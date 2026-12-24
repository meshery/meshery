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
	controllersConfigApplyTimeout     = 2 * time.Minute
)

// ControllersConfigApplyFunc writes a resolved controllers configuration to a cluster.
type ControllersConfigApplyFunc func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error)

type controllersConfigRetry struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// ApplyControllersConfig applies merged to the connection's cluster. When the
// MeshSync Deployment does not exist yet, it keeps retrying in the background
// until the settings are applied. The retry ends with lifecycle, when a newer
// apply replaces it, or on StopControllersConfigRetry. A nil apply uses
// models.ApplyControllersConfigToCluster.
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
	if err == nil && result != nil && result.Pending {
		m.startControllersConfigRetry(lifecycle, generation, merged, apply)
	}
	return result, err
}

// StopControllersConfigRetry ends a pending retry and waits for it to exit. An
// apply that is still running will not start a new one.
func (m *MachineCtx) StopControllersConfigRetry() {
	m.replaceControllersConfigRetry()
}

// replaceControllersConfigRetry stops the pending retry and returns the
// generation a new one has to carry to be started.
func (m *MachineCtx) replaceControllersConfigRetry() uint64 {
	m.controllersConfigRetryLock.Lock()
	m.controllersConfigGeneration++
	generation := m.controllersConfigGeneration
	pending := m.controllersConfigRetry
	m.controllersConfigRetry = nil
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

	go func() {
		defer func() {
			cancel()
			m.controllersConfigRetryLock.Lock()
			if m.controllersConfigRetry == retry {
				m.controllersConfigRetry = nil
			}
			m.controllersConfigRetryLock.Unlock()
			close(retry.done)
		}()
		timer := time.NewTimer(interval)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			if m.MesheryCtrlsHelper != nil && m.MesheryCtrlsHelper.GetMeshsyncDeploymentMode() != connections.MeshsyncDeploymentModeOperator {
				return
			}
			if m.retryControllersConfig(ctx, merged, apply) {
				return
			}
			interval = min(interval*2, controllersConfigMaxRetryInterval)
			timer.Reset(interval)
		}
	}()
}

// retryControllersConfig reports whether the settings were applied. It uses the
// connection's current credentials and leaves the cluster alone until the
// MeshSync Deployment exists.
func (m *MachineCtx) retryControllersConfig(
	ctx context.Context,
	merged *controllersconfig.MesheryControllersConfig,
	apply ControllersConfigApplyFunc,
) bool {
	ctx, cancel := context.WithTimeout(ctx, controllersConfigApplyTimeout)
	defer cancel()

	k8sCtx := m.K8sContextSnapshot()
	result, err := func() (*models.ControllersConfigApplyResult, error) {
		kubeClient, err := k8sCtx.GenerateKubeHandler()
		if err != nil {
			return nil, err
		}
		exists, err := models.MeshSyncDeploymentExists(ctx, kubeClient)
		if err != nil || !exists {
			return nil, err
		}
		return apply(ctx, m.log, kubeClient, merged)
	}()
	if err != nil {
		if ctx.Err() == nil && m.log != nil {
			m.log.Warnf("controllers config: retry failed for Kubernetes context %s: %v", k8sCtx.Name, err)
		}
		return false
	}
	if result == nil || result.Pending {
		return false
	}
	if m.log != nil {
		m.log.Infof("controllers config: applied saved settings to the MeshSync Deployment for Kubernetes context %s", k8sCtx.Name)
	}
	return true
}
