package machines

import (
	"sync"

	"github.com/meshery/schemas/models/core"
)

type ConnectionToStateMachineInstanceTracker struct {
	ConnectToInstanceMap map[core.Uuid]*StateMachine
	mx                   sync.RWMutex
}

func (smt *ConnectionToStateMachineInstanceTracker) Get(id core.Uuid) (*StateMachine, bool) {
	if smt == nil {
		return nil, false
	}
	smt.mx.Lock()
	defer smt.mx.Unlock()
	if smt.ConnectToInstanceMap == nil {
		return nil, false
	}
	inst, ok := smt.ConnectToInstanceMap[id]
	return inst, ok
}

func (smt *ConnectionToStateMachineInstanceTracker) Remove(id core.Uuid) {
	if smt == nil {
		return
	}
	smt.mx.Lock()
	defer smt.mx.Unlock()
	if smt.ConnectToInstanceMap == nil {
		return
	}
	delete(smt.ConnectToInstanceMap, id)
}

// CompareAndDelete removes the state machine entry for id only if the currently
// tracked instance matches the expected inst pointer. It returns true if the
// entry was removed, or false if the entry was absent or held a different instance.
func (smt *ConnectionToStateMachineInstanceTracker) CompareAndDelete(id core.Uuid, inst *StateMachine) bool {
	if smt == nil {
		return false
	}
	smt.mx.Lock()
	defer smt.mx.Unlock()
	if smt.ConnectToInstanceMap == nil {
		return false
	}
	if current, ok := smt.ConnectToInstanceMap[id]; ok && current == inst {
		delete(smt.ConnectToInstanceMap, id)
		return true
	}
	return false
}

func (smt *ConnectionToStateMachineInstanceTracker) Add(id core.Uuid, inst *StateMachine) {
	if smt == nil {
		return
	}
	smt.mx.Lock()
	defer smt.mx.Unlock()
	if smt.ConnectToInstanceMap == nil {
		smt.ConnectToInstanceMap = make(map[core.Uuid]*StateMachine)
	}
	smt.ConnectToInstanceMap[id] = inst
}

// Range calls fn for a snapshot of the tracked connection/state-machine
// pairs. Iteration happens over a copy taken under the read lock, so fn may
// safely interact with the tracker or perform slow work.
func (smt *ConnectionToStateMachineInstanceTracker) Range(fn func(id core.Uuid, inst *StateMachine) bool) {
	if smt == nil || fn == nil {
		return
	}
	smt.mx.RLock()
	snapshot := make(map[core.Uuid]*StateMachine, len(smt.ConnectToInstanceMap))
	for id, inst := range smt.ConnectToInstanceMap {
		snapshot[id] = inst
	}
	smt.mx.RUnlock()

	for id, inst := range snapshot {
		if !fn(id, inst) {
			return
		}
	}
}
