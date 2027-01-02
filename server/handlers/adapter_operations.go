package handlers

import (
	"sync"
	"time"

	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
)

// adapterOperationOwnerTTL is how long the owner of an adapter operation is
// remembered. Adapters report an operation's events while it runs, which takes
// minutes, so a day leaves ample room while keeping the map bounded.
const adapterOperationOwnerTTL = 24 * time.Hour

// adapterOperationOwners remembers which user started each adapter operation.
// Adapters send every event to every subscriber of their event stream, so this
// is what keeps the events of one user's operation from reaching other users.
type adapterOperationOwners struct {
	mu     sync.Mutex
	owners map[string]adapterOperationOwner
	now    func() time.Time
}

type adapterOperationOwner struct {
	userID string
	// location is the adapter address the operation was sent to.
	location string
	// provider and token save the operation's events for the user.
	provider models.Provider
	token    string
	started  time.Time
	// reported is set once the adapter sent a result.
	reported bool
}

func newAdapterOperationOwners() *adapterOperationOwners {
	return &adapterOperationOwners{
		owners: map[string]adapterOperationOwner{},
		now:    time.Now,
	}
}

// record notes who started the operation, and drops expired entries.
func (o *adapterOperationOwners) record(operationID string, owner adapterOperationOwner) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()

	now := o.now()
	for id, other := range o.owners {
		if now.Sub(other.started) > adapterOperationOwnerTTL {
			delete(o.owners, id)
		}
	}
	owner.started = now
	o.owners[operationID] = owner
	// The entry holds the user's token, so don't keep it until the next operation.
	time.AfterFunc(adapterOperationOwnerTTL, func() { o.forget(operationID) })
}

// forget drops an operation that expired or never started.
func (o *adapterOperationOwners) forget(operationID string) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.owners, operationID)
}

// owner returns who started the operation. An unknown or expired operation
// belongs to nobody.
func (o *adapterOperationOwners) owner(operationID string) (adapterOperationOwner, bool) {
	if o == nil {
		return adapterOperationOwner{}, false
	}
	o.mu.Lock()
	defer o.mu.Unlock()

	owner, ok := o.owners[operationID]
	if !ok || o.now().Sub(owner.started) > adapterOperationOwnerTTL {
		return adapterOperationOwner{}, false
	}
	return owner, true
}

// ownedBy reports whether userID started the operation.
func (o *adapterOperationOwners) ownedBy(operationID, userID string) bool {
	owner, ok := o.owner(operationID)
	return ok && owner.userID == userID
}

// markReported notes that the adapter sent a result for the operation.
func (o *adapterOperationOwners) markReported(operationID string) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if owner, ok := o.owners[operationID]; ok {
		owner.reported = true
		o.owners[operationID] = owner
	}
}

// awaitingResult reports whether an operation sent to location has no result.
func (o *adapterOperationOwners) awaitingResult(location string) bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, owner := range o.owners {
		if owner.location == location && !owner.reported && o.now().Sub(owner.started) <= adapterOperationOwnerTTL {
			return true
		}
	}
	return false
}

// forwardAdapterEvent reports whether an adapter event may go to userID. An
// event of an operation goes only to the user who started it. An event without
// an operation ID isn't tied to any user's operation and is forwarded as before.
func forwardAdapterEvent(owners *adapterOperationOwners, event *meshes.EventsResponse, userID string) bool {
	operationID := event.GetOperationId()
	if operationID == "" {
		return true
	}
	return owners.ownedBy(operationID, userID)
}
