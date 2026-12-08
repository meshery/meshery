package machines

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetOrInitializeThunderingHerd(t *testing.T) {
	tracker := &ConnectionToStateMachineInstanceTracker{}
	connID, _ := uuid.NewV4()

	initAttempts := 0
	expectedErr := fmt.Errorf("mock initialization failure")

	// initFn will block until we close the barrier, then fail
	barrier := make(chan struct{})
	initFn := func() (*StateMachine, error) {
		initAttempts++
		<-barrier
		return nil, expectedErr
	}

	var wg sync.WaitGroup
	numWaiters := 5

	results := make([]error, numWaiters)

	// Launch multiple concurrent callers
	for i := 0; i < numWaiters; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := tracker.GetOrInitialize(core.Uuid(connID), initFn)
			results[idx] = err
		}(i)
	}

	// Wait a moment to ensure all goroutines are blocked waiting on the same in-flight state
	time.Sleep(100 * time.Millisecond)

	// Unblock the initialization
	close(barrier)

	wg.Wait()

	// Verify that initialization was only attempted ONCE, despite 5 concurrent callers
	if initAttempts != 1 {
		t.Fatalf("expected initialization to be attempted exactly 1 time, got %d", initAttempts)
	}

	// Verify that ALL callers received the exact same error
	for i, err := range results {
		if err != expectedErr {
			t.Errorf("caller %d expected error %v, got %v", i, expectedErr, err)
		}
	}

	// Verify that a SUBSEQUENT call triggers a NEW initialization attempt
	initAttempts = 0
	barrier2 := make(chan struct{})
	close(barrier2) // unblock immediately
	initFnSuccess := func() (*StateMachine, error) {
		initAttempts++
		<-barrier2
		return &StateMachine{}, nil
	}

	inst, err := tracker.GetOrInitialize(core.Uuid(connID), initFnSuccess)
	if err != nil {
		t.Fatalf("expected subsequent initialization to succeed, got error: %v", err)
	}
	if inst == nil {
		t.Fatalf("expected non-nil StateMachine instance")
	}
	if initAttempts != 1 {
		t.Fatalf("expected subsequent initialization to be attempted exactly 1 time, got %d", initAttempts)
	}
}

// TestGetOrInitializePanicYieldsErrorToAllWaiters verifies that if an
// initialization function panics, the panic is safely recovered and converted
// into an error, ensuring that no waiter receives a raw (nil, nil) result and
// that the tracker cleans up in-flight state so subsequent attempts can succeed.
func TestGetOrInitializePanicYieldsErrorToAllWaiters(t *testing.T) {
	tracker := &ConnectionToStateMachineInstanceTracker{}
	connID, _ := uuid.NewV4()

	initAttempts := 0

	barrier := make(chan struct{})
	initFn := func() (*StateMachine, error) {
		initAttempts++
		<-barrier
		panic("simulated fatal panic during initialization")
	}

	var wg sync.WaitGroup
	numWaiters := 5
	results := make([]error, numWaiters)

	for i := 0; i < numWaiters; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			inst, err := tracker.GetOrInitialize(core.Uuid(connID), initFn)
			if inst == nil && err == nil {
				t.Errorf("waiter %d received (nil, nil) after initialization panic", idx)
			}
			results[idx] = err
		}(i)
	}

	time.Sleep(100 * time.Millisecond)
	close(barrier)
	wg.Wait()

	if initAttempts != 1 {
		t.Fatalf("expected initialization to be attempted exactly 1 time, got %d", initAttempts)
	}

	for i, err := range results {
		if err == nil {
			t.Errorf("caller %d expected an error due to panic, got nil", i)
		}
	}

	// Verify that a SUBSEQUENT call triggers a NEW initialization attempt
	initAttempts = 0
	barrier2 := make(chan struct{})
	close(barrier2) // unblock immediately
	initFnSuccess := func() (*StateMachine, error) {
		initAttempts++
		<-barrier2
		return &StateMachine{}, nil
	}

	inst, err := tracker.GetOrInitialize(core.Uuid(connID), initFnSuccess)
	if err != nil {
		t.Fatalf("expected subsequent initialization to succeed, got error: %v", err)
	}
	if inst == nil {
		t.Fatalf("expected non-nil StateMachine instance")
	}
	if initAttempts != 1 {
		t.Fatalf("expected subsequent initialization to be attempted exactly 1 time, got %d", initAttempts)
	}
}

func TestConnectionToStateMachineInstanceTracker_CompareAndDelete(t *testing.T) {
	connID := core.Uuid(uuid.Must(uuid.NewV4()))
	otherConnID := core.Uuid(uuid.Must(uuid.NewV4()))

	tracker := &ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*StateMachine),
	}

	inst1 := &StateMachine{ID: connID}
	inst2 := &StateMachine{ID: connID}

	t.Run("returns false when key not found", func(t *testing.T) {
		removed := tracker.CompareAndDelete(connID, inst1)
		assert.False(t, removed)
	})

	t.Run("returns false and preserves entry when tracked instance does not match", func(t *testing.T) {
		tracker.Add(connID, inst1)

		// Attempt to delete with a different instance pointer
		removed := tracker.CompareAndDelete(connID, inst2)
		assert.False(t, removed, "should not delete when instance pointer does not match")

		// Verify inst1 is still tracked
		got, ok := tracker.Get(connID)
		require.True(t, ok)
		assert.Same(t, inst1, got)
	})

	t.Run("returns true and deletes entry when tracked instance matches", func(t *testing.T) {
		tracker.Add(connID, inst1)
		removed := tracker.CompareAndDelete(connID, inst1)
		assert.True(t, removed, "should delete when instance pointer matches")

		// Verify entry is gone
		_, ok := tracker.Get(connID)
		assert.False(t, ok)
	})

	t.Run("prevents stale teardown from evicting re-imported instance", func(t *testing.T) {
		// 1. Initial machine is registered
		oldMachine := &StateMachine{ID: connID}
		tracker.Add(connID, oldMachine)

		// 2. Start asynchronous teardown of oldMachine
		addDone := make(chan struct{})
		teardownDone := make(chan struct{})
		go func() {
			// Wait until re-import has registered newMachine
			<-addDone
			tracker.CompareAndDelete(connID, oldMachine)
			close(teardownDone)
		}()

		// 3. Re-import registers newMachine before the stale teardown runs
		newMachine := &StateMachine{ID: connID}
		tracker.Add(connID, newMachine)
		close(addDone)

		// Wait for old teardown to complete
		<-teardownDone

		// 4. Verify newMachine survived and was NOT evicted by old teardown
		surviving, ok := tracker.Get(connID)
		require.True(t, ok, "newMachine must still be tracked")
		assert.Same(t, newMachine, surviving, "tracker must still hold newMachine, not nil or oldMachine")
	})

	t.Run("concurrent CompareAndDelete operations are race-free", func(t *testing.T) {
		tracker.Add(otherConnID, inst1)

		var wg sync.WaitGroup
		successCount := 0
		var countMu sync.Mutex

		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if tracker.CompareAndDelete(otherConnID, inst1) {
					countMu.Lock()
					successCount++
					countMu.Unlock()
				}
			}()
		}

		wg.Wait()
		assert.Equal(t, 1, successCount, "exactly one concurrent CompareAndDelete should succeed")
		_, ok := tracker.Get(otherConnID)
		assert.False(t, ok)
	})
}
