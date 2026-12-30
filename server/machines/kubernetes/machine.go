package kubernetes

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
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
			machines.Connect:    machines.CONNECTED,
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
			machines.Discovery:  machines.DISCOVERED,
			machines.Connect:    machines.CONNECTED,
			machines.Disconnect: machines.DISCONNECTED,
			machines.Ignore:     machines.IGNORED,
			machines.Delete:     machines.DELETED,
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
	// controllerLock serializes connect attach and async detach work without
	// holding setupLock across I/O. Lock order: controllerLock -> setupLock,
	// and controllerLock -> MesheryControllersHelper.lifecycleMu.
	controllerLock   sync.Mutex
	lifecycleLock    sync.Mutex
	probeCommitLock  sync.Mutex
	setupInProgress  bool
	setupBumpedEpoch bool
	retryPending     bool
	disconnected     bool
	probeSetupStatus connections.ConnectionStatus
	// True when a mode transition invalidates the worker's captured config.
	setupConfigInvalidated bool
	// lifecycleEpoch increments when a new lifecycle context begins after
	// disconnect/init so a queued detachFromClusterAsyncForEpoch skips teardown
	// if a newer connected epoch has already started.
	lifecycleEpoch      uint64
	sessionEpoch        uint64
	explicitConnectGen  uint64
	probeCommitGen      atomic.Uint64
	lifecycleCtx        context.Context
	lifecycleCancel     context.CancelFunc
	detachFromClusterFn func(context.Context, models.K8sContext)
	detachWG            sync.WaitGroup
	beforeFastPathLock  func()
	stopMeshSyncFn      func(context.Context, string) // hook to record MeshSync handler stops in tests
	lastKnownServerID   *core.Uuid                    // last non-nil server ID, survives a refresh that drops it

	// controllersConfigApplyLock makes applies of the controllers configuration
	// run one after another. The retry and StopControllersConfigRetry never
	// take it.
	controllersConfigApplyLock sync.Mutex

	// controllersConfigRetryLock guards the pending controllers configuration
	// retry. It is not held across I/O or while taking another lock.
	controllersConfigRetryLock     sync.Mutex
	controllersConfigRetry         *controllersConfigRetry
	controllersConfigGeneration    uint64
	controllersConfigRetryInterval time.Duration // tests shorten it, zero means the default
	controllersConfigRetryLimit    time.Duration // tests shorten it, zero means the default
}

// Clientset returns the Kubernetes client associated with this machine context, or nil if unset.
func (m *MachineCtx) Clientset() *kubernetes.Client {
	if m == nil {
		return nil
	}
	m.setupLock.Lock()
	defer m.setupLock.Unlock()
	return m.clientset
}

// SetClientset sets the Kubernetes client on this machine context.
func (m *MachineCtx) SetClientset(c *kubernetes.Client) {
	if m == nil {
		return
	}
	m.setupLock.Lock()
	defer m.setupLock.Unlock()
	m.clientset = c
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

func (m *MachineCtx) detachFromClusterAsync(ctx context.Context, k8sCtx models.K8sContext) {
	m.setupLock.Lock()
	epoch := m.lifecycleEpoch
	m.setupLock.Unlock()
	m.detachFromClusterAsyncForEpoch(ctx, k8sCtx, epoch)
}

func (m *MachineCtx) detachFromClusterAsyncForEpoch(ctx context.Context, k8sCtx models.K8sContext, detachEpoch uint64) {
	detachBaseCtx := context.WithoutCancel(ctx)
	m.detachWG.Add(1)
	go func() {
		defer m.detachWG.Done()
		m.controllerLock.Lock()
		defer m.controllerLock.Unlock()

		m.setupLock.Lock()
		if m.lifecycleEpoch != detachEpoch {
			m.setupLock.Unlock()
			return
		}
		detachFn := m.detachFromClusterFn
		ctrlsHelper := m.MesheryCtrlsHelper
		operatorTracker := m.OperatorTracker
		m.setupLock.Unlock()

		detachCtx, cancelDetach := context.WithTimeout(detachBaseCtx, 30*time.Second)
		defer cancelDetach()
		if detachFn != nil {
			detachFn(detachCtx, k8sCtx)
			return
		}
		if ctrlsHelper != nil {
			// Releases this connection's claim on the cluster's Meshery Operator
			// without uninstalling it: the operator is cluster-scoped and other
			// connections may still depend on it.
			ctrlsHelper.DetachFromCluster(detachCtx, operatorTracker, k8sCtx)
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

func (m *MachineCtx) setDisconnectedLocked(disconnected bool) {
	m.disconnected = disconnected
	if disconnected {
		m.lifecycleEpoch++
		m.probeCommitGen.Add(1)
		m.probeSetupStatus = ""
		m.retryPending = false
		m.setupConfigInvalidated = false
		m.setupBumpedEpoch = false
		if m.lifecycleCancel != nil {
			m.lifecycleCancel()
			m.lifecycleCancel = nil
		} else if m.lifecycleCtx == nil {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			m.lifecycleCtx = ctx
		}
		return
	}
	if m.lifecycleCtx == nil || m.lifecycleCtx.Err() != nil {
		m.lifecycleEpoch++
		m.sessionEpoch++
		m.probeCommitGen.Add(1)
		m.resetLifecycleLocked()
	}
}

func (m *MachineCtx) disconnectForDetach() (models.K8sContext, uint64) {
	m.probeCommitLock.Lock()
	defer m.probeCommitLock.Unlock()

	m.lifecycleLock.Lock()
	defer m.lifecycleLock.Unlock()

	m.setupLock.Lock()
	m.setDisconnectedLocked(true)
	k8sCtx := m.K8sContext
	epoch := m.lifecycleEpoch
	m.setupLock.Unlock()
	return k8sCtx, epoch
}

// SetDisconnected updates the connection lifecycle state while serializing
// against cache flushes. Always acquire lifecycleLock before setupLock.
func (m *MachineCtx) SetDisconnected(disconnected bool) {
	m.probeCommitLock.Lock()
	defer m.probeCommitLock.Unlock()

	m.lifecycleLock.Lock()
	defer m.lifecycleLock.Unlock()

	m.setupLock.Lock()
	m.setDisconnectedLocked(disconnected)
	m.setupLock.Unlock()
}

// WithControllerLock serializes controller attachment, teardown, and
// deployment-mode reconciliation for this Kubernetes machine.
// Acquire this lock before lifecycleLock whenever both are required.
// Callbacks must not recursively acquire controllerLock.
func (m *MachineCtx) WithControllerLock(fn func() error) error {
	m.controllerLock.Lock()
	defer m.controllerLock.Unlock()

	if fn == nil {
		return nil
	}
	return fn()
}

// QueueControllerSetupRetry requests a fresh provider lookup when a controller
// setup worker is already running.
func (m *MachineCtx) QueueControllerSetupRetry() {
	m.setupLock.Lock()
	defer m.setupLock.Unlock()

	if m.setupInProgress {
		m.retryPending = true
		m.setupConfigInvalidated = true
	}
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
