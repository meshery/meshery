package k8s

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/v1beta2/component"
	kubeerror "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/rest/fake"
	"k8s.io/client-go/util/flowcontrol"
)

// brokenRESTMapper stands for a cluster whose discovery fails, so it is not known which kinds it serves.
type brokenRESTMapper struct{ meta.RESTMapper }

func (brokenRESTMapper) RESTMapping(schema.GroupKind, ...string) (*meta.RESTMapping, error) {
	return nil, fmt.Errorf("discovery failed")
}

// newTestRESTMapper constructs a mock meta.RESTMapper configured with irregular plural Kubernetes resources for unit testing.
func newTestRESTMapper() meta.RESTMapper {
	groupVersions := []schema.GroupVersion{
		{Group: "", Version: "v1"},
		{Group: "apps", Version: "v1"},
		{Group: "networking.k8s.io", Version: "v1"},
		{Group: "storage.k8s.io", Version: "v1"},
	}
	mapper := meta.NewDefaultRESTMapper(groupVersions)

	// Add irregular plural kinds
	mapper.AddSpecific(
		schema.GroupVersionKind{Group: "networking.k8s.io", Version: "v1", Kind: "Ingress"},
		schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"},
		schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingress"},
		meta.RESTScopeNamespace,
	)
	mapper.AddSpecific(
		schema.GroupVersionKind{Group: "networking.k8s.io", Version: "v1", Kind: "NetworkPolicy"},
		schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicies"},
		schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicy"},
		meta.RESTScopeNamespace,
	)
	mapper.AddSpecific(
		schema.GroupVersionKind{Group: "storage.k8s.io", Version: "v1", Kind: "StorageClass"},
		schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"},
		schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclass"},
		meta.RESTScopeRoot,
	)
	mapper.AddSpecific(
		schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Endpoints"},
		schema.GroupVersionResource{Group: "", Version: "v1", Resource: "endpoints"},
		schema.GroupVersionResource{Group: "", Version: "v1", Resource: "endpoint"},
		meta.RESTScopeNamespace,
	)
	mapper.AddSpecific(
		schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Namespace"},
		schema.GroupVersionResource{Group: "", Version: "v1", Resource: "namespaces"},
		schema.GroupVersionResource{Group: "", Version: "v1", Resource: "namespace"},
		meta.RESTScopeRoot,
	)

	return mapper
}

// newFakeRESTClient constructs a fake Kubernetes REST client using the provided HTTP round-trip handler function.
func newFakeRESTClient(fn func(req *http.Request) (*http.Response, error)) *fake.RESTClient {
	scheme := runtime.NewScheme()
	codecs := serializer.NewCodecFactory(scheme)
	return &fake.RESTClient{
		NegotiatedSerializer: codecs.WithoutConversion(),
		GroupVersion:         schema.GroupVersion{Group: "", Version: "v1"},
		Client:               fake.CreateHTTPClient(fn),
	}
}

// jsonResponse serializes an object into JSON and wraps it in an HTTP response with the specified status code.
func jsonResponse(statusCode int, obj interface{}) (*http.Response, error) {
	data, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	resp := &http.Response{
		StatusCode: statusCode,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(data)),
	}
	return resp, nil
}

// TestResolveResourcePath_IrregularPlurals tests dynamic resource path resolution for irregular plural Kubernetes resources.
func TestResolveResourcePath_IrregularPlurals(t *testing.T) {
	mapper := newTestRESTMapper()

	tests := []struct {
		name             string
		k8sResource      map[string]interface{}
		namespace        string
		useMapper        bool
		wantBasePath     string
		wantResourcePath string
	}{
		{
			name: "Ingress with RESTMapper discovers ingresses",
			k8sResource: map[string]interface{}{
				"apiVersion": "networking.k8s.io/v1",
				"kind":       "Ingress",
			},
			namespace:        "test-ns",
			useMapper:        true,
			wantBasePath:     "/apis/networking.k8s.io/v1/namespaces/test-ns",
			wantResourcePath: "ingresses",
		},
		{
			name: "NetworkPolicy with RESTMapper discovers networkpolicies",
			k8sResource: map[string]interface{}{
				"apiVersion": "networking.k8s.io/v1",
				"kind":       "NetworkPolicy",
			},
			namespace:        "prod",
			useMapper:        true,
			wantBasePath:     "/apis/networking.k8s.io/v1/namespaces/prod",
			wantResourcePath: "networkpolicies",
		},
		{
			name: "StorageClass with RESTMapper discovers storageclasses and root scope",
			k8sResource: map[string]interface{}{
				"apiVersion": "storage.k8s.io/v1",
				"kind":       "StorageClass",
			},
			namespace:        "ignored-ns",
			useMapper:        true,
			wantBasePath:     "/apis/storage.k8s.io/v1",
			wantResourcePath: "storageclasses",
		},
		{
			name: "Endpoints with RESTMapper discovers endpoints",
			k8sResource: map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "Endpoints",
			},
			namespace:        "default",
			useMapper:        true,
			wantBasePath:     "/api/v1/namespaces/default",
			wantResourcePath: "endpoints",
		},
		{
			name: "Fallback when mapper is nil uses strings.ToLower(kind) + s",
			k8sResource: map[string]interface{}{
				"apiVersion": "networking.k8s.io/v1",
				"kind":       "Ingress",
			},
			namespace:        "test-ns",
			useMapper:        false,
			wantBasePath:     "/apis/networking.k8s.io/v1/namespaces/test-ns",
			wantResourcePath: "ingresss", // naive fallback
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var m meta.RESTMapper
			if tc.useMapper {
				m = mapper
			}
			basePath, resourcePath, err := resolveResourcePath(tc.k8sResource, tc.namespace, m)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if basePath != tc.wantBasePath {
				t.Errorf("basePath = %q, want %q", basePath, tc.wantBasePath)
			}
			if resourcePath != tc.wantResourcePath {
				t.Errorf("resourcePath = %q, want %q", resourcePath, tc.wantResourcePath)
			}
		})
	}
}

// TestDryRun_UndeployNotFoundSuppression verifies that 404/NotFound errors during delete/undeploy dry-runs are suppressed.
func TestDryRun_UndeployNotFoundSuppression(t *testing.T) {
	t.Run("suppresses 404 NotFound on delete dry-run", func(t *testing.T) {
		rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodDelete {
				t.Fatalf("expected DELETE request, got %s", req.Method)
			}
			if req.URL.Query().Get("dryRun") != "All" {
				t.Errorf("expected dryRun=All query param, got %s", req.URL.Query().Get("dryRun"))
			}
			status := metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure,
				Message:  "deployments.apps \"my-deploy\" not found",
				Reason:   metav1.StatusReasonNotFound,
				Code:     http.StatusNotFound,
				Details: &metav1.StatusDetails{
					Name: "my-deploy",
					Kind: "deployments",
				},
			}
			return jsonResponse(http.StatusNotFound, status)
		})

		resource := map[string]interface{}{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]interface{}{
				"name": "my-deploy",
			},
		}

		st, success, err := dryRun(rClient, resource, "default", true, DryRunOptions{})
		if err != nil {
			t.Fatalf("expected nil error on undeploy dry-run 404, got: %v", err)
		}
		if !success {
			t.Fatalf("expected success=true on undeploy dry-run 404, got false")
		}
		if st == nil || st["status"] != "Success" {
			t.Errorf("expected status=Success, got: %v", st)
		}
	})

	t.Run("does not suppress non-404 error on delete dry-run", func(t *testing.T) {
		rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
			status := metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure,
				Message:  "forbidden",
				Reason:   metav1.StatusReasonForbidden,
				Code:     http.StatusForbidden,
			}
			return jsonResponse(http.StatusForbidden, status)
		})

		resource := map[string]interface{}{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]interface{}{
				"name": "my-deploy",
			},
		}

		st, success, _ := dryRun(rClient, resource, "default", true, DryRunOptions{})
		if success {
			t.Fatalf("expected success=false on delete forbidden, got true")
		}
		if st == nil || st["status"] != "Failure" {
			t.Errorf("expected status=Failure, got: %v", st)
		}
	})
}

// TestDryRun_InDesignNamespaces tests dry-run validation when resources reference namespaces declared within the same design pattern.
func TestDryRun_InDesignNamespaces(t *testing.T) {
	t.Run("substitutes default namespace when target namespace is in declaredNamespaces and missing", func(t *testing.T) {
		mapper := newTestRESTMapper()
		var requestedPaths []string

		rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
			requestedPaths = append(requestedPaths, req.URL.Path)

			if req.URL.Path == "/apis/networking.k8s.io/v1/namespaces/my-custom-ns/ingresses" {
				// Initial call targeting undeployed in-design namespace fails with 404
				status := metav1.Status{
					TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
					Status:   metav1.StatusFailure,
					Message:  "namespaces \"my-custom-ns\" not found",
					Reason:   metav1.StatusReasonNotFound,
					Code:     http.StatusNotFound,
					Details: &metav1.StatusDetails{
						Name: "my-custom-ns",
						Kind: "namespaces",
					},
				}
				return jsonResponse(http.StatusNotFound, status)
			}

			if req.URL.Path == "/apis/networking.k8s.io/v1/namespaces/default/ingresses" {
				// Re-run substituting default succeeds
				status := metav1.Status{
					TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
					Status:   metav1.StatusSuccess,
				}
				return jsonResponse(http.StatusOK, status)
			}

			return nil, fmt.Errorf("unexpected path: %s", req.URL.Path)
		})

		resource := map[string]interface{}{
			"apiVersion": "networking.k8s.io/v1",
			"kind":       "Ingress",
			"metadata": map[string]interface{}{
				"name":      "my-ingress",
				"namespace": "my-custom-ns",
			},
		}

		opts := DryRunOptions{
			RESTMapper: mapper,
			DeclaredNamespaces: map[string]bool{
				"my-custom-ns": true,
			},
		}

		st, success, err := dryRun(rClient, resource, "my-custom-ns", false, opts)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !success {
			t.Fatalf("expected dry-run to succeed via default namespace fallback")
		}
		if st == nil || st["status"] != "Success" {
			t.Errorf("expected status=Success, got: %v", st)
		}

		// Verify that both paths were requested: first custom-ns, then default
		if len(requestedPaths) != 2 {
			t.Fatalf("expected 2 requests, got %d: %v", len(requestedPaths), requestedPaths)
		}
		if requestedPaths[0] != "/apis/networking.k8s.io/v1/namespaces/my-custom-ns/ingresses" {
			t.Errorf("request 0 = %s, want custom-ns path", requestedPaths[0])
		}
		if requestedPaths[1] != "/apis/networking.k8s.io/v1/namespaces/default/ingresses" {
			t.Errorf("request 1 = %s, want default path", requestedPaths[1])
		}

		// Verify original resource object was not mutated
		metaMap := resource["metadata"].(map[string]interface{})
		if metaMap["namespace"] != "my-custom-ns" {
			t.Errorf("expected original resource namespace to remain my-custom-ns, got %v", metaMap["namespace"])
		}
	})

	t.Run("surfaces workload field errors when validation against default fails", func(t *testing.T) {
		mapper := newTestRESTMapper()

		rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/apis/networking.k8s.io/v1/namespaces/my-custom-ns/ingresses" {
				status := metav1.Status{
					TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
					Status:   metav1.StatusFailure,
					Message:  "namespaces \"my-custom-ns\" not found",
					Reason:   metav1.StatusReasonNotFound,
					Code:     http.StatusNotFound,
					Details: &metav1.StatusDetails{
						Name: "my-custom-ns",
						Kind: "namespaces",
					},
				}
				return jsonResponse(http.StatusNotFound, status)
			}

			if req.URL.Path == "/apis/networking.k8s.io/v1/namespaces/default/ingresses" {
				// Workload itself has invalid fields
				status := metav1.Status{
					TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
					Status:   metav1.StatusFailure,
					Message:  "Ingress.networking.k8s.io \"my-ingress\" is invalid: spec.rules: Required value",
					Reason:   metav1.StatusReasonInvalid,
					Code:     http.StatusUnprocessableEntity,
					Details: &metav1.StatusDetails{
						Causes: []metav1.StatusCause{
							{
								Type:    metav1.CauseTypeFieldValueRequired,
								Message: "Required value",
								Field:   "spec.rules",
							},
						},
					},
				}
				return jsonResponse(http.StatusUnprocessableEntity, status)
			}

			return nil, fmt.Errorf("unexpected path: %s", req.URL.Path)
		})

		resource := map[string]interface{}{
			"apiVersion": "networking.k8s.io/v1",
			"kind":       "Ingress",
			"metadata": map[string]interface{}{
				"name":      "my-ingress",
				"namespace": "my-custom-ns",
			},
		}

		opts := DryRunOptions{
			RESTMapper: mapper,
			DeclaredNamespaces: map[string]bool{
				"my-custom-ns": true,
			},
		}

		st, success, _ := dryRun(rClient, resource, "my-custom-ns", false, opts)
		if success {
			t.Fatalf("expected validation against default to fail with workload field errors, got success")
		}
		if st == nil || st["status"] != "Failure" {
			t.Errorf("expected status=Failure from workload validation, got: %v", st)
		}
	})

	t.Run("does not substitute when deploy could not create the undeclared namespace", func(t *testing.T) {
		mapper := newTestRESTMapper()
		var requestedPaths []string

		rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
			requestedPaths = append(requestedPaths, req.URL.Path)
			if req.URL.Path == "/api/v1/namespaces" {
				return jsonResponse(http.StatusForbidden, metav1.Status{
					TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
					Status:   metav1.StatusFailure,
					Message:  "namespaces is forbidden",
					Reason:   metav1.StatusReasonForbidden,
					Code:     http.StatusForbidden,
				})
			}
			status := metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure,
				Message:  "namespaces \"undeclared-ns\" not found",
				Reason:   metav1.StatusReasonNotFound,
				Code:     http.StatusNotFound,
				Details: &metav1.StatusDetails{
					Name: "undeclared-ns",
					Kind: "namespaces",
				},
			}
			return jsonResponse(http.StatusNotFound, status)
		})

		resource := map[string]interface{}{
			"apiVersion": "networking.k8s.io/v1",
			"kind":       "Ingress",
			"metadata": map[string]interface{}{
				"name":      "my-ingress",
				"namespace": "undeclared-ns",
			},
		}

		opts := DryRunOptions{
			RESTMapper: mapper,
			DeclaredNamespaces: map[string]bool{
				"other-ns": true,
			},
		}

		st, success, _ := dryRun(rClient, resource, "undeclared-ns", false, opts)
		if success {
			t.Fatalf("expected failure when deploy could not create the namespace, got success")
		}
		if st["reason"] != string(metav1.StatusReasonNotFound) {
			t.Errorf("expected the original NotFound, got %v", st)
		}
		want := []string{"/apis/networking.k8s.io/v1/namespaces/undeclared-ns/ingresses", "/api/v1/namespaces"}
		if !slices.Equal(requestedPaths, want) {
			t.Errorf("requests = %v, want %v (no retry in default)", requestedPaths, want)
		}
	})

	t.Run("substitutes default when deploy would create the undeclared namespace", func(t *testing.T) {
		var requestedPaths []string
		rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
			requestedPaths = append(requestedPaths, req.URL.Path)
			if req.URL.Query().Get("dryRun") != "All" {
				t.Errorf("%s %s would change the cluster", req.Method, req.URL)
			}
			if req.URL.Path == "/apis/networking.k8s.io/v1/namespaces/undeclared-ns/ingresses" {
				return jsonResponse(http.StatusNotFound, metav1.Status{
					TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
					Status:   metav1.StatusFailure,
					Reason:   metav1.StatusReasonNotFound,
					Code:     http.StatusNotFound,
					Details:  &metav1.StatusDetails{Name: "undeclared-ns", Kind: "namespaces"},
				})
			}
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			return jsonResponse(http.StatusCreated, json.RawMessage(body))
		})

		_, success, err := dryRun(rClient, map[string]interface{}{
			"apiVersion": "networking.k8s.io/v1",
			"kind":       "Ingress",
			"metadata":   map[string]interface{}{"name": "my-ingress", "namespace": "undeclared-ns"},
		}, "undeclared-ns", false, DryRunOptions{RESTMapper: newTestRESTMapper()})
		if err != nil || !success {
			t.Fatalf("success = %v, err = %v, want the dry run to pass like the deploy does", success, err)
		}
		want := []string{
			"/apis/networking.k8s.io/v1/namespaces/undeclared-ns/ingresses",
			"/api/v1/namespaces",
			"/apis/networking.k8s.io/v1/namespaces/default/ingresses",
		}
		if !slices.Equal(requestedPaths, want) {
			t.Errorf("requests = %v, want %v", requestedPaths, want)
		}
	})
}

// TestDryRunHelper_NilClient verifies that passing a nil Kubernetes client to DryRunHelper returns an error.
func TestDryRunHelper_NilClient(t *testing.T) {
	comp := component.ComponentDefinition{
		Component: component.Component{
			Kind: "Pod",
		},
	}
	_, success, err := DryRunHelper(nil, comp, false, DryRunOptions{})
	if success || err == nil {
		t.Fatalf("expected failure with nil client, got success=%v, err=%v", success, err)
	}
}

// TestIsMissingNamespaceError_StatusError tests detection of missing namespace errors from Kubernetes StatusError objects.
func TestIsMissingNamespaceError_StatusError(t *testing.T) {
	statusErr := &kubeerror.StatusError{
		ErrStatus: metav1.Status{
			Status: metav1.StatusFailure,
			Reason: metav1.StatusReasonNotFound,
			Code:   http.StatusNotFound,
			Details: &metav1.StatusDetails{
				Name: "test-ns",
				Kind: "namespaces",
			},
		},
	}

	if !isMissingNamespaceError(statusErr, nil, "test-ns") {
		t.Errorf("expected isMissingNamespaceError to be true for statusErr matching target namespace")
	}

	if isMissingNamespaceError(statusErr, nil, "other-ns") {
		t.Errorf("expected isMissingNamespaceError to be false for statusErr with different namespace name")
	}
}

// TestResolveResourcePath_MissingFields tests that resolveResourcePath validates that kind and apiVersion are non-empty.
func TestResolveResourcePath_MissingFields(t *testing.T) {
	_, _, err := resolveResourcePath(map[string]interface{}{"kind": "Pod"}, "default", nil)
	if err == nil {
		t.Errorf("expected error when apiVersion is empty")
	}

	_, _, err = resolveResourcePath(map[string]interface{}{"apiVersion": "v1"}, "default", nil)
	if err == nil {
		t.Errorf("expected error when kind is empty")
	}
}

// TestDryRun_InDesignNamespaces_DefaultAlsoNotFound tests fallback behavior when the fallback default namespace also returns NotFound.
func TestDryRun_InDesignNamespaces_DefaultAlsoNotFound(t *testing.T) {
	mapper := newTestRESTMapper()

	// Both custom-ns and fallback default-ns return 404 missing namespace
	rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
		ns := "my-custom-ns"
		if req.URL.Path == "/apis/networking.k8s.io/v1/namespaces/default/ingresses" {
			ns = "default"
		}
		return jsonResponse(http.StatusNotFound, namespaceNotFoundStatus(ns))
	})

	resource := map[string]interface{}{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "Ingress",
		"metadata": map[string]interface{}{
			"name":      "my-ingress",
			"namespace": "my-custom-ns",
		},
	}

	opts := DryRunOptions{
		RESTMapper: mapper,
		DeclaredNamespaces: map[string]bool{
			"my-custom-ns": true,
		},
	}

	st, success, err := dryRun(rClient, resource, "my-custom-ns", false, opts)
	if err != nil || !success {
		t.Fatalf("expected a non-fatal pass when default is missing too, got success=%v err=%v st=%v", success, err, st)
	}
	// The component must keep its original configuration, not a synthetic {"status": "Success"}.
	if st["kind"] != "Ingress" || st["status"] != nil {
		t.Errorf("expected the workload itself to be returned, got: %v", st)
	}
	metadata, _ := st["metadata"].(map[string]interface{})
	if metadata["namespace"] != "my-custom-ns" {
		t.Errorf("expected the original namespace to be kept, got: %v", metadata["namespace"])
	}
}

// TestDryRun_InDesignKinds covers custom resources whose definition is part of the same design: the cluster serves
// their kind only after deploy has applied the definition.
func TestDryRun_InDesignKinds(t *testing.T) {
	const group = "example.com"
	declared := map[schema.GroupVersionKind]bool{{Group: group, Version: "v2", Kind: "Widget"}: true}
	servesV1 := meta.NewDefaultRESTMapper(nil)
	servesV1.Add(schema.GroupVersionKind{Group: group, Version: "v1", Kind: "Widget"}, meta.RESTScopeNamespace)
	servesV2 := meta.NewDefaultRESTMapper(nil)
	servesV2.Add(schema.GroupVersionKind{Group: group, Version: "v2", Kind: "Widget"}, meta.RESTScopeNamespace)

	for _, tt := range []struct {
		name         string
		version      string
		isDelete     bool
		opts         DryRunOptions
		wantSuccess  bool
		wantRequests int
	}{
		{name: "the design defines the kind", version: "v2", opts: DryRunOptions{RESTMapper: newTestRESTMapper(), DeclaredKinds: declared}, wantSuccess: true},
		{name: "the design adds a version to a kind the cluster serves", version: "v2", opts: DryRunOptions{RESTMapper: servesV1, DeclaredKinds: declared}, wantSuccess: true},
		{name: "nothing defines the kind", version: "v2", opts: DryRunOptions{RESTMapper: newTestRESTMapper()}, wantRequests: 1},
		{name: "the definition does not serve the version", version: "v3", opts: DryRunOptions{RESTMapper: newTestRESTMapper(), DeclaredKinds: declared}, wantRequests: 1},
		{name: "the cluster serves the kind already and refuses the resource", version: "v2", opts: DryRunOptions{RESTMapper: servesV2, DeclaredKinds: declared}, wantRequests: 1},
		{name: "it is not known what the cluster serves", version: "v2", opts: DryRunOptions{DeclaredKinds: declared}, wantRequests: 1},
		{name: "discovery fails", version: "v2", opts: DryRunOptions{RESTMapper: brokenRESTMapper{newTestRESTMapper()}, DeclaredKinds: declared}, wantRequests: 1},
		{name: "undeploy", version: "v2", isDelete: true, opts: DryRunOptions{RESTMapper: newTestRESTMapper(), DeclaredKinds: declared}, wantRequests: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			rClient := newFakeRESTClient(func(*http.Request) (*http.Response, error) {
				requests++
				return jsonResponse(http.StatusNotFound, map[string]interface{}{
					"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "NotFound", "code": 404,
					"message": "the server could not find the requested resource",
				})
			})
			resource := map[string]interface{}{
				"apiVersion": group + "/" + tt.version,
				"kind":       "Widget",
				"metadata":   map[string]interface{}{"name": "my-widget", "namespace": "default"},
				"spec":       map[string]interface{}{"size": 3},
			}

			st, success, err := dryRun(rClient, resource, "default", tt.isDelete, tt.opts)

			if success != tt.wantSuccess || requests != tt.wantRequests {
				t.Fatalf("got success=%v after %d requests (err=%v, st=%v), want success=%v after %d", success, requests, err, st, tt.wantSuccess, tt.wantRequests)
			}
			if tt.wantSuccess && (err != nil || !reflect.DeepEqual(st, resource)) {
				t.Errorf("got st=%v err=%v, want the custom resource itself", st, err)
			}
		})
	}
}

// TestGetNamespaceForComponent tests extraction and defaulting of namespaces from component definition configuration and metadata.
func TestGetNamespaceForComponent(t *testing.T) {
	t.Run("extracts namespace from metadata.namespace", func(t *testing.T) {
		comp := &component.ComponentDefinition{
			Configuration: map[string]interface{}{
				"metadata": map[string]interface{}{
					"namespace": "meta-ns",
				},
			},
		}
		ns := getNamespaceForComponent(comp)
		if ns != "meta-ns" {
			t.Errorf("got %q, want %q", ns, "meta-ns")
		}
	})

	t.Run("ignores a top-level Configuration namespace", func(t *testing.T) {
		// The converter drops a top-level namespace key from the manifest, so it must not steer apply or dry-run.
		comp := &component.ComponentDefinition{
			Configuration: map[string]interface{}{
				"namespace": "top-ns",
			},
		}
		comp.Metadata.AdditionalProperties = map[string]interface{}{
			"isNamespaced": true,
		}
		ns := getNamespaceForComponent(comp)
		if ns != "default" {
			t.Errorf("got %q, want %q", ns, "default")
		}
	})

	t.Run("defaults to default when isNamespaced is true and no namespace specified", func(t *testing.T) {
		comp := &component.ComponentDefinition{}
		comp.Metadata.AdditionalProperties = map[string]interface{}{
			"isNamespaced": true,
		}
		ns := getNamespaceForComponent(comp)
		if ns != "default" {
			t.Errorf("got %q, want %q", ns, "default")
		}
	})
}

// TestIsMissingNamespaceError_SingularKind tests detection of missing namespace errors when error details specify singular kind "namespace".
func TestIsMissingNamespaceError_SingularKind(t *testing.T) {
	st := map[string]interface{}{
		"status": "Failure",
		"reason": "NotFound",
		"details": map[string]interface{}{
			"kind": "namespace", // singular
			"name": "my-ns",
		},
	}

	if !isMissingNamespaceError(nil, st, "my-ns") {
		t.Errorf("expected isMissingNamespaceError to be true for singular kind 'namespace'")
	}
}

// namespaceNotFoundStatus builds the Status the API server returns when creating into a missing namespace.
func namespaceNotFoundStatus(ns string) metav1.Status {
	return metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure,
		Message:  fmt.Sprintf("namespaces %q not found", ns),
		Reason:   metav1.StatusReasonNotFound,
		Code:     http.StatusNotFound,
		Details:  &metav1.StatusDetails{Name: ns, Kind: "namespaces"},
	}
}

// TestIsMissingNamespaceError_RejectsUnverifiedFailures pins that only a NotFound Status naming the target
// namespace counts as a missing namespace; anything else must keep its original error.
func TestIsMissingNamespaceError_RejectsUnverifiedFailures(t *testing.T) {
	cases := []struct {
		name string
		err  error
		st   map[string]interface{}
	}{
		{
			name: "NotFound for another resource whose message mentions the namespace",
			err:  kubeerror.NewNotFound(schema.GroupResource{Resource: "configmaps"}, "app-config"),
			st: map[string]interface{}{
				"status":  "Failure",
				"reason":  "NotFound",
				"message": "configmaps \"app-config\" not found in namespace \"my-ns\"",
				"details": map[string]interface{}{"kind": "configmaps", "name": "app-config"},
			},
		},
		{
			name: "non-NotFound failure whose message mentions a missing namespace",
			err:  kubeerror.NewForbidden(schema.GroupResource{Resource: "namespaces"}, "my-ns", fmt.Errorf("namespace not found in allow list")),
			st: map[string]interface{}{
				"status":  "Failure",
				"reason":  "Forbidden",
				"message": "namespace my-ns not found in allow list",
				"details": map[string]interface{}{"kind": "namespaces", "name": "my-ns"},
			},
		},
		{
			name: "message-only status without reason or details",
			st: map[string]interface{}{
				"status":  "Failure",
				"message": "namespaces \"my-ns\" not found",
			},
		},
		{
			name: "NotFound for namespaces without a name",
			st: map[string]interface{}{
				"status":  "Failure",
				"reason":  "NotFound",
				"details": map[string]interface{}{"kind": "namespaces"},
			},
		},
		{
			name: "NotFound for a different namespace",
			err:  kubeerror.NewNotFound(schema.GroupResource{Resource: "namespaces"}, "other-ns"),
		},
		{
			name: "plain error mentioning a namespace",
			err:  fmt.Errorf("namespace my-ns not found"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if isMissingNamespaceError(tc.err, tc.st, "my-ns") {
				t.Errorf("expected isMissingNamespaceError to be false")
			}
		})
	}

	t.Run("accepts a wrapped namespace NotFound", func(t *testing.T) {
		err := fmt.Errorf("dry run: %w", kubeerror.NewNotFound(schema.GroupResource{Resource: "namespaces"}, "my-ns"))
		if !isMissingNamespaceError(err, nil, "my-ns") {
			t.Errorf("expected isMissingNamespaceError to be true for wrapped namespace NotFound")
		}
	})

	t.Run("rejects an empty target namespace", func(t *testing.T) {
		err := kubeerror.NewNotFound(schema.GroupResource{Resource: "namespaces"}, "")
		if isMissingNamespaceError(err, nil, "") {
			t.Errorf("expected isMissingNamespaceError to be false for empty target")
		}
	})
}

// TestDryRun_InDesignNamespaces_KeepsUnrelatedNotFound pins that a NotFound for something other than the
// declared namespace is surfaced as-is instead of being retried against default.
func TestDryRun_InDesignNamespaces_KeepsUnrelatedNotFound(t *testing.T) {
	callCount := 0
	rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
		callCount++
		status := metav1.Status{
			TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
			Status:   metav1.StatusFailure,
			Message:  "serviceaccounts \"builder\" not found in namespace \"my-custom-ns\"",
			Reason:   metav1.StatusReasonNotFound,
			Code:     http.StatusNotFound,
			Details:  &metav1.StatusDetails{Name: "builder", Kind: "serviceaccounts"},
		}
		return jsonResponse(http.StatusNotFound, status)
	})

	resource := map[string]interface{}{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "Ingress",
		"metadata":   map[string]interface{}{"name": "my-ingress", "namespace": "my-custom-ns"},
	}
	opts := DryRunOptions{
		RESTMapper:         newTestRESTMapper(),
		DeclaredNamespaces: map[string]bool{"my-custom-ns": true},
	}

	st, success, _ := dryRun(rClient, resource, "my-custom-ns", false, opts)
	if success {
		t.Fatalf("expected the unrelated NotFound to fail the dry-run, got success")
	}
	if callCount != 1 {
		t.Errorf("expected exactly 1 call (no default fallback), got %d", callCount)
	}
	if st == nil || st["message"] != "serviceaccounts \"builder\" not found in namespace \"my-custom-ns\"" {
		t.Errorf("expected the original Status to be returned, got: %v", st)
	}
}

// TestIsDeleteTargetNotFound pins that a delete dry-run 404 counts as "not deployed" only when the
// NotFound Status names the object being deleted, or the namespace holding it.
func TestIsDeleteTargetNotFound(t *testing.T) {
	deployment := map[string]interface{}{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata":   map[string]interface{}{"name": "web", "namespace": "team"},
	}

	t.Run("object being deleted is not found", func(t *testing.T) {
		err := kubeerror.NewNotFound(schema.GroupResource{Group: "apps", Resource: "deployments"}, "web")
		if !isDeleteTargetNotFound(err, nil, deployment, "team", newTestRESTMapper()) {
			t.Errorf("expected true for a NotFound naming the deleted object")
		}
	})

	t.Run("namespace holding the object is not found", func(t *testing.T) {
		err := kubeerror.NewNotFound(schema.GroupResource{Resource: "namespaces"}, "team")
		if !isDeleteTargetNotFound(err, nil, deployment, "team", newTestRESTMapper()) {
			t.Errorf("expected true for a NotFound naming the object's namespace")
		}
	})

	notMatching := []struct {
		name string
		err  error
		st   map[string]interface{}
	}{
		{
			name: "missing CRD or unknown resource path",
			st: map[string]interface{}{
				"status":  "Failure",
				"reason":  "NotFound",
				"code":    float64(http.StatusNotFound),
				"message": "the server could not find the requested resource",
				"details": map[string]interface{}{},
			},
		},
		{
			name: "bare 404 without reason or details",
			st:   map[string]interface{}{"status": "Failure", "code": float64(http.StatusNotFound)},
		},
		{
			name: "NotFound for another object of the same resource",
			err:  kubeerror.NewNotFound(schema.GroupResource{Group: "apps", Resource: "deployments"}, "api"),
		},
		{
			name: "NotFound for a different resource",
			err:  kubeerror.NewNotFound(schema.GroupResource{Resource: "configmaps"}, "web"),
		},
		{
			name: "NotFound for a different namespace",
			err:  kubeerror.NewNotFound(schema.GroupResource{Resource: "namespaces"}, "other"),
		},
		{
			name: "non-NotFound failure",
			err:  kubeerror.NewForbidden(schema.GroupResource{Group: "apps", Resource: "deployments"}, "web", nil),
		},
	}
	for _, tc := range notMatching {
		t.Run(tc.name, func(t *testing.T) {
			if isDeleteTargetNotFound(tc.err, tc.st, deployment, "team", newTestRESTMapper()) {
				t.Errorf("expected false")
			}
		})
	}
}

// TestDryRun_UndeployMissingCRD pins that deleting a custom resource whose CRD is not installed is reported
// as a failure, not as an already-undeployed object.
func TestDryRun_UndeployMissingCRD(t *testing.T) {
	var requested string
	rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
		requested = req.URL.Path
		status := metav1.Status{
			TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
			Status:   metav1.StatusFailure,
			Message:  "the server could not find the requested resource",
			Reason:   metav1.StatusReasonNotFound,
			Code:     http.StatusNotFound,
			Details:  &metav1.StatusDetails{},
		}
		return jsonResponse(http.StatusNotFound, status)
	})

	widget := map[string]interface{}{
		"apiVersion": "example.com/v1",
		"kind":       "Widget",
		"metadata":   map[string]interface{}{"name": "my-widget", "namespace": "default"},
	}

	st, success, _ := dryRun(rClient, widget, "default", true, DryRunOptions{RESTMapper: newTestRESTMapper()})
	if success {
		t.Fatalf("expected a missing CRD to fail the undeploy dry-run, got success")
	}
	if st == nil || st["status"] != "Failure" {
		t.Errorf("expected the original Failure Status, got: %v", st)
	}
	if requested != "/apis/example.com/v1/namespaces/default/widgets/my-widget" {
		t.Errorf("unexpected request path %q", requested)
	}
}

// TestResolveResourcePath_UnservedVersion pins that a kind the cluster serves only at another version fails with
// an explicit error naming the preferred version, and that no request is sent to another version's endpoint.
func TestResolveResourcePath_UnservedVersion(t *testing.T) {
	ingress := map[string]interface{}{
		"apiVersion": "networking.k8s.io/v1beta1",
		"kind":       "Ingress",
		"metadata":   map[string]interface{}{"name": "web", "namespace": "team"},
	}

	_, _, err := resolveResourcePath(ingress, "team", newTestRESTMapper())
	if err == nil {
		t.Fatalf("expected an error for an unserved apiVersion")
	}
	want := "apiVersion networking.k8s.io/v1beta1 is not served by this cluster (preferred: networking.k8s.io/v1)"
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to contain %q", err.Error(), want)
	}

	requests := 0
	rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
		requests++
		return jsonResponse(http.StatusOK, map[string]interface{}{"kind": "Ingress"})
	})
	_, success, _ := dryRun(rClient, ingress, "team", false, DryRunOptions{RESTMapper: newTestRESTMapper()})
	if success {
		t.Errorf("expected the dry-run to fail for an unserved apiVersion")
	}
	if requests != 0 {
		t.Errorf("expected no request to the API server, got %d", requests)
	}
}

// TestDryRun_InDesignNamespaces_FallbackNameConflict pins that an unrelated object of the same name in default
// does not fail a workload whose declared namespace is missing, and that the workload, not a Status, is returned.
func TestDryRun_InDesignNamespaces_FallbackNameConflict(t *testing.T) {
	rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/apis/networking.k8s.io/v1/namespaces/default/ingresses" {
			status := kubeerror.NewAlreadyExists(schema.GroupResource{Group: "networking.k8s.io", Resource: "ingresses"}, "web").ErrStatus
			status.TypeMeta = metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}
			return jsonResponse(http.StatusConflict, status)
		}
		return jsonResponse(http.StatusNotFound, namespaceNotFoundStatus("staging"))
	})

	ingress := map[string]interface{}{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "Ingress",
		"metadata":   map[string]interface{}{"name": "web", "namespace": "staging"},
		"spec":       map[string]interface{}{"ingressClassName": "nginx"},
	}
	opts := DryRunOptions{
		RESTMapper:         newTestRESTMapper(),
		DeclaredNamespaces: map[string]bool{"staging": true},
	}

	st, success, err := dryRun(rClient, ingress, "staging", false, opts)
	if err != nil || !success {
		t.Fatalf("expected success on a fallback name conflict, got success=%v err=%v st=%v", success, err, st)
	}
	if st["kind"] != "Ingress" || st["spec"] == nil {
		t.Errorf("expected the workload to be returned, got %v", st)
	}

	t.Run("AlreadyExists for another name is not a pass", func(t *testing.T) {
		if isFallbackNameConflict(nil, map[string]interface{}{
			"reason":  "AlreadyExists",
			"details": map[string]interface{}{"name": "other"},
		}, ingress) {
			t.Errorf("expected false for a conflict on another object")
		}
	})
}

// TestResolveResourcePath_NamespaceResolution tests namespace resolution order for namespaced and cluster-scoped resources.
func TestResolveResourcePath_NamespaceResolution(t *testing.T) {
	groupVersions := []schema.GroupVersion{
		{Group: "", Version: "v1"},
		{Group: "rbac.authorization.k8s.io", Version: "v1"},
	}
	mapper := meta.NewDefaultRESTMapper(groupVersions)
	mapper.AddSpecific(
		schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Pod"},
		schema.GroupVersionResource{Group: "", Version: "v1", Resource: "pods"},
		schema.GroupVersionResource{Group: "", Version: "v1", Resource: "pod"},
		meta.RESTScopeNamespace,
	)
	mapper.AddSpecific(
		schema.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole"},
		schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterroles"},
		schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterrole"},
		meta.RESTScopeRoot,
	)

	tests := []struct {
		name             string
		k8sResource      map[string]interface{}
		namespace        string
		mapper           meta.RESTMapper
		wantBasePath     string
		wantResourcePath string
	}{
		{
			name:             "Pod, no namespace arg, no metadata.namespace -> /api/v1/namespaces/default",
			k8sResource:      map[string]interface{}{"apiVersion": "v1", "kind": "Pod"},
			namespace:        "",
			mapper:           mapper,
			wantBasePath:     "/api/v1/namespaces/default",
			wantResourcePath: "pods",
		},
		{
			name: "Pod, metadata.namespace=staging -> /api/v1/namespaces/staging",
			k8sResource: map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "Pod",
				"metadata":   map[string]interface{}{"namespace": "staging"},
			},
			namespace:        "",
			mapper:           mapper,
			wantBasePath:     "/api/v1/namespaces/staging",
			wantResourcePath: "pods",
		},
		{
			name: "Pod, explicit arg prod with metadata staging -> arg wins (prod)",
			k8sResource: map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "Pod",
				"metadata":   map[string]interface{}{"namespace": "staging"},
			},
			namespace:        "prod",
			mapper:           mapper,
			wantBasePath:     "/api/v1/namespaces/prod",
			wantResourcePath: "pods",
		},
		{
			name:             "ClusterRole -> /apis/rbac.authorization.k8s.io/v1, no namespace segment",
			k8sResource:      map[string]interface{}{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole"},
			namespace:        "",
			mapper:           mapper,
			wantBasePath:     "/apis/rbac.authorization.k8s.io/v1",
			wantResourcePath: "clusterroles",
		},
		{
			name: "nil mapper ignores metadata.namespace",
			k8sResource: map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "Pod",
				"metadata":   map[string]interface{}{"namespace": "staging"},
			},
			namespace:        "",
			mapper:           nil,
			wantBasePath:     "/api/v1",
			wantResourcePath: "pods",
		},
		{
			name:             "nil mapper + nothing -> no segment",
			k8sResource:      map[string]interface{}{"apiVersion": "v1", "kind": "Pod"},
			namespace:        "",
			mapper:           nil,
			wantBasePath:     "/api/v1",
			wantResourcePath: "pods",
		},
		{
			name: "nil mapper, ClusterRole with meshkit default metadata.namespace -> cluster-scoped",
			k8sResource: map[string]interface{}{
				"apiVersion": "rbac.authorization.k8s.io/v1",
				"kind":       "ClusterRole",
				"metadata":   map[string]interface{}{"namespace": "default"},
			},
			namespace:        "",
			mapper:           nil,
			wantBasePath:     "/apis/rbac.authorization.k8s.io/v1",
			wantResourcePath: "clusterroles",
		},
		{
			name:             "nil mapper, explicit namespace arg -> namespaced path",
			k8sResource:      map[string]interface{}{"apiVersion": "v1", "kind": "Pod"},
			namespace:        "staging",
			mapper:           nil,
			wantBasePath:     "/api/v1/namespaces/staging",
			wantResourcePath: "pods",
		},
		{
			name: "ClusterRole with meshkit default metadata.namespace -> no namespace segment",
			k8sResource: map[string]interface{}{
				"apiVersion": "rbac.authorization.k8s.io/v1",
				"kind":       "ClusterRole",
				"metadata":   map[string]interface{}{"namespace": "default"},
			},
			namespace:        "",
			mapper:           mapper,
			wantBasePath:     "/apis/rbac.authorization.k8s.io/v1",
			wantResourcePath: "clusterroles",
		},
		{
			name: "Pod with meshkit default metadata.namespace -> /api/v1/namespaces/default",
			k8sResource: map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "Pod",
				"metadata":   map[string]interface{}{"namespace": "default"},
			},
			namespace:        "",
			mapper:           mapper,
			wantBasePath:     "/api/v1/namespaces/default",
			wantResourcePath: "pods",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			basePath, resourcePath, err := resolveResourcePath(tc.k8sResource, tc.namespace, tc.mapper)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if basePath != tc.wantBasePath {
				t.Errorf("basePath = %q, want %q", basePath, tc.wantBasePath)
			}
			if resourcePath != tc.wantResourcePath {
				t.Errorf("resourcePath = %q, want %q", resourcePath, tc.wantResourcePath)
			}
		})
	}
}

// forbiddenStatus builds the Forbidden Status the API server returns when a policy rejects a create.
func forbiddenStatus(message string) metav1.Status {
	return metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure,
		Message:  message,
		Reason:   metav1.StatusReasonForbidden,
		Code:     http.StatusForbidden,
		Details:  &metav1.StatusDetails{Name: "web", Kind: "pods"},
	}
}

// TestDryRun_InDesignNamespaces_FallbackForbidden pins that a Forbidden from the retry in default names the
// declared namespace and the retry, while keeping the Forbidden reason, code and the server's own message.
func TestDryRun_InDesignNamespaces_FallbackForbidden(t *testing.T) {
	tests := []struct {
		name    string
		message string
	}{
		{
			name:    "PodSecurity",
			message: `pods "web" is forbidden: violates PodSecurity "restricted:latest": allowPrivilegeEscalation != false`,
		},
		{
			name:    "ResourceQuota",
			message: `pods "web" is forbidden: exceeded quota: compute-quota, requested: limits.cpu=2, used: limits.cpu=4, limited: limits.cpu=4`,
		},
		{
			name:    "RBAC",
			message: `pods is forbidden: User "meshery" cannot create resource "pods" in API group "" in the namespace "default"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/v1/namespaces/default/pods" {
					return jsonResponse(http.StatusForbidden, forbiddenStatus(tt.message))
				}
				return jsonResponse(http.StatusNotFound, namespaceNotFoundStatus("staging"))
			})

			pod := map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "Pod",
				"metadata":   map[string]interface{}{"name": "web", "namespace": "staging"},
			}
			opts := DryRunOptions{
				RESTMapper:         newTestRESTMapper(),
				DeclaredNamespaces: map[string]bool{"staging": true},
			}

			st, success, err := dryRun(rClient, pod, "staging", false, opts)
			if err != nil || success {
				t.Fatalf("expected a failed dry-run with no error, got success=%v err=%v", success, err)
			}
			if st["reason"] != string(metav1.StatusReasonForbidden) {
				t.Errorf("expected reason Forbidden, got %v", st["reason"])
			}
			if code, _ := st["code"].(float64); int(code) != http.StatusForbidden {
				t.Errorf("expected code 403, got %v", st["code"])
			}
			message, _ := st["message"].(string)
			for _, want := range []string{`"staging"`, `retried and rejected in namespace "default"`, tt.message} {
				if !strings.Contains(message, want) {
					t.Errorf("expected message to contain %q, got %q", want, message)
				}
			}
			if strings.Contains(message, "policies of") {
				t.Errorf("message must not attribute the rejection to namespace policies, got %q", message)
			}
		})
	}

	t.Run("Forbidden without a fallback keeps its message", func(t *testing.T) {
		message := `pods "web" is forbidden: violates PodSecurity "restricted:latest"`
		rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
			return jsonResponse(http.StatusForbidden, forbiddenStatus(message))
		})
		pod := map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "Pod",
			"metadata":   map[string]interface{}{"name": "web", "namespace": "staging"},
		}
		opts := DryRunOptions{
			RESTMapper:         newTestRESTMapper(),
			DeclaredNamespaces: map[string]bool{"staging": true},
		}

		st, success, err := dryRun(rClient, pod, "staging", false, opts)
		if err != nil || success {
			t.Fatalf("expected a failed dry-run with no error, got success=%v err=%v", success, err)
		}
		if st["message"] != message {
			t.Errorf("expected the server's message unchanged, got %q", st["message"])
		}
	})
}

// TestDryRun_UnconfiguredNamespace pins that a component without a configured namespace has its namespace checks
// run against the namespace its request is sent to, and that a cluster-scoped kind is never given one.
func TestDryRun_UnconfiguredNamespace(t *testing.T) {
	ingress := func() map[string]interface{} {
		return map[string]interface{}{
			"apiVersion": "networking.k8s.io/v1",
			"kind":       "Ingress",
			"metadata":   map[string]interface{}{"name": "web", "namespace": "default"},
		}
	}
	defaultMissing := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, namespaceNotFoundStatus("default"))
	})

	t.Run("declared default missing from the cluster passes the create", func(t *testing.T) {
		opts := DryRunOptions{RESTMapper: newTestRESTMapper(), DeclaredNamespaces: map[string]bool{"default": true}}
		st, success, err := dryRun(defaultMissing, ingress(), "", false, opts)
		if err != nil || !success {
			t.Fatalf("expected a non-fatal pass, got success=%v err=%v st=%v", success, err, st)
		}
		if st["kind"] != "Ingress" {
			t.Errorf("expected the workload itself to be returned, got: %v", st)
		}
	})

	t.Run("missing default namespace on undeploy is not deployed", func(t *testing.T) {
		st, success, err := dryRun(defaultMissing, ingress(), "", true, DryRunOptions{RESTMapper: newTestRESTMapper()})
		if err != nil || !success || st["status"] != "Success" {
			t.Fatalf("expected the missing namespace to be suppressed, got success=%v err=%v st=%v", success, err, st)
		}
	})

	t.Run("cluster-scoped kind keeps no namespace", func(t *testing.T) {
		var paths []string
		rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
			paths = append(paths, req.URL.Path)
			return jsonResponse(http.StatusNotFound, namespaceNotFoundStatus("default"))
		})
		ns := map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "Namespace",
			"metadata":   map[string]interface{}{"name": "staging", "namespace": "default"},
		}
		opts := DryRunOptions{RESTMapper: newTestRESTMapper(), DeclaredNamespaces: map[string]bool{"default": true}}
		_, success, _ := dryRun(rClient, ns, "", false, opts)
		if success {
			t.Errorf("expected the failure to surface without a fallback retry")
		}
		if len(paths) != 1 || paths[0] != "/api/v1/namespaces" {
			t.Errorf("expected a single cluster-scoped request, got %v", paths)
		}
	})
}

// TestDryRun_ExistingObject pins that an object which is already in the cluster is dry-run as the update a
// deploy would make, not rejected because a create found the name taken.
func TestDryRun_ExistingObject(t *testing.T) {
	const jobPath = "/apis/batch/v1/namespaces/default/jobs"
	const deploymentPath = "/apis/apps/v1/namespaces/default/deployments"
	uidLabels := map[string]interface{}{"batch.kubernetes.io/controller-uid": "u1", "batch.kubernetes.io/job-name": "once"}

	conflict := func(resource, name string) (*http.Response, error) {
		status := kubeerror.NewAlreadyExists(schema.GroupResource{Resource: resource}, name).ErrStatus
		status.TypeMeta = metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}
		return jsonResponse(http.StatusConflict, status)
	}
	sentObject := func(t *testing.T, req *http.Request) map[string]interface{} {
		var sent map[string]interface{}
		if err := json.NewDecoder(req.Body).Decode(&sent); err != nil {
			t.Fatalf("reading the request body: %v", err)
		}
		if req.URL.Query().Get("dryRun") != "All" {
			t.Errorf("%s %s was not a dry run", req.Method, req.URL.Path)
		}
		if sent["metadata"].(map[string]interface{})["resourceVersion"] != "7" {
			t.Errorf("update did not carry the live resourceVersion: %v", sent["metadata"])
		}
		return sent
	}
	object := func(apiVersion, kind, name string) map[string]interface{} {
		return map[string]interface{}{
			"apiVersion": apiVersion,
			"kind":       kind,
			"metadata":   map[string]interface{}{"name": name, "namespace": "default"},
			"spec":       map[string]interface{}{"template": map[string]interface{}{}},
		}
	}

	t.Run("a valid update passes", func(t *testing.T) {
		rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
			switch {
			case req.Method == http.MethodPost:
				return conflict("deployments", "web")
			case req.Method == http.MethodGet && req.URL.Path == deploymentPath+"/web":
				live := object("apps/v1", "Deployment", "web")
				live["metadata"].(map[string]interface{})["resourceVersion"] = "7"
				return jsonResponse(http.StatusOK, live)
			case req.Method == http.MethodPut && req.URL.Path == deploymentPath+"/web":
				sent := sentObject(t, req)
				sent["status"] = map[string]interface{}{"replicas": 1}
				return jsonResponse(http.StatusOK, sent)
			}
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			return jsonResponse(http.StatusNotFound, namespaceNotFoundStatus("default"))
		})
		workload := object("apps/v1", "Deployment", "web")

		st, success, err := dryRun(rClient, workload, "default", false, DryRunOptions{})
		if err != nil || !success {
			t.Fatalf("expected the update to pass, got success=%v err=%v st=%v", success, err, st)
		}
		if _, ok := st["status"]; ok {
			t.Errorf("expected no live status in the result, got %v", st["status"])
		}
		if _, ok := workload["metadata"].(map[string]interface{})["resourceVersion"]; ok {
			t.Errorf("the component's own object was changed")
		}
	})

	t.Run("a Job keeps the generated selector and a rejected update is reported", func(t *testing.T) {
		rClient := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
			switch req.Method {
			case http.MethodPost:
				return conflict("jobs", "once")
			case http.MethodGet:
				live := object("batch/v1", "Job", "once")
				live["metadata"].(map[string]interface{})["resourceVersion"] = "7"
				live["spec"] = map[string]interface{}{
					"selector": map[string]interface{}{"matchLabels": map[string]interface{}{"batch.kubernetes.io/controller-uid": "u1"}},
					"template": map[string]interface{}{"metadata": map[string]interface{}{"labels": uidLabels}},
				}
				return jsonResponse(http.StatusOK, live)
			}
			if req.URL.Path != jobPath+"/once" {
				t.Errorf("unexpected update path %s", req.URL.Path)
			}
			spec := sentObject(t, req)["spec"].(map[string]interface{})
			labels := spec["template"].(map[string]interface{})["metadata"].(map[string]interface{})["labels"]
			if spec["selector"] == nil || !reflect.DeepEqual(labels, uidLabels) {
				t.Errorf("expected the live selector and labels, got selector=%v labels=%v", spec["selector"], labels)
			}
			status := kubeerror.NewBadRequest("spec.template: field is immutable").ErrStatus
			status.TypeMeta = metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}
			return jsonResponse(http.StatusUnprocessableEntity, status)
		})

		st, success, err := dryRun(rClient, object("batch/v1", "Job", "once"), "default", false, DryRunOptions{})
		if err != nil || success || st["status"] != "Failure" || st["message"] != "spec.template: field is immutable" {
			t.Fatalf("expected the rejected update's Status, got success=%v err=%v st=%v", success, err, st)
		}
	})
}

// crdCluster is a stand-in API server that accepts a custom resource definition and starts to serve its kind only
// after it has been asked for it a number of times, as a real one does.
type crdCluster struct {
	mu       sync.Mutex
	applied  bool
	missing  int // how many more requests for the kind are answered with a 404
	requests int // how many requests for the kind arrived after the definition was applied
}

func (c *crdCluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()

	reply := func(code int, body interface{}) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
	extensions := metav1.GroupVersionForDiscovery{GroupVersion: "apiextensions.k8s.io/v1", Version: "v1"}

	switch {
	case r.URL.Path == "/api":
		reply(http.StatusOK, metav1.APIVersions{TypeMeta: metav1.TypeMeta{Kind: "APIVersions"}, Versions: []string{"v1"}})
	case r.URL.Path == "/api/v1":
		reply(http.StatusOK, metav1.APIResourceList{GroupVersion: "v1"})
	case r.URL.Path == "/apis":
		reply(http.StatusOK, metav1.APIGroupList{
			TypeMeta: metav1.TypeMeta{Kind: "APIGroupList", APIVersion: "v1"},
			Groups:   []metav1.APIGroup{{Name: "apiextensions.k8s.io", Versions: []metav1.GroupVersionForDiscovery{extensions}, PreferredVersion: extensions}},
		})
	case r.URL.Path == "/apis/apiextensions.k8s.io/v1":
		reply(http.StatusOK, metav1.APIResourceList{
			GroupVersion: "apiextensions.k8s.io/v1",
			APIResources: []metav1.APIResource{{Name: "customresourcedefinitions", Kind: "CustomResourceDefinition", Verbs: metav1.Verbs{"create", "delete", "get"}}},
		})
	case r.URL.Path == "/apis/example.com/v1":
		if c.applied {
			c.requests++
		}
		if !c.applied || c.missing > 0 {
			c.missing--
			reply(http.StatusNotFound, metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Reason: metav1.StatusReasonNotFound, Code: http.StatusNotFound})
			return
		}
		reply(http.StatusOK, metav1.APIResourceList{GroupVersion: "example.com/v1", APIResources: []metav1.APIResource{{Name: "widgets", Kind: "Widget"}}})
	case strings.HasPrefix(r.URL.Path, "/apis/apiextensions.k8s.io/v1/customresourcedefinitions"):
		c.applied = r.Method != http.MethodDelete
		reply(http.StatusOK, map[string]interface{}{"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": map[string]interface{}{"name": "widgets.example.com"}})
	default:
		reply(http.StatusOK, map[string]interface{}{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]interface{}{"name": "default"}})
	}
}

func (c *crdCluster) client(t *testing.T) *meshkube.Client {
	t.Helper()

	server := httptest.NewServer(c)
	t.Cleanup(server.Close)

	client, err := meshkube.New([]byte(fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: test
clusters: [{name: test, cluster: {server: %q}}]
contexts: [{name: test, context: {cluster: test, user: test}}]
users: [{name: test, user: {}}]
`, server.URL)))
	if err != nil {
		t.Fatalf("no client for the stand-in cluster: %v", err)
	}
	return client
}

func widgetDefinition() component.ComponentDefinition {
	return component.ComponentDefinition{
		DisplayName: "widgets.example.com",
		Component:   component.Component{Kind: "CustomResourceDefinition", Version: "apiextensions.k8s.io/v1"},
		Configuration: map[string]interface{}{"spec": map[string]interface{}{
			"group": "example.com",
			"names": map[string]interface{}{"kind": "Widget", "plural": "widgets"},
			"versions": []interface{}{
				map[string]interface{}{"name": "v1alpha1", "served": false},
				map[string]interface{}{"name": "v1", "served": true},
			},
		}},
	}
}

// The components that depend on a definition are deployed as soon as Deploy returns, so it returns only once the
// cluster accepts them.
func TestDeployWaitsUntilTheClusterServesACustomResourceDefinition(t *testing.T) {
	cluster := &crdCluster{missing: 2}

	if err := Deploy(context.Background(), cluster.client(t), widgetDefinition(), false); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if cluster.requests != 3 {
		t.Errorf("the cluster was asked %d times for the kind, want 3: two misses and a hit", cluster.requests)
	}
}

func TestDeployDoesNotWaitWhenItRemovesACustomResourceDefinition(t *testing.T) {
	cluster := &crdCluster{applied: true}

	if err := Deploy(context.Background(), cluster.client(t), widgetDefinition(), true); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if cluster.applied || cluster.requests != 0 {
		t.Errorf("applied=%v after %d requests for the kind, want it removed and none", cluster.applied, cluster.requests)
	}
}

func TestWaitUntilServedReportsAKindThatIsNeverServed(t *testing.T) {
	cluster := (&crdCluster{applied: true, missing: 1000}).client(t).KubeClient.Discovery().RESTClient()
	comp := widgetDefinition()

	err := waitUntilServed(context.Background(), cluster, comp.Configuration, 50*time.Millisecond)
	if meshkiterrors.GetCode(err) != ErrWaitForReadyCode {
		t.Fatalf("got %v, want the error %s", err, ErrWaitForReadyCode)
	}
	if long := meshkiterrors.GetLDescription(err); !strings.Contains(long, "widgets.example.com") || !strings.Contains(long, "example.com/v1") {
		t.Errorf("the error does not name the definition and its version: %s", long)
	}
}

// The answer of the cluster is what tells the user why the kind is missing, for example a connection without access.
func TestWaitUntilServedPassesOnTheAnswerOfTheCluster(t *testing.T) {
	cluster := discoveryOf(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("discovery is not allowed for this user"))
	})
	comp := widgetDefinition()

	err := waitUntilServed(context.Background(), cluster, comp.Configuration, 50*time.Millisecond)
	if long := meshkiterrors.GetLDescription(err); !strings.Contains(long, "discovery is not allowed for this user") {
		t.Errorf("the error does not carry the answer of the cluster: %s", long)
	}
}

// The group can be served already, through another definition, before this kind is.
func TestWaitUntilServedLooksForTheKindAndNotOnlyItsGroup(t *testing.T) {
	cluster := (&crdCluster{applied: true}).client(t).KubeClient.Discovery().RESTClient()
	comp := widgetDefinition()
	comp.Configuration["spec"].(map[string]interface{})["names"] = map[string]interface{}{"kind": "Gadget", "plural": "gadgets"}

	if err := waitUntilServed(context.Background(), cluster, comp.Configuration, 50*time.Millisecond); err == nil {
		t.Error("gadgets were taken for served, but the group has only widgets")
	}
}

// discoveryOf returns a client for a stand-in API server that answers discovery requests with handler.
func discoveryOf(t *testing.T, handler http.HandlerFunc) rest.Interface {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	client, err := discovery.NewDiscoveryClientForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatalf("no client for the stand-in cluster: %v", err)
	}
	return client.RESTClient()
}

// A version that is served late leaves less time for the next one, so a definition with many versions does not
// block the deployment for longer than one with a single version.
func TestWaitUntilServedSharesOneTimeLimitBetweenVersions(t *testing.T) {
	const timeout = time.Second
	comp := widgetDefinition()
	comp.Configuration["spec"].(map[string]interface{})["versions"] = []interface{}{
		map[string]interface{}{"name": "v1", "served": true},
		map[string]interface{}{"name": "v2", "served": true},
	}

	start := time.Now()
	cluster := discoveryOf(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/apis/example.com/v1" || time.Since(start) < timeout*7/10 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(metav1.APIResourceList{APIResources: []metav1.APIResource{{Name: "widgets", Kind: "Widget"}}})
	})
	err := waitUntilServed(context.Background(), cluster, comp.Configuration, timeout)
	if took := time.Since(start); took > timeout*3/2 {
		t.Errorf("waited %s, want about %s for both versions together", took, timeout)
	}
	if meshkiterrors.GetCode(err) != ErrWaitForReadyCode || !strings.Contains(meshkiterrors.GetLDescription(err), "example.com/v2") {
		t.Errorf("got %v, want the error %s for example.com/v2", err, ErrWaitForReadyCode)
	}
}

// A request that the API server never answers does not hold up the deployment past the limit.
func TestWaitUntilServedStopsARequestThatHangs(t *testing.T) {
	cluster := discoveryOf(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	comp := widgetDefinition()

	start := time.Now()
	err := waitUntilServed(context.Background(), cluster, comp.Configuration, 100*time.Millisecond)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("waited %s, want about 100ms", took)
	}
	if meshkiterrors.GetCode(err) != ErrWaitForReadyCode {
		t.Errorf("got %v, want the error %s", err, ErrWaitForReadyCode)
	}
}

func TestWaitUntilServedStopsWhenTheDeploymentIsCancelled(t *testing.T) {
	cluster := (&crdCluster{applied: true, missing: 1000}).client(t).KubeClient.Discovery().RESTClient()
	comp := widgetDefinition()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	if err := waitUntilServed(ctx, cluster, comp.Configuration, time.Minute); err != context.DeadlineExceeded {
		t.Errorf("got %v, want %v", err, context.DeadlineExceeded)
	}
}

// A client-side refusal near the limit, such as one of the rate limiter, is not an answer of the cluster, so it is not
// reported as one. Here the cluster serves the group without the kind and answers every request.
func TestWaitUntilServedDoesNotReportTheRateLimiterAsTheAnswerOfTheCluster(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(metav1.APIResourceList{GroupVersion: "example.com/v1", APIResources: []metav1.APIResource{{Name: "gadgets", Kind: "Gadget"}}})
	}))
	t.Cleanup(server.Close)
	// One request per second: the second poll, 200ms later, would wait past the limit, so the rate limiter refuses it.
	client, err := discovery.NewDiscoveryClientForConfig(&rest.Config{Host: server.URL, RateLimiter: flowcontrol.NewTokenBucketRateLimiter(1, 1)})
	if err != nil {
		t.Fatalf("no client for the stand-in cluster: %v", err)
	}
	comp := widgetDefinition()

	err = waitUntilServed(context.Background(), client.RESTClient(), comp.Configuration, 500*time.Millisecond)
	if meshkiterrors.GetCode(err) != ErrWaitForReadyCode {
		t.Fatalf("got %v, want the error %s", err, ErrWaitForReadyCode)
	}
	if long := meshkiterrors.GetLDescription(err); strings.Contains(long, "rate limiter") {
		t.Errorf("the error reports the client-side rate limiter as the answer of the cluster: %s", long)
	}
}

// A connection that fails is not the client's own refusal: the user needs to see it.
func TestWaitUntilServedPassesOnAConnectionThatFails(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	address := server.Listener.Addr().String()
	client, err := discovery.NewDiscoveryClientForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatalf("no client for the stand-in cluster: %v", err)
	}
	server.Close()
	comp := widgetDefinition()

	err = waitUntilServed(context.Background(), client.RESTClient(), comp.Configuration, 50*time.Millisecond)
	if meshkiterrors.GetCode(err) != ErrWaitForReadyCode {
		t.Fatalf("got %v, want the error %s", err, ErrWaitForReadyCode)
	}
	if long := meshkiterrors.GetLDescription(err); !strings.Contains(long, address) {
		t.Errorf("the error does not name the address that could not be reached, %s: %s", address, long)
	}
}

// TestDryRunNamespaceCheckAnswers pins what each answer to the check of a missing namespace leads to, and that only a
// final answer is remembered for the next component.
func TestDryRunNamespaceCheckAnswers(t *testing.T) {
	const (
		workloads  = "/apis/networking.k8s.io/v1/namespaces/team/ingresses"
		namespaces = "/api/v1/namespaces"
		inDefault  = "/apis/networking.k8s.io/v1/namespaces/default/ingresses"
	)
	failure := func(code int32, reason metav1.StatusReason, message string) *metav1.Status {
		return &metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: metav1.StatusFailure, Code: code, Reason: reason, Message: message}
	}
	for _, tc := range []struct {
		name        string
		answer      *metav1.Status // nil accepts the namespace
		unreachable bool
		wantSuccess bool
		wantReason  metav1.StatusReason
		wantErr     string
		wantFirst   []string
		wantSecond  []string
	}{
		{name: "accepted", wantSuccess: true,
			wantFirst: []string{workloads, namespaces, inDefault}, wantSecond: []string{workloads, inDefault}},
		{name: "forbidden", answer: failure(403, metav1.StatusReasonForbidden, "no"), wantReason: metav1.StatusReasonNotFound,
			wantFirst: []string{workloads, namespaces}, wantSecond: []string{workloads}},
		{name: "invalid name", answer: failure(422, metav1.StatusReasonInvalid, "no"), wantReason: metav1.StatusReasonInvalid,
			wantFirst: []string{workloads, namespaces}, wantSecond: []string{workloads}},
		{name: "server error", answer: failure(500, metav1.StatusReasonInternalError, "etcd is down"), wantErr: "etcd is down",
			wantFirst: []string{workloads, namespaces}, wantSecond: []string{workloads, namespaces}},
		{name: "no reason given", answer: failure(200, "", ""), wantErr: "gave no reason",
			wantFirst: []string{workloads, namespaces}, wantSecond: []string{workloads, namespaces}},
		{name: "connection lost", unreachable: true, wantErr: "connection reset",
			wantFirst: []string{workloads, namespaces}, wantSecond: []string{workloads, namespaces}},
		{name: "created in the meantime", answer: failure(409, metav1.StatusReasonAlreadyExists, "exists"), wantSuccess: true,
			wantFirst: []string{workloads, namespaces, workloads}, wantSecond: []string{workloads}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []string
			exists := false
			client := newFakeRESTClient(func(req *http.Request) (*http.Response, error) {
				requests = append(requests, req.URL.Path)
				switch {
				case req.URL.Path == namespaces && tc.unreachable:
					return nil, fmt.Errorf("connection reset")
				case req.URL.Path == namespaces && tc.answer != nil:
					exists = tc.answer.Reason == metav1.StatusReasonAlreadyExists
					return jsonResponse(int(tc.answer.Code), tc.answer)
				case req.URL.Path == workloads && !exists:
					missing := failure(404, metav1.StatusReasonNotFound, `namespaces "team" not found`)
					missing.Details = &metav1.StatusDetails{Name: "team", Kind: "namespaces"}
					return jsonResponse(http.StatusNotFound, missing)
				}
				body, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				return jsonResponse(http.StatusCreated, json.RawMessage(body))
			})
			opts := DryRunOptions{RESTMapper: newTestRESTMapper(), MissingNamespaces: map[string]NamespaceAnswer{}}
			for i, want := range [][]string{tc.wantFirst, tc.wantSecond} {
				requests = nil
				st, success, err := dryRun(client, map[string]interface{}{
					"apiVersion": "networking.k8s.io/v1",
					"kind":       "Ingress",
					"metadata":   map[string]interface{}{"name": "web", "namespace": "team"},
				}, "team", false, opts)
				if success != tc.wantSuccess {
					t.Errorf("component %d: success = %v, want %v", i+1, success, tc.wantSuccess)
				}
				if tc.wantReason != "" && st["reason"] != string(tc.wantReason) {
					t.Errorf("component %d: status = %v, want reason %s", i+1, st, tc.wantReason)
				}
				if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
					t.Errorf("component %d: err = %v, want %q", i+1, err, tc.wantErr)
				}
				if !slices.Equal(requests, want) {
					t.Errorf("component %d: requests = %v, want %v", i+1, requests, want)
				}
			}
		})
	}
}
