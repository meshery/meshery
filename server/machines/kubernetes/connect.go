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
	"github.com/spf13/viper"
)

type ConnectAction struct {
	// applyControllersConfigFn allows tests to control the Kubernetes apply
	// phase without bypassing production configuration resolution.
	applyControllersConfigFn func(context.Context, models.K8sContext) error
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
	if connection.Kind != "kubernetes" {
		errConnection := ErrConnectAction(fmt.Errorf("connection is not of kind kubernetes"))
		eventBuilder.WithMetadata(map[string]interface{}{"error": errConnection})
		return machines.NoOp, eventBuilder.Build(), errConnection
	}

	machinectx.lifecycleLock.Lock()
	machinectx.setupLock.Lock()
	if machinectx.disconnected {
		machinectx.lifecycleGeneration++
	}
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
		return machines.NoOp, nil, nil
	}
	machinectx.setupInProgress = true
	machinectx.setupLock.Unlock()
	machinectx.lifecycleLock.Unlock()

	go func() {
		workerExitedCleanly := false
		operationLocked := false
		defer func() {
			if operationLocked {
				machinectx.setupOperationLock.Unlock()
			}
			if !workerExitedCleanly {
				machinectx.setupLock.Lock()
				machinectx.setupInProgress = false
				machinectx.setupLock.Unlock()
			}
		}()

		for {
			machinectx.setupOperationLock.Lock()
			operationLocked = true
			machinectx.setupLock.Lock()
			if machinectx.disconnected {
				machinectx.setupInProgress = false
				workerExitedCleanly = true
				machinectx.setupLock.Unlock()
				machinectx.setupOperationLock.Unlock()
				operationLocked = false
				return
			}
			machinectx.setupLock.Unlock()

			// Fetch the latest connection state for every setup pass.
			latestConn, _, errConn := provider.GetConnectionByID(token, connectionID)
			if errConn != nil {
				machinectx.setupLock.Lock()
				disconnected := machinectx.disconnected
				retryCtx := machinectx.lifecycleContextLocked()
				machinectx.setupLock.Unlock()
				machinectx.setupOperationLock.Unlock()
				operationLocked = false
				if disconnected {
					machinectx.setupLock.Lock()
					machinectx.setupInProgress = false
					workerExitedCleanly = true
					machinectx.setupLock.Unlock()
					return
				}
				if machinectx.log != nil {
					machinectx.log.Warnf("Kubernetes connection lookup failed during setup for %s; retrying: %v", connectionID, errConn)
				}
				if waitForSetupLookupRetry(retryCtx) {
					continue
				}
				machinectx.setupLock.Lock()
				restart := !machinectx.disconnected && machinectx.retryPending
				if restart {
					machinectx.retryPending = false
				} else {
					machinectx.setupInProgress = false
					workerExitedCleanly = true
				}
				machinectx.setupLock.Unlock()
				if restart {
					continue
				}
				return
			}
			if !isConnectionMeantToBeConnected(latestConn) {
				if machinectx.log != nil {
					machinectx.log.Infof(
						"Skipping Kubernetes connection setup for %s: connection is no longer connected",
						connectionID.String(),
					)
				}

				machinectx.setupLock.Lock()
				machinectx.retryPending = false
				machinectx.setupInProgress = false
				workerExitedCleanly = true
				machinectx.setupLock.Unlock()
				machinectx.setupOperationLock.Unlock()
				operationLocked = false
				return
			}

			// Resolve configuration from the latest persisted connection metadata.
			mergedControllersConfig, _, errResolve :=
				machinectx.MesheryCtrlsHelper.ResolveControllersConfigForConnection(latestConn.Metadata)

			controllersConfigResolved := errResolve == nil

			if errResolve != nil {
				if machinectx.log != nil {
					machinectx.log.Error(errResolve)
				}
				mergedControllersConfig = nil
			}

			meshsyncDeploymentMode := connections.ResolveDeploymentMode(
				mergedControllersConfig,
				latestConn.Metadata,
				connections.MeshsyncDeploymentModeFromString(
					viper.GetString("MESHSYNC_DEFAULT_DEPLOYMENT_MODE"),
				),
			).Mode

			machinectx.setupLock.Lock()

			if machinectx.disconnected {
				machinectx.setupInProgress = false
				workerExitedCleanly = true
				machinectx.setupLock.Unlock()
				machinectx.setupOperationLock.Unlock()
				operationLocked = false
				return
			}

			// Snapshot the context for this setup pass: a credential
			// refresh can replace machinectx.K8sContext while setup runs,
			// so every read in this iteration uses one immutable copy
			// instead of re-reading a field that may change mid-setup.
			k8sCtx := machinectx.K8sContext
			lifecycleCtx := machinectx.lifecycleContextLocked()

			// SetControllersConfig first: AddCtxControllerHandlers constructs the
			// operator controller handler with the Helm chart version this document
			// resolves to (operator.version), and captures it there.
			ctrlHelper := machinectx.MesheryCtrlsHelper.
				SetControllersConfig(mergedControllersConfig).
				SetMeshsyncDeploymentMode(meshsyncDeploymentMode).
				AddCtxControllerHandlers(k8sCtx).
				UpdateOperatorsStatusMap(machinectx.OperatorTracker).
				DeployUndeployedOperators(machinectx.OperatorTracker, k8sCtx)

			ctrlHelper.AddMeshsyncDataHandlers(ctx, k8sCtx, userUUID, systemID, provider)
			machinectx.setupLock.Unlock()

			// Operator mode: best-effort apply of the explicitly-set
			// configuration onto the cluster's MeshSync/Broker custom resources
			// and the MeshSync deployment. An empty resolved configuration is
			// applied too: it withdraws previously-applied fields (cleared
			// while the connection was down) and heals drift. Targets that do
			// not exist yet (the operator is still coming up) are skipped and
			// re-applied on the next connect or configuration change.
			if meshsyncDeploymentMode == connections.MeshsyncDeploymentModeOperator &&
				controllersConfigResolved && lifecycleCtx.Err() == nil {

				applyCtx, cancelApply := context.WithTimeout(lifecycleCtx, 2*time.Minute)

				if ca.applyControllersConfigFn != nil {
					if err := ca.applyControllersConfigFn(applyCtx, k8sCtx); err != nil {
						if machinectx.log != nil {
							machinectx.log.Error(err)
						}
					}
				} else {
					kubeClient, errClient := k8sCtx.GenerateKubeHandler()
					if errClient != nil {
						if machinectx.log != nil {
							machinectx.log.Error(ErrConnectAction(errClient))
						}
					} else if lifecycleCtx.Err() == nil {
						if _, errApply := models.ApplyControllersConfigToCluster(
							applyCtx,
							machinectx.log,
							kubeClient,
							mergedControllersConfig,
						); errApply != nil {
							if machinectx.log != nil {
								machinectx.log.Error(errApply)
							}
						}
					}
				}

				cancelApply()
			}

			// Atomic check and exit under setupLock
			machinectx.setupLock.Lock()

			if machinectx.disconnected || !machinectx.retryPending {
				machinectx.retryPending = false
				machinectx.setupInProgress = false
				workerExitedCleanly = true
				machinectx.setupLock.Unlock()
				machinectx.setupOperationLock.Unlock()
				operationLocked = false
				return
			}

			machinectx.retryPending = false
			machinectx.setupLock.Unlock()
			machinectx.setupOperationLock.Unlock()
			operationLocked = false

		}
	}()
	return machines.NoOp, nil, nil
}

func waitForSetupLookupRetry(ctx context.Context) bool {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (ca *ConnectAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}
