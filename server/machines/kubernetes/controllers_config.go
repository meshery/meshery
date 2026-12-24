package kubernetes

import (
	"context"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
)

const (
	controllersConfigRetryInterval    = 5 * time.Second
	controllersConfigMaxRetryInterval = time.Minute
	controllersConfigRetryLimit       = time.Hour
	controllersConfigApplyTimeout     = 2 * time.Minute
)

// ControllersConfigApplyFunc writes a resolved controllers configuration to a cluster.
type ControllersConfigApplyFunc func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error)

type controllersConfigRetry struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// ApplyControllersConfig applies merged to the connection's cluster. When a
// target the settings need does not exist yet, it keeps retrying in the
// background until the settings are applied, also when another target failed.
// The retry ends with lifecycle, when a newer apply replaces it, on
// StopControllersConfigRetry, or after controllersConfigRetryLimit. A nil apply
// uses models.ApplyControllersConfigToCluster.
func (m *MachineCtx) ApplyControllersConfig(
	ctx, lifecycle context.Context,
	kubeClient *mesherykube.Client,
	merged *controllersconfig.MesheryControllersConfig,
	apply ControllersConfigApplyFunc,
) (*models.ControllersConfigApplyResult, error) {
	if apply == nil {
		apply = models.ApplyControllersConfigToCluster
	}
	generation := m.replaceControllersConfigRetry()
	result, err := apply(ctx, m.log, kubeClient, merged)
	if result != nil && result.Pending {
		m.startControllersConfigRetry(lifecycle, generation, merged, apply)
	}
	return result, err
}

// StopControllersConfigRetry ends a pending retry and waits for it to exit, so
// it cannot write to the cluster after this returns. The wait is short because
// the retry's cluster requests are cancelled. An apply that is still running
// will not start a new retry.
func (m *MachineCtx) StopControllersConfigRetry() {
	m.replaceControllersConfigRetry()
}

// replaceControllersConfigRetry stops the pending retry and returns the
// generation a new one has to carry to be started. The retry stays registered
// until it has exited, so every concurrent caller waits for it.
func (m *MachineCtx) replaceControllersConfigRetry() uint64 {
	m.controllersConfigRetryLock.Lock()
	m.controllersConfigGeneration++
	generation := m.controllersConfigGeneration
	pending := m.controllersConfigRetry
	m.controllersConfigRetryLock.Unlock()

	if pending != nil {
		pending.cancel()
		<-pending.done
	}
	return generation
}

func (m *MachineCtx) startControllersConfigRetry(
	lifecycle context.Context,
	generation uint64,
	merged *controllersconfig.MesheryControllersConfig,
	apply ControllersConfigApplyFunc,
) {
	m.controllersConfigRetryLock.Lock()
	defer m.controllersConfigRetryLock.Unlock()
	if m.controllersConfigGeneration != generation || lifecycle.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(lifecycle)
	retry := &controllersConfigRetry{cancel: cancel, done: make(chan struct{})}
	m.controllersConfigRetry = retry
	interval := m.controllersConfigRetryInterval
	if interval <= 0 {
		interval = controllersConfigRetryInterval
	}
	limit := m.controllersConfigRetryLimit
	if limit <= 0 {
		limit = controllersConfigRetryLimit
	}
	deadline := time.Now().Add(limit)

	go func() {
		defer func() {
			cancel()
			m.controllersConfigRetryLock.Lock()
			m.controllersConfigRetry = nil
			m.controllersConfigRetryLock.Unlock()
			close(retry.done)
		}()
		timer := time.NewTimer(interval)
		defer timer.Stop()
		lastFailure := ""
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			if m.MesheryCtrlsHelper != nil && m.MesheryCtrlsHelper.GetMeshsyncDeploymentMode() != connections.MeshsyncDeploymentModeOperator {
				return
			}
			applied, err := m.retryControllersConfig(ctx, merged, apply)
			if applied || ctx.Err() != nil {
				return
			}
			// Log a failure once, not on every attempt that repeats it.
			failure := ""
			if err != nil {
				failure = err.Error()
			}
			if failure != "" && failure != lastFailure && m.log != nil {
				m.log.Warnf("controllers config: retry failed for Kubernetes context %s: %v", m.K8sContextSnapshot().Name, err)
			}
			lastFailure = failure
			if !time.Now().Before(deadline) {
				if m.log != nil {
					m.log.Warnf("controllers config: gave up applying the saved settings to Kubernetes context %s after %s; they apply on the next save or reconnect", m.K8sContextSnapshot().Name, limit)
				}
				return
			}
			interval = min(interval*2, controllersConfigMaxRetryInterval)
			timer.Reset(interval)
		}
	}()
}

// retryControllersConfig reports whether all settings were applied. It uses the
// connection's current credentials.
func (m *MachineCtx) retryControllersConfig(
	ctx context.Context,
	merged *controllersconfig.MesheryControllersConfig,
	apply ControllersConfigApplyFunc,
) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, controllersConfigApplyTimeout)
	defer cancel()

	k8sCtx := m.K8sContextSnapshot()
	kubeClient, err := k8sCtx.GenerateKubeHandler()
	if err != nil {
		return false, err
	}
	result, err := apply(ctx, m.log, kubeClient, merged)
	if err != nil || result == nil || result.Pending {
		return false, err
	}
	if m.log != nil {
		m.log.Infof("controllers config: applied the saved settings to Kubernetes context %s", k8sCtx.Name)
	}
	return true, nil
}
