package kubernetes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	mkkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	k8sclient "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type threadSafeMockProviderForDiscoverTest struct {
	models.Provider
	mu           sync.Mutex
	savedContext models.K8sContext
}

func (m *threadSafeMockProviderForDiscoverTest) SaveK8sContext(_ string, k8sContext models.K8sContext, _ map[string]any) (connections.Connection, error) {
	m.mu.Lock()
	m.savedContext = k8sContext
	m.mu.Unlock()
	return connections.Connection{ID: core.Uuid(uuid.Must(uuid.NewV4()))}, nil
}

func TestConcurrency_DiscoverActionSameURLCredentialRefreshDiscardsStaleDiscovery(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	oldClusterID := core.Uuid(uuid.Must(uuid.NewV4()))
	newClusterID := core.Uuid(uuid.Must(uuid.NewV4()))

	inDiscovery := make(chan struct{})
	releaseDiscovery := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			close(inDiscovery)
			<-releaseDiscovery
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": oldClusterID.String()},
			})
		case "/version":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"major":      "1",
				"minor":      "30",
				"gitVersion": "v1.30.0",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	clientset, err := k8sclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}

	ot := models.NewOperatorTracker(false)
	initialCtx := buildCtx("conn-1", server.URL, "token-old", oldClusterID)
	initialCtx.KubernetesServerID = nil
	m := &MachineCtx{
		K8sContext:      initialCtx,
		clientset:       &mkkube.Client{KubeClient: clientset},
		OperatorTracker: ot,
		log:             log,
	}

	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, &threadSafeMockProviderForDiscoverTest{})
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

	var wg sync.WaitGroup
	var nextEvt machines.EventType
	var execErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		nextEvt, _, execErr = (&DiscoverAction{}).Execute(ctx, m, nil)
	}()

	<-inDiscovery
	// Concurrent refresh at the SAME URL with rotated credentials and new server ID.
	refreshedCtx := buildCtx("conn-1", server.URL, "token-new", newClusterID)
	changed, refreshErr := m.RefreshK8sContext(refreshedCtx, events.NewEvent(), log)
	if refreshErr != nil || !changed {
		close(releaseDiscovery)
		t.Fatalf("RefreshK8sContext failed: changed=%v err=%v", changed, refreshErr)
	}
	seedClaim(log, ot, refreshedCtx)
	close(releaseDiscovery)
	wg.Wait()

	if execErr != nil {
		t.Fatalf("DiscoverAction.Execute returned error: %v", execErr)
	}
	if nextEvt != machines.NoOp {
		t.Fatalf("expected stale DiscoverAction to return NoOp, got %v", nextEvt)
	}
	snap := m.K8sContextSnapshot()
	if snap.KubernetesServerID == nil || *snap.KubernetesServerID != newClusterID {
		t.Fatalf("expected KubernetesServerID to remain %s, got %v", newClusterID, snap.KubernetesServerID)
	}
	if consumers := ot.OperatorConsumers(models.K8sContext{ID: "probe-new", KubernetesServerID: &newClusterID}); len(consumers) != 1 || consumers[0] != "conn-1" {
		t.Fatalf("expected operator consumer [conn-1] under newClusterID, got %v", consumers)
	}
	if consumers := ot.OperatorConsumers(models.K8sContext{ID: "probe-old", KubernetesServerID: &oldClusterID}); len(consumers) != 0 {
		t.Fatalf("expected no operator consumer under stale oldClusterID, got %v", consumers)
	}
}

func TestConcurrency_DiscoverActionAndRefreshRaceFree(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	clusterID := core.Uuid(uuid.Must(uuid.NewV4()))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": clusterID.String()},
			})
		case "/version":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"major":      "1",
				"minor":      "30",
				"gitVersion": "v1.30.0",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	clientset, err := k8sclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}

	ot := models.NewOperatorTracker(false)
	ctx1 := buildCtx("conn-1", server.URL, "token-1", clusterID)
	ctx1.KubernetesServerID = nil
	ctx2 := buildCtx("conn-1", server.URL, "token-2", clusterID)
	m := &MachineCtx{
		K8sContext:      ctx1,
		clientset:       &mkkube.Client{KubeClient: clientset},
		OperatorTracker: ot,
		log:             log,
	}

	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, &threadSafeMockProviderForDiscoverTest{})
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _, _ = (&DiscoverAction{}).Execute(ctx, m, nil)
		}()
		go func(n int) {
			defer wg.Done()
			target := ctx1
			if n%2 == 0 {
				target = ctx2
			}
			_, _ = m.RefreshK8sContext(target, events.NewEvent(), log)
		}(i)
	}
	wg.Wait()
}
