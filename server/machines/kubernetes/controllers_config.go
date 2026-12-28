package kubernetes

import (
	"context"
	"fmt"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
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

// ControllersConfigReadFunc returns the resolved settings that are saved now. A
// nil function stands for no settings.
type ControllersConfigReadFunc func() (*controllersconfig.MesheryControllersConfig, error)

// SavedControllersConfig reads the connection again and resolves the settings
// saved on it.
func SavedControllersConfig(provider models.Provider, token string, connectionID core.Uuid, helper *models.MesheryControllersHelper) ControllersConfigReadFunc {
	return func() (*controllersconfig.MesheryControllersConfig, error) {
		connection, _, err := provider.GetConnectionByID(token, connectionID)
		if err != nil {
			return nil, ErrConnectAction(err)
		}
		if connection == nil {
			return nil, ErrConnectAction(fmt.Errorf("connection %s not found", connectionID))
		}
		merged, _, err := helper.ResolveControllersConfigForConnection(connection.Metadata)
		return merged, err
	}
}

// ControllersConfigPrepareFunc readies the cluster for the settings that are about
// to be applied and returns the client to apply them with.
type ControllersConfigPrepareFunc func(*controllersconfig.MesheryControllersConfig) (*mesherykube.Client, error)

type controllersConfigRetry struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// ApplyControllersConfig applies the saved settings to the connection's cluster.
// Applies for one connection run one after another, and each reads the settings
// when its turn comes. The last one to run therefore always writes the newest
// saved settings, however long its caller took to get here. If the settings
// can't be read, nothing is written, and the background retry tries again. A
// retry that is already pending is left alone, it reads the same settings.
//
// prepare runs with those settings before they are applied, still in turn. An
// apply whose connection was disconnected, or left operator mode, while it waited
// is skipped: the result is nil, without an error. One that is already writing
// at that moment finishes.
//
// When a target the settings need does not exist yet, it keeps retrying in the
// background until the settings are applied, also when another target failed. It
// reads the settings again for every attempt. The retry ends with lifecycle,
// when a newer apply replaces it, on StopControllersConfigRetry, or after
// controllersConfigRetryLimit. A nil apply uses
// models.ApplyControllersConfigToCluster.
func (m *MachineCtx) ApplyControllersConfig(
	ctx, lifecycle context.Context,
	prepare ControllersConfigPrepareFunc,
	read ControllersConfigReadFunc,
	apply ControllersConfigApplyFunc,
) (*models.ControllersConfigApplyResult, error) {
	m.controllersConfigApplyLock.Lock()
	defer m.controllersConfigApplyLock.Unlock()

	skip := func() bool { return lifecycle.Err() != nil || m.leftOperatorMode() }
	if skip() {
		return nil, nil
	}
	if apply == nil {
		apply = models.ApplyControllersConfigToCluster
	}
	if read == nil {
		read = func() (*controllersconfig.MesheryControllersConfig, error) { return nil, nil }
	}
	generation, pending := m.controllersConfigRetryState()
	merged, err := read()
	if err != nil {
		if !pending {
			m.startControllersConfigRetry(lifecycle, generation, read, apply)
		}
		return nil, err
	}
	var kubeClient *mesherykube.Client
	if prepare != nil {
		if kubeClient, err = prepare(merged); err != nil {
			return nil, err
		}
	}
	// Reading and preparing can take a while too.
	if skip() {
		return nil, nil
	}
	// Stopping a retry that is still reading can take as long as that read.
	generation = m.replaceControllersConfigRetry()
	if skip() {
		return nil, nil
	}
	// The time spent waiting for other applies and retries does not count.
	ctx, cancel := context.WithTimeout(ctx, controllersConfigApplyTimeout)
	defer cancel()
	result, err := apply(ctx, m.log, kubeClient, merged)
	if result != nil && result.Pending {
		m.startControllersConfigRetry(lifecycle, generation, read, apply)
	}
	return result, err
}

// RunEmbeddedRestart runs restart once the earlier restarts of this connection
// have finished. A restart that reads the saved settings inside restart can
// therefore not be followed by one that read older settings. A mode switch runs
// its reconciliation here too, so no restart that read the earlier mode runs
// after it. It does not hold the lifecycle lock, so a slow read does not block a
// disconnect.
func (m *MachineCtx) RunEmbeddedRestart(restart func()) {
	m.embeddedRestartLock.Lock()
	defer m.embeddedRestartLock.Unlock()
	restart()
}

// leftOperatorMode reports whether the connection runs in another mode by now.
// Its settings are not written to the cluster then.
func (m *MachineCtx) leftOperatorMode() bool {
	return m.MesheryCtrlsHelper != nil && m.MesheryCtrlsHelper.GetMeshsyncDeploymentMode() != connections.MeshsyncDeploymentModeOperator
}

// StopControllersConfigRetry ends a pending retry and waits for it to exit, so
// it cannot write to the cluster after this returns. The wait is short because
// the retry's cluster requests are cancelled. An apply that is still running
// will not start a new retry.
func (m *MachineCtx) StopControllersConfigRetry() {
	m.replaceControllersConfigRetry()
}

// controllersConfigRetryState returns the current generation and whether a retry
// is pending. A stop changes the generation, so a retry that is started with the
// one from before the stop does not run.
func (m *MachineCtx) controllersConfigRetryState() (generation uint64, pending bool) {
	m.controllersConfigRetryLock.Lock()
	defer m.controllersConfigRetryLock.Unlock()
	return m.controllersConfigGeneration, m.controllersConfigRetry != nil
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
	read ControllersConfigReadFunc,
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
			if !time.Now().Before(deadline) {
				if m.log != nil {
					m.log.Warnf("controllers config: gave up applying the saved settings to Kubernetes context %s after %s; they apply on the next save or reconnect", m.K8sContextSnapshot().Name, limit)
				}
				return
			}
			if m.leftOperatorMode() {
				return
			}
			applied, err := m.retryControllersConfig(ctx, read, apply)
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
			interval = min(interval*2, controllersConfigMaxRetryInterval)
			timer.Reset(interval)
		}
	}()
}

// retryControllersConfig reports whether all settings were applied. It uses the
// connection's current credentials.
func (m *MachineCtx) retryControllersConfig(
	ctx context.Context,
	read ControllersConfigReadFunc,
	apply ControllersConfigApplyFunc,
) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, controllersConfigApplyTimeout)
	defer cancel()

	merged, err := read()
	if err != nil {
		return false, err
	}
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
