package models

import (
	"sync"
	"testing"
	"time"

	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
)

type registrationTestProvider struct {
	Provider
}

// TestGetMeshSyncRegistrationQueueLazyInit tests that GetMeshSyncRegistrationQueue
// initializes the queue lazily even if InitMeshSyncRegistrationQueue wasn't called.
func TestGetMeshSyncRegistrationQueueLazyInit(t *testing.T) {
	queue := GetMeshSyncRegistrationQueue()
	if queue == nil {
		t.Fatal("GetMeshSyncRegistrationQueue returned nil")
	}
	if queue.RegChan == nil {
		t.Fatal("RegChan is nil")
	}
}

// TestSendWithNilQueue tests that Send doesn't panic and returns false when called on a nil queue.
func TestSendWithNilQueue(t *testing.T) {
	var nilQueue *MeshSyncRegistrationQueue

	enqueued := nilQueue.Send(MeshSyncRegistrationData{
		Obj: meshsyncmodel.KubernetesResource{},
	})
	if enqueued {
		t.Fatal("expected Send to return false on nil queue")
	}
}

// TestSendWithNilChannel tests that Send doesn't panic and returns false when RegChan is nil.
func TestSendWithNilChannel(t *testing.T) {
	queue := &MeshSyncRegistrationQueue{
		RegChan: nil,
	}

	enqueued := queue.Send(MeshSyncRegistrationData{
		Obj: meshsyncmodel.KubernetesResource{},
	})
	if enqueued {
		t.Fatal("expected Send to return false on nil RegChan")
	}
}

// TestSendWithValidQueue tests that Send works correctly with an available queue.
func TestSendWithValidQueue(t *testing.T) {
	queue := NewMeshSyncRegistrationQueue(5)

	done := make(chan bool)
	go func() {
		enqueued := queue.Send(MeshSyncRegistrationData{
			Obj: meshsyncmodel.KubernetesResource{
				Kind: "Pod",
			},
		})
		done <- enqueued
	}()

	select {
	case data := <-queue.RegChan:
		if data.Obj.Kind != "Pod" {
			t.Errorf("Expected Kind 'Pod', got '%s'", data.Obj.Kind)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("Timeout waiting for data on RegChan")
	}

	enqueued := <-done
	if !enqueued {
		t.Fatal("expected Send to return true on non-full queue")
	}
}

// TestSendNonBlockingWhenQueueFull tests that Send does not block when the queue buffer
// is saturated, dropping the overflow element and returning false immediately.
func TestSendNonBlockingWhenQueueFull(t *testing.T) {
	capacity := 3
	q := NewMeshSyncRegistrationQueue(capacity)

	// Fill the queue to capacity
	for i := 0; i < capacity; i++ {
		enqueued := q.Send(MeshSyncRegistrationData{
			Obj: meshsyncmodel.KubernetesResource{Kind: "Pod"},
		})
		if !enqueued {
			t.Fatalf("expected item %d to be enqueued successfully", i)
		}
	}

	// Channel is now full. Next send MUST drop without blocking and return false.
	start := time.Now()
	enqueued := q.Send(MeshSyncRegistrationData{
		Obj: meshsyncmodel.KubernetesResource{Kind: "OverflowPod"},
	})
	duration := time.Since(start)

	if enqueued {
		t.Fatal("expected Send to return false when queue buffer is full")
	}
	if duration > 100*time.Millisecond {
		t.Fatalf("Send took %v on a full queue; expected non-blocking drop", duration)
	}
	if q.Dropped() != 1 {
		t.Fatalf("expected dropped count 1, got %d", q.Dropped())
	}
}

// TestSendDoesNotLeakGoroutines verifies that concurrent calls to Send on a saturated
// queue never block indefinitely, avoiding unbounded goroutine leaks.
func TestSendDoesNotLeakGoroutines(t *testing.T) {
	capacity := 5
	q := NewMeshSyncRegistrationQueue(capacity)
	const numGoroutines = 50

	var wg sync.WaitGroup
	wg.Add(numGoroutines)

	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			defer wg.Done()
			_ = q.Send(MeshSyncRegistrationData{
				Obj: meshsyncmodel.KubernetesResource{Kind: "Resource"},
			})
		}(i)
	}

	// If Send were blocking unconditionally, unconsumed goroutines would hang
	// and wg.Wait() would timeout. With non-blocking Send, all goroutines finish promptly.
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// All goroutines completed promptly
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for goroutines to complete; Send appears to have blocked indefinitely")
	}
}

// TestNewMeshSyncRegistrationQueueCapacity verifies custom and fallback capacity behavior.
func TestNewMeshSyncRegistrationQueueCapacity(t *testing.T) {
	qDefault := NewMeshSyncRegistrationQueue(0)
	if cap(qDefault.RegChan) != DefaultQueueCapacity {
		t.Fatalf("expected default capacity %d, got %d", DefaultQueueCapacity, cap(qDefault.RegChan))
	}

	qNegative := NewMeshSyncRegistrationQueue(-10)
	if cap(qNegative.RegChan) != DefaultQueueCapacity {
		t.Fatalf("expected default capacity %d, got %d", DefaultQueueCapacity, cap(qNegative.RegChan))
	}

	customCap := 42
	qCustom := NewMeshSyncRegistrationQueue(customCap)
	if cap(qCustom.RegChan) != customCap {
		t.Fatalf("expected custom capacity %d, got %d", customCap, cap(qCustom.RegChan))
	}
}

// TestConcurrentAccess tests that multiple goroutines can safely send and receive from the queue.
func TestConcurrentAccess(t *testing.T) {
	const numGoroutines = 20
	queue := NewMeshSyncRegistrationQueue(numGoroutines)
	done := make(chan bool, numGoroutines)

	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			enqueued := queue.Send(MeshSyncRegistrationData{
				Obj: meshsyncmodel.KubernetesResource{
					Kind: "Test",
				},
			})
			done <- enqueued
		}(i)
	}

	// Drain the channel
	received := 0
	timeout := time.After(2 * time.Second)
	for received < numGoroutines {
		select {
		case <-queue.RegChan:
			received++
		case <-timeout:
			t.Fatalf("Timeout: only received %d/%d messages", received, numGoroutines)
		}
	}

	for i := 0; i < numGoroutines; i++ {
		<-done
	}
}

// TestMeshSyncRegistrationQueueObservability verifies SetLogger and Dropped counter behavior.
func TestMeshSyncRegistrationQueueObservability(t *testing.T) {
	var nilQ *MeshSyncRegistrationQueue
	if nilQ.Dropped() != 0 {
		t.Fatalf("expected 0 dropped for nil queue, got %d", nilQ.Dropped())
	}
	nilQ.SetLogger(nil) // should not panic

	q := NewMeshSyncRegistrationQueue(1)
	q.SetLogger(nil)
	if q.Dropped() != 0 {
		t.Fatalf("expected 0 dropped initially, got %d", q.Dropped())
	}

	q.Send(MeshSyncRegistrationData{Obj: meshsyncmodel.KubernetesResource{Kind: "Pod"}})
	q.Send(MeshSyncRegistrationData{Obj: meshsyncmodel.KubernetesResource{Kind: "Overflow"}})
	if q.Dropped() != 1 {
		t.Fatalf("expected 1 dropped, got %d", q.Dropped())
	}
}

// TestMeshSyncRegistrationQueueCloseIdempotent verifies Close is idempotent,
// marks the queue closed, and causes subsequent Send calls to return false.
func TestMeshSyncRegistrationQueueCloseIdempotent(t *testing.T) {
	var nilQueue *MeshSyncRegistrationQueue
	nilQueue.Close()
	if !nilQueue.IsClosed() {
		t.Fatal("expected nil queue IsClosed to return true")
	}

	q := NewMeshSyncRegistrationQueue(2)
	if q.IsClosed() {
		t.Fatal("expected newly created queue not to be closed")
	}
	if !q.Send(MeshSyncRegistrationData{Obj: meshsyncmodel.KubernetesResource{Kind: "Pod"}}) {
		t.Fatal("expected Send to succeed before Close")
	}

	q.Close()
	q.Close() // idempotent
	if !q.IsClosed() {
		t.Fatal("expected IsClosed to return true after Close")
	}
	if q.Send(MeshSyncRegistrationData{Obj: meshsyncmodel.KubernetesResource{Kind: "Pod"}}) {
		t.Fatal("expected Send to return false after Close")
	}
	if q.Dropped() != 0 {
		t.Fatalf("expected Dropped to remain 0 after Close, got %d", q.Dropped())
	}

	select {
	case item, ok := <-q.RegChan:
		if !ok {
			t.Fatal("expected pre-close item to remain deliverable before channel close")
		}
		if item.Obj.Kind != "Pod" {
			t.Fatalf("expected pre-close item Kind %q, got %q", "Pod", item.Obj.Kind)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for pre-close item from RegChan")
	}

	select {
	case _, ok := <-q.RegChan:
		if ok {
			t.Fatal("expected RegChan to be closed after draining pre-close items")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for RegChan to report closed")
	}
}

// TestMeshSyncRegistrationQueueConcurrentSendAndClose verifies concurrent Send
// and Close calls never panic or race.
func TestMeshSyncRegistrationQueueConcurrentSendAndClose(t *testing.T) {
	q := NewMeshSyncRegistrationQueue(16)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				q.Send(MeshSyncRegistrationData{Obj: meshsyncmodel.KubernetesResource{Kind: "Pod"}})
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		q.Close()
	}()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	deadline := time.After(time.Second)
	select {
	case <-done:
	case <-deadline:
		t.Fatal("timed out waiting for concurrent Send and Close goroutines")
	}
	if !q.IsClosed() {
		t.Fatal("expected queue to be closed")
	}
	for {
		select {
		case _, ok := <-q.RegChan:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for RegChan to close after concurrent Send and Close")
		}
	}
}

// TestNewMeshSyncRegistrationData verifies that handler fields
// are copied into an isolated registration snapshot.
func TestNewMeshSyncRegistrationData(t *testing.T) {
	originalUserID := mustUUID(t)
	originalConnectionID := mustUUID(t)
	updatedUserID := mustUUID(t)
	updatedConnectionID := mustUUID(t)

	originalProvider := &registrationTestProvider{}
	updatedProvider := &registrationTestProvider{}

	handler := &MeshsyncDataHandler{
		Provider:     originalProvider,
		UserID:       originalUserID,
		ConnectionID: originalConnectionID,
		Token:        "original-token",
	}

	obj := meshsyncmodel.KubernetesResource{Kind: "Pod"}

	data := NewMeshSyncRegistrationData(handler, obj)

	// Change the original handler after creating the snapshot.
	handler.Provider = updatedProvider
	handler.UserID = updatedUserID
	handler.ConnectionID = updatedConnectionID
	handler.Token = "updated-token"

	// The snapshot must retain the original values.
	if data.Handler.Provider != originalProvider {
		t.Fatal("expected original provider in snapshot")
	}
	if data.Handler.UserID != originalUserID {
		t.Fatalf("expected original user ID %v, got %v", originalUserID, data.Handler.UserID)
	}
	if data.Handler.ConnectionID != originalConnectionID {
		t.Fatalf("expected original connection ID %v, got %v", originalConnectionID, data.Handler.ConnectionID)
	}
	if data.Handler.Token != "original-token" {
		t.Fatalf("expected original token, got %q", data.Handler.Token)
	}
	if data.Obj.Kind != "Pod" {
		t.Fatalf("expected resource kind Pod, got %q", data.Obj.Kind)
	}
}
