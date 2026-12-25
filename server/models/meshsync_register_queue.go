package models

import (
	"sync"
	"sync/atomic"

	"github.com/meshery/meshkit/logger"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/core"
)

var (
	once              sync.Once
	registrationQueue *MeshSyncRegistrationQueue
)

// DefaultQueueCapacity is the default buffer size for the registration channel.
const DefaultQueueCapacity = 100

// MeshSyncRegistrationQueue holds a channel for queuing Kubernetes resources that are
// eligible to be registered as Meshery connections.
//
// TODO: MeshSync additionally publishes these resources to a broker topic/subject
// (meshsync.registerconnection.queue?); Meshery Server subscribes and performs the
// necessary action.
type MeshSyncRegistrationQueue struct {
	RegChan   chan MeshSyncRegistrationData
	log       logger.Handler
	dropped   int64
	mu        sync.RWMutex
	closed    bool
	closeOnce sync.Once
}

// MeshSyncRegistrationContext is an immutable snapshot of the
// MeshsyncDataHandler fields that registration handling reads after the
// registration is queued.
type MeshSyncRegistrationContext struct {
	Provider     Provider
	UserID       core.Uuid
	ConnectionID core.Uuid
	Token        string
	log          logger.Handler
}

type MeshSyncRegistrationData struct {
	Handler MeshSyncRegistrationContext
	Obj     meshsyncmodel.KubernetesResource
}

// NewMeshSyncRegistrationData snapshots handler's registration fields into a
// MeshSyncRegistrationData. Queued work reads the snapshot instead of the
// handler, so concurrent handler mutation (for example PauseSubscriptions on
// the broker supervisor goroutine) cannot race with registration handling.
func NewMeshSyncRegistrationData(
	handler *MeshsyncDataHandler,
	obj meshsyncmodel.KubernetesResource,
) MeshSyncRegistrationData {
	data := MeshSyncRegistrationData{Obj: obj}
	if handler == nil {
		return data
	}

	data.Handler = MeshSyncRegistrationContext{
		Provider:     handler.Provider,
		UserID:       handler.UserID,
		ConnectionID: handler.ConnectionID,
		Token:        handler.Token,
		log:          handler.log,
	}

	return data
}

// InitMeshSyncRegistrationQueue initializes the registration queue singleton.
func InitMeshSyncRegistrationQueue() {
	initQueue()
}

// GetMeshSyncRegistrationQueue returns the registration queue singleton,
// initializing it if necessary.
func GetMeshSyncRegistrationQueue() *MeshSyncRegistrationQueue {
	initQueue()
	return registrationQueue
}

// NewMeshSyncRegistrationQueue creates a new MeshSyncRegistrationQueue with the specified channel capacity.
func NewMeshSyncRegistrationQueue(capacity int) *MeshSyncRegistrationQueue {
	if capacity <= 0 {
		capacity = DefaultQueueCapacity
	}
	return &MeshSyncRegistrationQueue{
		RegChan: make(chan MeshSyncRegistrationData, capacity),
	}
}

// SetLogger assigns an optional logger to the registration queue for observability.
func (mrq *MeshSyncRegistrationQueue) SetLogger(log logger.Handler) {
	if mrq != nil {
		mrq.log = log
	}
}

// Dropped returns the total number of registration items dropped due to a saturated queue buffer.
func (mrq *MeshSyncRegistrationQueue) Dropped() int64 {
	if mrq == nil {
		return 0
	}
	return atomic.LoadInt64(&mrq.dropped)
}

// initQueue initializes the registration queue exactly once using sync.Once.
func initQueue() {
	once.Do(func() {
		registrationQueue = NewMeshSyncRegistrationQueue(DefaultQueueCapacity)
	})
}

// Close marks the registration queue as closed and closes RegChan exactly once.
// Concurrent Send calls observe the closed state and return false without panicking.
func (mrq *MeshSyncRegistrationQueue) Close() {
	if mrq == nil {
		return
	}
	mrq.closeOnce.Do(func() {
		mrq.mu.Lock()
		mrq.closed = true
		if mrq.RegChan != nil {
			close(mrq.RegChan)
		}
		mrq.mu.Unlock()
	})
}

// IsClosed reports whether the registration queue has been closed.
func (mrq *MeshSyncRegistrationQueue) IsClosed() bool {
	if mrq == nil {
		return true
	}
	mrq.mu.RLock()
	defer mrq.mu.RUnlock()
	return mrq.closed
}

// Send enqueues data into RegChan in a non-blocking manner.
// If mrq is nil, closed, RegChan is nil, or the channel buffer is full, Send returns false
// immediately (incrementing the dropped counter when full) to prevent panics or unbounded goroutine leaks.
func (mrq *MeshSyncRegistrationQueue) Send(data MeshSyncRegistrationData) bool {
	if mrq == nil || mrq.RegChan == nil {
		return false
	}
	mrq.mu.RLock()
	if mrq.closed {
		mrq.mu.RUnlock()
		return false
	}
	var sent bool
	select {
	case mrq.RegChan <- data:
		sent = true
	default:
	}
	mrq.mu.RUnlock()
	if sent {
		return true
	}
	atomic.AddInt64(&mrq.dropped, 1)
	var resName, resNamespace string
	if data.Obj.KubernetesResourceMeta != nil {
		resName = data.Obj.KubernetesResourceMeta.Name
		resNamespace = data.Obj.KubernetesResourceMeta.Namespace
	}
	resKind := data.Obj.Kind
	if resKind == "" {
		resKind = "resource"
	}
	if data.Handler.log != nil {
		data.Handler.log.Warnf("MeshSync registration queue is full (capacity %d); dropping registration event for %s %s/%s", cap(mrq.RegChan), resKind, resNamespace, resName)
	} else if mrq.log != nil {
		mrq.log.Warnf("MeshSync registration queue is full (capacity %d); dropping registration event for %s %s/%s", cap(mrq.RegChan), resKind, resNamespace, resName)
	}
	return false
}
