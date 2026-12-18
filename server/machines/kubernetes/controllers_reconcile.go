package kubernetes

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
)

// ControllersConfigReconcilePolicy controls initial synchronous apply passes
// and bounded background convergence after partial target failures.
type ControllersConfigReconcilePolicy struct {
	InitialTimeout           time.Duration
	InitialOptions           models.ApplyControllersConfigOptions
	BackgroundMaxAttempts    int
	BackgroundAttemptTimeout time.Duration
	BackgroundInitialDelay   time.Duration
	BackgroundMaxDelay       time.Duration
	BackgroundPassOptions    models.ApplyControllersConfigOptions
}

// DefaultControllersConfigReconcilePolicy returns the default synchronous +
// background convergence policy for controllers configuration applies.
func DefaultControllersConfigReconcilePolicy() ControllersConfigReconcilePolicy {
	return ControllersConfigReconcilePolicy{
		InitialTimeout:           2 * time.Minute,
		InitialOptions:           models.DefaultApplyControllersConfigOptions(),
		BackgroundMaxAttempts:    5,
		BackgroundAttemptTimeout: 1 * time.Minute,
		BackgroundInitialDelay:   5 * time.Second,
		BackgroundMaxDelay:       60 * time.Second,
		BackgroundPassOptions: models.ApplyControllersConfigOptions{
			MaxAttempts: 1,
		},
	}
}

// ControllersConfigReconcileRequest describes an idempotent controllers
// configuration apply + bounded background convergence run for one connection.
type ControllersConfigReconcileRequest struct {
	K8sContext   models.K8sContext
	KubeClient   *mesherykube.Client
	MergedConfig *controllersconfig.MesheryControllersConfig
	Policy       *ControllersConfigReconcilePolicy
	OnInitial    func(result *models.ControllersConfigApplyResult, err error, backgroundScheduled bool)
	OnConverged  func(result *models.ControllersConfigApplyResult)
	OnExhausted  func(result *models.ControllersConfigApplyResult, err error)
}

// ApplyAndConvergeControllersConfig runs the initial bounded apply pass and,
// when a retryable partial failure leaves targets unconverged, schedules a
// single generation-scoped background convergence loop bound to the
// connection's LifecycleContext. Starting a newer apply cancels any earlier
// background convergence loop for the same connection.
func (m *MachineCtx) ApplyAndConvergeControllersConfig(
	req ControllersConfigReconcileRequest,
) (*models.ControllersConfigApplyResult, error) {
	if m == nil {
		return nil, nil
	}

	policy := DefaultControllersConfigReconcilePolicy()
	if req.Policy != nil {
		policy = *req.Policy
	}
	if policy.InitialTimeout <= 0 {
		policy.InitialTimeout = 2 * time.Minute
	}
	if policy.BackgroundAttemptTimeout <= 0 {
		policy.BackgroundAttemptTimeout = time.Minute
	}

	lifecycleCtx := m.LifecycleContext()
	if m.IsDisconnected() || lifecycleCtx.Err() != nil {
		return nil, nil
	}

	gen, runCtx := m.beginControllersConfigReconcile(lifecycleCtx)

	kubeClient := req.KubeClient
	if kubeClient == nil {
		var errClient error
		kubeClient, errClient = req.K8sContext.GenerateKubeHandler()
		if errClient != nil {
			errResult := &models.ControllersConfigApplyResult{}
			if req.OnInitial != nil {
				req.OnInitial(errResult, errClient, false)
			}
			m.clearControllersConfigReconcile(gen)
			return errResult, errClient
		}
	}

	initialCtx, cancelInitial := context.WithTimeout(runCtx, policy.InitialTimeout)
	result, err := models.ApplyControllersConfigToClusterWithOptions(initialCtx, m.log, kubeClient, req.MergedConfig, policy.InitialOptions)
	cancelInitial()

	if !m.isControllersConfigReconcileCurrent(gen, runCtx) {
		if err != nil && m.log != nil {
			m.log.Debugf("controllers config: superseded or cancelled apply ended with: %v", err)
		}
		m.clearControllersConfigReconcile(gen)
		return result, err
	}

	backgroundScheduled := err != nil &&
		result != nil &&
		result.Retryable &&
		policy.BackgroundMaxAttempts > 0

	if req.OnInitial != nil {
		req.OnInitial(result, err, backgroundScheduled)
	}

	if !backgroundScheduled {
		m.clearControllersConfigReconcile(gen)
		return result, err
	}

	go m.runControllersConfigConvergenceLoop(gen, runCtx, kubeClient, req, policy, result)
	return result, err
}

func (m *MachineCtx) beginControllersConfigReconcile(lifecycleCtx context.Context) (uint64, context.Context) {
	runCtx, runCancel := context.WithCancel(lifecycleCtx)
	m.configReconcileMu.Lock()
	m.configReconcileGen++
	gen := m.configReconcileGen
	prevCancel := m.configReconcileCancel
	m.configReconcileCancel = runCancel
	m.configReconcileMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	return gen, runCtx
}

func (m *MachineCtx) isControllersConfigReconcileCurrent(gen uint64, runCtx context.Context) bool {
	if runCtx.Err() != nil || m.IsDisconnected() {
		return false
	}
	m.configReconcileMu.Lock()
	current := m.configReconcileGen == gen
	m.configReconcileMu.Unlock()
	return current
}

func (m *MachineCtx) clearControllersConfigReconcile(gen uint64) {
	m.configReconcileMu.Lock()
	var cancel context.CancelFunc
	if m.configReconcileGen == gen {
		cancel = m.configReconcileCancel
		m.configReconcileCancel = nil
	}
	m.configReconcileMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *MachineCtx) runControllersConfigConvergenceLoop(
	gen uint64,
	runCtx context.Context,
	kubeClient *mesherykube.Client,
	req ControllersConfigReconcileRequest,
	policy ControllersConfigReconcilePolicy,
	seed *models.ControllersConfigApplyResult,
) {
	defer m.clearControllersConfigReconcile(gen)

	for round := 1; round <= policy.BackgroundMaxAttempts; round++ {
		delay := models.ControllersConfigBackoff(policy.BackgroundInitialDelay, policy.BackgroundMaxDelay, round-1)
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-runCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}

		if !m.isControllersConfigReconcileCurrent(gen, runCtx) {
			return
		}

		if refreshedClient, errClient := req.K8sContext.GenerateKubeHandler(); errClient == nil && refreshedClient != nil {
			kubeClient = refreshedClient
		}

		passOpts := policy.BackgroundPassOptions
		if passOpts.MaxAttempts <= 0 {
			passOpts.MaxAttempts = 1
		}
		passOpts.SeedResult = seed

		attemptCtx, cancelAttempt := context.WithTimeout(runCtx, policy.BackgroundAttemptTimeout)
		nextResult, nextErr := models.ApplyControllersConfigToClusterWithOptions(attemptCtx, m.log, kubeClient, req.MergedConfig, passOpts)
		cancelAttempt()

		if !m.isControllersConfigReconcileCurrent(gen, runCtx) {
			return
		}

		nextResult = mergeControllersConfigPassHistory(seed, nextResult)

		if nextErr == nil {
			if m.log != nil {
				m.log.Debugf("controllers config background convergence succeeded: %+v", nextResult)
			}
			if req.OnConverged != nil {
				req.OnConverged(nextResult)
			}
			return
		}

		seed = nextResult
		if nextResult == nil || !nextResult.Retryable || round == policy.BackgroundMaxAttempts {
			if req.OnExhausted != nil {
				req.OnExhausted(nextResult, nextErr)
			} else if m.log != nil {
				m.log.Error(nextErr)
			}
			return
		}
	}
}

func mergeControllersConfigPassHistory(
	previous *models.ControllersConfigApplyResult,
	current *models.ControllersConfigApplyResult,
) *models.ControllersConfigApplyResult {
	if current == nil || previous == nil || len(previous.Passes) == 0 {
		return current
	}
	merged := make([]models.ControllersConfigApplyPass, 0, len(previous.Passes)+len(current.Passes))
	for _, pass := range previous.Passes {
		merged = append(merged, pass)
	}
	offset := len(previous.Passes)
	for i, pass := range current.Passes {
		pass.Attempt = offset + i + 1
		merged = append(merged, pass)
	}
	current.Passes = merged
	current.Attempts = len(merged)
	return current
}

// ControllersConfigRecoverySummary builds a concise human-readable description
// of which targets succeeded, which failed, and whether background convergence
// is active or manual recovery is needed.
func ControllersConfigRecoverySummary(result *models.ControllersConfigApplyResult, retrying bool) string {
	var parts []string
	if result != nil {
		if len(result.Failed) > 0 {
			parts = append(parts, fmt.Sprintf("failed targets: %s", strings.Join(result.Failed, ", ")))
		}
		var reached []string
		if result.MeshSyncCRPatched {
			reached = append(reached, models.ControllersConfigTargetMeshSyncCR)
		}
		if result.BrokerCRPatched {
			reached = append(reached, models.ControllersConfigTargetBrokerCR)
		}
		if result.DeploymentOverlayApplied {
			reached = append(reached, models.ControllersConfigTargetMeshSyncDeployment)
		}
		if len(reached) > 0 {
			parts = append(parts, fmt.Sprintf("already applied: %s", strings.Join(reached, ", ")))
		}
	}
	switch {
	case retrying:
		parts = append(parts, "background reconciliation is retrying the remaining targets automatically")
	case !controllersConfigClusterReached(result):
		parts = append(parts, "the cluster could not be reached (for example invalid connection credentials or an unreachable API server); verify the connection and reconnect the cluster")
	case result.TimedOut:
		parts = append(parts, "the apply timed out before every target converged; inspect cluster/operator health and re-save configuration or reconnect the cluster to retry")
	case !result.Retryable:
		parts = append(parts, "failure is non-retryable (for example RBAC forbidden or invalid configuration); resolve the cluster error and re-save configuration or reconnect the cluster")
	default:
		parts = append(parts, "background reconciliation exhausted its retry budget; inspect cluster/operator health and re-save configuration or reconnect the cluster to retry")
	}
	return strings.Join(parts, "; ")
}

func controllersConfigClusterReached(result *models.ControllersConfigApplyResult) bool {
	return result != nil && len(result.Passes) > 0
}

// ControllersConfigEmitFn persists and broadcasts an operational event for a
// controllers configuration apply or background reconciliation outcome.
type ControllersConfigEmitFn func(severity events.EventSeverity, description string, metadata map[string]interface{})

// EmitControllersConfigEvent persists and publishes a controllers
// configuration convergence event from MachineCtx (used by ConnectAction).
func (m *MachineCtx) EmitControllersConfigEvent(
	provider models.Provider,
	token string,
	userID core.Uuid,
	systemID core.Uuid,
	connectionID uuid.UUID,
	severity events.EventSeverity,
	description string,
	metadata map[string]interface{},
) {
	if provider == nil {
		return
	}
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	event := events.NewEvent().
		ActedUpon(connectionID).
		WithCategory("connection").
		WithAction("update").
		FromSystem(systemID).
		FromOwner(userID).
		WithSeverity(severity).
		WithDescription(description).
		WithMetadata(metadata).
		Build()
	prepared := models.PrepareEventForPersistence(*event, m.log)
	persisted, err := provider.PersistEvent(prepared, token)
	if err != nil {
		if m.log != nil {
			m.log.Error(err)
		}
		return
	}
	if persisted.Event != nil && m.EventBroadcaster != nil {
		m.EventBroadcaster.Publish(userID, persisted.Event)
	}
}

// BuildControllersConfigEventCallbacks returns standardized callbacks that
// surface initial partial/failed applies, background convergence, and
// non-retryable or exhausted recovery failures through emit.
func BuildControllersConfigEventCallbacks(
	log logger.Handler,
	connectionID uuid.UUID,
	emitInitialSuccess bool,
	emit ControllersConfigEmitFn,
) (
	onInitial func(*models.ControllersConfigApplyResult, error, bool),
	onConverged func(*models.ControllersConfigApplyResult),
	onExhausted func(*models.ControllersConfigApplyResult, error),
) {
	onInitial = func(result *models.ControllersConfigApplyResult, err error, backgroundScheduled bool) {
		if err == nil {
			if emitInitialSuccess && emit != nil {
				emit(events.Informational, "Controllers configuration applied to the cluster.", map[string]interface{}{
					"connectionId": connectionID,
					"result":       result,
				})
			}
			return
		}
		if log != nil {
			log.Error(err)
		}
		if emit == nil {
			return
		}
		prefix := "Failed to apply the controllers configuration to the cluster"
		if !controllersConfigClusterReached(result) {
			prefix = "Failed to reach the connection's cluster to apply the controllers configuration"
		} else if result.MeshSyncCRPatched || result.BrokerCRPatched || result.DeploymentOverlayApplied {
			prefix = "Controllers configuration partially applied to the cluster"
		}
		desc := fmt.Sprintf("%s; %s.", prefix, ControllersConfigRecoverySummary(result, backgroundScheduled))
		emit(events.Error, desc, map[string]interface{}{
			"error":        err,
			"connectionId": connectionID,
			"result":       result,
			"retrying":     backgroundScheduled,
		})
	}
	onConverged = func(result *models.ControllersConfigApplyResult) {
		if emit == nil {
			return
		}
		emit(events.Informational, "Controllers configuration converged across all cluster targets after background reconciliation.", map[string]interface{}{
			"connectionId": connectionID,
			"result":       result,
		})
	}
	onExhausted = func(result *models.ControllersConfigApplyResult, err error) {
		if log != nil && err != nil {
			log.Error(err)
		}
		if emit == nil {
			return
		}
		desc := fmt.Sprintf("Controllers configuration failed to converge cleanly; %s.", ControllersConfigRecoverySummary(result, false))
		emit(events.Error, desc, map[string]interface{}{
			"error":        err,
			"connectionId": connectionID,
			"result":       result,
			"retrying":     false,
		})
	}
	return onInitial, onConverged, onExhausted
}
