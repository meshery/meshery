package resolver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

func fakeK8sContext(id, name, serverURL string) models.K8sContext {
	return models.K8sContext{
		ID:     id,
		Name:   name,
		Server: serverURL,
		Cluster: sql.Map{
			"name": name + "-cluster",
			"cluster": map[string]interface{}{
				"server": serverURL,
			},
		},
		Auth: sql.Map{
			"name": name + "-user",
			"user": map[string]interface{}{
				"token": "fake-token",
			},
		},
	}
}

func fakeConfigMapServer(t *testing.T, cmName, value string, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"` + cmName + `","namespace":"default"},"data":{"cluster":"` + value + `"}}`))
	}))
}

func TestGetKubectlDescribe_SelectsRequestedContextID(t *testing.T) {
	var hitsA, hitsB atomic.Int32
	srvA := fakeConfigMapServer(t, "demo", "cluster-a", &hitsA)
	defer srvA.Close()
	srvB := fakeConfigMapServer(t, "demo", "cluster-b", &hitsB)
	defer srvB.Close()

	ctxA := fakeK8sContext("ctx-a", "cluster-a", srvA.URL)
	ctxB := fakeK8sContext("ctx-b", "cluster-b", srvB.URL)

	ctx := context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{&ctxA, &ctxB})
	targetID := "ctx-b"

	r := &Resolver{}
	res, err := r.getKubectlDescribe(ctx, "demo", "configmap", "default", &targetID)
	if err != nil {
		t.Fatalf("getKubectlDescribe returned unexpected error: %v", err)
	}
	if hitsA.Load() != 0 {
		t.Fatalf("expected 0 requests to cluster A, got %d", hitsA.Load())
	}
	if hitsB.Load() == 0 {
		t.Fatalf("expected requests to selected cluster B, got 0")
	}
	if res == nil || res.Describe == nil || !strings.Contains(*res.Describe, "cluster-b") {
		t.Fatalf("expected describe output from cluster-b, got %+v", res)
	}
}

func TestGetKubectlDescribe_UnknownContextIDReturnsError(t *testing.T) {
	var hitsA atomic.Int32
	srvA := fakeConfigMapServer(t, "demo", "cluster-a", &hitsA)
	defer srvA.Close()

	ctxA := fakeK8sContext("ctx-a", "cluster-a", srvA.URL)
	ctx := context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{&ctxA})
	missingID := "ctx-does-not-exist"

	r := &Resolver{}
	_, err := r.getKubectlDescribe(ctx, "demo", "configmap", "default", &missingID)
	if err == nil {
		t.Fatalf("expected an error for unknown context ID %q, got nil", missingID)
	}
	if !strings.Contains(err.Error(), missingID) {
		t.Fatalf("expected error to name the unknown context ID %q, got %v", missingID, err)
	}
	if errors.Is(err, ErrEmptyCurrentK8sContext) {
		t.Fatalf("expected a distinct not-found error, got ErrEmptyCurrentK8sContext")
	}
	if hitsA.Load() != 0 {
		t.Fatalf("expected 0 requests when context ID is unknown, got %d", hitsA.Load())
	}
}

func TestGetKubectlDescribe_FallsBackToSelectedKubeClustersKey(t *testing.T) {
	var hitsA, hitsB atomic.Int32
	srvA := fakeConfigMapServer(t, "demo", "cluster-a", &hitsA)
	defer srvA.Close()
	srvB := fakeConfigMapServer(t, "demo", "cluster-b", &hitsB)
	defer srvB.Close()

	ctxA := fakeK8sContext("ctx-a", "cluster-a", srvA.URL)
	ctxB := fakeK8sContext("ctx-b", "cluster-b", srvB.URL)

	ctx := context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{&ctxA, &ctxB})
	ctx = context.WithValue(ctx, models.KubeClustersKey, []models.K8sContext{ctxB})

	r := &Resolver{}
	res, err := r.getKubectlDescribe(ctx, "demo", "configmap", "default", nil)
	if err != nil {
		t.Fatalf("getKubectlDescribe returned unexpected error: %v", err)
	}
	if hitsA.Load() != 0 || hitsB.Load() == 0 {
		t.Fatalf("expected KubeClustersKey (cluster B) to be queried, got hitsA=%d hitsB=%d", hitsA.Load(), hitsB.Load())
	}
	if res == nil || res.Describe == nil || !strings.Contains(*res.Describe, "cluster-b") {
		t.Fatalf("expected describe output from cluster-b, got %+v", res)
	}
}

func TestGetKubectlDescribe_FallsBackToAllKubeClusterKey(t *testing.T) {
	var hitsA atomic.Int32
	srvA := fakeConfigMapServer(t, "demo", "cluster-a", &hitsA)
	defer srvA.Close()

	ctxA := fakeK8sContext("ctx-a", "cluster-a", srvA.URL)
	ctx := context.WithValue(context.Background(), models.KubeClustersKey, []models.K8sContext{})
	ctx = context.WithValue(ctx, models.AllKubeClusterKey, []*models.K8sContext{&ctxA})

	r := &Resolver{}
	res, err := r.getKubectlDescribe(ctx, "demo", "configmap", "default", nil)
	if err != nil {
		t.Fatalf("getKubectlDescribe returned unexpected error: %v", err)
	}
	if hitsA.Load() == 0 {
		t.Fatalf("expected fallback to AllKubeClusterKey cluster A, got 0 hits")
	}
	if res == nil || res.Describe == nil || !strings.Contains(*res.Describe, "cluster-a") {
		t.Fatalf("expected describe output from cluster-a, got %+v", res)
	}
}

func TestGetKubectlDescribe_NoContextsReturnsError(t *testing.T) {
	r := &Resolver{}
	_, err := r.getKubectlDescribe(context.Background(), "demo", "configmap", "default", nil)
	if !errors.Is(err, ErrEmptyCurrentK8sContext) {
		t.Fatalf("expected ErrEmptyCurrentK8sContext, got %v", err)
	}
}

func TestGetKubectlDescribe_MultipleContextsWithoutIDReturnsError(t *testing.T) {
	var hitsA, hitsB atomic.Int32
	srvA := fakeConfigMapServer(t, "demo", "cluster-a", &hitsA)
	defer srvA.Close()
	srvB := fakeConfigMapServer(t, "demo", "cluster-b", &hitsB)
	defer srvB.Close()

	ctxA := fakeK8sContext("ctx-a", "cluster-a", srvA.URL)
	ctxB := fakeK8sContext("ctx-b", "cluster-b", srvB.URL)

	tests := []struct {
		name string
		ctx  context.Context
	}{
		{
			name: "multiple contexts in AllKubeClusterKey",
			ctx:  context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{&ctxA, &ctxB}),
		},
		{
			name: "multiple contexts in KubeClustersKey",
			ctx: context.WithValue(
				context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{&ctxA, &ctxB}),
				models.KubeClustersKey, []models.K8sContext{ctxA, ctxB},
			),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hitsA.Store(0)
			hitsB.Store(0)

			r := &Resolver{}
			_, err := r.getKubectlDescribe(tt.ctx, "demo", "configmap", "default", nil)
			if err == nil {
				t.Fatalf("expected an error when multiple contexts are available and no k8scontextID is given, got nil")
			}
			if !errors.Is(err, errMultipleK8sContexts) || !strings.Contains(err.Error(), "k8scontextID") {
				t.Fatalf("expected error asking for k8scontextID because multiple contexts are available, got %v", err)
			}
			if hitsA.Load() != 0 || hitsB.Load() != 0 {
				t.Fatalf("expected no cluster to be queried, got hitsA=%d hitsB=%d", hitsA.Load(), hitsB.Load())
			}
		})
	}
}

func TestGetKubectlDescribe_UnsupportedKindDoesNotDescribeAService(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"apiVersion":"v1","kind":"Service","metadata":{"name":"reviews","namespace":"default"}}`))
	}))
	defer srv.Close()

	kctx := fakeK8sContext("ctx-a", "cluster-a", srv.URL)
	ctx := context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{&kctx})

	r := &Resolver{}
	res, err := r.getKubectlDescribe(ctx, "reviews", "VirtualService", "default", nil)
	if err == nil {
		t.Fatalf("expected an error for an unsupported kind, got %+v", res)
	}
	if code := meshkiterrors.GetCode(err); code != ErrUnsupportedDescribeKindCode {
		t.Fatalf("expected error code %s, got %s (%v)", ErrUnsupportedDescribeKindCode, code, err)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("expected no request to the cluster, got %d", got)
	}
}

func TestGetKubectlDescribe_KindIsCaseInsensitive(t *testing.T) {
	var hits atomic.Int32
	srv := fakeConfigMapServer(t, "demo", "cluster-a", &hits)
	defer srv.Close()

	kctx := fakeK8sContext("ctx-a", "cluster-a", srv.URL)
	ctx := context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{&kctx})

	r := &Resolver{}
	if _, err := r.getKubectlDescribe(ctx, "demo", "ConfigMap", "default", nil); err != nil {
		t.Fatalf("getKubectlDescribe returned unexpected error: %v", err)
	}
	if hits.Load() == 0 {
		t.Fatal("expected the ConfigMap to be described")
	}
}
