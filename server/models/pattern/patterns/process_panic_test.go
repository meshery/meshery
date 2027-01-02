package patterns

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models/pattern/patterns/k8s"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta2/component"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
)

const kubeconfigTemplate = `apiVersion: v1
kind: Config
current-context: test
clusters:
- name: test
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: test
    user: test
users:
- name: test
  user: {}
`

func testComponent(name string) component.ComponentDefinition {
	return component.ComponentDefinition{
		DisplayName: name,
		Model:       &modelv1beta2.ModelDefinition{Name: "kubernetes"},
		Component:   component.Component{Kind: "ConfigMap", Version: "v1"},
	}
}

func stubApply(t *testing.T, apply func(cluster, name string) error) {
	t.Helper()
	original := applyComponent
	t.Cleanup(func() { applyComponent = original })
	applyComponent = func(_ context.Context, kcli *kubernetes.Client, comp component.ComponentDefinition, _ bool, _ k8s.DeployOptions) error {
		return apply(kcli.RestConfig.Host, comp.DisplayName)
	}
}

// process deploys the components to the clusters and returns what was reported
// for each, keyed by cluster and component.
func process(t *testing.T, clusters []string, comps ...component.ComponentDefinition) map[string]map[string]DeploymentMessagePerComp {
	t.Helper()
	kubeconfigs := make([]string, 0, len(clusters))
	for _, cluster := range clusters {
		kubeconfigs = append(kubeconfigs, fmt.Sprintf(kubeconfigTemplate, cluster))
	}

	msgs, err := Process(context.Background(), kubeconfigs, comps, false, "design", nil, "user", nil,
		connection.Connection{Kind: "kubernetes"}, false, false)
	if err != nil {
		t.Fatalf("Process returned %v, want the failure on the component's own entry", err)
	}

	reported := map[string]map[string]DeploymentMessagePerComp{}
	for _, msg := range msgs {
		reported[msg.Location] = map[string]DeploymentMessagePerComp{}
		for _, summary := range msg.Summary {
			reported[msg.Location][summary.CompName] = summary
		}
	}
	return reported
}

// The goroutine that applies to a cluster is out of reach of the recover in the
// Provision stage, so a panic there has to be contained where it happens.
func TestProcess_PanicFailsOnlyThatComponentOnThatCluster(t *testing.T) {
	const broken, healthy = "https://broken.invalid", "https://healthy.invalid"
	stubApply(t, func(cluster, name string) error {
		if cluster == broken && name == "faulty" {
			panic("boom")
		}
		return nil
	})

	reported := process(t, []string{broken, healthy}, testComponent("faulty"), testComponent("next"))

	faulty, ok := reported[broken]["faulty"]
	if !ok {
		t.Fatalf("nothing was reported for the component that panicked: %v", reported)
	}
	if faulty.Success {
		t.Error("the component that panicked was reported as deployed")
	}
	if got := errors.GetCode(faulty.Error); got != ErrProvisionPanicCode {
		t.Errorf("error code %q, want %q", got, ErrProvisionPanicCode)
	}
	if faulty.Error == nil || !strings.Contains(faulty.Error.Error(), "boom") {
		t.Errorf("error %v does not say what the panic was", faulty.Error)
	}

	for _, other := range []struct{ cluster, name string }{{broken, "next"}, {healthy, "faulty"}, {healthy, "next"}} {
		if got, ok := reported[other.cluster][other.name]; !ok || !got.Success {
			t.Errorf("%s on %s: reported %+v (found %t), want it deployed", other.name, other.cluster, got, ok)
		}
	}
}

func TestProcess_PanicOnComponentWithoutModelIsReportedAsFailed(t *testing.T) {
	const cluster = "https://cluster.invalid"
	stubApply(t, func(_, name string) error {
		if name == "no-model" {
			panic("boom")
		}
		return nil
	})

	noModel := testComponent("no-model")
	noModel.Model = nil
	reported := process(t, []string{cluster}, noModel, testComponent("next"))

	got, ok := reported[cluster]["no-model"]
	if !ok {
		t.Fatalf("nothing was reported for the component without a model: %v", reported)
	}
	if got.Success {
		t.Error("the component without a model that panicked was reported as deployed")
	}
	if code := errors.GetCode(got.Error); code != ErrProvisionPanicCode {
		t.Errorf("error code %q, want %q", code, ErrProvisionPanicCode)
	}
	if next := reported[cluster]["next"]; !next.Success {
		t.Errorf("the component after it was reported as %+v, want it deployed", next)
	}
}

// A component with prerequisites has two entries, one for them and one for
// itself, and a panic while applying it takes the place of the second only.
func TestProcess_PanicKeepsThePrerequisiteEntry(t *testing.T) {
	comp := testComponent("gateway")
	comp.Model.Name = "istio" // only components outside the kubernetes model have prerequisites

	deploy := func(apply func(cluster, name string) error) []DeploymentMessagePerComp {
		t.Helper()
		stubApply(t, apply)
		msgs, err := Process(context.Background(), []string{fmt.Sprintf(kubeconfigTemplate, "https://cluster.invalid")},
			[]component.ComponentDefinition{comp}, false, "design", nil, "user", nil,
			connection.Connection{Kind: "kubernetes"}, false, false)
		if err != nil || len(msgs) != 1 {
			t.Fatalf("Process returned %d clusters and error %v, want 1 and none", len(msgs), err)
		}
		return msgs[0].Summary
	}

	for name, tc := range map[string]struct {
		apply       func(cluster, name string) error
		wantSuccess bool
	}{
		"applied":  {func(string, string) error { return nil }, true},
		"panicked": {func(string, string) error { panic("boom") }, false},
	} {
		t.Run(name, func(t *testing.T) {
			summary := deploy(tc.apply)
			if len(summary) != 2 {
				t.Fatalf("reported %d entries, want the prerequisite and the component: %+v", len(summary), summary)
			}
			if !summary[0].IsPrerequisite || !summary[0].Success {
				t.Errorf("first entry %+v, want the successful prerequisite", summary[0])
			}
			if summary[1].IsPrerequisite || summary[1].Success != tc.wantSuccess {
				t.Errorf("second entry %+v, want the component with success %t", summary[1], tc.wantSuccess)
			}
		})
	}
}
