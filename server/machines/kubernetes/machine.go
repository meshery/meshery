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
			machines.Register: machines.REGISTERED,
			machines.Connect:  machines.CONNECTED,
			machines.Delete:   machines.DELETED,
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
	K8sContext          models.K8sContext
	MesheryCtrlsHelper  *models.MesheryControllersHelper
	K8sCompRegHelper    *models.ComponentsRegistrationHelper
	EventBroadcaster    *models.Broadcast
	clientset           *kubernetes.Client
	log                 logger.Handler
	OperatorTracker     *models.OperatorTracker
	K8scontextChannel   *models.K8scontextChan
	RegistryManager     *meshmodel.RegistryManager
	ActionMutex         *sync.Mutex
	setupLock           sync.Mutex
	lifecycleLock       sync.Mutex
	setupInProgress     bool
	retryPending        bool
	disconnected        bool
	lifecycleCtx        context.Context
	lifecycleCancel     context.CancelFunc
	deleteCleanupWG     sync.WaitGroup
	detachFromClusterFn func(context.Context, models.K8sContext)
}

// AddDeleteCleanup registers an in-flight asynchronous DeleteAction cleanup worker.
func (m *MachineCtx) AddDeleteCleanup() {
	m.deleteCleanupWG.Add(1)
}

// DoneDeleteCleanup marks an asynchronous DeleteAction cleanup worker as finished.
func (m *MachineCtx) DoneDeleteCleanup() {
	m.deleteCleanupWG.Done()
}

// WaitDeleteCleanup waits for any in-flight asynchronous DeleteAction cleanup workers to finish.
func (m *MachineCtx) WaitDeleteCleanup() {
	m.deleteCleanupWG.Wait()
}

// GetActionMutex returns the mutex serializing heavy cluster side-effects for this
// machine context, lazily initializing it under setupLock if nil. Callers must
// always acquire GetActionMutex before setupLock to prevent lock-order inversions.
func (m *MachineCtx) GetActionMutex() *sync.Mutex {
	m.setupLock.Lock()
	defer m.setupLock.Unlock()
	if m.ActionMutex == nil {
		m.ActionMutex = &sync.Mutex{}
	}
	return m.ActionMutex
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

func (m *MachineCtx) detachFromCluster(detachCtx context.Context, k8sCtx models.K8sContext) {
	m.setupLock.Lock()
	defer m.setupLock.Unlock()
	if !m.disconnected {
		return
	}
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
}

func (m *MachineCtx) detachFromClusterAsync(ctx context.Context, k8sCtx models.K8sContext) {
	detachBaseCtx := context.WithoutCancel(ctx)
	go func() {
		am := m.GetActionMutex()
		am.Lock()
		defer am.Unlock()

		detachCtx, cancelDetach := context.WithTimeout(detachBaseCtx, 30*time.Second)
		defer cancelDetach()
		m.detachFromCluster(detachCtx, k8sCtx)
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
	m.lifecycleLock.Lock()
	defer m.lifecycleLock.Unlock()

	m.setupLock.Lock()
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
	m.setupLock.Unlock()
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
	if machinectx.ActionMutex == nil {
		machinectx.ActionMutex = &sync.Mutex{}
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
