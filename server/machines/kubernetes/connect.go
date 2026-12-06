package kubernetes

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/events"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
	"github.com/spf13/viper"
)

type ConnectAction struct{}

func lockCurrentConnectionTransition(provider models.Provider, expected *connections.Connection) (func(), *connections.Connection, bool) {
	if expected == nil {
		return func() {}, nil, true
	}
	unlock := models.LockConnectionTransition(expected.ID)
	current, _, err := provider.GetConnectionByID("", expected.ID)
	if err != nil || current == nil || !models.SameConnectionTransition(current, expected) {
		unlock()
		return nil, nil, false
	}
	return unlock, current, true
}

// ExecuteOnEntry is a no-op; ConnectAction performs all of its work in Execute.
//
// TODO: Execute On Entry and Exit should not return next eventtype i suppose, look again.
func (ca *ConnectAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

// isConnectionMeantToBeConnected reports whether the connection is in a state
// intended to be active and connected. If the connection transitioned to
// disconnected, deleted, or ignored, queued retries must not execute.
func isConnectionMeantToBeConnected(conn *connections.Connection) bool {
	if conn == nil {
		return false
	}
	switch conn.Status {
	case connections.DISCONNECTED, connections.DELETED, connections.NOTFOUND, connections.IGNORED:
		return false
	default:
		return true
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
	k8sCtx := machinectx.K8sContextSnapshot()
	if transition := machines.ConnectionTransition(ctx); transition != nil && transition.K8sContext != nil {
		k8sCtx = *transition.K8sContext
	}
	connectionID := uuid.FromStringOrNil(k8sCtx.ConnectionID)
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
	transition := machines.ConnectionTransition(ctx)
	if connection.Kind != "kubernetes" && (transition == nil || transition.K8sContext == nil || connection.Kind != "") {
		errConnection := ErrConnectAction(fmt.Errorf("connection is not of kind kubernetes"))
		eventBuilder.WithMetadata(map[string]interface{}{"error": errConnection})
		return machines.NoOp, eventBuilder.Build(), errConnection
	}

	// Resolve the layered controllers configuration for this connection:
	// per-connection override -> server-wide defaults (Settings) -> built-in
	// defaults. The merged document is stashed on the controllers helper so
	// the embedded meshsync run picks up its knobs, and is applied to the
	// cluster after the operator machinery attaches (operator mode).
	resolveConfig := func(connection *connections.Connection) (*controllersconfig.MesheryControllersConfig, connections.MeshsyncDeploymentMode, bool) {
		mergedControllersConfig, _, errResolve := machinectx.MesheryCtrlsHelper.ResolveControllersConfigForConnection(connection.Metadata)
		if errResolve != nil {
			// The defaults store failed (a malformed override alone degrades
			// inside the resolver and still yields the Settings defaults):
			// connect with layer-free defaults and skip the cluster apply
			// below, since the intended configuration is unknown.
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
		mode := connections.ResolveDeploymentMode(
			mergedControllersConfig,
			connection.Metadata,
			connections.MeshsyncDeploymentModeFromString(viper.GetString("MESHSYNC_DEFAULT_DEPLOYMENT_MODE")),
		).Mode
		return mergedControllersConfig, mode, errResolve == nil
	}
	mergedControllersConfig, meshsyncDeploymentMode, controllersConfigResolved := resolveConfig(connection)

	machines.AfterConnectionTransition(ctx, func(accepted *connections.Connection) {
		machinectx.lifecycleLock.Lock()
		machinectx.setupLock.Lock()
		machinectx.setupConnection = accepted
		machinectx.disconnected = false
		if machinectx.lifecycleCtx == nil || machinectx.lifecycleCtx.Err() != nil {
			machinectx.resetLifecycleLocked()
		}
		if machinectx.setupInProgress {
			machinectx.retryPending = true
			ctxName := machinectx.K8sContext.Name
			machinectx.setupLock.Unlock()
			machinectx.lifecycleLock.Unlock()
			if machinectx.log != nil {
				machinectx.log.Infof("Kubernetes connection setup already in progress for %s, queued retry after current setup finishes", ctxName)
			}
			return
		}
		machinectx.setupInProgress = true
		machinectx.setupLock.Unlock()
		machinectx.lifecycleLock.Unlock()

		go func() {
			workerExitedCleanly := false
			defer func() {
				if !workerExitedCleanly {
					machinectx.setupLock.Lock()
					machinectx.setupInProgress = false
					machinectx.setupLock.Unlock()
				}
			}()

			for {
				machinectx.setupLock.Lock()
				if machinectx.disconnected {
					machinectx.retryPending = false
					machinectx.setupInProgress = false
					workerExitedCleanly = true
					machinectx.setupLock.Unlock()
					return
				}

				// Snapshot the context for this setup pass: a credential
				// refresh can replace machinectx.K8sContext while setup runs,
				// so every read in this iteration uses one immutable copy
				// instead of re-reading a field that may change mid-setup.
				k8sCtx := machinectx.K8sContext
				lifecycleCtx := machinectx.lifecycleContextLocked()
				expected := machinectx.setupConnection
				machinectx.setupLock.Unlock()

				cfg, mode, resolved := mergedControllersConfig, meshsyncDeploymentMode, controllersConfigResolved
				if expected != nil && expected != accepted {
					cfg, mode, resolved = resolveConfig(expected)
				}
				beginSetup := func() (func(), *connections.Connection, bool) {
					unlock, current, ok := lockCurrentConnectionTransition(provider, expected)
					if !ok {
						return nil, nil, false
					}
					machinectx.setupLock.Lock()
					if machinectx.disconnected ||
						lifecycleCtx.Err() != nil || (expected != nil && !isConnectionMeantToBeConnected(expected)) {
						machinectx.setupLock.Unlock()
						unlock()
						return nil, nil, false
					}
					return unlock, current, true
				}
				runSetup := func(work func()) bool {
					unlock, _, ok := beginSetup()
					if !ok {
						return false
					}
					defer unlock()
					defer machinectx.setupLock.Unlock()
					work()
					return true
				}
				ctrlHelper := machinectx.MesheryCtrlsHelper
				prepare := func() {
					ctrlHelper.SetControllersConfig(cfg).
						SetMeshsyncDeploymentMode(mode).
						AddCtxControllerHandlers(k8sCtx).
						UpdateOperatorsStatusMap(machinectx.OperatorTracker)
				}
				deploy := func() { ctrlHelper.DeployUndeployedOperators(machinectx.OperatorTracker, k8sCtx) }
				attach := func() { ctrlHelper.AddMeshsyncDataHandlers(ctx, k8sCtx, userUUID, systemID, provider) }
				var attached bool
				if expected == nil {
					attached = runSetup(func() {
						prepare()
						deploy()
						attach()
					})
				} else {
					attached = runSetup(prepare)
					if attached && mode == connections.MeshsyncDeploymentModeOperator {
						attached = ctrlHelper.DeployUndeployedOperatorsForSetup(machinectx.OperatorTracker, k8sCtx, runSetup)
					}
					attached = attached && runSetup(attach)
				}

				// Operator mode: best-effort apply of the explicitly-set
				// configuration onto the cluster's MeshSync/Broker custom resources
				// and the MeshSync deployment. An empty resolved configuration is
				// applied too: it withdraws previously-applied fields (cleared
				// while the connection was down) and heals drift. Targets that do
				// not exist yet (the operator is still coming up) are skipped and
				// re-applied on the next connect or configuration change.
				if attached && mode == connections.MeshsyncDeploymentModeOperator && resolved && lifecycleCtx.Err() == nil {
					if kubeClient, errClient := k8sCtx.GenerateKubeHandler(); errClient != nil {
						machinectx.log.Error(ErrConnectAction(errClient))
					} else if unlock, current, ok := beginSetup(); ok {
						workCtx := lifecycleCtx
						if current != nil {
							workCtx = provider.(*models.DefaultLocalProvider).ConnectionPersister.ConnectionTransitionContext(current)
						}
						applyCtx, cancelApply := context.WithTimeout(workCtx, 2*time.Minute)
						machinectx.setupLock.Unlock()
						unlock()
						if _, errApply := models.ApplyControllersConfigToCluster(applyCtx, machinectx.log, kubeClient, cfg); errApply != nil {
							machinectx.log.Error(errApply)
						}
						cancelApply()
					}
				}

				// Atomic check and exit under setupLock
				machinectx.setupLock.Lock()
				if machinectx.disconnected || !machinectx.retryPending {
					machinectx.retryPending = false
					machinectx.setupInProgress = false
					workerExitedCleanly = true
					machinectx.setupLock.Unlock()
					return
				}
				machinectx.retryPending = false
				local := machinectx.setupConnection != nil
				machinectx.setupLock.Unlock()
				if local {
					continue
				}

				// A retry was queued. Before re-running setup, verify that the
				// connection is still meant to be connected. If it transitioned away
				// (e.g. Disconnect or Delete), abort the queued setup.
				latestConn, _, errConn := provider.GetConnectionByID(token, connectionID)
				if errConn != nil || !isConnectionMeantToBeConnected(latestConn) {
					if machinectx.log != nil {
						machinectx.log.Infof("Skipping queued Kubernetes connection setup for %s: connection is no longer connected", k8sCtx.Name)
					}
					machinectx.setupLock.Lock()
					machinectx.retryPending = false
					machinectx.setupInProgress = false
					workerExitedCleanly = true
					machinectx.setupLock.Unlock()
					return
				}
			}
		}()
	})
	return machines.NoOp, nil, nil
}

func (ca *ConnectAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}
