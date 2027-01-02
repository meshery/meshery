package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/meshery/meshery/server/models/pattern/patterns/k8s"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/meshery/meshery/server/models"
	patterncore "github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshery/server/models/pattern/planner"
	"github.com/meshery/meshery/server/models/pattern/stages"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	meshkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/sirupsen/logrus"
	kubeerror "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest/fake"
)

func mutateTestComponent(displayName, kind string) *component.ComponentDefinition {
	return &component.ComponentDefinition{
		ID:          uuid.Must(uuid.NewV4()),
		DisplayName: displayName,
		Component:   component.Component{Kind: kind},
	}
}

func newMutateActionProvider(t *testing.T) *serviceActionProvider {
	t.Helper()

	log, err := logger.New("mutate-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	return &serviceActionProvider{log: log}
}

// The dependency Mutate writes has to be one the execution plan can resolve: a
// dependency names another component of the same design by its name, and no
// component depends on itself.
func TestMutateOrdersComponentsBehindACustomResourceDefinition(t *testing.T) {
	crd := mutateTestComponent("widgets.example.com", "CustomResourceDefinition")
	widget := mutateTestComponent("a widget", "Widget")

	design := pattern.PatternFile{
		ID:         uuid.Must(uuid.NewV4()),
		Name:       "mutate-test",
		Components: []*component.ComponentDefinition{crd, widget},
	}

	newMutateActionProvider(t).Mutate(&design)

	dependsOn, err := planner.DeclaredDependencies(design.Name, widget)
	if err != nil {
		t.Fatalf("the dependency Mutate wrote cannot be read back: %v", err)
	}

	if len(dependsOn) != 1 || dependsOn[0] != crd.DisplayName {
		t.Errorf("%q depends on %v, want [%q]", widget.DisplayName, dependsOn, crd.DisplayName)
	}

	for _, dep := range dependsOn {
		if dep == widget.DisplayName || dep == widget.ID.String() {
			t.Errorf("%q was made to depend on itself through %q", widget.DisplayName, dep)
		}
	}

	if crdDependsOn, err := planner.DeclaredDependencies(design.Name, crd); err != nil || len(crdDependsOn) != 0 {
		t.Errorf("the custom resource definition depends on %v (err %v), want nothing", crdDependsOn, err)
	}

	// The plan is what consumes the dependency, so building one is what proves
	// Mutate wrote a value that is actually usable.
	plan, err := planner.CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("no plan could be built from the design Mutate produced: %v", err)
	}

	log, err := logger.New("mutate-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	order := []string{}
	if err := plan.Execute(context.Background(), func(_ context.Context, id string, comp component.ComponentDefinition) bool {
		order = append(order, comp.DisplayName)
		return true
	}, func(string, component.ComponentDefinition, string) {}, log); err != nil {
		t.Fatalf("the plan could not be executed: %v", err)
	}

	if len(order) != 2 || order[0] != crd.DisplayName {
		t.Errorf("deployed in the order %v, want the custom resource definition first", order)
	}
}

// A design that already declares the dependency Mutate would add is left alone,
// rather than accumulating the same name twice.
func TestMutateDoesNotRepeatADependencyTheDesignAlreadyDeclares(t *testing.T) {
	crd := mutateTestComponent("widgets.example.com", "CustomResourceDefinition")
	widget := mutateTestComponent("a widget", "Widget")
	widget.Metadata.AdditionalProperties = map[string]interface{}{
		"dependsOn": []interface{}{crd.DisplayName},
	}

	design := pattern.PatternFile{
		ID:         uuid.Must(uuid.NewV4()),
		Name:       "mutate-test",
		Components: []*component.ComponentDefinition{crd, widget},
	}

	newMutateActionProvider(t).Mutate(&design)

	dependsOn, err := planner.DeclaredDependencies(design.Name, widget)
	if err != nil {
		t.Fatalf("the dependency Mutate wrote cannot be read back: %v", err)
	}

	if len(dependsOn) != 1 || dependsOn[0] != crd.DisplayName {
		t.Errorf("%q depends on %v, want [%q]", widget.DisplayName, dependsOn, crd.DisplayName)
	}
}

// TestGetNamespaceNameFromComponent tests extracting namespace names from component metadata, configuration, or display name fallback.
func TestGetNamespaceNameFromComponent(t *testing.T) {
	t.Run("returns DisplayName even when metadata.name differs", func(t *testing.T) {
		cmp := &component.ComponentDefinition{
			DisplayName: "staging",
			Configuration: map[string]interface{}{
				"metadata": map[string]interface{}{
					"name": "production",
				},
			},
		}
		if name := getNamespaceNameFromComponent(cmp); name != "staging" {
			t.Errorf("got %q, want %q", name, "staging")
		}
	})

	t.Run("returns DisplayName without configuration", func(t *testing.T) {
		cmp := &component.ComponentDefinition{
			DisplayName: "fallback-display-name",
		}
		if name := getNamespaceNameFromComponent(cmp); name != "fallback-display-name" {
			t.Errorf("got %q, want %q", name, "fallback-display-name")
		}
	})

	t.Run("returns empty string for nil component", func(t *testing.T) {
		if name := getNamespaceNameFromComponent(nil); name != "" {
			t.Errorf("got %q, want empty string", name)
		}
	})
}

// TestCollectDeclaredNamespaces pins that a Namespace is registered under the name deploy creates it with,
// its DisplayName, and never under a differing metadata.name.
func TestCollectDeclaredNamespaces(t *testing.T) {
	ns := mutateTestComponent("staging", "Namespace")
	ns.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"name": "production"},
	}
	workload := mutateTestComponent("web", "Deployment")

	got := collectDeclaredNamespaces([]*component.ComponentDefinition{ns, workload, nil})

	if len(got) != 1 || !got["staging"] {
		t.Fatalf("got %v, want only %q declared", got, "staging")
	}
	if got["production"] {
		t.Errorf("metadata.name %q must not be registered; deploy creates the Namespace as %q", "production", "staging")
	}
}

// TestCollectDeclaredKinds pins that only what a custom resource definition will serve counts as declared.
func TestCollectDeclaredKinds(t *testing.T) {
	crd := func(group string) *component.ComponentDefinition {
		c := mutateTestComponent("widgets.example.com", "CustomResourceDefinition")
		c.Configuration = map[string]interface{}{"spec": map[string]interface{}{
			"group": group,
			"names": map[string]interface{}{"kind": "Widget", "plural": "widgets"},
			"versions": []interface{}{
				map[string]interface{}{"name": "v1", "served": true},
				map[string]interface{}{"name": "v1beta1", "served": false},
			},
		}}
		return c
	}
	empty := mutateTestComponent("empty", "CustomResourceDefinition")
	otherKind := crd("other.example.com")
	otherKind.Component.Kind = "Deployment"

	got := collectDeclaredKinds([]*component.ComponentDefinition{crd("example.com"), crd(""), empty, otherKind, nil})

	want := schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Widget"}
	if len(got) != 1 || !got[want] {
		t.Fatalf("got %v, want only %v declared", got, want)
	}
}

// fakeCluster is a stand-in API server for DryRun tests. It serves discovery for core/v1 and
// networking.k8s.io/v1 unless discovery is broken, records the path of every dry-run request, and
// answers dry-runs with the response chosen by respond.
type fakeCluster struct {
	server *httptest.Server
	mu     sync.Mutex
	paths  []string
}

func newFakeCluster(t *testing.T, brokenDiscovery bool, respond func(path string, body []byte) (int, interface{})) *fakeCluster {
	t.Helper()

	discovery := map[string]interface{}{
		"/api": metav1.APIVersions{
			TypeMeta: metav1.TypeMeta{Kind: "APIVersions"},
			Versions: []string{"v1"},
		},
		"/apis": metav1.APIGroupList{
			TypeMeta: metav1.TypeMeta{Kind: "APIGroupList", APIVersion: "v1"},
			Groups: []metav1.APIGroup{{
				Name:             "networking.k8s.io",
				Versions:         []metav1.GroupVersionForDiscovery{{GroupVersion: "networking.k8s.io/v1", Version: "v1"}},
				PreferredVersion: metav1.GroupVersionForDiscovery{GroupVersion: "networking.k8s.io/v1", Version: "v1"},
			}},
		},
		"/api/v1": metav1.APIResourceList{
			TypeMeta:     metav1.TypeMeta{Kind: "APIResourceList", APIVersion: "v1"},
			GroupVersion: "v1",
			APIResources: []metav1.APIResource{{Name: "namespaces", Kind: "Namespace", Verbs: []string{"create", "delete", "get"}}},
		},
		"/apis/networking.k8s.io/v1": metav1.APIResourceList{
			TypeMeta:     metav1.TypeMeta{Kind: "APIResourceList", APIVersion: "v1"},
			GroupVersion: "networking.k8s.io/v1",
			APIResources: []metav1.APIResource{{Name: "ingresses", Namespaced: true, Kind: "Ingress", Verbs: []string{"create", "delete", "get"}}},
		},
	}

	fc := &fakeCluster{}
	fc.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Query().Get("dryRun") != "All" {
			obj, ok := discovery[r.URL.Path]
			if brokenDiscovery || !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(obj)
			return
		}

		body, _ := io.ReadAll(r.Body)
		fc.mu.Lock()
		fc.paths = append(fc.paths, r.URL.Path)
		fc.mu.Unlock()

		code, obj := respond(r.URL.Path, body)
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(obj)
	}))
	t.Cleanup(fc.server.Close)
	return fc
}

func (fc *fakeCluster) kubeconfig() string {
	return fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: fake
  cluster:
    server: %s
contexts:
- name: fake
  context:
    cluster: fake
    user: fake
current-context: fake
users:
- name: fake
  user:
    token: fake
`, fc.server.URL)
}

func (fc *fakeCluster) requestedPaths() []string {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return append([]string(nil), fc.paths...)
}

// echoDryRun answers a dry-run create the way the API server does on success: with the object itself.
func echoDryRun(_ string, body []byte) (int, interface{}) {
	return http.StatusCreated, json.RawMessage(body)
}

// namespaceNotFoundStatus is the Status the API server returns when creating into a missing namespace.
func namespaceNotFoundStatus(ns string) metav1.Status {
	status := kubeerror.NewNotFound(schema.GroupResource{Resource: "namespaces"}, ns).ErrStatus
	status.TypeMeta = metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}
	return status
}

func dryRunTestComponent(displayName, kind, version string, configuration map[string]interface{}) *component.ComponentDefinition {
	cmp := mutateTestComponent(displayName, kind)
	cmp.Component.Version = version
	cmp.Configuration = configuration
	return cmp
}

// TestDryRunCreateFallsBackOnlyForNamespacesDeployCreates runs DryRun end to end on the create path: a workload
// in a Namespace the design declares, or in one the credentials may create, is validated against default, while a
// workload in a namespace that deploy could not create fails with the original NotFound.
func TestDryRunCreateFallsBackOnlyForNamespacesDeployCreates(t *testing.T) {
	const (
		stagingPath    = "/apis/networking.k8s.io/v1/namespaces/staging/ingresses"
		productionPath = "/apis/networking.k8s.io/v1/namespaces/production/ingresses"
		teamPath       = "/apis/networking.k8s.io/v1/namespaces/team/ingresses"
		defaultPath    = "/apis/networking.k8s.io/v1/namespaces/default/ingresses"
	)
	cluster := newFakeCluster(t, false, func(path string, body []byte) (int, interface{}) {
		switch path {
		case stagingPath:
			return http.StatusNotFound, namespaceNotFoundStatus("staging")
		case productionPath:
			return http.StatusNotFound, namespaceNotFoundStatus("production")
		case teamPath:
			return http.StatusNotFound, namespaceNotFoundStatus("team")
		case "/api/v1/namespaces":
			if bytes.Contains(body, []byte(`"production"`)) {
				status := kubeerror.NewForbidden(schema.GroupResource{Resource: "namespaces"}, "production", nil).ErrStatus
				status.TypeMeta = metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}
				return http.StatusForbidden, status
			}
		}
		return echoDryRun(path, body)
	})

	// Deploy creates this Namespace as "staging", its DisplayName, not as its metadata.name.
	namespace := dryRunTestComponent("staging", "Namespace", "v1", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "production"},
	})
	inDeclared := dryRunTestComponent("web", "Ingress", "networking.k8s.io/v1", map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "staging"},
	})
	inCreatable := dryRunTestComponent("jobs", "Ingress", "networking.k8s.io/v1", map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team"},
	})
	alsoCreatable := dryRunTestComponent("reports", "Ingress", "networking.k8s.io/v1", map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team"},
	})
	inUndeclared := dryRunTestComponent("api", "Ingress", "networking.k8s.io/v1", map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "production"},
	})

	sap := newMutateActionProvider(t)
	sap.ctxTokubeconfig = map[string]string{"ctx-a": cluster.kubeconfig()}

	resp, err := sap.DryRun([]*component.ComponentDefinition{namespace, inDeclared, inCreatable, alsoCreatable, inUndeclared})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !resp["staging"]["ctx-a"].Success {
		t.Errorf("expected the Namespace to pass, got %+v", resp["staging"]["ctx-a"].Error)
	}
	if !resp["web"]["ctx-a"].Success {
		t.Errorf("expected the workload in the declared namespace to pass against default, got %+v", resp["web"]["ctx-a"].Error)
	}
	if !resp["jobs"]["ctx-a"].Success {
		t.Errorf("expected the workload in the namespace deploy creates to pass, got %+v", resp["jobs"]["ctx-a"].Error)
	}
	if !resp["reports"]["ctx-a"].Success {
		t.Errorf("expected the second workload in that namespace to pass, got %+v", resp["reports"]["ctx-a"].Error)
	}
	if resp["api"]["ctx-a"].Success {
		t.Errorf("expected the workload in the namespace deploy cannot create to fail")
	}

	defaultRetries, namespaceCreates := 0, 0
	for _, path := range cluster.requestedPaths() {
		switch path {
		case defaultPath:
			defaultRetries++
		case "/api/v1/namespaces":
			namespaceCreates++
		}
	}
	if namespaceCreates != 3 {
		t.Errorf("expected three namespace creates (the declared one, and one check each for team and production), got %d in %v", namespaceCreates, cluster.requestedPaths())
	}
	if defaultRetries != 3 {
		t.Errorf("expected exactly three retries against default (for web, jobs and reports), got %d in %v", defaultRetries, cluster.requestedPaths())
	}
}

// TestDryRunMultiClusterWithFailingDiscovery pins that a context whose discovery fails falls back to the
// default resource mapping without affecting another context, and that both contexts get a result.
func TestDryRunMultiClusterWithFailingDiscovery(t *testing.T) {
	healthy := newFakeCluster(t, false, echoDryRun)
	broken := newFakeCluster(t, true, echoDryRun)

	web := dryRunTestComponent("web", "Ingress", "networking.k8s.io/v1", map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team"},
	})

	sap := newMutateActionProvider(t)
	sap.ctxTokubeconfig = map[string]string{
		"healthy": healthy.kubeconfig(),
		"broken":  broken.kubeconfig(),
	}

	resp, err := sap.DryRun([]*component.ComponentDefinition{web})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp["web"]) != 2 {
		t.Fatalf("expected a result for both contexts, got %v", resp["web"])
	}
	for ctxID, r := range resp["web"] {
		if !r.Success {
			t.Errorf("context %s: expected success, got %+v", ctxID, r.Error)
		}
	}

	if got := healthy.requestedPaths(); len(got) != 1 || got[0] != "/apis/networking.k8s.io/v1/namespaces/team/ingresses" {
		t.Errorf("healthy context should use the discovered path, got %v", got)
	}
	if got := broken.requestedPaths(); len(got) != 1 || got[0] != "/apis/networking.k8s.io/v1/namespaces/team/ingresss" {
		t.Errorf("broken context should use the default mapping, got %v", got)
	}
}

// TestDryRunPreservesFailureCausesOverHTTP drives sap.DryRun end-to-end against a disposable
// Kubernetes API server over localhost HTTP and verifies that parseDryRunFailure preserves
// per-cause field descriptions (even when a cause message is empty) and handles incomplete
// Status payloads without panicking.
func TestDryRunPreservesFailureCausesOverHTTP(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		status     metav1.Status
		want       []patterncore.DryRunFailureCause
	}{
		{
			name:       "empty cause message preserves field name",
			statusCode: http.StatusUnprocessableEntity,
			status: metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure,
				Message:  "validation failed",
				Reason:   metav1.StatusReasonInvalid,
				Code:     http.StatusUnprocessableEntity,
				Details: &metav1.StatusDetails{
					Causes: []metav1.StatusCause{
						{Type: metav1.CauseTypeFieldValueInvalid, Field: "spec.a", Message: "first error"},
						{Type: metav1.CauseTypeFieldValueInvalid, Field: "spec.b", Message: ""},
					},
				},
			},
			want: []patterncore.DryRunFailureCause{
				{Type: string(metav1.CauseTypeFieldValueInvalid), FieldPath: "web.settings.spec.a", Message: "first error"},
				{Type: string(metav1.CauseTypeFieldValueInvalid), FieldPath: "web.settings.spec.b", Message: "Field 'spec.b': "},
			},
		},
		{
			name:       "several causes with incomplete entry",
			statusCode: http.StatusUnprocessableEntity,
			status: metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure,
				Reason:   metav1.StatusReasonInvalid,
				Code:     http.StatusUnprocessableEntity,
				Details: &metav1.StatusDetails{
					Causes: []metav1.StatusCause{
						{Type: metav1.CauseTypeFieldValueInvalid, Field: "spec.replicas", Message: "must be positive"},
						{},
						{Type: metav1.CauseTypeFieldValueRequired, Field: "metadata.labels.app", Message: "missing"},
					},
				},
			},
			want: []patterncore.DryRunFailureCause{
				{Type: string(metav1.CauseTypeFieldValueInvalid), FieldPath: "web.settings.spec.replicas", Message: "must be positive"},
				{Type: "Failure", FieldPath: "unknown"},
				{Type: string(metav1.CauseTypeFieldValueRequired), FieldPath: "web.labels", Message: "missing"},
			},
		},
		{
			name:       "no details",
			statusCode: http.StatusForbidden,
			status: metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure,
				Message:  "denied",
				Reason:   metav1.StatusReasonForbidden,
				Code:     http.StatusForbidden,
			},
			want: []patterncore.DryRunFailureCause{
				{Type: string(metav1.StatusReasonForbidden), FieldPath: "unknown", Message: "denied"},
			},
		},
		{
			name:       "empty causes",
			statusCode: http.StatusUnprocessableEntity,
			status: metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure,
				Reason:   metav1.StatusReasonInvalid,
				Code:     http.StatusUnprocessableEntity,
				Details:  &metav1.StatusDetails{Causes: []metav1.StatusCause{}},
			},
			want: []patterncore.DryRunFailureCause{
				{Type: string(metav1.StatusReasonInvalid), FieldPath: "unknown"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cluster := newFakeCluster(t, false, func(_ string, _ []byte) (int, interface{}) {
				return tt.statusCode, tt.status
			})

			web := dryRunTestComponent("web", "Ingress", "networking.k8s.io/v1", map[string]interface{}{
				"metadata": map[string]interface{}{"namespace": "team"},
			})

			sap := newMutateActionProvider(t)
			sap.ctxTokubeconfig = map[string]string{"ctx-a": cluster.kubeconfig()}

			resp, err := sap.DryRun([]*component.ComponentDefinition{web})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			result, ok := resp["web"]["ctx-a"]
			if !ok {
				t.Fatalf("missing dry-run result for web/ctx-a: %+v", resp)
			}
			if result.Success {
				t.Fatalf("expected dry-run failure, got success")
			}

			want := &patterncore.DryRunResponse{Status: "Failure", Causes: tt.want}
			if diff := cmp.Diff(want, result.Error, cmpopts.IgnoreFields(patterncore.DryRunFailureCause{}, "Message")); diff != "" {
				t.Fatalf("unexpected failure (-want +got):\n%s", diff)
			}
			for i, cause := range result.Error.Causes {
				if !strings.Contains(cause.Message, tt.want[i].Message) {
					t.Errorf("cause %d has message %q, want it to contain %q", i, cause.Message, tt.want[i].Message)
				}
			}

			encoded, err := json.Marshal(result.Error)
			if err != nil {
				t.Fatalf("failed to marshal DryRunResponse: %v", err)
			}
			t.Logf("dry-run response JSON: %s", encoded)
		})
	}
}

// TestDryRunComponent_PreservesComponentOnDelete verifies that dry-run delete operations do not strip component configuration and preserve original spec.
func TestDryRunComponent_PreservesComponentOnDelete(t *testing.T) {
	originalConfig := map[string]interface{}{
		"metadata": map[string]interface{}{
			"name":      "my-workload",
			"namespace": "default",
		},
		"spec": map[string]interface{}{
			"replicas": 3,
		},
	}
	cmp := &component.ComponentDefinition{
		DisplayName: "my-workload",
		Component: component.Component{
			Kind:    "Deployment",
			Version: "apps/v1",
		},
		Configuration: originalConfig,
	}

	rClient := &fake.RESTClient{
		NegotiatedSerializer: serializer.NewCodecFactory(runtime.NewScheme()).WithoutConversion(),
		GroupVersion:         schema.GroupVersion{Group: "apps", Version: "v1"},
		Client: fake.CreateHTTPClient(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodDelete {
				t.Fatalf("expected DELETE request, got %s", req.Method)
			}
			status := metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusSuccess,
			}
			data, err := json.Marshal(status)
			if err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewReader(data)),
			}, nil
		}),
	}
	fakeClient := &meshkube.Client{
		KubeClient: kubernetes.New(rClient),
	}

	dResp, err := dryRunComponent(fakeClient, cmp, true, k8s.DryRunOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !dResp.Success {
		t.Fatalf("expected dResp.Success to be true, got false, Error: %+v", dResp.Error)
	}
	if dResp.Component == nil || dResp.Component.Configuration["spec"] == nil {
		t.Errorf("expected dResp.Component.Configuration to retain spec, got: %v", dResp.Component)
	}
	// Original component configuration must remain untouched
	if cmp.Configuration["spec"] == nil {
		t.Errorf("original component configuration was mutated: %v", cmp.Configuration)
	}
}

// postDryRun sends a design to PatternFileHandler as a dry-run and returns the recorded response. The
// registry holds the Namespace, EnvoyFilter and HelmRelease kinds of the kubernetes model. A nil cluster means that no
// Kubernetes cluster is connected.
func postDryRun(t *testing.T, cluster *fakeCluster, components []interface{}) *httptest.ResponseRecorder {
	t.Helper()

	rm, db := newTestRegistryDB(t)
	seedNamespaceComponent(t, rm)
	seedKubernetesComponent(t, rm, "EnvoyFilter")
	seedKubernetesComponentWithSchema(t, rm, "HelmRelease", helmReleaseSchema)
	if err := db.AutoMigrate(events.Event{}); err != nil {
		t.Fatalf("failed to migrate events: %v", err)
	}
	log, err := logger.New("dry-run-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config:          &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("Events")},
		log:             log,
		SystemID:        &systemID,
		registryManager: rm,
	}
	provider := &models.DefaultLocalProvider{EventsPersister: &models.EventsPersister{DB: db}, GenericPersister: db}

	design, err := json.Marshal(map[string]interface{}{
		"id":            uuid.Must(uuid.NewV4()).String(),
		"name":          "dry-run-test",
		"schemaVersion": "designs.meshery.io/v1beta3",
		"version":       "0.0.1",
		"components":    components,
	})
	if err != nil {
		t.Fatalf("failed to encode the design: %v", err)
	}
	body, err := json.Marshal(models.MesheryPatternFileDeployPayload{PatternFile: string(design)})
	if err != nil {
		t.Fatalf("failed to encode the payload: %v", err)
	}

	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "token")
	k8sContexts := []models.K8sContext{}
	if cluster != nil {
		k8sContexts = append(k8sContexts, models.K8sContext{
			ID:      "ctx-a",
			Name:    "fake",
			Cluster: map[string]interface{}{"name": "fake", "cluster": map[string]interface{}{"server": cluster.server.URL}},
			Auth:    map[string]interface{}{"name": "fake", "user": map[string]interface{}{"token": "fake"}},
		})
	}
	ctx = context.WithValue(ctx, models.KubeClustersKey, k8sContexts)
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/deploy?dryRun=true", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.PatternFileHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	return rec
}

// designComponent describes a component that carries a model reference but no model of its own.
func designComponent(displayName, kind, version string) map[string]interface{} {
	return map[string]interface{}{
		"id":             uuid.Must(uuid.NewV4()).String(),
		"displayName":    displayName,
		"component":      map[string]interface{}{"kind": kind, "version": version},
		"modelReference": map[string]interface{}{"name": "kubernetes"},
		"configuration":  map[string]interface{}{},
		"metadata":       map[string]interface{}{},
	}
}

// TestPatternFileHandlerDryRunReportsEveryComponent runs a 19-component design through the handler. One
// component is rejected by Kubernetes; the other 18 keep their own successful results.
//
// The design of #24856 is not available, so this is a stand-in of the same size.
func TestPatternFileHandlerDryRunReportsEveryComponent(t *testing.T) {
	cluster := newFakeCluster(t, false, func(path string, body []byte) (int, interface{}) {
		if strings.Contains(string(body), `"ns-7"`) {
			return http.StatusUnprocessableEntity, metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure,
				Reason:   metav1.StatusReasonInvalid,
				Code:     http.StatusUnprocessableEntity,
				Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{
					{Type: metav1.CauseTypeFieldValueInvalid, Field: "metadata.name", Message: "bad name"},
				}},
			}
		}
		return echoDryRun(path, body)
	})

	components := []interface{}{}
	for i := 0; i < 19; i++ {
		components = append(components, designComponent(fmt.Sprintf("ns-%d", i), "Namespace", "v1"))
	}
	rec := postDryRun(t, cluster, components)
	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var got map[string]map[string]map[string]patterncore.DryRunResponseWrapper
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("failed to decode the response: %v", err)
	}
	results := got[stages.DryRunResponseKey]
	if len(results) != 19 {
		t.Fatalf("got %d component results, want 19", len(results))
	}
	for name, perContext := range results {
		result := perContext["ctx-a"]
		if want := name != "ns-7"; result.Success != want {
			t.Errorf("%s: got success %t, want %t (error %+v)", name, result.Success, want, result.Error)
		}
	}
	failure := results["ns-7"]["ctx-a"].Error
	if failure == nil || len(failure.Causes) != 1 || failure.Causes[0].FieldPath != "ns-7.name" {
		t.Errorf("got failure %+v for ns-7, want one cause on ns-7.name", failure)
	}
}

// TestPatternFileHandlerDryRunRejectsUnusableComponents covers designs that used to panic the handler
// (#24856). Each now gets an error naming the problem, and nothing is sent to the cluster.
func TestPatternFileHandlerDryRunRejectsUnusableComponents(t *testing.T) {
	withoutReference := designComponent("orphan", "Widget", "example.com/v1")
	delete(withoutReference, "modelReference")

	malformedSpec := designComponent("filter", "EnvoyFilter", "v1")
	malformedSpec["configuration"] = map[string]interface{}{"spec": "not an object"}

	tests := []struct {
		name     string
		bad      interface{}
		wantCode int
		want     []string
	}{
		{"no model, unknown to the registry", designComponent("gateway", "Widget", "example.com/v1"), http.StatusInternalServerError, []string{"gateway", "Widget", "model: kubernetes"}},
		{"no model and no model reference", withoutReference, http.StatusInternalServerError, []string{"orphan", "model name is required"}},
		{"spec that is not an object", malformedSpec, http.StatusInternalServerError, []string{"invalid spec provided for component: EnvoyFilter"}},
		{"null component", nil, http.StatusBadRequest, []string{"component at index 18 of the design is empty"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cluster := newFakeCluster(t, false, echoDryRun)
			components := []interface{}{}
			for i := 0; i < 18; i++ {
				components = append(components, designComponent(fmt.Sprintf("ns-%d", i), "Namespace", "v1"))
			}
			rec := postDryRun(t, cluster, append(components, tt.bad))

			if rec.Code != tt.wantCode {
				t.Errorf("got status %d, want %d", rec.Code, tt.wantCode)
			}
			for _, want := range tt.want {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("response %s does not mention %q", rec.Body.String(), want)
				}
			}
			if paths := cluster.requestedPaths(); len(paths) != 0 {
				t.Errorf("the cluster was called at %v, want no calls", paths)
			}
		})
	}
}

// A valid design that the server cannot process is a server error, not a fault of the design.
func TestPatternFileHandlerDryRunWithoutAClusterIsAServerError(t *testing.T) {
	rec := postDryRun(t, nil, []interface{}{designComponent("ns", "Namespace", "v1")})

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("got status %d, want 500: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "cluster not being available") {
		t.Errorf("response %s does not name the unavailable cluster", rec.Body.String())
	}
}

func TestParseDryRunFailure(t *testing.T) {
	cause := func(typ, field, message string) map[string]interface{} {
		return map[string]interface{}{"reason": typ, "field": field, "message": message}
	}
	tests := []struct {
		name   string
		status map[string]interface{}
		want   []patterncore.DryRunFailureCause
	}{
		{"several causes, some incomplete", map[string]interface{}{
			"status": "Failure",
			"details": map[string]interface{}{"causes": []interface{}{
				cause("FieldValueInvalid", "spec.replicas", "must be positive"),
				cause("", "", ""),
				cause("FieldValueRequired", "metadata.labels.app", "missing"),
			}},
		}, []patterncore.DryRunFailureCause{
			{Type: "FieldValueInvalid", FieldPath: "web.settings.spec.replicas", Message: "must be positive"},
			{Type: "Failure", FieldPath: "unknown"},
			{Type: "FieldValueRequired", FieldPath: "web.labels", Message: "missing"},
		}},
		{"no details", map[string]interface{}{"status": "Failure", "message": "denied", "code": 403},
			[]patterncore.DryRunFailureCause{{Type: "Failure", FieldPath: "unknown", Message: "denied"}}},
		{"no details but a reason", map[string]interface{}{"status": "Failure", "reason": "Forbidden", "message": "denied", "code": 403},
			[]patterncore.DryRunFailureCause{{Type: "Forbidden", FieldPath: "unknown", Message: "denied"}}},
		{"empty causes", map[string]interface{}{"status": "Failure", "details": map[string]interface{}{"causes": []interface{}{}}},
			[]patterncore.DryRunFailureCause{{Type: "Failure", FieldPath: "unknown"}}},
		{"empty cause message preserves field name", map[string]interface{}{
			"status":  "Failure",
			"message": "validation failed",
			"details": map[string]interface{}{"causes": []interface{}{
				cause("FieldValueInvalid", "spec.a", "first error"),
				cause("FieldValueInvalid", "spec.b", ""),
			}},
		}, []patterncore.DryRunFailureCause{
			{Type: "FieldValueInvalid", FieldPath: "web.settings.spec.a", Message: "first error"},
			{Type: "FieldValueInvalid", FieldPath: "web.settings.spec.b", Message: "Field 'spec.b': "},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseDryRunFailure(tt.status, "web")
			want := &patterncore.DryRunResponse{Status: "Failure", Causes: tt.want}
			// MeshKit words the message around the one Kubernetes sent, so only the latter is compared.
			if diff := cmp.Diff(want, got, cmpopts.IgnoreFields(patterncore.DryRunFailureCause{}, "Message")); diff != "" {
				t.Fatalf("unexpected failure (-want +got):\n%s", diff)
			}
			for i, cause := range got.Causes {
				if !strings.Contains(cause.Message, tt.want[i].Message) {
					t.Errorf("cause %d has message %q, want it to contain %q", i, cause.Message, tt.want[i].Message)
				}
			}
		})
	}
}

// TestPatternFileHandler_RejectsInvalidBoolQueryParams verifies that a present
// but non-boolean flag value makes /api/pattern/deploy answer 400 before the
// handler does any design processing. Without this, a malformed dryRun was read
// as false and the request ran the provisioning pipeline instead of a dry run.
func TestPatternFileHandler_RejectsInvalidBoolQueryParams(t *testing.T) {
	log, err := logger.New("design-engine-flags-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	// SystemID is deliberately left nil. PatternFileHandler dereferences it as
	// soon as it starts processing the design, so if the flag validation did not
	// stop the request first, this test would panic instead of passing.
	h := &Handler{log: log}

	for _, flag := range []string{"dryRun", "skipCRD", "verify", "upgrade"} {
		t.Run(flag, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/pattern/deploy?"+flag+"=yes", bytes.NewReader([]byte(`{}`)))
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			rw := httptest.NewRecorder()

			h.PatternFileHandler(rw, req, &models.Preference{}, &models.User{}, nil)

			if rw.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body: %s", rw.Code, http.StatusBadRequest, rw.Body.String())
			}
			var resp struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rw.Body.Bytes(), &resp); err != nil {
				t.Fatalf("response is not valid JSON: %v; body: %s", err, rw.Body.String())
			}
			if resp.Code != ErrInvalidBoolQueryParamCode {
				t.Errorf("error code = %q, want %q", resp.Code, ErrInvalidBoolQueryParamCode)
			}
		})
	}
}

type patternResourceSpyProvider struct {
	*models.DefaultLocalProvider
	gotToken     string
	gotPage      string
	gotPageSize  string
	gotSearch    string
	gotOrder     string
	gotName      string
	gotNamespace string
	gotType      string
	gotOAMType   string
	result       *models.PatternResourcePage
	err          error
}

func (p *patternResourceSpyProvider) GetMesheryPatternResources(
	token, page, pageSize, search, order, name, namespace, typ, oamType string,
) (*models.PatternResourcePage, error) {
	p.gotToken = token
	p.gotPage = page
	p.gotPageSize = pageSize
	p.gotSearch = search
	p.gotOrder = order
	p.gotName = name
	p.gotNamespace = namespace
	p.gotType = typ
	p.gotOAMType = oamType
	return p.result, p.err
}

func TestServiceInfoProviderGetMesheryPatternResource(t *testing.T) {
	t.Run("passes page and pageSize in canonical order to provider", func(t *testing.T) {
		wantID := uuid.Must(uuid.NewV4())
		spy := &patternResourceSpyProvider{
			result: &models.PatternResourcePage{
				Resources: []*models.PatternResource{{ID: &wantID}},
			},
		}
		sip := &serviceInfoProvider{provider: spy, token: "tok-123"}

		gotID, err := sip.GetMesheryPatternResource("web", "default", "Deployment", "workload")
		if err != nil {
			t.Fatalf("GetMesheryPatternResource returned error: %v", err)
		}
		if gotID == nil || *gotID != wantID {
			t.Fatalf("GetMesheryPatternResource ID = %v, want %v", gotID, wantID)
		}
		if spy.gotToken != "tok-123" {
			t.Errorf("token = %q, want %q", spy.gotToken, "tok-123")
		}
		if spy.gotPage != "0" {
			t.Errorf("page = %q, want %q", spy.gotPage, "0")
		}
		if spy.gotPageSize != "1" {
			t.Errorf("pageSize = %q, want %q", spy.gotPageSize, "1")
		}
		if spy.gotName != "web" || spy.gotNamespace != "default" || spy.gotType != "Deployment" || spy.gotOAMType != "workload" {
			t.Errorf("filters = (%q, %q, %q, %q), want (web, default, Deployment, workload)",
				spy.gotName, spy.gotNamespace, spy.gotType, spy.gotOAMType)
		}
	})

	t.Run("finds persisted resource via DefaultLocalProvider", func(t *testing.T) {
		db, err := database.New(database.Options{
			Engine:   database.SQLITE,
			Filename: ":memory:",
		})
		if err != nil {
			t.Fatalf("open in-memory sqlite: %v", err)
		}
		if err := db.AutoMigrate(&models.PatternResource{}); err != nil {
			t.Fatalf("migrate PatternResource: %v", err)
		}

		persister := &models.PatternResourcePersister{DB: &db}
		saved, err := persister.SavePatternResource(&models.PatternResource{
			Name:      "web",
			Namespace: "default",
			Type:      "Deployment",
			OAMType:   "workload",
		})
		if err != nil {
			t.Fatalf("SavePatternResource: %v", err)
		}

		provider := &models.DefaultLocalProvider{
			MesheryPatternResourcePersister: persister,
		}
		sip := &serviceInfoProvider{provider: provider}

		gotID, err := sip.GetMesheryPatternResource("web", "default", "Deployment", "workload")
		if err != nil {
			t.Fatalf("GetMesheryPatternResource returned error: %v", err)
		}
		if gotID == nil || *gotID != *saved.ID {
			t.Fatalf("GetMesheryPatternResource ID = %v, want %v", gotID, saved.ID)
		}
	})

	t.Run("handles nil page and nil resource entry without panicking", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			page *models.PatternResourcePage
		}{
			{"nil page", nil},
			{"empty resources", &models.PatternResourcePage{}},
			{"nil first entry", &models.PatternResourcePage{Resources: []*models.PatternResource{nil}}},
			{"nil ID", &models.PatternResourcePage{Resources: []*models.PatternResource{{}}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sip := &serviceInfoProvider{provider: &patternResourceSpyProvider{result: tc.page}}
				gotID, err := sip.GetMesheryPatternResource("web", "default", "Deployment", "workload")
				if err == nil || gotID != nil {
					t.Fatalf("got (%v, %v), want (nil, resource not found error)", gotID, err)
				}
			})
		}
	})

	t.Run("propagates provider error", func(t *testing.T) {
		wantErr := fmt.Errorf("provider unavailable")
		sip := &serviceInfoProvider{provider: &patternResourceSpyProvider{err: wantErr}}
		gotID, err := sip.GetMesheryPatternResource("web", "default", "Deployment", "workload")
		if gotID != nil || err != wantErr {
			t.Fatalf("got (%v, %v), want (nil, %v)", gotID, err, wantErr)
		}
	})
}

func TestExtractWaitTimeout(t *testing.T) {
	cases := []struct {
		name    string
		url     string
		wait    bool
		want    string
		wantErr bool
	}{
		{"absent means default", "/api/pattern/deploy?wait=true", true, "0s", false},
		{"seconds", "/api/pattern/deploy?wait=true&waitTimeout=90s", true, "1m30s", false},
		{"invalid", "/api/pattern/deploy?wait=true&waitTimeout=soon", true, "", true},
		{"non-positive", "/api/pattern/deploy?wait=true&waitTimeout=-5s", true, "", true},
		{"malformed encoding", "/api/pattern/deploy?wait=true&waitTimeout=%zz", true, "", true},
		{"empty means default", "/api/pattern/deploy?wait=true&waitTimeout=", true, "0s", false},
		{"unrelated malformed pair ignored", "/api/pattern/deploy?wait=true&page=%zz&waitTimeout=90s", true, "1m30s", false},
		{"maximum accepted", "/api/pattern/deploy?wait=true&waitTimeout=30m", true, "30m0s", false},
		{"over maximum rejected", "/api/pattern/deploy?wait=true&waitTimeout=30m1s", true, "", true},
		{"far over maximum rejected", "/api/pattern/deploy?wait=true&waitTimeout=24h", true, "", true},
		// Without wait=true the parameter is not validated at all: a stray
		// waitTimeout must not fail a deploy that is not waiting.
		{"invalid ignored without wait", "/api/pattern/deploy?waitTimeout=soon", false, "0s", false},
		{"over maximum ignored without wait", "/api/pattern/deploy?wait=false&waitTimeout=24h", false, "0s", false},
		{"malformed encoding ignored without wait", "/api/pattern/deploy?waitTimeout=%zz", false, "0s", false},
		{"valid ignored without wait", "/api/pattern/deploy?waitTimeout=90s", false, "0s", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := extractWaitTimeout(httptest.NewRequest(http.MethodPost, tc.url, nil), tc.wait)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("extractWaitTimeout(%s) error = nil, want error", tc.url)
				}
				return
			}
			if err != nil || got.String() != tc.want {
				t.Fatalf("extractWaitTimeout(%s) = (%v, %v), want (%s, nil)", tc.url, got, err, tc.want)
			}
		})
	}
}

// TestPatternFileHandler_RejectsMalformedPatternFile verifies that malformed
// client-supplied patternFile content returns HTTP 400 with the structured
// MeshKit error envelope rather than HTTP 500.
func TestPatternFileHandler_RejectsMalformedPatternFile(t *testing.T) {
	log, err := logger.New("design-engine-malformed-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		log:      log,
		SystemID: &systemID,
	}

	tests := []struct {
		name         string
		patternFile  string
		wantCode     string
		wantCauses   bool
		wantRemedies bool
	}{
		{
			name:         "malformed YAML syntax",
			patternFile:  "invalid: [",
			wantCode:     ErrPatternFileCode,
			wantCauses:   true,
			wantRemedies: true,
		},
		{
			name:        "malformed v1alpha2 structure",
			patternFile: `services: "not-a-map"`,
			wantCode:    ErrParsePatternCode,
		},
		{
			name:         "malformed v1beta3 structure",
			patternFile:  `{"schemaVersion":"designs.meshery.io/v1beta3","components":"not-a-slice"}`,
			wantCode:     ErrPatternFileCode,
			wantCauses:   true,
			wantRemedies: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(models.MesheryPatternFileDeployPayload{
				PatternFile: tc.patternFile,
			})
			if err != nil {
				t.Fatalf("failed to encode payload: %v", err)
			}

			req := httptest.NewRequest(http.MethodPost, "/api/pattern/deploy", bytes.NewReader(body))
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			rw := httptest.NewRecorder()

			h.PatternFileHandler(rw, req, &models.Preference{}, &models.User{ID: uuid.Must(uuid.NewV4())}, nil)

			if rw.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body: %s", rw.Code, http.StatusBadRequest, rw.Body.String())
			}

			if ct := rw.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}

			var resp struct {
				Error                string   `json:"error"`
				Code                 string   `json:"code"`
				Severity             string   `json:"severity"`
				ProbableCause        []string `json:"probableCause"`
				SuggestedRemediation []string `json:"suggestedRemediation"`
				LongDescription      []string `json:"longDescription"`
			}
			if err := json.Unmarshal(rw.Body.Bytes(), &resp); err != nil {
				t.Fatalf("response is not valid JSON: %v; body: %s", err, rw.Body.String())
			}

			if resp.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", resp.Code, tc.wantCode)
			}
			if resp.Error == "" {
				t.Errorf("expected non-empty error field; body: %s", rw.Body.String())
			}
			if resp.Severity == "" {
				t.Errorf("expected non-empty severity field; body: %s", rw.Body.String())
			}
			if len(resp.LongDescription) == 0 {
				t.Errorf("expected longDescription to be populated, got %+v", resp)
			}
			if tc.wantCauses && len(resp.ProbableCause) == 0 {
				t.Errorf("expected probableCause to be populated, got %+v", resp)
			}
			if tc.wantRemedies && len(resp.SuggestedRemediation) == 0 {
				t.Errorf("expected suggestedRemediation to be populated, got %+v", resp)
			}
		})
	}
}

// helmReleaseSchema has a free-form field the way MeshKit generates one: as a string with a text box.
const helmReleaseSchema = `{"type": "object", "properties": {"spec": {"type": "object", "properties": {
	"interval": {"type": "string"},
	"values": {"type": "string", "format": "textarea"}
}}}}`

// The text of a free-form field is an object to Kubernetes, which rejects a string there.
func TestPatternFileHandlerSendsFreeFormFieldAsObject(t *testing.T) {
	const text = "replicaCount: 2\nresources:\n  limits:\n    memory: 256Mi\n"
	object := map[string]interface{}{
		"replicaCount": float64(2),
		"resources":    map[string]interface{}{"limits": map[string]interface{}{"memory": "256Mi"}},
	}
	envoyFilterSpec := func(value interface{}) map[string]interface{} {
		return map[string]interface{}{"configPatches": []interface{}{
			map[string]interface{}{"patch": map[string]interface{}{"operation": "MERGE", "value": value}},
		}}
	}

	tests := []struct {
		kind       string
		spec, want map[string]interface{}
	}{
		{"HelmRelease", map[string]interface{}{"interval": "5m", "values": text}, map[string]interface{}{"interval": "5m", "values": object}},
		{"EnvoyFilter", envoyFilterSpec(text), envoyFilterSpec(object)},
	}
	for _, tt := range tests {
		t.Run(tt.kind, func(t *testing.T) {
			var sent map[string]interface{}
			cluster := newFakeCluster(t, false, func(path string, body []byte) (int, interface{}) {
				if err := json.Unmarshal(body, &sent); err != nil {
					t.Errorf("the request body is not JSON: %v", err)
				}
				return echoDryRun(path, body)
			})
			comp := designComponent("free-form", tt.kind, "v1")
			comp["configuration"] = map[string]interface{}{"spec": tt.spec}

			rec := postDryRun(t, cluster, []interface{}{comp})

			if rec.Code != http.StatusOK {
				t.Fatalf("got status %d, want 200: %s", rec.Code, rec.Body.String())
			}
			if diff := cmp.Diff(tt.want, sent["spec"]); diff != "" {
				t.Errorf("the cluster received a different spec (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPatternFileHandler_RejectsOversizedBody(t *testing.T) {
	log, err := logger.New("design-engine-oversized-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{log: log, SystemID: &systemID}

	const maxBytes = maxDesignEnginePayloadSize

	// Valid JSON padded inside the patternFile string to exactly the
	// limit, with the closing brace as the final byte. The decoded
	// patternFile is malformed YAML, so a body read in full fails
	// design-format validation with ErrPatternFileCode; a truncated
	// read would instead fail JSON decoding with ErrDecodingCode.
	exactLimitPrefix := "{\"patternFile\":\"invalid: ["
	exactLimitSuffix := "\"}"
	exactLimitBody := exactLimitPrefix +
		strings.Repeat("a", maxBytes-len(exactLimitPrefix)-len(exactLimitSuffix)) +
		exactLimitSuffix

	tests := []struct {
		name        string
		body        string
		wantStatus  int
		wantErrCode string
	}{
		{
			name:        "body over the limit is rejected with 413",
			body:        strings.Repeat("a", maxBytes+1),
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantErrCode: ErrRequestBodyCode,
		},
		{
			name:        "body at exactly the limit is read in full",
			body:        exactLimitBody,
			wantStatus:  http.StatusBadRequest,
			wantErrCode: ErrPatternFileCode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			req := httptest.NewRequest(http.MethodPost, "/api/pattern/deploy", strings.NewReader(body))
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			rw := httptest.NewRecorder()

			h.PatternFileHandler(rw, req, &models.Preference{}, &models.User{}, nil)

			if rw.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", rw.Code, tc.wantStatus, rw.Body.String())
			}
			assertMeshkitErrorBody(t, rw, tc.wantErrCode)
		})
	}

	t.Run("body read error returns 400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/deploy", failingReadCloser{err: errors.New("read failed")})
		req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
		rw := httptest.NewRecorder()

		h.PatternFileHandler(rw, req, &models.Preference{}, &models.User{}, nil)

		if rw.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d; body: %s", rw.Code, http.StatusBadRequest, rw.Body.String())
		}
		assertMeshkitErrorBody(t, rw, ErrRequestBodyCode)
	})
}

// Terminate is handed the error that aborted a deploy, undeploy or dry-run. It
// must log it unless the caller asked for a quiet run, and must record it in
// every case.
func TestServiceActionProviderTerminate(t *testing.T) {
	abort := fmt.Errorf("terminate-test: the chain was aborted")

	t.Run("logs the error by default", func(t *testing.T) {
		var out bytes.Buffer
		log, err := logger.New("terminate-test", logger.Options{Output: &out, ErrorOutput: &out, LogLevel: int(logrus.DebugLevel)})
		if err != nil {
			t.Fatalf("failed to build a logger: %v", err)
		}

		sap := &serviceActionProvider{log: log}
		sap.Terminate(abort)

		if !strings.Contains(out.String(), abort.Error()) {
			t.Errorf("Terminate did not log the error; logged %q", out.String())
		}
		if sap.err != abort {
			t.Errorf("Terminate recorded %v, want %v", sap.err, abort)
		}
	})

	t.Run("stays quiet when asked to", func(t *testing.T) {
		var out bytes.Buffer
		log, err := logger.New("terminate-test", logger.Options{Output: &out, ErrorOutput: &out, LogLevel: int(logrus.DebugLevel)})
		if err != nil {
			t.Fatalf("failed to build a logger: %v", err)
		}

		sap := &serviceActionProvider{log: log, skipPrintLogs: true}
		sap.Terminate(abort)

		if strings.Contains(out.String(), abort.Error()) {
			t.Errorf("Terminate logged the error on a quiet run: %q", out.String())
		}
		if sap.err != abort {
			t.Errorf("Terminate recorded %v, want %v", sap.err, abort)
		}
	})

	t.Run("does not panic without a logger", func(t *testing.T) {
		sap := &serviceActionProvider{}
		sap.Terminate(abort)

		if sap.err != abort {
			t.Errorf("Terminate recorded %v, want %v", sap.err, abort)
		}
	})
}
