package kubernetes

import (
	"context"
	"sync"
	"time"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	meshmodel "github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/meshkit/utils/kubernetes"
)

// One FSM per connection
// ID of the machine corresponds to ID of the machine.
// Mapping b/w Connection and its associated machine is created if not already exist in ConnectionStateMachineMap.
// Maintenance state is not considered.

func Discovered() machines.State {
	return machines.State{
		Events: machines.Events{
			machines.Register: machines.REGISTERED,
			machines.NotFound: machines.NOTFOUND,
			machines.Delete:   machines.DELETED,
		},
		Action: &DiscoverAction{},
	}
}

func Registered() machines.State {
	return machines.State{
		Events: machines.Events{
			machines.Connect:  machines.CONNECTED,
			machines.NotFound: machines.NOTFOUND,
			machines.Ignore:   machines.IGNORED,
			machines.Delete:   machines.DELETED,
		},
		Action: &RegisterAction{},
	}
}

func Connected() machines.State {
	return machines.State{
		Events: machines.Events{
			machines.Disconnect: machines.DISCONNECTED,
			machines.Delete:     machines.DELETED,
			machines.NotFound:   machines.NOTFOUND,
			machines.Ignore:     machines.IGNORED,
		},
		Action: &ConnectAction{},
	}
}

func Ignored() machines.State {
	return machines.State{
		Events: machines.Events{
			machines.Delete:   machines.DELETED,
			machines.Register: machines.REGISTERED,
		},
		Action: &IgnoreAction{},
	}
}

func Disconnected() machines.State {
	return machines.State{
		Events: machines.Events{
			machines.Connect: machines.CONNECTED,
			machines.Delete:  machines.DELETED,
		},
		Action: &DisconnectAction{},
	}
}

func NotFound() machines.State {
	return machines.State{
		Events: machines.Events{
			machines.Discovery: machines.DISCOVERED,
			machines.Delete:    machines.DELETED,
		},
		Action: &NotFoundAction{},
	}
}

func Delete() machines.State {
	return machines.State{
		Events: machines.Events{
			machines.Delete: machines.DELETED,
		},
		Action: &DeleteAction{},
	}
}

func Initial() machines.State {
	return machines.State{
		Events: machines.Events{
			machines.Discovery:  machines.DISCOVERED,
			machines.Register:   machines.REGISTERED,
			machines.Connect:    machines.CONNECTED,
			machines.Disconnect: machines.DISCONNECTED,
			machines.Ignore:     machines.IGNORED,
			machines.Delete:     machines.DELETED,
			machines.NotFound:   machines.NOTFOUND,
		},
		Action: nil,
	}
}

type MachineCtx struct {
	K8sContext         models.K8sContext
	MesheryCtrlsHelper *models.MesheryControllersHelper
	K8sCompRegHelper   *models.ComponentsRegistrationHelper
	EventBroadcaster   *models.Broadcast
	clientset          *kubernetes.Client
	log                logger.Handler
	OperatorTracker    *models.OperatorTracker
	K8scontextChannel  *models.K8scontextChan
	RegistryManager    *meshmodel.RegistryManager
	setupLock          sync.Mutex
	lifecycleLock      sync.Mutex
	// setupOperationLock serializes complete connection setup operations,
	// including the operator configuration apply, against mode teardown.
	setupOperationLock        sync.Mutex
	setupInProgress           bool
	retryPending              bool
	disconnected              bool
	lifecycleCtx              context.Context
	lifecycleCancel           context.CancelFunc
	lifecycleGeneration       uint64
	detachFromClusterFn       func(context.Context, models.K8sContext)
	beforeDetachFromClusterFn func()
	afterDetachFromClusterFn  func()
}

// resetLifecycleLocked initializes a fresh cancellable lifecycle context under setupLock.
func (m *MachineCtx) resetLifecycleLocked() {
	if m.lifecycleCancel != nil {
		m.lifecycleCancel()
	}
	m.lifecycleCtx, m.lifecycleCancel = context.WithCancel(context.Background())
}

// lifecycleContextLocked returns the current lifecycle context; callers must hold setupLock.
func (m *MachineCtx) lifecycleContextLocked() context.Context {
	if m.disconnected {
		if m.lifecycleCtx == nil {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			m.lifecycleCtx = ctx
			m.lifecycleCancel = nil
		}
		return m.lifecycleCtx
	}
	if m.lifecycleCtx == nil || m.lifecycleCtx.Err() != nil {
		m.resetLifecycleLocked()
	}
	return m.lifecycleCtx
}

// LifecycleContext returns a context that is cancelled when the connection transitions
// to disconnected or deleted.
func (m *MachineCtx) LifecycleContext() context.Context {
	m.setupLock.Lock()
	defer m.setupLock.Unlock()
	return m.lifecycleContextLocked()
}

func (m *MachineCtx) detachFromClusterAsyncForGeneration(
	ctx context.Context,
	k8sCtx models.K8sContext,
	generation uint64,
) {
	detachBaseCtx := context.WithoutCancel(ctx)
	go func() {
		if m.beforeDetachFromClusterFn != nil {
			m.beforeDetachFromClusterFn()
		}
		m.setupLock.Lock()

		defer func() {
			if m.afterDetachFromClusterFn != nil {
				m.afterDetachFromClusterFn()
			}
		}()

		if m.lifecycleGeneration != generation {
			m.setupLock.Unlock()
			return
		}

		defer m.setupLock.Unlock()
		detachCtx, cancelDetach := context.WithTimeout(detachBaseCtx, 30*time.Second)
		defer cancelDetach()
		if m.detachFromClusterFn != nil {
			m.detachFromClusterFn(detachCtx, k8sCtx)
			return
		}
		if m.MesheryCtrlsHelper != nil {
			// Releases this connection's claim on the cluster's Meshery Operator
			// without uninstalling it: the operator is cluster-scoped and other
			// connections may still depend on it.
			m.MesheryCtrlsHelper.DetachFromCluster(detachCtx, m.OperatorTracker, k8sCtx)
		}
	}()
}

// IsSetupInProgress reports whether background connection setup is currently running.
func (m *MachineCtx) IsSetupInProgress() bool {
	m.setupLock.Lock()
	defer m.setupLock.Unlock()
	return m.setupInProgress
}

// IsRetryPending reports whether a connection setup retry has been queued.
func (m *MachineCtx) IsRetryPending() bool {
	m.setupLock.Lock()
	defer m.setupLock.Unlock()
	return m.retryPending
}

// IsDisconnected reports whether the connection has transitioned to disconnected or deleted.
func (m *MachineCtx) IsDisconnected() bool {
	m.setupLock.Lock()
	defer m.setupLock.Unlock()
	return m.disconnected
}

// SetDisconnected updates the connection lifecycle state while serializing
// against cache flushes. Always acquire lifecycleLock before setupLock.
func (m *MachineCtx) SetDisconnected(disconnected bool) {
	m.setDisconnectedAndGetGeneration(disconnected)
}

func (m *MachineCtx) setDisconnectedAndGetGeneration(disconnected bool) uint64 {
	m.lifecycleLock.Lock()
	defer m.lifecycleLock.Unlock()

	m.setupLock.Lock()
	if m.disconnected != disconnected {
		m.lifecycleGeneration++
	}
	m.disconnected = disconnected

	if disconnected {
		m.retryPending = false
		if m.lifecycleCancel != nil {
			m.lifecycleCancel()
			m.lifecycleCancel = nil
		} else if m.lifecycleCtx == nil {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			m.lifecycleCtx = ctx
		}
	} else if m.lifecycleCtx == nil || m.lifecycleCtx.Err() != nil {
		m.resetLifecycleLocked()
	}

	generation := m.lifecycleGeneration
	m.setupLock.Unlock()

	return generation
}

// WithConnectedK8sContext runs fn with a consistent Kubernetes context snapshot
// while preventing the connection from transitioning to disconnected. The
// lifecycle lock is released when fn returns; callers should keep fn limited
// to the operation that must be atomic with respect to disconnect.
func (m *MachineCtx) WithConnectedK8sContext(fn func(models.K8sContext) error) (bool, error) {
	m.lifecycleLock.Lock()
	defer m.lifecycleLock.Unlock()

	m.setupLock.Lock()
	if m.disconnected {
		m.setupLock.Unlock()
		return false, nil
	}
	k8sCtx := m.K8sContext
	m.setupLock.Unlock()

	if fn != nil {
		if err := fn(k8sCtx); err != nil {
			return true, err
		}
	}
	return true, nil
}

// WithSetupOperationLock serializes a complete setup or mode-transition
// operation against the background Kubernetes connection setup worker.
func (m *MachineCtx) WithSetupOperationLock(fn func() error) error {
	m.setupOperationLock.Lock()
	defer m.setupOperationLock.Unlock()

	if fn != nil {
		return fn()
	}

	return nil
}

// WithSetupLock protects the Kubernetes context while the callback executes.
// Callers coordinating a mode transition with connection setup should hold
// WithSetupOperationLock around the larger operation.
func (m *MachineCtx) WithSetupLock(fn func(models.K8sContext) error) (bool, error) {
	m.setupLock.Lock()
	defer m.setupLock.Unlock()

	if m.disconnected {
		return false, nil
	}

	if fn != nil {
		if err := fn(m.K8sContext); err != nil {
			return true, err
		}
	}

	return true, nil
}

// K8sContextSnapshot returns a copy of K8sContext taken under setupLock, so a
// reader outside the setup goroutine does not race a RefreshK8sContext write.
// RefreshK8sContext replaces the whole struct (it never mutates the stored
// value in place), so the copy's scalar fields stay consistent even if a
// refresh lands after the snapshot is taken.
func (m *MachineCtx) K8sContextSnapshot() models.K8sContext {
	m.setupLock.Lock()
	defer m.setupLock.Unlock()
	return m.K8sContext
}

const (
	machineName = "kubernetes"

	// conditionComponent is the component segment of the correlationKey of a
	// Kubernetes connection's conditions, for example
	// meshery-server/k8s-connection/<connectionId>/unreachable.
	conditionComponent = "k8s-connection"
)

// UnreachableConditionKey is the correlationKey of a Kubernetes connection's
// unreachable condition, for code that resolves it without driving the
// connection's machine (deleting the connection).
func UnreachableConditionKey(connectionID core.Uuid) string {
	return models.ConditionKey(conditionComponent, connectionID.String(), machines.ConditionUnreachable)
}

func New(ID string, userID core.Uuid, log logger.Handler) (*machines.StateMachine, error) {
	connectionID, err := uuid.FromString(ID)
	log.Info("initialising K8s machine for connection Id", connectionID)
	if err != nil {
		return nil, machines.ErrInititalizeK8sMachine(err)
	}

	return &machines.StateMachine{
		ID:                 connectionID,
		UserID:             userID,
		Name:               machineName,
		ConditionComponent: conditionComponent,
		PreviousState:      machines.DefaultState,
		InitialState:       machines.InitialState,
		CurrentState:       machines.InitialState,
		Log:                log,
		States: machines.States{
			machines.DISCOVERED:   Discovered(),
			machines.REGISTERED:   Registered(),
			machines.CONNECTED:    Connected(),
			machines.DISCONNECTED: Disconnected(),
			machines.IGNORED:      Ignored(),
			machines.DELETED:      Delete(),
			machines.NOTFOUND:     NotFound(),
			machines.InitialState: Initial(),
		},
	}, nil
}

// AssignInitialCtx initializes the MachineCtx with loggers, client sets, and controller handlers.
func AssignInitialCtx(ctx context.Context, machineCtx interface{}, log logger.Handler) (interface{}, *events.Event, error) {
	userUUID, systemID := machines.ResolveUserAndSystemID(ctx)
	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)

	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("register").FromSystem(systemID).FromOwner(userUUID) // pass userID and systemID in acted upon first pass user id if we can get context then update with connection Id
	machinectx, err := GetMachineCtx(machineCtx, eventBuilder)
	if err != nil {
		return nil, eventBuilder.Build(), err
	}
	// Attach the logger before any action that may log on an error path.
	// AssignClientSetToContext threads machinectx.log into GenerateK8sClientSet,
	// which log.Warn()s when the kube handler cannot be constructed (e.g. the
	// persisted context's API server is unreachable from this machine). A nil
	// logger.Handler there causes an interface-method-on-nil panic.
	machinectx.log = log
	err = AssignClientSetToContext(machinectx, eventBuilder)
	if err != nil {
		return nil, eventBuilder.Build(), err
	}
	AssignControllerHandlers(machinectx, &systemID, provider)
	return machinectx, nil, nil
}
