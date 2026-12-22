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
	if !errors.Is(err, ErrEmptyCurrentK8sContext) {
		t.Fatalf("expected ErrEmptyCurrentK8sContext, got %v", err)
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
