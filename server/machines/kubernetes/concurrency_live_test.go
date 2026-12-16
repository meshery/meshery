package kubernetes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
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

// TestConcurrency_RefreshK8sContextDoubleUnlockGuard verifies that when
// RefreshK8sContext snapshots a context with matching credentials and nil
// KubernetesServerID, and a concurrent update changes m.K8sContext before the
// fast path acquires setupLock, RefreshK8sContext unlocks setupLock exactly
// once, falls through to a full refresh (returning (true, nil) and updating
// m.K8sContext to newCtx) when credentials changed, or returns (false, nil)
// when only KubernetesServerID was populated, leaving the lock intact.
func TestConcurrency_RefreshK8sContextDoubleUnlockGuard(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	prevProcs := runtime.GOMAXPROCS(4)
	defer runtime.GOMAXPROCS(prevProcs)

	clusterID := core.Uuid(uuid.Must(uuid.NewV4()))
	otherClusterID := core.Uuid(uuid.Must(uuid.NewV4()))
	const clusterURL = "https://cluster.example.invalid:6443"
	const otherURL = "https://other.example.invalid:6443"

	ctxInitial := buildCtx("conn-1", clusterURL, "token-1", clusterID)
	ctxInitial.KubernetesServerID = nil

	ctxWithID := buildCtx("conn-1", clusterURL, "token-1", clusterID)

	ctxRotatedNilID := buildCtx("conn-1", clusterURL, "token-2", clusterID)
	ctxRotatedNilID.KubernetesServerID = nil

	ctxOtherCluster := buildCtx("conn-1", otherURL, "token-other", otherClusterID)

	cases := []struct {
		name             string
		concurrentCtx    models.K8sContext
		expectFallThrough bool
		wantServer       string
		wantToken        string
		wantNilServerID  bool
		wantServerID     core.Uuid
		requiredRaceHits int
	}{
		{
			name:              "concurrent credential rotation with nil server ID avoids double unlock",
			concurrentCtx:     ctxRotatedNilID,
			expectFallThrough: true,
			wantServer:        clusterURL,
			wantToken:         "token-2",
			wantNilServerID:   true,
			requiredRaceHits:  5,
		},
		{
			name:              "concurrent cluster switch with non-nil server ID avoids double unlock",
			concurrentCtx:     ctxOtherCluster,
			expectFallThrough: true,
			wantServer:        otherURL,
			wantToken:         "token-other",
			wantNilServerID:   false,
			wantServerID:      otherClusterID,
			requiredRaceHits:  5,
		},
		{
			name:              "concurrent server ID enrichment on same credentials unlocks cleanly",
			concurrentCtx:     ctxWithID,
			expectFallThrough: false,
			wantServer:        clusterURL,
			wantToken:         "token-1",
			wantNilServerID:   false,
			wantServerID:      clusterID,
			requiredRaceHits:  5,
		},
	}

	assertSnap := func(t *testing.T, attempt int, snap models.K8sContext, wantServer, wantToken string, wantNilID bool, wantID core.Uuid) {
		t.Helper()
		if snap.Server != wantServer {
			t.Fatalf("attempt %d: snapshot Server = %q, want %q", attempt, snap.Server, wantServer)
		}
		if userMap, _ := snap.Auth["user"].(map[string]interface{}); userMap["token"] != wantToken {
			t.Fatalf("attempt %d: snapshot token = %v, want %q", attempt, userMap["token"], wantToken)
		}
		if wantNilID {
			if snap.KubernetesServerID != nil {
				t.Fatalf("attempt %d: snapshot KubernetesServerID = %v, want nil", attempt, snap.KubernetesServerID)
			}
		} else if snap.KubernetesServerID == nil || *snap.KubernetesServerID != wantID {
			t.Fatalf("attempt %d: snapshot KubernetesServerID = %v, want %s", attempt, snap.KubernetesServerID, wantID)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ot := models.NewOperatorTracker(false)
			m := &MachineCtx{
				K8sContext:      ctxInitial,
				OperatorTracker: ot,
				log:             log,
			}

			raceHits := 0
			const maxAttempts = 5000
			for attempt := 0; attempt < maxAttempts && raceHits < tc.requiredRaceHits; attempt++ {
				m.setupLock.Lock()
				m.K8sContext = ctxInitial
				m.clientset = nil
				m.setupLock.Unlock()

				parked := make(chan struct{})
				start := make(chan struct{})
				done := make(chan struct{})
				spinTarget := attempt % 256
				go func() {
					defer close(done)
					close(parked)
					<-start
					for s := 0; s < spinTarget; s++ {
					}
					m.setupLock.Lock()
					m.K8sContext = tc.concurrentCtx
					m.setupLock.Unlock()
				}()

				<-parked
				close(start)
				changed, refreshErr := m.RefreshK8sContext(ctxWithID, events.NewEvent(), log)
				<-done

				if refreshErr != nil {
					t.Fatalf("attempt %d: unexpected error from RefreshK8sContext: %v", attempt, refreshErr)
				}
				if tc.expectFallThrough {
					if !changed {
						t.Fatalf("attempt %d: expected changed == true on fall-through refresh, got false", attempt)
					}
					snap := m.K8sContextSnapshot()
					m.setupLock.Lock()
					cs := m.clientset
					m.setupLock.Unlock()
					if snap.Server == clusterURL && cs != nil {
						raceHits++
						assertSnap(t, attempt, snap, clusterURL, "token-1", false, clusterID)
					} else {
						assertSnap(t, attempt, snap, tc.wantServer, tc.wantToken, tc.wantNilServerID, tc.wantServerID)
					}
					continue
				}
				if !changed {
					raceHits++
					assertSnap(t, attempt, m.K8sContextSnapshot(), tc.wantServer, tc.wantToken, tc.wantNilServerID, tc.wantServerID)
				}
			}

			if raceHits < tc.requiredRaceHits {
				t.Fatalf("observed %d stale-snapshot fast-path races in %d attempts, want at least %d", raceHits, maxAttempts, tc.requiredRaceHits)
			}
			// Verify setupLock remains usable after the race.
			if snap := m.K8sContextSnapshot(); snap.ConnectionID != "conn-1" {
				t.Fatalf("unexpected ConnectionID after race: %q", snap.ConnectionID)
			}
		})
	}
}
