package dataloader

import (
	"runtime"
	"time"
)

// SetAddonBeforeDispatch sets a test-only hook invoked at the start of AddonBatchLoader.dispatch
// before snapshotting l.queue.
func SetAddonBeforeDispatch(l *AddonBatchLoader, fn func()) {
	l.mu.Lock()
	l.beforeDispatch = fn
	l.mu.Unlock()
}

// SetControlPlaneBeforeDispatch sets a test-only hook invoked at the start of ControlPlaneBatchLoader.dispatch
// before snapshotting l.queue.
func SetControlPlaneBeforeDispatch(l *ControlPlaneBatchLoader, fn func()) {
	l.mu.Lock()
	l.beforeDispatch = fn
	l.mu.Unlock()
}

// WaitForAddonInFlight blocks until at least count waiters are registered in l.inFlight[clusterID].
func WaitForAddonInFlight(l *AddonBatchLoader, clusterID string, count int) bool {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		n := len(l.inFlight[clusterID])
		l.mu.Unlock()
		if n >= count {
			return true
		}
		runtime.Gosched()
		time.Sleep(100 * time.Microsecond)
	}
	return false
}

// WaitForControlPlaneInFlight blocks until at least count waiters are registered in l.inFlight[clusterID].
func WaitForControlPlaneInFlight(l *ControlPlaneBatchLoader, clusterID string, count int) bool {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		n := len(l.inFlight[clusterID])
		l.mu.Unlock()
		if n >= count {
			return true
		}
		runtime.Gosched()
		time.Sleep(100 * time.Microsecond)
	}
	return false
}

// WaitForAddonQueued blocks until every specified clusterID has at least one waiter in l.queue.
func WaitForAddonQueued(l *AddonBatchLoader, clusterIDs ...string) bool {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		allPresent := true
		for _, cid := range clusterIDs {
			if len(l.queue[cid]) == 0 {
				allPresent = false
				break
			}
		}
		l.mu.Unlock()
		if allPresent {
			return true
		}
		runtime.Gosched()
		time.Sleep(100 * time.Microsecond)
	}
	return false
}

// WaitForControlPlaneQueued blocks until every specified clusterID has at least one waiter in l.queue.
func WaitForControlPlaneQueued(l *ControlPlaneBatchLoader, clusterIDs ...string) bool {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		allPresent := true
		for _, cid := range clusterIDs {
			if len(l.queue[cid]) == 0 {
				allPresent = false
				break
			}
		}
		l.mu.Unlock()
		if allPresent {
			return true
		}
		runtime.Gosched()
		time.Sleep(100 * time.Microsecond)
	}
	return false
}
