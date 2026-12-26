package core

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/capability"
	"github.com/meshery/schemas/models/v1beta2/model"
	"github.com/meshery/schemas/models/v1beta3/component"
	"github.com/spf13/viper"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	k8sclientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestGetResolvedManifest_InvalidOrEmpty(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
	}{
		{
			name:     "empty string",
			manifest: "",
		},
		{
			name:     "malformed json",
			manifest: "not-json",
		},
		{
			name:     "unclosed braces",
			manifest: `{"components":`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolved, err := getResolvedManifest(tt.manifest)
			if err == nil {
				t.Errorf("expected error for %s, got nil (resolved: %s)", tt.name, resolved)
			}
		})
	}
}

func TestGetCRDsFromManifest_InvalidOrEmpty(t *testing.T) {
	tests := []struct {
		name         string
		manifest     string
		apiResources []string
	}{
		{
			name:         "empty string",
			manifest:     "",
			apiResources: []string{"Pod"},
		},
		{
			name:         "malformed json",
			manifest:     "{broken",
			apiResources: []string{"Pod"},
		},
		{
			name:         "schemas field is not an object",
			manifest:     `{"components": {"schemas": "invalid-string"}}`,
			apiResources: []string{"Pod"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := getCRDsFromManifest(tt.manifest, tt.apiResources)
			if err == nil {
				t.Errorf("expected error for %s, got nil", tt.name)
			}
			if len(res) != 0 {
				t.Errorf("expected 0 crds for %s, got %d", tt.name, len(res))
			}
		})
	}
}

func TestGetCRDsFromManifest_AbsentSchemas(t *testing.T) {
	manifest := `{"openapi": "3.0.0", "info": {"title": "test without schemas"}}`
	res, err := getCRDsFromManifest(manifest, []string{"Pod"})
	if err != nil {
		t.Fatalf("unexpected error for manifest without schemas: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("expected 0 crds for manifest without schemas, got %d", len(res))
	}
}

func TestGetCRDsFromManifest_ValidManifest(t *testing.T) {
	manifest := `{
		"components": {
			"schemas": {
				"io.k8s.api.core.v1.Pod": {
					"type": "object",
					"x-kubernetes-group-version-kind": [
						{
							"group": "",
							"kind": "Pod",
							"version": "v1"
						}
					],
					"properties": {
						"apiVersion": { "type": "string" },
						"kind": { "type": "string" },
						"spec": { "type": "object" }
					}
				}
			}
		}
	}`

	crds, err := getCRDsFromManifest(manifest, []string{"Pod"})
	if err != nil {
		t.Fatalf("unexpected error for valid manifest: %v", err)
	}
	if len(crds) != 1 {
		t.Fatalf("expected 1 CRD, got %d", len(crds))
	}
	if crds[0].kind != "Pod" {
		t.Errorf("expected kind 'Pod', got '%s'", crds[0].kind)
	}
	if crds[0].apiVersion != "v1" {
		t.Errorf("expected apiVersion 'v1', got '%s'", crds[0].apiVersion)
	}
	if crds[0].schema == "" {
		t.Error("expected non-empty schema")
	}
}

func TestGetResolvedManifest_ValidManifest(t *testing.T) {
	manifest := `{
		"components": {
			"schemas": {
				"io.k8s.api.core.v1.Pod": {
					"type": "object",
					"properties": {
						"apiVersion": { "type": "string" },
						"kind": { "type": "string" }
					}
				}
			}
		}
	}`

	resolved, err := getResolvedManifest(manifest)
	if err != nil {
		t.Fatalf("unexpected error for valid manifest: %v", err)
	}
	if resolved == "" {
		t.Error("expected non-empty resolved manifest")
	}
}

func TestExtractCRDsFromManifests_AllSuccess(t *testing.T) {
	validPodManifest := `{
		"components": {
			"schemas": {
				"io.k8s.api.core.v1.Pod": {
					"type": "object",
					"x-kubernetes-group-version-kind": [
						{
							"group": "",
							"kind": "Pod",
							"version": "v1"
						}
					],
					"properties": {
						"apiVersion": { "type": "string" },
						"kind": { "type": "string" },
						"spec": { "type": "object" }
					}
				}
			}
		}
	}`

	contents := []apiResult{
		{
			path:    "/openapi/v3/api/v1",
			content: []byte(validPodManifest),
		},
	}

	crds, err := extractCRDsFromManifests(contents, []string{"Pod"})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if len(crds) != 1 {
		t.Fatalf("expected 1 CRD, got %d", len(crds))
	}
	if crds[0].kind != "Pod" {
		t.Errorf("expected kind 'Pod', got '%s'", crds[0].kind)
	}
}

func TestExtractCRDsFromManifests_PartialFailure(t *testing.T) {
	validPodManifest := `{
		"components": {
			"schemas": {
				"io.k8s.api.core.v1.Pod": {
					"type": "object",
					"x-kubernetes-group-version-kind": [
						{
							"group": "",
							"kind": "Pod",
							"version": "v1"
						}
					],
					"properties": {
						"apiVersion": { "type": "string" },
						"kind": { "type": "string" },
						"spec": { "type": "object" }
					}
				}
			}
		}
	}`

	contents := []apiResult{
		{
			path:    "/openapi/v3/api/v1",
			content: []byte(validPodManifest),
		},
		{
			path:    "/openapi/v3/apis/faulty.k8s.io/v1",
			content: []byte("{invalid-json"),
		},
	}

	crds, err := extractCRDsFromManifests(contents, []string{"Pod"})
	if err == nil {
		t.Fatal("expected error due to malformed manifest, got nil")
	}
	// Verify valid CRD was extracted despite the error
	if len(crds) != 1 {
		t.Fatalf("expected 1 CRD extracted from valid manifest, got %d", len(crds))
	}
	if crds[0].kind != "Pod" {
		t.Errorf("expected kind 'Pod', got '%s'", crds[0].kind)
	}
	// Verify API path retention in the error message
	if !strings.Contains(err.Error(), "/openapi/v3/apis/faulty.k8s.io/v1") {
		t.Errorf("expected error message to retain API path '/openapi/v3/apis/faulty.k8s.io/v1', got: %v", err)
	}
}

func TestExtractCRDsFromManifests_AllFailure(t *testing.T) {
	contents := []apiResult{
		{
			path:    "/openapi/v3/apis/bad1.k8s.io/v1",
			content: []byte("{bad-json-1"),
		},
		{
			path:    "/openapi/v3/apis/bad2.k8s.io/v1",
			content: []byte("{bad-json-2"),
		},
	}

	crds, err := extractCRDsFromManifests(contents, []string{"Pod"})
	if err == nil {
		t.Fatal("expected error when all manifests fail, got nil")
	}
	if len(crds) != 0 {
		t.Fatalf("expected 0 CRDs, got %d", len(crds))
	}
	if !strings.Contains(err.Error(), "/openapi/v3/apis/bad1.k8s.io/v1") {
		t.Errorf("expected error to contain bad1 path, got: %v", err)
	}
	if !strings.Contains(err.Error(), "/openapi/v3/apis/bad2.k8s.io/v1") {
		t.Errorf("expected error to contain bad2 path, got: %v", err)
	}
}

const podOpenAPIDoc = `{
	"components": {
		"schemas": {
			"io.k8s.api.core.v1.Pod": {
				"type": "object",
				"x-kubernetes-group-version-kind": [
					{
						"group": "",
						"kind": "Pod",
						"version": "v1"
					}
				],
				"properties": {
					"apiVersion": { "type": "string" },
					"kind": { "type": "string" },
					"spec": { "type": "object" }
				}
			}
		}
	}
}`

// openAPIIndex builds a /openapi/v3 index listing the given group paths
// (e.g. "api/v1", "apis/apps/v1"), each served under /openapi/v3/<path>.
func openAPIIndex(t *testing.T, groupPaths ...string) []byte {
	t.Helper()
	paths := make(map[string]Entry, len(groupPaths))
	for _, p := range groupPaths {
		paths[p] = Entry{URL: "/openapi/v3/" + p + "?hash=ABC123"}
	}
	b, err := json.Marshal(OpenAPIV3Response{Paths: paths})
	if err != nil {
		t.Fatalf("failed to marshal OpenAPI index: %v", err)
	}
	return b
}

// newFakeAPIServer serves the given handlers keyed by request path and fails
// the test on any request it was not told to expect.
func newFakeAPIServer(t *testing.T, handlers map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, ok := handlers[r.URL.Path]
		if !ok {
			t.Errorf("unexpected request to %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newTestKubeClient(t *testing.T, host string) *kubernetes.Client {
	t.Helper()
	clientset, err := k8sclientset.NewForConfig(&rest.Config{Host: host})
	if err != nil {
		t.Fatalf("failed to create clientset: %v", err)
	}
	return &kubernetes.Client{KubeClient: clientset}
}

func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func resultsByPath(results []apiResult) map[string]string {
	m := make(map[string]string, len(results))
	for _, r := range results {
		m[r.path] = string(r.content)
	}
	return m
}

// statusCodes returns the HTTP status code of every API error joined into err.
func statusCodes(err error) []int32 {
	var codes []int32
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return codes
	}
	for _, e := range joined.Unwrap() {
		var status apierrors.APIStatus
		if errors.As(e, &status) {
			codes = append(codes, status.Status().Code)
		}
	}
	return codes
}

func TestMergeAllAPIResults_PartialSuccess(t *testing.T) {
	srv := newFakeAPIServer(t, map[string]http.HandlerFunc{
		"/openapi/v3/apis/good.example.com/v1":    respond(http.StatusOK, `{"doc":"good"}`),
		"/openapi/v3/apis/metrics.k8s.io/v1beta1": respond(http.StatusServiceUnavailable, "the server is currently unable to handle the request"),
	})
	index := openAPIIndex(t, "apis/good.example.com/v1", "apis/metrics.k8s.io/v1beta1")

	results, err := mergeAllAPIResults(index, newTestKubeClient(t, srv.URL))

	if err == nil {
		t.Fatal("expected an error for the unavailable API group, got nil")
	}
	if !strings.Contains(err.Error(), "/openapi/v3/apis/metrics.k8s.io/v1beta1") {
		t.Errorf("expected error to name the failing API group path, got: %v", err)
	}
	if !apierrors.IsServiceUnavailable(err) {
		t.Errorf("expected the underlying 503 error to be preserved, got: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result from the healthy API group, got %d", len(results))
	}
	if got := results[0].content; string(got) != `{"doc":"good"}` {
		t.Errorf("unexpected content for healthy group: %s", got)
	}
	if !strings.Contains(results[0].path, "/openapi/v3/apis/good.example.com/v1") {
		t.Errorf("expected result path to identify the healthy group, got %q", results[0].path)
	}
}

func TestMergeAllAPIResults_AllSuccess(t *testing.T) {
	srv := newFakeAPIServer(t, map[string]http.HandlerFunc{
		"/openapi/v3/api/v1":                    respond(http.StatusOK, `{"doc":"core"}`),
		"/openapi/v3/apis/apps/v1":              respond(http.StatusOK, `{"doc":"apps"}`),
		"/openapi/v3/apis/networking.k8s.io/v1": respond(http.StatusOK, `{"doc":"networking"}`),
	})
	// Index keys that do not start with "api" are skipped, as before; the
	// fake server fails the test if one is requested.
	index := openAPIIndex(t, "api/v1", "apis/apps/v1", "apis/networking.k8s.io/v1", "openid/v1/jwks")

	results, err := mergeAllAPIResults(index, newTestKubeClient(t, srv.URL))

	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	got := resultsByPath(results)
	want := map[string]string{
		"/openapi/v3/api/v1?hash=ABC123":                    `{"doc":"core"}`,
		"/openapi/v3/apis/apps/v1?hash=ABC123":              `{"doc":"apps"}`,
		"/openapi/v3/apis/networking.k8s.io/v1?hash=ABC123": `{"doc":"networking"}`,
	}
	if len(got) != len(want) {
		t.Fatalf("expected %d results, got %d: %v", len(want), len(got), got)
	}
	for path, content := range want {
		if got[path] != content {
			t.Errorf("result for %s: expected %s, got %q", path, content, got[path])
		}
	}
}

func TestMergeAllAPIResults_MultipleFailures(t *testing.T) {
	srv := newFakeAPIServer(t, map[string]http.HandlerFunc{
		"/openapi/v3/api/v1":                      respond(http.StatusOK, `{"doc":"core"}`),
		"/openapi/v3/apis/metrics.k8s.io/v1beta1": respond(http.StatusServiceUnavailable, "unavailable"),
		"/openapi/v3/apis/broken.example.com/v1":  respond(http.StatusInternalServerError, "boom"),
	})
	index := openAPIIndex(t, "api/v1", "apis/metrics.k8s.io/v1beta1", "apis/broken.example.com/v1")

	results, err := mergeAllAPIResults(index, newTestKubeClient(t, srv.URL))

	if err == nil {
		t.Fatal("expected an error for the failing API groups, got nil")
	}
	for _, path := range []string{"/openapi/v3/apis/metrics.k8s.io/v1beta1", "/openapi/v3/apis/broken.example.com/v1"} {
		if !strings.Contains(err.Error(), path) {
			t.Errorf("expected error to name %s, got: %v", path, err)
		}
	}
	codes := statusCodes(err)
	slices.Sort(codes)
	if !slices.Equal(codes, []int32{http.StatusInternalServerError, http.StatusServiceUnavailable}) {
		t.Errorf("expected underlying 500 and 503 errors to be preserved, got codes %v", codes)
	}
	if len(results) != 1 || string(results[0].content) != `{"doc":"core"}` {
		t.Errorf("expected the healthy core group to be kept, got %v", resultsByPath(results))
	}
}

func TestMergeAllAPIResults_AllFailures(t *testing.T) {
	srv := newFakeAPIServer(t, map[string]http.HandlerFunc{
		"/openapi/v3/apis/a.example.com/v1": respond(http.StatusServiceUnavailable, "unavailable"),
		"/openapi/v3/apis/b.example.com/v1": respond(http.StatusServiceUnavailable, "unavailable"),
	})
	index := openAPIIndex(t, "apis/a.example.com/v1", "apis/b.example.com/v1")

	results, err := mergeAllAPIResults(index, newTestKubeClient(t, srv.URL))

	if err == nil {
		t.Fatal("expected an error when every API group fails, got nil")
	}
	if len(results) != 0 {
		t.Errorf("expected no results, got %d", len(results))
	}
	if n := len(statusCodes(err)); n != 2 {
		t.Errorf("expected both failures to be reported, got %d: %v", n, err)
	}
}

func TestMergeAllAPIResults_MalformedIndex(t *testing.T) {
	// No handlers: decoding must fail before any API group is requested.
	srv := newFakeAPIServer(t, map[string]http.HandlerFunc{})

	results, err := mergeAllAPIResults([]byte(`{"paths": {not-json`), newTestKubeClient(t, srv.URL))

	if err == nil {
		t.Fatal("expected an error for a malformed index, got nil")
	}
	if !strings.Contains(err.Error(), "failed to decode Kubernetes OpenAPI v3 index") {
		t.Errorf("expected error to identify the index decoding failure, got: %v", err)
	}
	var syntaxErr *json.SyntaxError
	if !errors.As(err, &syntaxErr) {
		t.Errorf("expected the underlying JSON syntax error to be preserved, got: %v", err)
	}
	if results != nil {
		t.Errorf("expected nil results for a malformed index, got %v", results)
	}
}

func TestMergeAllAPIResults_EmptyIndex(t *testing.T) {
	for name, index := range map[string]string{
		"empty paths":   `{"paths": {}}`,
		"no paths key":  `{}`,
		"only non-apis": `{"paths": {"openid/v1/jwks": {"serverRelativeURL": "/openapi/v3/openid/v1/jwks"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := newFakeAPIServer(t, map[string]http.HandlerFunc{})

			results, err := mergeAllAPIResults([]byte(index), newTestKubeClient(t, srv.URL))

			if err != nil {
				t.Fatalf("expected no error for an empty index, got: %v", err)
			}
			if results == nil || len(results) != 0 {
				t.Errorf("expected an empty, non-nil result slice, got %v", results)
			}
		})
	}
}

// fakeKubeAPIServer serves just enough of the Kubernetes API for
// GetK8sMeshModelComponents: version, CRDs, discovery of core/v1 Pods, and the
// OpenAPI v3 index plus the given per-group handlers. discovery overrides or
// adds discovery endpoints (e.g. advertising an API group under /apis).
func fakeKubeAPIServer(t *testing.T, groups, discovery map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	groupPaths := make([]string, 0, len(groups))
	handlers := map[string]http.HandlerFunc{
		"/version": respond(http.StatusOK, `{"major":"1","minor":"30","gitVersion":"v1.30.0"}`),
		"/apis/apiextensions.k8s.io/v1/customresourcedefinitions": respond(http.StatusOK, `{"items":[]}`),
		"/api":    respond(http.StatusOK, `{"kind":"APIVersions","versions":["v1"],"serverAddressByClientCIDRs":[{"clientCIDR":"0.0.0.0/0","serverAddress":"127.0.0.1"}]}`),
		"/apis":   respond(http.StatusOK, `{"kind":"APIGroupList","apiVersion":"v1","groups":[]}`),
		"/api/v1": respond(http.StatusOK, `{"kind":"APIResourceList","groupVersion":"v1","resources":[{"name":"pods","singularName":"pod","namespaced":true,"kind":"Pod","verbs":["get","list"]}]}`),
	}
	for p, h := range groups {
		groupPaths = append(groupPaths, p)
		handlers["/openapi/v3/"+p] = h
	}
	for p, h := range discovery {
		handlers[p] = h
	}
	index := string(openAPIIndex(t, groupPaths...))
	handlers["/openapi/v3"] = respond(http.StatusOK, index)
	return newFakeAPIServer(t, handlers)
}

func kubeconfigFor(host string) []byte {
	return []byte(`apiVersion: v1
kind: Config
clusters:
- name: fake
  cluster:
    server: ` + host + `
contexts:
- name: fake
  context:
    cluster: fake
    user: fake
current-context: fake
users:
- name: fake
  user: {}
`)
}

func TestGetK8sMeshModelComponents_PartialAPIGroupFailure(t *testing.T) {
	srv := fakeKubeAPIServer(t, map[string]http.HandlerFunc{
		"api/v1":                      respond(http.StatusOK, podOpenAPIDoc),
		"apis/metrics.k8s.io/v1beta1": respond(http.StatusServiceUnavailable, "the server is currently unable to handle the request"),
	}, nil)

	components, err := GetK8sMeshModelComponents(kubeconfigFor(srv.URL))

	if err == nil {
		t.Fatal("expected an error naming the unavailable API group, got nil")
	}
	if !strings.Contains(err.Error(), "metrics.k8s.io/v1beta1") {
		t.Errorf("expected error to name the failing API group, got: %v", err)
	}
	if len(components) != 1 {
		t.Fatalf("expected the Pod component from the healthy group, got %d components", len(components))
	}
	if components[0].Component.Kind != "Pod" || components[0].Component.Version != "v1" {
		t.Errorf("expected Pod v1, got %s %s", components[0].Component.Kind, components[0].Component.Version)
	}
}

func TestGetK8sMeshModelComponents_AllAPIGroupsHealthy(t *testing.T) {
	srv := fakeKubeAPIServer(t, map[string]http.HandlerFunc{
		"api/v1": respond(http.StatusOK, podOpenAPIDoc),
	}, nil)

	components, err := GetK8sMeshModelComponents(kubeconfigFor(srv.URL))

	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if len(components) != 1 || components[0].Component.Kind != "Pod" {
		t.Fatalf("expected one Pod component, got %d", len(components))
	}
}

// systemEventSink is the only part of a provider that component registration
// uses: it receives the registration event.
type systemEventSink struct {
	models.Provider
}

func (systemEventSink) PersistSystemEvent(event events.Event) (models.PersistedEvent, error) {
	return models.PersistedEvent{Event: &event}, nil
}

// TestApplyTemplateCapabilities_OnlyKubernetesModel covers a component whose registry
// definition belongs to another model. writeK8sMetadata can hand such a component
// that model, and it must keep no capabilities from the Kubernetes template.
func TestApplyTemplateCapabilities_OnlyKubernetesModel(t *testing.T) {
	template := models.ModelTemplate{
		ModelName:    "kubernetes",
		Capabilities: &[]capability.Capability{{DisplayName: "Performance Test"}},
	}
	previous := models.K8sMeshModelMetadata
	models.K8sMeshModelMetadata = template
	t.Cleanup(func() { models.K8sMeshModelMetadata = previous })

	pod := component.ComponentDefinition{Model: &model.ModelDefinition{Name: "kubernetes"}}
	applyTemplateCapabilities(&pod)
	if pod.Capabilities == nil || len(*pod.Capabilities) != 1 || (*pod.Capabilities)[0].DisplayName != "Performance Test" {
		t.Fatalf("a kubernetes component takes the template's capabilities, got %v", pod.Capabilities)
	}

	knative := component.ComponentDefinition{Model: &model.ModelDefinition{Name: "knative-serving"}}
	applyTemplateCapabilities(&knative)
	if knative.Capabilities != nil {
		t.Fatalf("a component of another model must keep no template capabilities, got %v", *knative.Capabilities)
	}

	var unmodelled component.ComponentDefinition
	applyTemplateCapabilities(&unmodelled)
	if unmodelled.Capabilities != nil {
		t.Fatalf("a component without a model must keep no template capabilities, got %v", *unmodelled.Capabilities)
	}
}

// TestRegisterK8sMeshModelComponents_AppliesTemplateCapabilities registers a
// cluster's components with the shipped model template and reads them back from
// the registry. A component generated from a cluster has no capabilities of its
// own, so it must carry the template's.
func TestRegisterK8sMeshModelComponents_AppliesTemplateCapabilities(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "models", "kubernetes", "model_template.json"))
	if err != nil {
		t.Fatalf("failed to read the shipped model template: %v", err)
	}
	var file struct {
		Capabilities []struct {
			DisplayName string `json:"displayName"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("failed to decode the shipped model template: %v", err)
	}
	want := make([]string, 0, len(file.Capabilities))
	for _, c := range file.Capabilities {
		want = append(want, c.DisplayName)
	}
	if len(want) == 0 {
		t.Fatal("the shipped model template declares no capabilities")
	}

	var template models.ModelTemplate
	if err := json.Unmarshal(raw, &template); err != nil {
		t.Fatalf("failed to decode the model template: %v", err)
	}
	// This test replaces the package-level K8sMeshModelMetadata and changes the working
	// directory, so no test in this package may run in parallel with it.
	previous := models.K8sMeshModelMetadata
	models.K8sMeshModelMetadata = template
	t.Cleanup(func() { models.K8sMeshModelMetadata = previous })

	// Registration writes component icons to ../../ui, relative to the working
	// directory, so it runs two levels down in a temporary tree.
	workDir := filepath.Join(t.TempDir(), "server", "cmd")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(workDir)
	previousLogFile := viper.Get("REGISTRY_LOG_FILE")
	viper.Set("REGISTRY_LOG_FILE", filepath.Join(workDir, "registry-logs.log"))
	t.Cleanup(func() { viper.Set("REGISTRY_LOG_FILE", previousLogFile) })

	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(workDir, "registry.db")})
	if err != nil {
		t.Fatalf("failed to open the database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	reg, err := registry.NewRegistryManager(&db)
	if err != nil {
		t.Fatalf("failed to create the registry manager: %v", err)
	}
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatal(err)
	}

	srv := fakeKubeAPIServer(t, map[string]http.HandlerFunc{
		"api/v1": respond(http.StatusOK, podOpenAPIDoc),
	}, map[string]http.HandlerFunc{
		"/api/v1/namespaces/kube-system": respond(http.StatusOK, `{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"kube-system","uid":"0b3c5b0e-6c0b-4d0e-9f0e-2f6a1c7d8e90"}}`),
	})
	var provider models.Provider = systemEventSink{}
	id := uuid.Must(uuid.NewV4())
	if err := RegisterK8sMeshModelComponents(&provider, t.Context(), kubeconfigFor(srv.URL), "ctx", id.String(), id.String(), core.Uuid(id), reg, models.NewBroadcaster("test"), log, "fake"); err != nil {
		t.Fatalf("registration failed: %v", err)
	}

	// Read the stored row directly: the registry's component filter also selects
	// by status, which this test does not cover.
	var stored []component.ComponentDefinition
	if err := db.Find(&stored).Error; err != nil {
		t.Fatalf("failed to read the registered components: %v", err)
	}
	if len(stored) != 1 || stored[0].Component.Kind != "Pod" {
		t.Fatalf("expected only the Pod component to be registered, got %d components", len(stored))
	}
	pod := stored[0]
	if pod.Capabilities == nil {
		t.Fatal("the registered Pod component has no capabilities")
	}
	got := make([]string, 0, len(*pod.Capabilities))
	for _, c := range *pod.Capabilities {
		got = append(got, c.DisplayName)
	}
	if !slices.Equal(got, want) {
		t.Errorf("capabilities of the registered Pod component = %q, want the template's %q", got, want)
	}
}

func TestGetK8sMeshModelComponents_AllAPIGroupsFail(t *testing.T) {
	srv := fakeKubeAPIServer(t, map[string]http.HandlerFunc{
		"api/v1": respond(http.StatusServiceUnavailable, "unavailable"),
	}, nil)

	components, err := GetK8sMeshModelComponents(kubeconfigFor(srv.URL))

	if err == nil {
		t.Fatal("expected an error when no API group could be fetched, got nil")
	}
	if !strings.Contains(err.Error(), "/openapi/v3/api/v1") {
		t.Errorf("expected error to name the failing API group, got: %v", err)
	}
	if len(components) != 0 {
		t.Errorf("expected no components, got %d", len(components))
	}
}

// metricsGroupList advertises the aggregated metrics.k8s.io/v1beta1 group, as
// a cluster running metrics-server does.
const metricsGroupList = `{"kind":"APIGroupList","apiVersion":"v1","groups":[{"name":"metrics.k8s.io","versions":[{"groupVersion":"metrics.k8s.io/v1beta1","version":"v1beta1"}],"preferredVersion":{"groupVersion":"metrics.k8s.io/v1beta1","version":"v1beta1"}}]}`

// joinedErrors returns the errors joined into err, or err itself if it is not a join.
func joinedErrors(err error) []error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return joined.Unwrap()
	}
	return []error{err}
}

func TestGetK8sMeshModelComponents_PartialDiscoveryFailure(t *testing.T) {
	unavailable := respond(http.StatusServiceUnavailable, "the server is currently unable to handle the request")
	tests := []struct {
		name   string
		groups map[string]http.HandlerFunc
		// wantErrs is how many independent failures are joined: discovery
		// only, or discovery plus the OpenAPI fetch of the same group.
		wantErrs     int
		wantErrTexts []string
	}{
		{
			name:         "discovery fails for an advertised group",
			groups:       map[string]http.HandlerFunc{"api/v1": respond(http.StatusOK, podOpenAPIDoc)},
			wantErrs:     1,
			wantErrTexts: []string{"metrics.k8s.io/v1beta1"},
		},
		{
			name: "discovery and OpenAPI fetch both fail for the group",
			groups: map[string]http.HandlerFunc{
				"api/v1":                      respond(http.StatusOK, podOpenAPIDoc),
				"apis/metrics.k8s.io/v1beta1": unavailable,
			},
			wantErrs:     2,
			wantErrTexts: []string{"metrics.k8s.io/v1beta1", "/openapi/v3/apis/metrics.k8s.io/v1beta1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := fakeKubeAPIServer(t, tt.groups, map[string]http.HandlerFunc{
				"/apis":                        respond(http.StatusOK, metricsGroupList),
				"/apis/metrics.k8s.io/v1beta1": unavailable,
			})

			components, err := GetK8sMeshModelComponents(kubeconfigFor(srv.URL))

			if err == nil {
				t.Fatal("expected an error naming the group that failed discovery, got nil")
			}
			for _, text := range tt.wantErrTexts {
				if !strings.Contains(err.Error(), text) {
					t.Errorf("expected error to contain %q, got: %v", text, err)
				}
			}
			if n := len(joinedErrors(err)); n != tt.wantErrs {
				t.Errorf("expected %d joined errors, got %d: %v", tt.wantErrs, n, err)
			}
			if len(components) != 1 {
				t.Fatalf("expected the Pod component from the healthy core group, got %d components", len(components))
			}
			if components[0].Component.Kind != "Pod" || components[0].Component.Version != "v1" {
				t.Errorf("expected Pod v1, got %s %s", components[0].Component.Kind, components[0].Component.Version)
			}
			if namespaced, _ := components[0].Metadata.AdditionalProperties[namespacedKey].(bool); !namespaced {
				t.Error("expected the discovered core resource list to mark Pod as namespaced")
			}
		})
	}
}

func TestGetK8sMeshModelComponents_AllDiscoveryFails(t *testing.T) {
	srv := fakeKubeAPIServer(t, map[string]http.HandlerFunc{
		"api/v1": respond(http.StatusOK, podOpenAPIDoc),
	}, map[string]http.HandlerFunc{
		"/api/v1": respond(http.StatusServiceUnavailable, "unavailable"),
	})

	components, err := GetK8sMeshModelComponents(kubeconfigFor(srv.URL))

	if err == nil {
		t.Fatal("expected an error when no resource list could be discovered, got nil")
	}
	if len(components) != 0 {
		t.Errorf("expected no components without any discovered resources, got %d", len(components))
	}
}

// emptyCoreResources is a core/v1 discovery document that lists no resources.
const emptyCoreResources = `{"kind":"APIResourceList","groupVersion":"v1","resources":[]}`

func TestGetK8sMeshModelComponents_EmptyOpenAPIIndex(t *testing.T) {
	srv := fakeKubeAPIServer(t, nil, nil)

	components, err := GetK8sMeshModelComponents(kubeconfigFor(srv.URL))

	if err == nil {
		t.Fatal("expected an error when the OpenAPI index lists no API groups, got nil")
	}
	if !strings.Contains(err.Error(), "no API group documents") {
		t.Errorf("expected error to explain the empty OpenAPI index, got: %v", err)
	}
	if len(components) != 0 {
		t.Errorf("expected no components, got %d", len(components))
	}
}

func TestGetK8sMeshModelComponents_EmptyDiscovery(t *testing.T) {
	srv := fakeKubeAPIServer(t, map[string]http.HandlerFunc{
		"api/v1": respond(http.StatusOK, podOpenAPIDoc),
	}, map[string]http.HandlerFunc{
		"/api/v1": respond(http.StatusOK, emptyCoreResources),
	})

	components, err := GetK8sMeshModelComponents(kubeconfigFor(srv.URL))

	if err == nil {
		t.Fatal("expected an error when discovery returns no resources, got nil")
	}
	if !strings.Contains(err.Error(), "discovery returned no resources") {
		t.Errorf("expected error to explain the empty discovery result, got: %v", err)
	}
	if len(components) != 0 {
		t.Errorf("expected no components, got %d", len(components))
	}
}

// When discovery yields nothing usable after an OpenAPI group also failed,
// both failures must be reported rather than the fetch error being dropped.
func TestGetK8sMeshModelComponents_FetchAndDiscoveryFail(t *testing.T) {
	srv := fakeKubeAPIServer(t, map[string]http.HandlerFunc{
		"api/v1":       respond(http.StatusOK, podOpenAPIDoc),
		"apis/apps/v1": respond(http.StatusServiceUnavailable, "unavailable"),
	}, map[string]http.HandlerFunc{
		"/api/v1":                      respond(http.StatusOK, emptyCoreResources),
		"/apis":                        respond(http.StatusOK, metricsGroupList),
		"/apis/metrics.k8s.io/v1beta1": respond(http.StatusServiceUnavailable, "unavailable"),
	})

	components, err := GetK8sMeshModelComponents(kubeconfigFor(srv.URL))

	if err == nil {
		t.Fatal("expected an error when no resources were discovered, got nil")
	}
	for _, text := range []string{"/openapi/v3/apis/apps/v1", "metrics.k8s.io/v1beta1"} {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("expected error to contain %q, got: %v", text, err)
		}
	}
	if len(components) != 0 {
		t.Errorf("expected no components, got %d", len(components))
	}
}

// serviceOnlyResources is a core/v1 discovery document listing only Services,
// a kind podOpenAPIDoc does not define.
const serviceOnlyResources = `{"kind":"APIResourceList","groupVersion":"v1","resources":[{"name":"services","singularName":"service","namespaced":true,"kind":"Service","verbs":["get","list"]}]}`

func TestGetK8sMeshModelComponents_NoDiscoveredKindInOpenAPI(t *testing.T) {
	srv := fakeKubeAPIServer(t, map[string]http.HandlerFunc{
		"api/v1": respond(http.StatusOK, podOpenAPIDoc),
	}, map[string]http.HandlerFunc{
		"/api/v1": respond(http.StatusOK, serviceOnlyResources),
	})

	components, err := GetK8sMeshModelComponents(kubeconfigFor(srv.URL))

	if err == nil {
		t.Fatal("expected an error when no discovered kind is defined in the OpenAPI documents, got nil")
	}
	if !strings.Contains(err.Error(), "no Kubernetes components could be generated") {
		t.Errorf("expected error to explain that no components were generated, got: %v", err)
	}
	if len(components) != 0 {
		t.Errorf("expected no components, got %d", len(components))
	}
}
