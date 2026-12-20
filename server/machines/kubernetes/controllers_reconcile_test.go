package kubernetes

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
	"k8s.io/client-go/dynamic"
	k8s "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const (
	reconcileMeshSyncCRPath = "/apis/meshery.io/v1alpha1/namespaces/meshery/meshsyncs/meshery-meshsync"
	reconcileBrokerCRPath   = "/apis/meshery.io/v1alpha1/namespaces/meshery/brokers/meshery-broker"
	reconcileDeploymentPath = "/apis/apps/v1/namespaces/meshery/deployments/meshery-meshsync"
)

type reconcileFakeCluster struct {
	mu      sync.Mutex
	calls   map[string]int
	objects map[string]map[string]interface{}
	fault   func(method, path string, call int) (int, string, string)
	client  *mesherykube.Client
}

func newReconcileFakeCluster(t *testing.T, fault func(method, path string, call int) (int, string, string)) *reconcileFakeCluster {
	t.Helper()
	cluster := &reconcileFakeCluster{
		calls: map[string]int{},
		objects: map[string]map[string]interface{}{
			reconcileMeshSyncCRPath: {
				"apiVersion": "meshery.io/v1alpha1",
				"kind":       "MeshSync",
				"metadata":   map[string]interface{}{"name": "meshery-meshsync", "namespace": "meshery"},
				"spec":       map[string]interface{}{},
			},
			reconcileBrokerCRPath: {
				"apiVersion": "meshery.io/v1alpha1",
				"kind":       "Broker",
				"metadata":   map[string]interface{}{"name": "meshery-broker", "namespace": "meshery"},
				"spec":       map[string]interface{}{},
			},
			reconcileDeploymentPath: {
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

	server := httptest.NewServer(http.HandlerFunc(cluster.serve))
	t.Cleanup(server.Close)

	cfg := &rest.Config{Host: server.URL}
	typed, err := k8s.NewForConfig(cfg)
	if err != nil {
		t.Fatalf("typed client: %v", err)
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		t.Fatalf("dynamic client: %v", err)
	}
	cluster.client = &mesherykube.Client{RestConfig: *cfg, KubeClient: typed, DynamicKubeClient: dyn}
	return cluster
}

func (c *reconcileFakeCluster) serve(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()

	key := r.Method + " " + r.URL.Path
	c.calls[key]++
	if c.fault != nil {
		if status, reason, msg := c.fault(r.Method, r.URL.Path, c.calls[key]); status != 0 {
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

	obj, ok := c.objects[r.URL.Path]
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"kind":       "Status",
			"apiVersion": "v1",
			"status":     "Failure",
			"reason":     "NotFound",
			"code":       http.StatusNotFound,
			"message":    r.URL.Path + " not found",
		})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(obj)
}

func (c *reconcileFakeCluster) callCount(method, path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[method+" "+path]
}

func newTestMachineCtx(t *testing.T) *MachineCtx {
	t.Helper()
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	return &MachineCtx{log: log}
}

func TestApplyAndConvergeControllersConfig_BackgroundConvergence(t *testing.T) {
	cluster := newReconcileFakeCluster(t, func(method, path string, call int) (int, string, string) {
		// Fail Broker CR PATCH on initial attempt and first background round, succeed on second background round.
		if method == http.MethodPatch && path == reconcileBrokerCRPath && call <= 2 {
			return http.StatusServiceUnavailable, "ServiceUnavailable", "broker temporarily unavailable"
		}
		return 0, "", ""
	})
	m := newTestMachineCtx(t)
	connID := uuid.Must(uuid.NewV4())

	var mu sync.Mutex
	var eventsEmitted []struct {
		severity events.EventSeverity
		desc     string
	}
	convergedCh := make(chan *models.ControllersConfigApplyResult, 1)
	var exhaustedCalls atomic.Int32

	onInitial, onConverged, onExhausted := BuildControllersConfigEventCallbacks(
		m.log,
		connID,
		true,
		func(severity events.EventSeverity, description string, _ map[string]interface{}) {
			mu.Lock()
			eventsEmitted = append(eventsEmitted, struct {
				severity events.EventSeverity
				desc     string
			}{severity, description})
			mu.Unlock()
		},
	)

	policy := ControllersConfigReconcilePolicy{
		InitialTimeout: 5 * time.Second,
		InitialOptions: models.ApplyControllersConfigOptions{
			MaxAttempts: 1,
		},
		BackgroundMaxAttempts:    3,
		BackgroundAttemptTimeout: 5 * time.Second,
		BackgroundInitialDelay:   10 * time.Millisecond,
		BackgroundMaxDelay:       20 * time.Millisecond,
		BackgroundPassOptions: models.ApplyControllersConfigOptions{
			MaxAttempts: 1,
		},
	}

	var initScheduled bool
	result, err := m.ApplyAndConvergeControllersConfig(ControllersConfigReconcileRequest{
		KubeClient: cluster.client,
		MergedConfig: &controllersconfig.MesheryControllersConfig{
			Broker: &controllersconfig.MesheryBrokerConfig{},
		},
		Policy: &policy,
		OnInitial: func(res *models.ControllersConfigApplyResult, initErr error, scheduled bool) {
			initScheduled = scheduled
			onInitial(res, initErr, scheduled)
		},
		OnConverged: func(res *models.ControllersConfigApplyResult) {
			onConverged(res)
			convergedCh <- res
		},
		OnExhausted: func(res *models.ControllersConfigApplyResult, exhaustErr error) {
			exhaustedCalls.Add(1)
			onExhausted(res, exhaustErr)
		},
	})
	if err == nil || result == nil {
		t.Fatalf("expected initial partial failure result and error, got res=%+v err=%v", result, err)
	}
	if !initScheduled || !result.Retryable {
		t.Fatalf("expected background reconciliation to be scheduled, scheduled=%v result=%+v", initScheduled, result)
	}
	if !result.MeshSyncCRPatched || result.BrokerCRPatched || !result.DeploymentOverlayApplied {
		t.Fatalf("unexpected initial target reachability: %+v", result)
	}

	select {
	case converged := <-convergedCh:
		if !converged.MeshSyncCRPatched || !converged.BrokerCRPatched || !converged.DeploymentOverlayApplied {
			t.Fatalf("expected all targets converged, got %+v", converged)
		}
		if converged.Attempts != 3 || len(converged.Passes) != 3 {
			t.Fatalf("expected 3 cumulative passes (1 initial + 2 background), got Attempts=%d Passes=%d", converged.Attempts, len(converged.Passes))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for background convergence")
	}

	if exhaustedCalls.Load() != 0 {
		t.Fatalf("OnExhausted must not run after convergence, calls=%d", exhaustedCalls.Load())
	}
	// Sibling targets that succeeded initially must never be redundantly re-patched.
	if got := cluster.callCount(http.MethodPatch, reconcileMeshSyncCRPath); got != 1 {
		t.Fatalf("MeshSync CR patch calls = %d, want 1", got)
	}
	if got := cluster.callCount(http.MethodPatch, reconcileDeploymentPath); got != 1 {
		t.Fatalf("MeshSync Deployment patch calls = %d, want 1", got)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(eventsEmitted) != 2 {
		t.Fatalf("expected 2 events (initial error + converged info), got %+v", eventsEmitted)
	}
	if eventsEmitted[0].severity != events.Error || !strings.Contains(eventsEmitted[0].desc, "partially applied") {
		t.Fatalf("unexpected initial event: %+v", eventsEmitted[0])
	}
	if eventsEmitted[1].severity != events.Informational || !strings.Contains(eventsEmitted[1].desc, "converged") {
		t.Fatalf("unexpected converged event: %+v", eventsEmitted[1])
	}
}

func TestApplyAndConvergeControllersConfig_DisconnectCancelsBackgroundLoop(t *testing.T) {
	cluster := newReconcileFakeCluster(t, func(method, path string, _ int) (int, string, string) {
		if method == http.MethodPatch && path == reconcileBrokerCRPath {
			return http.StatusServiceUnavailable, "ServiceUnavailable", "down"
		}
		return 0, "", ""
	})
	m := newTestMachineCtx(t)

	var done atomic.Bool
	policy := ControllersConfigReconcilePolicy{
		InitialTimeout:           5 * time.Second,
		InitialOptions:           models.ApplyControllersConfigOptions{MaxAttempts: 1},
		BackgroundMaxAttempts:    3,
		BackgroundAttemptTimeout: 5 * time.Second,
		BackgroundInitialDelay:   120 * time.Millisecond,
		BackgroundMaxDelay:       200 * time.Millisecond,
	}

	var scheduled bool
	_, _ = m.ApplyAndConvergeControllersConfig(ControllersConfigReconcileRequest{
		KubeClient: cluster.client,
		Policy:     &policy,
		OnInitial: func(_ *models.ControllersConfigApplyResult, _ error, bg bool) {
			scheduled = bg
		},
		OnConverged: func(*models.ControllersConfigApplyResult) { done.Store(true) },
		OnExhausted: func(*models.ControllersConfigApplyResult, error) { done.Store(true) },
	})
	if !scheduled {
		t.Fatal("expected background loop to be scheduled before disconnect")
	}

	m.SetDisconnected(true)
	time.Sleep(220 * time.Millisecond)

	if got := cluster.callCount(http.MethodPatch, reconcileBrokerCRPath); got != 1 {
		t.Fatalf("expected no background retries after disconnect, patch count=%d", got)
	}
	if done.Load() {
		t.Fatal("expected disconnected connection not to emit convergence/exhausted callbacks")
	}
}

func TestApplyAndConvergeControllersConfig_SupersedingApplyCancelsOlderLoop(t *testing.T) {
	var failBroker atomic.Bool
	failBroker.Store(true)

	cluster := newReconcileFakeCluster(t, func(method, path string, _ int) (int, string, string) {
		if method == http.MethodPatch && path == reconcileBrokerCRPath && failBroker.Load() {
			return http.StatusServiceUnavailable, "ServiceUnavailable", "transient"
		}
		return 0, "", ""
	})
	m := newTestMachineCtx(t)

	var oldCallbacks atomic.Int32
	slowPolicy := ControllersConfigReconcilePolicy{
		InitialTimeout:           5 * time.Second,
		InitialOptions:           models.ApplyControllersConfigOptions{MaxAttempts: 1},
		BackgroundMaxAttempts:    3,
		BackgroundAttemptTimeout: 5 * time.Second,
		BackgroundInitialDelay:   120 * time.Millisecond,
		BackgroundMaxDelay:       200 * time.Millisecond,
	}

	_, err := m.ApplyAndConvergeControllersConfig(ControllersConfigReconcileRequest{
		KubeClient:  cluster.client,
		Policy:      &slowPolicy,
		OnConverged: func(*models.ControllersConfigApplyResult) { oldCallbacks.Add(1) },
		OnExhausted: func(*models.ControllersConfigApplyResult, error) { oldCallbacks.Add(1) },
	})
	if err == nil {
		t.Fatal("expected first run to fail partially")
	}

	// Now fix the cluster and launch a newer configuration apply; the older
	// generation must be cancelled before its timer fires.
	failBroker.Store(false)
	fastPolicy := ControllersConfigReconcilePolicy{
		InitialTimeout:        5 * time.Second,
		InitialOptions:        models.ApplyControllersConfigOptions{MaxAttempts: 1},
		BackgroundMaxAttempts: 1,
	}
	res2, err2 := m.ApplyAndConvergeControllersConfig(ControllersConfigReconcileRequest{
		KubeClient: cluster.client,
		Policy:     &fastPolicy,
	})
	if err2 != nil || res2 == nil || !res2.BrokerCRPatched {
		t.Fatalf("expected superseding apply to succeed cleanly, got res=%+v err=%v", res2, err2)
	}

	time.Sleep(200 * time.Millisecond)
	if oldCallbacks.Load() != 0 {
		t.Fatalf("superseded apply loop should have been cancelled cleanly, callbacks=%d", oldCallbacks.Load())
	}
}

func TestApplyAndConvergeControllersConfig_ExhaustedAndNonRetryable(t *testing.T) {
	t.Run("non-retryable stops without scheduling background convergence", func(t *testing.T) {
		cluster := newReconcileFakeCluster(t, func(method, path string, _ int) (int, string, string) {
			if method == http.MethodPatch && path == reconcileBrokerCRPath {
				return http.StatusForbidden, "Forbidden", "missing RBAC"
			}
			return 0, "", ""
		})
		m := newTestMachineCtx(t)
		connID := uuid.Must(uuid.NewV4())

		var gotDesc string
		var gotScheduled bool
		onInitial, _, _ := BuildControllersConfigEventCallbacks(m.log, connID, false, func(_ events.EventSeverity, desc string, _ map[string]interface{}) {
			gotDesc = desc
		})

		policy := ControllersConfigReconcilePolicy{
			InitialTimeout:         5 * time.Second,
			InitialOptions:         models.ApplyControllersConfigOptions{MaxAttempts: 2},
			BackgroundMaxAttempts:  3,
			BackgroundInitialDelay: 10 * time.Millisecond,
		}
		_, _ = m.ApplyAndConvergeControllersConfig(ControllersConfigReconcileRequest{
			KubeClient: cluster.client,
			Policy:     &policy,
			OnInitial: func(res *models.ControllersConfigApplyResult, err error, scheduled bool) {
				gotScheduled = scheduled
				onInitial(res, err, scheduled)
			},
		})
		if gotScheduled {
			t.Fatal("non-retryable failure must not schedule background reconciliation")
		}
		if !strings.Contains(gotDesc, "non-retryable") {
			t.Fatalf("expected non-retryable guidance in description, got %q", gotDesc)
		}
	})

	t.Run("exhausted background retries emit actionable guidance", func(t *testing.T) {
		cluster := newReconcileFakeCluster(t, func(method, path string, _ int) (int, string, string) {
			if method == http.MethodPatch && path == reconcileBrokerCRPath {
				return http.StatusServiceUnavailable, "ServiceUnavailable", "persistent outage"
			}
			return 0, "", ""
		})
		m := newTestMachineCtx(t)
		connID := uuid.Must(uuid.NewV4())

		exhaustedCh := make(chan string, 1)
		onInitial, onConverged, onExhausted := BuildControllersConfigEventCallbacks(m.log, connID, false, func(_ events.EventSeverity, desc string, _ map[string]interface{}) {
			if strings.Contains(desc, "exhausted") {
				exhaustedCh <- desc
			}
		})

		policy := ControllersConfigReconcilePolicy{
			InitialTimeout:           5 * time.Second,
			InitialOptions:           models.ApplyControllersConfigOptions{MaxAttempts: 1},
			BackgroundMaxAttempts:    2,
			BackgroundAttemptTimeout: 5 * time.Second,
			BackgroundInitialDelay:   5 * time.Millisecond,
			BackgroundMaxDelay:       10 * time.Millisecond,
		}
		_, _ = m.ApplyAndConvergeControllersConfig(ControllersConfigReconcileRequest{
			KubeClient:  cluster.client,
			Policy:      &policy,
			OnInitial:   onInitial,
			OnConverged: onConverged,
			OnExhausted: onExhausted,
		})

		select {
		case desc := <-exhaustedCh:
			if !strings.Contains(desc, "Broker CR") {
				t.Fatalf("expected failed target name in exhausted description, got %q", desc)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for exhausted callback")
		}
	})
}

func TestApplyAndConvergeControllersConfig_SupersededInitialPassEmitsNothing(t *testing.T) {
	m := newTestMachineCtx(t)
	cluster := newReconcileFakeCluster(t, func(method, path string, call int) (int, string, string) {
		if method == http.MethodPatch && path == reconcileBrokerCRPath && call == 1 {
			// A newer apply for the same connection starts while this pass is
			// in flight, cancelling it.
			m.beginControllersConfigReconcile(m.LifecycleContext())
			return http.StatusServiceUnavailable, "ServiceUnavailable", "transient"
		}
		return 0, "", ""
	})

	var initialCalls atomic.Int32
	policy := ControllersConfigReconcilePolicy{
		InitialTimeout:         5 * time.Second,
		InitialOptions:         models.ApplyControllersConfigOptions{MaxAttempts: 2, InitialBackoff: 50 * time.Millisecond},
		BackgroundMaxAttempts:  3,
		BackgroundInitialDelay: 10 * time.Millisecond,
	}
	_, _ = m.ApplyAndConvergeControllersConfig(ControllersConfigReconcileRequest{
		KubeClient: cluster.client,
		Policy:     &policy,
		OnInitial: func(*models.ControllersConfigApplyResult, error, bool) {
			initialCalls.Add(1)
		},
	})
	if got := initialCalls.Load(); got != 0 {
		t.Fatalf("a superseded initial pass must not report its cancellation as an apply failure, OnInitial calls=%d", got)
	}
}

func TestApplyAndConvergeControllersConfig_TimeoutIsNotReportedAsRBACOrInvalidConfig(t *testing.T) {
	cluster := newReconcileFakeCluster(t, func(method, path string, _ int) (int, string, string) {
		if method == http.MethodPatch && path == reconcileBrokerCRPath {
			time.Sleep(300 * time.Millisecond)
		}
		return 0, "", ""
	})
	m := newTestMachineCtx(t)

	var gotDesc string
	onInitial, _, _ := BuildControllersConfigEventCallbacks(m.log, uuid.Must(uuid.NewV4()), false, func(_ events.EventSeverity, desc string, _ map[string]interface{}) {
		gotDesc = desc
	})
	policy := ControllersConfigReconcilePolicy{
		InitialTimeout: 100 * time.Millisecond,
		InitialOptions: models.ApplyControllersConfigOptions{MaxAttempts: 1},
	}
	_, err := m.ApplyAndConvergeControllersConfig(ControllersConfigReconcileRequest{
		KubeClient: cluster.client,
		Policy:     &policy,
		OnInitial:  onInitial,
	})
	if err == nil {
		t.Fatal("expected the slow Broker CR apply to exceed the initial timeout")
	}
	if !strings.Contains(gotDesc, "timed out") || strings.Contains(gotDesc, "RBAC") {
		t.Fatalf("a timeout must be described as a timeout, not as RBAC/invalid configuration, got %q", gotDesc)
	}
}

func TestBuildControllersConfigEventCallbacks_UnreachedClusterIsNotReportedAsRBACOrInvalidConfig(t *testing.T) {
	var gotDesc string
	onInitial, _, _ := BuildControllersConfigEventCallbacks(nil, uuid.Must(uuid.NewV4()), false, func(_ events.EventSeverity, desc string, _ map[string]interface{}) {
		gotDesc = desc
	})
	// What ApplyAndConvergeControllersConfig reports when no Kubernetes
	// client could be built for the connection: no apply pass ran.
	onInitial(&models.ControllersConfigApplyResult{}, models.ErrApplyControllersConfig(errUnreachable), false)
	if !strings.Contains(gotDesc, "Failed to reach the connection's cluster") || strings.Contains(gotDesc, "RBAC") {
		t.Fatalf("an unreached cluster must be described as such, got %q", gotDesc)
	}
}

var errUnreachable = errors.New("dial tcp: connection refused")
