package kubernetes

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"github.com/meshery/meshery/server/models/httputil"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
	"github.com/spf13/viper"
)

type ConnectAction struct{}

// ExecuteOnEntry is a no-op; ConnectAction performs all of its work in Execute.
//
// TODO: Execute On Entry and Exit should not return next eventtype i suppose, look again.
func (ca *ConnectAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

// isConnectionDisabled reports whether a connection is in a non-manageable
// lifecycle state (disconnected, deleted, ignored, or maintenance), so a stale
// or racing connect transition must not clear its disconnected state or attach
// cluster controllers.
func isConnectionDisabled(conn *connections.Connection) bool {
	if conn == nil {
		return true
	}
	switch conn.Status {
	case connections.DISCONNECTED, connections.DELETED, connections.IGNORED, connections.MAINTENANCE:
		return true
	default:
		return false
	}
}

// isConnectionMeantToBeConnected reports whether the connection is in a state
// intended to be active and connected. If the connection transitioned to
// disconnected, deleted, ignored, maintenance, or not found, queued retries
// must not execute.
func isConnectionMeantToBeConnected(conn *connections.Connection) bool {
	return !isConnectionDisabled(conn) && conn.Status != connections.NOTFOUND
}

const (
	queuedLookupMaxRetries  = 3
	queuedLookupBaseBackoff = 100 * time.Millisecond
	queuedLookupMaxBackoff  = time.Second
)

// isRetryableConnectionLookupStatus reports whether a queued connection
// lookup failure is likely to recover without another ConnectAction.
func isRetryableConnectionLookupStatus(status int) bool {
	return status == http.StatusRequestTimeout ||
		status == http.StatusTooManyRequests ||
		(status >= http.StatusInternalServerError && status <= 599)
}

// queuedLookupRetryDelay returns the retry delay for a queued connection
// lookup. A provider-supplied Retry-After takes precedence for HTTP 429.
func queuedLookupRetryDelay(status int, err error, retry int) (time.Duration, bool) {
	fallback := queuedLookupBackoff(retry)

	if status != http.StatusTooManyRequests {
		return fallback, true
	}

	retryAfter, ok := httputil.ProviderRetryAfterSeconds(err)
	if !ok {
		return fallback, true
	}

	seconds, parseErr := strconv.ParseUint(retryAfter, 10, 63)
	if parseErr != nil || seconds == 0 {
		return fallback, true
	}

	// time.Duration is an int64 measured in nanoseconds.
	maxSeconds := uint64((1<<63 - 1) / int64(time.Second))
	if seconds > maxSeconds {
		// Do not retry earlier than the provider requested.
		return 0, false
	}

	return time.Duration(seconds) * time.Second, true
}

// queuedLookupBackoff returns a bounded exponential delay for a retry
// number starting at one.
func queuedLookupBackoff(retry int) time.Duration {
	delay := queuedLookupBaseBackoff
	for i := 1; i < retry && delay < queuedLookupMaxBackoff; i++ {
		delay *= 2
	}
	if delay > queuedLookupMaxBackoff {
		return queuedLookupMaxBackoff
	}
	return delay
}

// waitForQueuedLookupRetry waits for the backoff interval or lifecycle
// cancellation, whichever happens first.
func waitForQueuedLookupRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// lookupQueuedConnection retrieves the latest connection for a queued setup
// pass. It retries transient provider failures and rejects responses that
// cross a disconnect/reconnect lifecycle or session boundary.
func lookupQueuedConnection(
	machinectx *MachineCtx,
	provider models.Provider,
	token string,
	connectionID uuid.UUID,
) (*connections.Connection, uint64, uint64, bool) {
	retries := 0

	for {
		machinectx.setupLock.Lock()

		if machinectx.disconnected {
			machinectx.setupLock.Unlock()
			return nil, 0, 0, false
		}

		lifecycleCtx := machinectx.lifecycleContextLocked()
		lifecycleEpoch := machinectx.lifecycleEpoch
		sessionEpoch := machinectx.sessionEpoch

		machinectx.setupLock.Unlock()

		latestConn, status, err := provider.GetConnectionByID(token, connectionID)

		machinectx.setupLock.Lock()

		if machinectx.disconnected {
			machinectx.setupLock.Unlock()
			return nil, 0, 0, false
		}

		currentLifecycleCtx := machinectx.lifecycleContextLocked()
		stale := lifecycleEpoch != machinectx.lifecycleEpoch ||
			sessionEpoch != machinectx.sessionEpoch ||
			lifecycleCtx.Err() != nil ||
			currentLifecycleCtx.Err() != nil

		if stale {
			// A newer session owns the next setup pass. Discard this response
			// and let this worker fetch the connection for that session.
			machinectx.retryPending = false
			machinectx.setupConfigInvalidated = false
			machinectx.setupLock.Unlock()
			retries = 0
			continue
		}

		// A configuration or mode change invalidates the captured setup inputs.
		// Fetch a fresh provider snapshot before proceeding.
		if machinectx.setupConfigInvalidated {
			machinectx.retryPending = false
			machinectx.setupConfigInvalidated = false
			machinectx.setupLock.Unlock()
			retries = 0
			continue
		}

		// A plain overlapping ConnectAction queues another setup pass.
		// Accept a successful current response and leave retryPending set,
		// so the worker performs that pass after this one.
		if machinectx.retryPending &&
			(err != nil || !isConnectionMeantToBeConnected(latestConn)) {
			machinectx.retryPending = false
			machinectx.setupLock.Unlock()
			retries = 0
			continue
		}

		if err == nil && isConnectionMeantToBeConnected(latestConn) {
			machinectx.setupLock.Unlock()
			return latestConn, lifecycleEpoch, sessionEpoch, true
		}

		if err != nil &&
			isRetryableConnectionLookupStatus(status) &&
			retries < queuedLookupMaxRetries {
			retries++
			delay, canRetry := queuedLookupRetryDelay(status, err, retries)
			machinectx.setupLock.Unlock()

			if !canRetry {
				return nil, 0, 0, false
			}

			// Re-enter the loop after cancellation too: it will distinguish
			// a new connected session from a permanently disconnected one.
			waitForQueuedLookupRetry(lifecycleCtx, delay)
			continue
		}

		machinectx.setupLock.Unlock()
		return nil, 0, 0, false
	}
}

// Execute establishes connection to the Kubernetes cluster and registers MeshSync data handlers.
func (ca *ConnectAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	userUUID, systemID := machines.ResolveUserAndSystemID(ctx)
	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)

	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.").WithSeverity(events.Error)

	machinectx, err := GetMachineCtx(machineCtx, eventBuilder)
	if err != nil {
		eventBuilder.WithMetadata(map[string]interface{}{"error": err})
		return machines.NoOp, eventBuilder.Build(), err
	}
	if provider == nil {
		errProvider := ErrConnectAction(fmt.Errorf("failed to retrieve provider from context"))
		eventBuilder.WithMetadata(map[string]interface{}{"error": errProvider})
		return machines.NoOp, eventBuilder.Build(), errProvider
	}

	token, ok := ctx.Value(models.TokenCtxKey).(string)
	if !ok {
		errToken := ErrConnectAction(fmt.Errorf("failed to retrieve user token"))
		eventBuilder.WithMetadata(map[string]interface{}{"error": errToken})
		return machines.NoOp, eventBuilder.Build(), errToken

	}
	connectionID := uuid.FromStringOrNil(machinectx.K8sContextSnapshot().ConnectionID)
	if connectionID == uuid.Nil {
		errConnection := ErrConnectAction(fmt.Errorf("k8sCtx.ConnectionID is empty or invalid"))
		eventBuilder.WithMetadata(map[string]interface{}{"error": errConnection})
		return machines.NoOp, eventBuilder.Build(), errConnection
	}

	connection, _, err := provider.GetConnectionByID(token, connectionID)
	if err != nil {
		errConnection := ErrConnectAction(err)
		eventBuilder.WithMetadata(map[string]interface{}{"error": errConnection})
		return machines.NoOp, eventBuilder.Build(), errConnection

	}
	if connection == nil {
		errConnection := ErrConnectAction(fmt.Errorf("connection %s not found", connectionID))
		eventBuilder.WithMetadata(map[string]interface{}{"error": errConnection})
		return machines.NoOp, eventBuilder.Build(), errConnection
	}
	if connection.Kind != "kubernetes" {
		errConnection := ErrConnectAction(fmt.Errorf("connection is not of kind kubernetes"))
		eventBuilder.WithMetadata(map[string]interface{}{"error": errConnection})
		return machines.NoOp, eventBuilder.Build(), errConnection
	}
	if machines.IsBackgroundDiscovery(ctx) && isConnectionDisabled(connection) {
		if machinectx.log != nil {
			machinectx.log.Infof("Skipping Kubernetes connection setup for %s: connection status is %s", machinectx.K8sContextSnapshot().Name, connection.Status)
		}
		return machines.Halt, nil, nil
	}

	return startConnectSetup(ctx, machinectx, provider, token, connectionID, connection, userUUID, systemID, true)
}

func startConnectSetup(ctx context.Context, machinectx *MachineCtx, provider models.Provider, token string, connectionID core.Uuid, connection *connections.Connection, userUUID, systemID core.Uuid, clearDisconnected bool) (machines.EventType, *events.Event, error) {
	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.").WithSeverity(events.Error)
	// Resolve the layered controllers configuration for this connection:
	// per-connection override -> server-wide defaults (Settings) -> built-in
	// defaults. The merged document is stashed on the controllers helper so
	// the embedded meshsync run picks up its knobs, and is applied to the
	// cluster after the operator machinery attaches (operator mode).
	mergedControllersConfig, _, errResolve := machinectx.MesheryCtrlsHelper.ResolveControllersConfigForConnection(connection.Metadata)
	controllersConfigResolved := errResolve == nil
	if errResolve != nil {
		// The configuration could not be resolved (the defaults store failed
		// or the stored override is unreadable): connect with layer-free
		// defaults, keep the running configuration and skip the cluster
		// apply below, since the intended configuration is unknown.
		machinectx.log.Error(errResolve)
		mergedControllersConfig = nil
	}

	// The layered document (per-connection override over the server-wide
	// default) outranks the materialized meshsync_deployment_mode cache, so a
	// connection that inherits its mode picks up a changed server-wide default
	// on reconnect instead of replaying the mode it last ran in.
	//
	// TODO:
	// maybe not call to viper here and propagate default value from above,
	// f.e. when machine is created
	meshsyncDeploymentMode := connections.ResolveDeploymentMode(
		mergedControllersConfig,
		connection.Metadata,
		connections.MeshsyncDeploymentModeFromString(viper.GetString("MESHSYNC_DEFAULT_DEPLOYMENT_MODE")),
	).Mode

	preConnectStatus := connection.Status
	if prior, ok := machines.PriorStatusFrom(ctx); ok {
		preConnectStatus = prior
	}

	machinectx.lifecycleLock.Lock()
	if machines.IsBackgroundDiscovery(ctx) && provider.GetProviderType() == models.LocalProviderType {
		applied, _, err := provider.UpdateConnectionStatusIf(token, connectionID, []connections.ConnectionStatus{connection.Status}, connection.Status)
		if err != nil {
			machinectx.lifecycleLock.Unlock()
			errStatus := ErrConnectAction(err)
			eventBuilder.WithMetadata(map[string]interface{}{"error": errStatus})
			return machines.NoOp, eventBuilder.Build(), errStatus
		}
		if !applied {
			machinectx.lifecycleLock.Unlock()
			if machinectx.log != nil {
				machinectx.log.Infof("Skipping Kubernetes connection setup for %s: connection status changed during discovery", machinectx.K8sContextSnapshot().Name)
			}
			return machines.Halt, nil, nil
		}
	}
	machinectx.setupLock.Lock()
	if !clearDisconnected {
		if machinectx.disconnected {
			machinectx.setupLock.Unlock()
			machinectx.lifecycleLock.Unlock()
			return machines.NoOp, nil, nil
		}
		if machinectx.probeSetupStatus != "" {
			preConnectStatus = machinectx.probeSetupStatus
		}
	} else if machines.IsBackgroundDiscovery(ctx) && machinectx.disconnected && connection.Status != connections.NOTFOUND {
		machinectx.setupLock.Unlock()
		machinectx.lifecycleLock.Unlock()
		if machinectx.log != nil {
			machinectx.log.Infof("Skipping Kubernetes connection setup for %s: Kubernetes connection lifecycle is disconnected", machinectx.K8sContextSnapshot().Name)
		}
		return machines.Halt, nil, nil
	}
	prevLifecycleEpoch := machinectx.lifecycleEpoch
	if clearDisconnected {
		machinectx.explicitConnectGen++
		machinectx.probeCommitGen.Add(1)
		machinectx.setDisconnectedLocked(false)
	} else if machinectx.lifecycleCtx == nil || machinectx.lifecycleCtx.Err() != nil {
		machinectx.lifecycleEpoch++
		machinectx.sessionEpoch++
		machinectx.probeCommitGen.Add(1)
		machinectx.resetLifecycleLocked()
	}
	lifecycleBumped := prevLifecycleEpoch != machinectx.lifecycleEpoch
	needsReconnectEpoch := lifecycleBumped || preConnectStatus != connections.CONNECTED
	if !lifecycleBumped && needsReconnectEpoch && !machinectx.setupBumpedEpoch {
		machinectx.sessionEpoch++
	}
	if needsReconnectEpoch {
		machinectx.setupBumpedEpoch = true
	}
	if machinectx.setupInProgress {
		machinectx.retryPending = true
		ctxName := machinectx.K8sContext.Name
		machinectx.setupLock.Unlock()
		machinectx.lifecycleLock.Unlock()
		if machinectx.log != nil {
			machinectx.log.Infof("Kubernetes connection setup already in progress for %s, queued retry after current setup finishes", ctxName)
		}
		return machines.NoOp, nil, nil
	}
	machinectx.probeSetupStatus = ""
	machinectx.setupInProgress = true
	machinectx.setupLock.Unlock()
	machinectx.lifecycleLock.Unlock()

	go func() {
		workerExitedCleanly := false
		defer func() {
			if !workerExitedCleanly {
				machinectx.setupLock.Lock()
				machinectx.setupInProgress = false
				machinectx.setupBumpedEpoch = false
				machinectx.setupLock.Unlock()
			}
		}()

		var (
			queuedLifecycleEpoch uint64
			queuedSessionEpoch   uint64
			hasQueuedLookupEpoch bool
		)

		for {
			var (
				k8sCtx         models.K8sContext
				lifecycleEpoch uint64
				lifecycleCtx   context.Context
				sessionEpoch   uint64
				skipSetup      bool
				shouldExit     bool
			)
			func() {
				machinectx.controllerLock.Lock()
				defer machinectx.controllerLock.Unlock()

				machinectx.setupLock.Lock()
				if machinectx.disconnected {
					machinectx.setupInProgress = false
					machinectx.setupBumpedEpoch = false
					workerExitedCleanly = true
					machinectx.setupLock.Unlock()
					shouldExit = true
					return
				}

				// Snapshot the context for this setup pass: a credential
				// refresh can replace machinectx.K8sContext while setup runs,
				// so every read in this iteration uses one immutable copy
				// instead of re-reading a field that may change mid-setup.
				k8sCtx = machinectx.K8sContext
				lifecycleCtx = machinectx.lifecycleContextLocked()
				sessionEpoch = machinectx.sessionEpoch
				lifecycleEpoch = machinectx.lifecycleEpoch
				if machinectx.setupConfigInvalidated ||
					(hasQueuedLookupEpoch &&
						(queuedLifecycleEpoch != lifecycleEpoch ||
							queuedSessionEpoch != sessionEpoch ||
							lifecycleCtx.Err() != nil)) {
					machinectx.retryPending = true
					machinectx.setupConfigInvalidated = false
					skipSetup = true
					machinectx.setupLock.Unlock()
					return
				}
				hasQueuedLookupEpoch = false
				machinectx.setupBumpedEpoch = false
				machinectx.probeSetupStatus = ""
				ctrlsHelper := machinectx.MesheryCtrlsHelper
				operatorTracker := machinectx.OperatorTracker
				machinectx.setupLock.Unlock()

				if !skipSetup && ctrlsHelper != nil && lifecycleCtx.Err() == nil {
					// SetControllersConfig first: AddCtxControllerHandlers constructs the
					// operator controller handler with the Helm chart version this document
					// resolves to (operator.version), and captures it there.
					attachCtx := models.WithLifecycleContext(ctx, lifecycleCtx)
					ctrlsHelper.AttachClusterAtEpoch(attachCtx, operatorTracker, k8sCtx, mergedControllersConfig, controllersConfigResolved, meshsyncDeploymentMode, sessionEpoch, userUUID, systemID, provider)
					// If a context refresh changed the context ID during attach, schedule
					// another pass so setup converges on the live context.
					machinectx.setupLock.Lock()
					if !machinectx.disconnected && machinectx.K8sContext.ID != k8sCtx.ID {
						machinectx.retryPending = true
					}
					machinectx.setupLock.Unlock()
				}

			}()
			if shouldExit {
				return
			}

			// Operator mode: best-effort apply of the explicitly-set
			// configuration onto the cluster's MeshSync/Broker custom resources
			// and the MeshSync deployment. An empty resolved configuration is
			// applied too: it withdraws previously-applied fields (cleared
			// while the connection was down) and heals drift. Targets that do
			// not exist yet (the operator is still coming up) are skipped, and
			// the settings waiting for them are retried in the background.
			if !skipSetup && meshsyncDeploymentMode == connections.MeshsyncDeploymentModeOperator && controllersConfigResolved && lifecycleCtx.Err() == nil {
				kubeClient, errClient := k8sCtx.GenerateKubeHandler()
				if errClient != nil {
					machinectx.log.Error(ErrConnectAction(errClient))
				} else if lifecycleCtx.Err() == nil {
					prepare := controllersConfigPrepare(machinectx, lifecycleCtx, k8sCtx, mergedControllersConfig, kubeClient)
					// Derive from the connection's lifecycle context so Disconnect/Delete
					// cancels in-flight cluster applies without tying them to the HTTP request.
					// The settings may have been saved again since they were resolved above.
					readSaved := SavedControllersConfig(provider, token, connectionID, machinectx.MesheryCtrlsHelper)
					if _, errApply := machinectx.ApplyControllersConfig(lifecycleCtx, lifecycleCtx, prepare, readSaved, nil); errApply != nil {
						machinectx.log.Error(errApply)
					}
				}
			}

			// Atomic check and exit under setupLock
			machinectx.setupLock.Lock()
			if machinectx.disconnected || !machinectx.retryPending {
				machinectx.retryPending = false
				machinectx.setupInProgress = false
				machinectx.setupBumpedEpoch = false
				workerExitedCleanly = true
				machinectx.setupLock.Unlock()
				return
			}
			machinectx.retryPending = false
			machinectx.setupLock.Unlock()

			// Fetch a fresh provider snapshot and retain the lifecycle/session
			// epochs that own the returned connection metadata.
			var latestConn *connections.Connection
			var lookupLifecycleEpoch, lookupSessionEpoch uint64
			for {
				var ok bool
				latestConn, lookupLifecycleEpoch, lookupSessionEpoch, ok =
					lookupQueuedConnection(machinectx, provider, token, connectionID)
				if ok {
					break
				}
				machinectx.setupLock.Lock()
				if machinectx.disconnected {
					machinectx.retryPending = false
					machinectx.setupInProgress = false
					machinectx.setupBumpedEpoch = false
					workerExitedCleanly = true
					machinectx.setupLock.Unlock()
					return
				}
				if machinectx.retryPending {
					machinectx.retryPending = false
					machinectx.setupLock.Unlock()
					continue
				}
				machinectx.setupInProgress = false
				machinectx.setupBumpedEpoch = false
				workerExitedCleanly = true
				machinectx.setupLock.Unlock()
				if machinectx.log != nil {
					machinectx.log.Infof("Skipping queued Kubernetes connection setup for %s: provider lookup failed or connection is no longer active", k8sCtx.Name)
				}
				return
			}

			connMeta := latestConn.Metadata
			mergedControllersConfig, _, errResolve = machinectx.MesheryCtrlsHelper.ResolveControllersConfigForConnection(connMeta)
			controllersConfigResolved = errResolve == nil
			if errResolve != nil {
				machinectx.log.Error(errResolve)
				mergedControllersConfig = nil
			}
			meshsyncDeploymentMode = connections.ResolveDeploymentMode(
				mergedControllersConfig,
				connMeta,
				connections.MeshsyncDeploymentModeFromString(viper.GetString("MESHSYNC_DEFAULT_DEPLOYMENT_MODE")),
			).Mode
			queuedLifecycleEpoch = lookupLifecycleEpoch
			queuedSessionEpoch = lookupSessionEpoch
			hasQueuedLookupEpoch = true
		}
	}()
	return machines.NoOp, nil, nil
}

func (ca *ConnectAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

// controllersConfigPrepare returns the prepare step of a connect apply. When the
// settings the apply reads differ from the attached ones, it reconciles the
// operator chart version from them, unless the lifecycle has ended. It uses the
// k8sCtx that kubeClient was made from, so the chart and the other settings go to
// the same cluster even if the connection's context was replaced meanwhile.
func controllersConfigPrepare(machinectx *MachineCtx, lifecycleCtx context.Context, k8sCtx models.K8sContext, attached *controllersconfig.MesheryControllersConfig, kubeClient *mesherykube.Client) ControllersConfigPrepareFunc {
	return func(saved *controllersconfig.MesheryControllersConfig) (*mesherykube.Client, error) {
		if reflect.DeepEqual(saved, attached) {
			return kubeClient, nil
		}
		_, _ = machinectx.WithConnectedK8sContext(func(models.K8sContext) error {
			if lifecycleCtx.Err() != nil {
				return nil
			}
			machinectx.MesheryCtrlsHelper.SetControllersConfig(saved)
			if _, _, err := machinectx.MesheryCtrlsHelper.ReconcileOperatorChartVersion(k8sCtx, machinectx.OperatorTracker); err != nil {
				machinectx.log.Error(err)
			}
			return nil
		})
		return kubeClient, nil
	}
}
