// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package helm

import (
	"encoding/json"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/yaml"
)

func TestMesheryServiceExcludesConnectionTestPod(t *testing.T) {
	for _, release := range []string{"meshery", "2026", "true", "null"} {
		t.Run(release, func(t *testing.T) { checkMesheryServiceSelector(t, release, "") })
	}
	for _, name := range []string{"true", "null"} {
		t.Run("nameOverride-"+name, func(t *testing.T) { checkMesheryServiceSelector(t, "staging", name) })
	}
}

func checkMesheryServiceSelector(t *testing.T, release, nameOverride string) {
	t.Helper()
	chart, err := loader.LoadDir("meshery")
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]any{"testCase": map[string]any{"enabled": true}}
	wantName := chart.Name()
	if nameOverride != "" {
		values["nameOverride"] = nameOverride
		wantName = nameOverride
	}
	if err := chartutil.ProcessDependencies(chart, values); err != nil {
		t.Fatal(err)
	}
	renderValues, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: release, Namespace: "meshery"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, renderValues)
	if err != nil {
		t.Fatal(err)
	}

	var svc corev1.Service
	var deploy appsv1.Deployment
	var hook corev1.Pod
	for name, obj := range map[string]any{
		"service.yaml": &svc, "deployment.yaml": &deploy, "tests/test-connection.yaml": &hook,
	} {
		manifest := rendered["meshery/templates/"+name]
		if manifest == "" {
			t.Fatalf("missing %s", name)
		}
		// Preserve YAML scalar types during decoding, as the API server expects string labels.
		data, err := yaml.YAMLToJSON([]byte(manifest))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := json.Unmarshal(data, obj); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for source, fields := range map[string]map[string]string{
		"Service labels": svc.Labels, "Service selector": svc.Spec.Selector,
		"Deployment labels": deploy.Labels, "Pod labels": deploy.Spec.Template.Labels,
		"Deployment selector": deploy.Spec.Selector.MatchLabels,
	} {
		if got := fields["app.kubernetes.io/name"]; got != wantName {
			t.Errorf("%s: name label = %q, want %q", source, got, wantName)
		}
		if got := fields["app.kubernetes.io/instance"]; got != release {
			t.Errorf("%s: release label = %q, want %q", source, got, release)
		}
	}
	if got := hook.Labels["app.kubernetes.io/instance"]; got != release {
		t.Errorf("hook release label = %q, want %q", got, release)
	}
	if svc.Name != wantName || deploy.Name != wantName {
		t.Errorf("Service and Deployment names = %q and %q, want %q", svc.Name, deploy.Name, wantName)
	}
	selector := labels.SelectorFromSet(svc.Spec.Selector)
	if selector.Empty() || !selector.Matches(labels.Set(deploy.Spec.Template.Labels)) {
		t.Fatalf("Service selector %q does not select the server Pod template", selector)
	}
	if selector.Matches(labels.Set(hook.Labels)) {
		t.Fatalf("Service selector %q also selects test Pod %s", selector, hook.Name)
	}
}
