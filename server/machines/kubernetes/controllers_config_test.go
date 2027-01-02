package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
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

// saved reads settings that keep only one output namespace.
func saved(namespace string) ControllersConfigReadFunc {
	return func() (*controllersconfig.MesheryControllersConfig, error) {
		return &controllersconfig.MesheryControllersConfig{
			Meshsync: &controllersconfig.MeshSyncConfig{OutputNamespaces: []string{namespace}},
		}, nil
	}
}

func using(client *mesherykube.Client) ControllersConfigPrepareFunc {
	return func(*controllersconfig.MesheryControllersConfig) (*mesherykube.Client, error) { return client, nil }
}

func applyOutputNamespace(t *testing.T, m *MachineCtx, namespace string) *models.ControllersConfigApplyResult {
	t.Helper()
	k8sCtx := m.K8sContextSnapshot()
	client, err := k8sCtx.GenerateKubeHandler()
	if err != nil {
		t.Fatalf("kube client: %v", err)
	}
	result, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), using(client), saved(namespace), nil)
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
	k8sCtx := m.K8sContextSnapshot()
	client, err := k8sCtx.GenerateKubeHandler()
	if err != nil {
		t.Fatalf("kube client: %v", err)
	}
	result, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), using(client), saved("team-a"), apply)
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
	waitUntil(t, "the retry to end", func() bool { return !m.controllersConfigRetryPending() })
	cluster.deploy()
	if _, patches := cluster.state(); len(patches) != 0 {
		t.Fatalf("a retry outlived the switch away from operator mode and patched the Deployment: %v", patches)
	}
}

func TestApplyControllersConfig_RetryDoesNotWriteAfterModeTransitionOwnsControllerLock(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	m := cluster.machine()
	m.controllersConfigRetryInterval = 5 * time.Millisecond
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

	m.controllerLock.Lock()
	helper.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
	m.StopControllersConfigRetry()
	cluster.deploy()
	m.controllerLock.Unlock()

	waitUntil(t, "the retry to end", func() bool { return !m.controllersConfigRetryPending() })
	if _, patches := cluster.state(); len(patches) != 0 {
		t.Fatalf("retry wrote operator configuration after the mode transition: %v", patches)
	}
}

func TestRetryControllersConfigRechecksModeAfterAcquiringControllerLock(t *testing.T) {
	m := &MachineCtx{}
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	helper := models.NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	helper.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
	m.MesheryCtrlsHelper = helper

	readCalled := false
	applyCalled := false
	m.controllerLock.Lock()
	applied, err := m.retryControllersConfig(
		context.Background(),
		func() (*controllersconfig.MesheryControllersConfig, error) {
			readCalled = true
			return nil, nil
		},
		func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
			applyCalled = true
			return &models.ControllersConfigApplyResult{}, nil
		},
	)
	m.controllerLock.Unlock()

	if applied || err != nil {
		t.Fatalf("retry result = (%t, %v), want skipped without error", applied, err)
	}
	if readCalled || applyCalled {
		t.Fatalf("retry performed stale work: read=%t apply=%t", readCalled, applyCalled)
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

// A missing target is retried even when another target failed in the same apply.
func TestApplyControllersConfig_RetriesWhenAnotherTargetFailed(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	m := cluster.machine()
	t.Cleanup(m.StopControllersConfigRetry)

	failure := errors.New("broker apply failed")
	var calls atomic.Int32
	apply := func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		if calls.Add(1) == 1 {
			return &models.ControllersConfigApplyResult{Pending: true}, failure
		}
		return &models.ControllersConfigApplyResult{}, nil
	}
	if _, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), nil, nil, apply); !errors.Is(err, failure) {
		t.Fatalf("err = %v, want the failure of the first apply", err)
	}
	waitUntil(t, "the retry to finish", func() bool { return !m.controllersConfigRetryPending() })
	if got := calls.Load(); got != 2 {
		t.Fatalf("apply calls = %d, want the failed one and one retry", got)
	}
}

// warnLog records warnings and drops everything else.
type warnLog struct {
	logger.Handler
	mu       sync.Mutex
	warnings []string
}

func (l *warnLog) Warnf(format string, args ...interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warnings = append(l.warnings, fmt.Sprintf(format, args...))
}

func TestApplyControllersConfig_RetryGivesUpAndLogsARepeatedFailureOnce(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	m := cluster.machine()
	m.controllersConfigRetryLimit = 100 * time.Millisecond
	log := &warnLog{}
	m.log = log
	t.Cleanup(m.StopControllersConfigRetry)

	var calls atomic.Int32
	apply := func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		if calls.Add(1) == 1 {
			return &models.ControllersConfigApplyResult{Pending: true}, nil
		}
		return nil, errors.New("forbidden")
	}
	if _, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), nil, nil, apply); err != nil {
		t.Fatalf("apply: %v", err)
	}
	waitUntil(t, "the retry to give up", func() bool { return !m.controllersConfigRetryPending() })
	if got := calls.Load(); got < 3 {
		t.Fatalf("apply calls = %d, want the failure repeated", got)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	if len(log.warnings) != 2 || !strings.Contains(log.warnings[0], "forbidden") || !strings.Contains(log.warnings[1], "gave up") {
		t.Fatalf("warnings = %q, want the failure once and then that the retry gave up", log.warnings)
	}
}

func TestApplyControllersConfig_NoRetryStartsAfterTheLimit(t *testing.T) {
	log := &warnLog{}
	m := &MachineCtx{
		log:                            log,
		controllersConfigRetryInterval: 50 * time.Millisecond,
		controllersConfigRetryLimit:    time.Millisecond,
	}
	var calls atomic.Int32
	apply := func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		calls.Add(1)
		return &models.ControllersConfigApplyResult{Pending: true}, nil
	}
	if _, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), nil, nil, apply); err != nil {
		t.Fatalf("apply: %v", err)
	}
	waitUntil(t, "the retry to give up", func() bool { return !m.controllersConfigRetryPending() })
	if got := calls.Load(); got != 1 {
		t.Fatalf("apply calls = %d, want none after the limit", got)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	if len(log.warnings) != 1 || !strings.Contains(log.warnings[0], "gave up") {
		t.Fatalf("warnings = %q, want one that the retry gave up", log.warnings)
	}
}

// A save that lands while an older apply is writing to the cluster has to be
// written after it. A caller that set off before the save, like a connect or a
// mode switch, has to write the saved settings too.
func TestApplyControllersConfig_LastApplyWritesTheNewestSettings(t *testing.T) {
	m := &MachineCtx{}
	var current atomic.Value
	current.Store("team-a")
	read := func() (*controllersconfig.MesheryControllersConfig, error) {
		return saved(current.Load().(string))()
	}
	writing, release := make(chan struct{}), make(chan struct{})
	written, prepared := make(chan string, 3), make(chan string, 3)
	prepare := func(merged *controllersconfig.MesheryControllersConfig) (*mesherykube.Client, error) {
		prepared <- merged.Meshsync.OutputNamespaces[0]
		return nil, nil
	}
	var running, calls atomic.Int32
	apply := func(_ context.Context, _ logger.Handler, _ *mesherykube.Client, merged *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		if running.Add(1) != 1 {
			t.Error("two applies ran at the same time")
		}
		defer running.Add(-1)
		if calls.Add(1) == 1 {
			close(writing)
			<-release
		}
		written <- merged.Meshsync.OutputNamespaces[0]
		return &models.ControllersConfigApplyResult{}, nil
	}
	var wg sync.WaitGroup
	start := func() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), prepare, read, apply); err != nil {
				t.Errorf("apply: %v", err)
			}
		}()
	}
	start()
	<-writing
	start()
	time.Sleep(20 * time.Millisecond) // let it reach the queue before the save
	current.Store("team-b")
	start()
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	for what, ch := range map[string]chan string{"written": written, "prepared": prepared} {
		close(ch)
		var got []string
		for namespace := range ch {
			got = append(got, namespace)
		}
		if want := []string{"team-a", "team-b", "team-b"}; !slices.Equal(got, want) {
			t.Fatalf("%s = %q, want %q", what, got, want)
		}
	}
}

// An apply that waited for its turn must not touch a cluster that its connection
// has left in the meantime. The one that was already writing may finish.
func TestApplyControllersConfig_SkipsWaitingApplyAfterTheConnectionMovedOn(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	disconnect := func(m *MachineCtx) { m.SetDisconnected(true) }
	switchMode := func(m *MachineCtx) {
		m.MesheryCtrlsHelper.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
	}
	for _, tt := range []struct {
		name    string
		moveOn  func(*MachineCtx)
		whileIn string
	}{
		{"disconnected while waiting", disconnect, "queue"},
		{"reconnected while waiting", func(m *MachineCtx) { m.SetDisconnected(true); m.SetDisconnected(false) }, "queue"},
		{"left operator mode while waiting", switchMode, "queue"},
		{"disconnected while preparing", disconnect, "prepare"},
		{"left operator mode while preparing", switchMode, "prepare"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := &MachineCtx{MesheryCtrlsHelper: models.NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)}
			m.MesheryCtrlsHelper.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
			lifecycle := m.LifecycleContext()

			writing, release := make(chan struct{}), make(chan struct{})
			first := make(chan *models.ControllersConfigApplyResult, 1)
			go func() {
				result, _ := m.ApplyControllersConfig(context.Background(), lifecycle, nil, nil, func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
					close(writing)
					<-release
					return &models.ControllersConfigApplyResult{}, nil
				})
				first <- result
			}()
			<-writing

			var prepared, applied atomic.Bool
			done := make(chan struct{})
			go func() {
				defer close(done)
				result, err := m.ApplyControllersConfig(context.Background(), lifecycle,
					func(*controllersconfig.MesheryControllersConfig) (*mesherykube.Client, error) {
						prepared.Store(true)
						if tt.whileIn == "prepare" {
							tt.moveOn(m)
						}
						return nil, nil
					}, nil,
					func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
						applied.Store(true)
						return &models.ControllersConfigApplyResult{Pending: true}, nil
					})
				if result != nil || err != nil {
					t.Errorf("result = %+v, err = %v, want a skipped apply", result, err)
				}
			}()
			if tt.whileIn == "queue" {
				tt.moveOn(m)
			}
			close(release)
			<-done
			if result := <-first; result == nil {
				t.Error("the apply that was already writing was skipped")
			}
			if applied.Load() || m.controllersConfigRetryPending() {
				t.Error("the waiting apply wrote to the cluster or left a retry")
			}
			if tt.whileIn == "queue" && prepared.Load() {
				t.Error("the waiting apply still prepared the cluster")
			}
		})
	}
}

func TestApplyControllersConfig_SkipsApplyWaitingForTheOldRetry(t *testing.T) {
	m := &MachineCtx{
		controllersConfigRetryInterval: time.Millisecond,
		MesheryCtrlsHelper:             models.NewMesheryControllersHelper(testLogger(t), controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil),
	}
	m.MesheryCtrlsHelper.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
	t.Cleanup(m.StopControllersConfigRetry)
	lifecycle := m.LifecycleContext()

	var reads atomic.Int32
	retryReading, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	oldRead := func() (*controllersconfig.MesheryControllersConfig, error) {
		if reads.Add(1) == 1 {
			return nil, nil
		}
		once.Do(func() { close(retryReading) })
		<-release
		return nil, errors.New("read released")
	}
	pending := func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		return &models.ControllersConfigApplyResult{Pending: true}, nil
	}
	first, err := m.ApplyControllersConfig(context.Background(), lifecycle, nil, oldRead, pending)
	if err != nil || first == nil || !first.Pending {
		t.Fatalf("first apply: result = %+v, err = %v; want a pending result", first, err)
	}
	<-retryReading

	var applied atomic.Bool
	done := make(chan *models.ControllersConfigApplyResult, 1)
	go func() {
		result, err := m.ApplyControllersConfig(context.Background(), lifecycle, nil,
			func() (*controllersconfig.MesheryControllersConfig, error) { return nil, nil },
			func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
				applied.Store(true)
				return &models.ControllersConfigApplyResult{}, nil
			})
		if err != nil {
			t.Errorf("waiting apply: err = %v", err)
		}
		done <- result
	}()
	time.Sleep(50 * time.Millisecond)
	m.SetDisconnected(true)
	close(release)

	if result := <-done; result != nil {
		t.Errorf("result = %+v, want the waiting apply skipped", result)
	}
	if applied.Load() {
		t.Error("the apply that waited for the old retry wrote to the cluster")
	}
	if m.controllersConfigRetryPending() {
		t.Error("a retry is still pending after the connection moved on")
	}
}

func TestControllersConfigPrepare_ReconcilesOnlyChangedSettings(t *testing.T) {
	attached := &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{OutputNamespaces: []string{"team-a"}},
	}
	saved := &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{OutputNamespaces: []string{"team-b"}},
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	kubeClient := &mesherykube.Client{}

	for _, tt := range []struct {
		name       string
		lifecycle  func(*MachineCtx) context.Context
		saved      *controllersconfig.MesheryControllersConfig
		reconciled bool
	}{
		{"saved settings differ", (*MachineCtx).LifecycleContext, saved, true},
		{"saved settings are the attached ones", (*MachineCtx).LifecycleContext, attached, false},
		{"lifecycle ended", func(*MachineCtx) context.Context { return ended }, saved, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			helper := models.NewMesheryControllersHelper(testLogger(t), controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
			helper.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
			m := &MachineCtx{
				MesheryCtrlsHelper: helper,
				OperatorTracker:    models.NewOperatorTracker(false),
				log:                testLogger(t),
			}

			prepare := controllersConfigPrepare(m, tt.lifecycle(m), models.K8sContext{}, attached, kubeClient)
			if got, err := prepare(tt.saved); got != kubeClient || err != nil {
				t.Fatalf("prepare = (%p, %v), want the client passed in", got, err)
			}
			if reconciled := helper.GetOperatorError() != nil; reconciled != tt.reconciled {
				t.Errorf("reconciled = %v, want %v", reconciled, tt.reconciled)
			}
		})
	}
}

// The connection's context can be replaced while the settings are read. The
// chart then still has to go to the cluster that the other settings go to.
func TestControllersConfigPrepare_UsesTheContextOfTheClient(t *testing.T) {
	helper := models.NewMesheryControllersHelper(testLogger(t), controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	helper.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
	tracker := models.NewOperatorTracker(false)
	// The operator was removed for the client's context, so there is no chart to
	// reconcile. The replaced context would have one.
	tracker.Undeployed("client", true)
	m := &MachineCtx{
		MesheryCtrlsHelper: helper,
		OperatorTracker:    tracker,
		K8sContext:         models.K8sContext{ConnectionID: "replaced"},
		log:                testLogger(t),
	}
	saved := &controllersconfig.MesheryControllersConfig{}
	prepare := controllersConfigPrepare(m, m.LifecycleContext(), models.K8sContext{ConnectionID: "client"}, nil, &mesherykube.Client{})
	if _, err := prepare(saved); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if err := helper.GetOperatorError(); err != nil {
		t.Fatalf("the chart was reconciled on the replaced context: %v", err)
	}
}

func testLogger(t *testing.T) logger.Handler {
	t.Helper()
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	return log
}

// Settings can be saved without an apply that reaches this connection. The
// retry must not write the ones from before.
func TestApplyControllersConfig_RetryReadsTheSettingsAgain(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	m := cluster.machine()
	t.Cleanup(m.StopControllersConfigRetry)
	var current atomic.Value
	current.Store("team-a")
	k8sCtx := m.K8sContextSnapshot()
	client, err := k8sCtx.GenerateKubeHandler()
	if err != nil {
		t.Fatalf("kube client: %v", err)
	}
	read := func() (*controllersconfig.MesheryControllersConfig, error) {
		return saved(current.Load().(string))()
	}
	result, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), using(client), read, nil)
	if err != nil || !result.Pending {
		t.Fatalf("result = %+v, err = %v, want the missing Deployment reported as pending", result, err)
	}

	current.Store("team-b")
	lookups, _ := cluster.state()
	waitUntil(t, "an attempt with the new settings", func() bool { now, _ := cluster.state(); return now > lookups+2 })
	cluster.deploy()
	waitUntil(t, "the retry to finish", func() bool { return !m.controllersConfigRetryPending() })
	if _, patches := cluster.state(); len(patches) != 1 || !strings.Contains(patches[0], "--outputNamespaces=team-b") {
		t.Fatalf("patches = %v, want one with the settings saved last", patches)
	}
}

func TestApplyControllersConfig_FailedReadKeepsThePendingRetry(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	m := cluster.machine()
	t.Cleanup(m.StopControllersConfigRetry)
	applyOutputNamespace(t, m, "team-a")

	failure := errors.New("provider unreachable")
	unread := func() (*controllersconfig.MesheryControllersConfig, error) { return nil, failure }
	if _, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), nil, unread, nil); !errors.Is(err, failure) {
		t.Fatalf("err = %v, want the failed read", err)
	}
	cluster.deploy()
	waitUntil(t, "the retry to finish", func() bool { return !m.controllersConfigRetryPending() })
	if _, patches := cluster.state(); len(patches) != 1 || !strings.Contains(patches[0], "--outputNamespaces=team-a") {
		t.Fatalf("patches = %v, want the settings of the pending retry", patches)
	}
}

// Every concurrent stop has to wait until the running attempt has exited, so
// none of them returns while it can still write to the cluster.
func TestApplyControllersConfig_RetriesAfterAFailedRead(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	cluster.deploy()
	m := cluster.machine()
	t.Cleanup(m.StopControllersConfigRetry)

	failure := errors.New("provider unreachable")
	var reads atomic.Int32
	read := func() (*controllersconfig.MesheryControllersConfig, error) {
		if reads.Add(1) == 1 {
			return nil, failure
		}
		return &controllersconfig.MesheryControllersConfig{
			Meshsync: &controllersconfig.MeshSyncConfig{OutputNamespaces: []string{"team-a"}},
		}, nil
	}
	if _, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), nil, read, nil); !errors.Is(err, failure) {
		t.Fatalf("err = %v, want the failed read", err)
	}
	waitUntil(t, "the retry to finish", func() bool { return !m.controllersConfigRetryPending() })
	if _, patches := cluster.state(); len(patches) != 1 || !strings.Contains(patches[0], "--outputNamespaces=team-a") {
		t.Fatalf("patches = %v, want the saved output namespace once the read works", patches)
	}
}

// A mode switch or disconnect during the failing read has the last word.
func TestApplyControllersConfig_NoRetryWhenStoppedDuringAFailedRead(t *testing.T) {
	m := &MachineCtx{}
	_, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), nil, func() (*controllersconfig.MesheryControllersConfig, error) {
		m.StopControllersConfigRetry()
		return nil, errors.New("provider unreachable")
	}, nil)
	if err == nil {
		t.Fatal("want the failed read")
	}
	if m.controllersConfigRetryPending() {
		t.Fatal("a retry was started after the stop")
	}
}

func TestStopControllersConfigRetry_ConcurrentStopsWaitForRunningAttempt(t *testing.T) {
	cluster := newLateDeploymentCluster(t)
	m := cluster.machine()

	var calls atomic.Int32
	attempt := make(chan struct{})
	cancelled := make(chan struct{})
	release := make(chan struct{})
	apply := func(ctx context.Context, _ logger.Handler, _ *mesherykube.Client, _ *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
		if calls.Add(1) == 1 {
			return &models.ControllersConfigApplyResult{Pending: true}, nil
		}
		close(attempt)
		<-ctx.Done()
		close(cancelled)
		<-release
		return nil, ctx.Err()
	}
	if _, err := m.ApplyControllersConfig(context.Background(), m.LifecycleContext(), nil, nil, apply); err != nil {
		t.Fatalf("apply: %v", err)
	}
	receive := func(what string, ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", what)
		}
	}
	stopped := make(chan struct{}, 2)
	stop := func() {
		m.StopControllersConfigRetry()
		stopped <- struct{}{}
	}

	receive("the retry to run", attempt)
	go stop()
	receive("the first stop to cancel the attempt", cancelled)
	go stop()
	select {
	case <-stopped:
		close(release)
		t.Fatal("a stop returned while the attempt was still running")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	receive("the first stop", stopped)
	receive("the second stop", stopped)
}
