package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
)

const testMeshSyncDeploymentPath = "/apis/apps/v1/namespaces/meshery/deployments/meshery-meshsync"

// lateDeploymentCluster serves the MeshSync Deployment as missing until deploy
// is called, the way a cluster looks while Meshery Operator is starting.
type lateDeploymentCluster struct {
	mu       sync.Mutex
	deployed bool
	lookups  int
	patches  []string
	server   *httptest.Server
}

func newLateDeploymentCluster(t *testing.T) *lateDeploymentCluster {
	t.Helper()
	c := &lateDeploymentCluster{}
	c.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == testMeshSyncDeploymentPath {
			c.lookups++
		}
		if r.URL.Path != testMeshSyncDeploymentPath || !c.deployed {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "NotFound", "code": http.StatusNotFound,
			})
			return
		}
		if r.Method == http.MethodPatch {
			body, _ := io.ReadAll(r.Body)
			c.patches = append(c.patches, string(body))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"kind": "Deployment", "apiVersion": "apps/v1",
			"metadata": map[string]any{"name": "meshery-meshsync", "namespace": "meshery"},
		})
	}))
	t.Cleanup(c.server.Close)
	return c
}

func (c *lateDeploymentCluster) deploy() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deployed = true
}

func (c *lateDeploymentCluster) state() (int, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lookups, append([]string(nil), c.patches...)
}

func (c *lateDeploymentCluster) machine() *MachineCtx {
	return &MachineCtx{
		controllersConfigRetryInterval: 5 * time.Millisecond,
		K8sContext: models.K8sContext{
			ID:      "ctx",
			Name:    "test",
			Server:  c.server.URL,
			Cluster: map[string]any{"name": "test", "cluster": map[string]any{"server": c.server.URL}},
			Auth:    map[string]any{"name": "user", "user": map[string]any{"token": "token"}},
		},
	}
}

func applyOutputNamespace(t *testing.T, m *MachineCtx, namespace string) *models.ControllersConfigApplyResult {
	t.Helper()
	k8sCtx := m.K8sContextSnapshot()
	client, err := k8sCtx.GenerateKubeHandler()
	if err != nil {
		t.Fatalf("kube client: %v", err)
	}
	result, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), client, &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{OutputNamespaces: []string{namespace}},
	}, nil)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	return result
}

func waitUntil(t *testing.T, what string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if check() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (m *MachineCtx) controllersConfigRetryPending() bool {
	m.controllersConfigRetryLock.Lock()
	defer m.controllersConfigRetryLock.Unlock()
	return m.controllersConfigRetry != nil
}

func TestApplyControllersConfig_AppliesOnceDeploymentExists(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	m := cluster.machine()
	t.Cleanup(m.StopControllersConfigRetry)

	if result := applyOutputNamespace(t, m, "team-a"); !result.Pending {
		t.Fatalf("result = %+v, want the missing Deployment reported as pending", result)
	}
	waitUntil(t, "a retry", func() bool { lookups, _ := cluster.state(); return lookups > 2 })
	if _, patches := cluster.state(); len(patches) != 0 {
		t.Fatalf("patched a missing Deployment: %v", patches)
	}

	cluster.deploy()
	waitUntil(t, "the retry to finish", func() bool { return !m.controllersConfigRetryPending() })
	_, patches := cluster.state()
	if len(patches) != 1 || !strings.Contains(patches[0], "--outputNamespaces=team-a") {
		t.Fatalf("patches = %v, want one with the saved output namespace", patches)
	}
}

func TestApplyControllersConfig_NewerSettingsReplacePendingRetry(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	m := cluster.machine()
	t.Cleanup(m.StopControllersConfigRetry)

	applyOutputNamespace(t, m, "old")
	applyOutputNamespace(t, m, "new")
	cluster.deploy()
	waitUntil(t, "the retry to finish", func() bool { return !m.controllersConfigRetryPending() })
	_, patches := cluster.state()
	if len(patches) != 1 || !strings.Contains(patches[0], "--outputNamespaces=new") {
		t.Fatalf("patches = %v, want only the newer settings", patches)
	}
}

func TestApplyControllersConfig_RetryStops(t *testing.T) {
	for name, stop := range map[string]func(*MachineCtx){
		"when the connection disconnects": func(m *MachineCtx) { m.SetDisconnected(true) },
		"when it is no longer wanted":     func(m *MachineCtx) { m.StopControllersConfigRetry() },
	} {
		t.Run(name, func(t *testing.T) {
			cluster := newLateDeploymentCluster(t)
			m := cluster.machine()
			applyOutputNamespace(t, m, "team-a")
			stop(m)
			waitUntil(t, "the retry to stop", func() bool { return !m.controllersConfigRetryPending() })

			cluster.deploy()
			time.Sleep(50 * time.Millisecond)
			if _, patches := cluster.state(); len(patches) != 0 {
				t.Fatalf("the stopped retry still patched the Deployment: %v", patches)
			}
		})
	}
}

func TestApplyControllersConfig_RetryContinuesThroughApplyError(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	m := cluster.machine()
	t.Cleanup(m.StopControllersConfigRetry)

	var calls atomic.Int32
	apply := func(ctx context.Context, log logger.Handler, client *mesherykube.Client, merged *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		if calls.Add(1) == 2 {
			return nil, errors.New("transient apply failure")
		}
		return models.ApplyControllersConfigToCluster(ctx, log, client, merged)
	}
	merged := &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{OutputNamespaces: []string{"team-a"}},
	}
	k8sCtx := m.K8sContextSnapshot()
	client, err := k8sCtx.GenerateKubeHandler()
	if err != nil {
		t.Fatalf("kube client: %v", err)
	}
	result, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), client, merged, apply)
	if err != nil || result == nil || !result.Pending {
		t.Fatalf("result = %+v, err = %v, want the missing Deployment reported as pending", result, err)
	}

	cluster.deploy()
	waitUntil(t, "the retry to finish", func() bool { return !m.controllersConfigRetryPending() })
	if calls.Load() < 3 {
		t.Fatalf("apply calls = %d, want the retry to continue past the failed apply", calls.Load())
	}
	_, patches := cluster.state()
	if len(patches) != 1 || !strings.Contains(patches[0], "--outputNamespaces=team-a") {
		t.Fatalf("patches = %v, want one with the saved output namespace", patches)
	}
}

func TestApplyControllersConfig_RetryEndsWhenModeLeavesOperator(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	m := cluster.machine()
	t.Cleanup(m.StopControllersConfigRetry)
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	helper := models.NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	m.MesheryCtrlsHelper = helper

	if result := applyOutputNamespace(t, m, "team-a"); !result.Pending {
		t.Fatalf("result = %+v, want the missing Deployment reported as pending", result)
	}
	waitUntil(t, "a retry", func() bool { lookups, _ := cluster.state(); return lookups > 2 })

	helper.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
	cluster.deploy()
	waitUntil(t, "the retry to end", func() bool { return !m.controllersConfigRetryPending() })
	if _, patches := cluster.state(); len(patches) != 0 {
		t.Fatalf("a retry outlived the switch away from operator mode and patched the Deployment: %v", patches)
	}
}

// A stop that lands while the first apply is still running must also prevent
// that apply from scheduling a retry afterwards.
func TestApplyControllersConfig_StopDuringApplyPreventsRetry(t *testing.T) {
	m := &MachineCtx{}
	apply := func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		m.StopControllersConfigRetry()
		return &models.ControllersConfigApplyResult{Pending: true}, nil
	}
	if _, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), nil, nil, apply); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if m.controllersConfigRetryPending() {
		t.Fatal("a stopped apply scheduled a retry")
	}
}
