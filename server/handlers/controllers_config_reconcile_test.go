package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

const (
	handlerMeshSyncCRPath = "/apis/meshery.io/v1alpha1/namespaces/meshery/meshsyncs/meshery-meshsync"
	handlerBrokerCRPath   = "/apis/meshery.io/v1alpha1/namespaces/meshery/brokers/meshery-broker"
	handlerDeploymentPath = "/apis/apps/v1/namespaces/meshery/deployments/meshery-meshsync"
)

type handlerFaultCluster struct {
	mu      sync.Mutex
	calls   map[string]int
	objects map[string]map[string]interface{}
	fault   func(method, path string, call int) (int, string, string)
	url     string
}

func newHandlerFaultCluster(t *testing.T, fault func(method, path string, call int) (int, string, string)) *handlerFaultCluster {
	t.Helper()
	cluster := &handlerFaultCluster{
		calls: map[string]int{},
		objects: map[string]map[string]interface{}{
			handlerMeshSyncCRPath: {
				"apiVersion": "meshery.io/v1alpha1",
				"kind":       "MeshSync",
				"metadata":   map[string]interface{}{"name": "meshery-meshsync", "namespace": "meshery"},
				"spec":       map[string]interface{}{},
			},
			handlerBrokerCRPath: {
				"apiVersion": "meshery.io/v1alpha1",
				"kind":       "Broker",
				"metadata":   map[string]interface{}{"name": "meshery-broker", "namespace": "meshery"},
				"spec":       map[string]interface{}{},
			},
			handlerDeploymentPath: {
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata":   map[string]interface{}{"name": "meshery-meshsync", "namespace": "meshery"},
				"spec": map[string]interface{}{
					"template": map[string]interface{}{
						"spec": map[string]interface{}{
							"containers": []interface{}{
								map[string]interface{}{"name": "meshsync"},
							},
						},
					},
				},
			},
		},
		fault: fault,
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cluster.mu.Lock()
		defer cluster.mu.Unlock()
		key := r.Method + " " + r.URL.Path
		cluster.calls[key]++
		if cluster.fault != nil {
			if status, reason, msg := cluster.fault(r.Method, r.URL.Path, cluster.calls[key]); status != 0 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"kind":       "Status",
					"apiVersion": "v1",
					"status":     "Failure",
					"reason":     reason,
					"code":       status,
					"message":    msg,
				})
				return
			}
		}
		obj, ok := cluster.objects[r.URL.Path]
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(obj)
	}))
	t.Cleanup(server.Close)
	cluster.url = server.URL
	return cluster
}

func (c *handlerFaultCluster) callCount(method, path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[method+" "+path]
}

type handlerEventsFakeProvider struct {
	*controllersConfigFakeProvider
	mu     sync.Mutex
	events []events.Event
}

func (p *handlerEventsFakeProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, event)
	copied := event
	return models.PersistedEvent{Event: &copied}, nil
}

func (p *handlerEventsFakeProvider) snapshotEvents() []events.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]events.Event, len(p.events))
	copy(out, p.events)
	return out
}

func registerTrackedOperatorConnection(
	t *testing.T,
	h *Handler,
	p *handlerEventsFakeProvider,
	clusterURL string,
) (core.Uuid, *kubernetes.MachineCtx) {
	t.Helper()
	connID := seedKubernetesConnection(p.controllersConfigFakeProvider, nil)

	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{},
	}
	h.ConnectionToStateMachineInstanceTracker = tracker

	inst, err := kubernetes.New(connID.String(), core.Uuid(uuid.Nil), h.log)
	if err != nil {
		t.Fatalf("new k8s machine: %v", err)
	}
	ctrlHelper := models.NewMesheryControllersHelper(h.log, models.NewOperatorDeploymentConfig(nil), h.dbHandler, models.NewBroadcaster("test"), p, h.SystemID)
	machineCtx := &kubernetes.MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "ctx-" + connID.String(),
			Name:         "test-ctx",
			ConnectionID: connID.String(),
			Server:       clusterURL,
			Cluster: map[string]interface{}{
				"name": "test-cluster",
				"cluster": map[string]interface{}{
					"server": clusterURL,
				},
			},
			Auth: map[string]interface{}{
				"name": "test-user",
				"user": map[string]interface{}{
					"token": "test-token",
				},
			},
		},
		MesheryCtrlsHelper: ctrlHelper,
	}
	// Inject logger into MachineCtx via AssignInitialCtx or helper? AssignInitialCtx connects,
	// whereas MachineCtx exposes K8sContextSnapshot and LifecycleContext cleanly with nil log.
	inst.Context = machineCtx
	tracker.Add(connID, inst)
	return connID, machineCtx
}

func TestPutConnectionControllersConfig_PartialFailureConvergesInBackground(t *testing.T) {
	origPolicy := controllersConfigReconcilePolicy
	controllersConfigReconcilePolicy = kubernetes.ControllersConfigReconcilePolicy{
		InitialTimeout:           5 * time.Second,
		InitialOptions:           models.ApplyControllersConfigOptions{MaxAttempts: 1},
		BackgroundMaxAttempts:    3,
		BackgroundAttemptTimeout: 5 * time.Second,
		BackgroundInitialDelay:   15 * time.Millisecond,
		BackgroundMaxDelay:       30 * time.Millisecond,
	}
	t.Cleanup(func() { controllersConfigReconcilePolicy = origPolicy })

	cluster := newHandlerFaultCluster(t, func(method, path string, call int) (int, string, string) {
		if method == http.MethodPatch && path == handlerBrokerCRPath && call == 1 {
			return http.StatusServiceUnavailable, "ServiceUnavailable", "broker webhook transiently unavailable"
		}
		return 0, "", ""
	})

	h, baseProvider := newControllersConfigTestHandler(t)
	provider := &handlerEventsFakeProvider{controllersConfigFakeProvider: baseProvider}
	connID, _ := registerTrackedOperatorConnection(t, h, provider, cluster.url)

	rec := putConnectionConfig(h, provider, connID.String(), `{"meshsync":{"debugLogging":true},"broker":{"replicas":2}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT failed with %d: %s", rec.Code, rec.Body.String())
	}

	deadline := time.Now().Add(2 * time.Second)
	var recorded []events.Event
	for time.Now().Before(deadline) {
		recorded = provider.snapshotEvents()
		if len(recorded) >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(recorded) != 2 {
		t.Fatalf("expected 2 events (initial partial error + background converged info), got %d: %+v", len(recorded), recorded)
	}
	if recorded[0].Severity != events.Error || !strings.Contains(recorded[0].Description, "partially applied") {
		t.Fatalf("unexpected initial event: %+v", recorded[0])
	}
	if recorded[1].Severity != events.Informational || !strings.Contains(recorded[1].Description, "converged") {
		t.Fatalf("unexpected convergence event: %+v", recorded[1])
	}
	// Sibling targets that succeeded on the initial pass must not be re-patched.
	if got := cluster.callCount(http.MethodPatch, handlerMeshSyncCRPath); got != 1 {
		t.Fatalf("MeshSync CR patch calls = %d, want 1", got)
	}
	if got := cluster.callCount(http.MethodPatch, handlerDeploymentPath); got != 1 {
		t.Fatalf("MeshSync Deployment patch calls = %d, want 1", got)
	}
	if got := cluster.callCount(http.MethodPatch, handlerBrokerCRPath); got != 2 {
		t.Fatalf("Broker CR patch calls = %d, want 2", got)
	}
}

func TestPutConnectionControllersConfig_NonRetryableStopsWithoutBackgroundRetries(t *testing.T) {
	origPolicy := controllersConfigReconcilePolicy
	controllersConfigReconcilePolicy = kubernetes.ControllersConfigReconcilePolicy{
		InitialTimeout:           5 * time.Second,
		InitialOptions:           models.ApplyControllersConfigOptions{MaxAttempts: 2},
		BackgroundMaxAttempts:    3,
		BackgroundAttemptTimeout: 5 * time.Second,
		BackgroundInitialDelay:   15 * time.Millisecond,
	}
	t.Cleanup(func() { controllersConfigReconcilePolicy = origPolicy })

	cluster := newHandlerFaultCluster(t, func(method, path string, _ int) (int, string, string) {
		if method == http.MethodPatch && path == handlerBrokerCRPath {
			return http.StatusForbidden, "Forbidden", "RBAC forbids updating brokers"
		}
		return 0, "", ""
	})

	h, baseProvider := newControllersConfigTestHandler(t)
	provider := &handlerEventsFakeProvider{controllersConfigFakeProvider: baseProvider}
	connID, _ := registerTrackedOperatorConnection(t, h, provider, cluster.url)

	rec := putConnectionConfig(h, provider, connID.String(), `{"broker":{"replicas":2}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT failed with %d: %s", rec.Code, rec.Body.String())
	}

	time.Sleep(80 * time.Millisecond)
	recorded := provider.snapshotEvents()
	if len(recorded) != 1 {
		t.Fatalf("expected exactly 1 event for non-retryable failure, got %d: %+v", len(recorded), recorded)
	}
	if recorded[0].Severity != events.Error || !strings.Contains(recorded[0].Description, "non-retryable") {
		t.Fatalf("expected non-retryable guidance in error event, got %+v", recorded[0])
	}
	if got := cluster.callCount(http.MethodPatch, handlerBrokerCRPath); got != 1 {
		t.Fatalf("non-retryable failure must not retry Broker CR, patch calls=%d", got)
	}
}
