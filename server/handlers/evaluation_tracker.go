package handlers

import (
	"context"
	"sync"
	"time"

	"github.com/meshery/schemas/models/v1beta1/pattern"
)

// maxConcurrentRelationshipEvaluations caps evaluations started by
// EvaluateRelationshipPolicy that are running at once, including timed-out ones
// that have not yet returned. Other EvaluateDesign callers are not counted. The
// value is a conservative starting point, not a measured limit.
const maxConcurrentRelationshipEvaluations = 8

type evalResult struct {
	resp    pattern.EvaluationResponse
	err     error
	timeout time.Duration
}

// evaluationTracker coalesces concurrent evaluations sharing the same key:
// the first caller runs the evaluation, the rest wait for its result.
type evaluationTracker struct {
	mu       sync.Mutex
	inFlight map[string][]chan evalResult
	slots    chan struct{}
}

func newEvaluationTracker() *evaluationTracker {
	return &evaluationTracker{
		inFlight: make(map[string][]chan evalResult),
		slots:    make(chan struct{}, maxConcurrentRelationshipEvaluations),
	}
}

// acquireSlot waits for room to run an evaluation and gives up when ctx ends.
// Each successful call must be paired with releaseSlot.
func (t *evaluationTracker) acquireSlot(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	select {
	case t.slots <- struct{}{}:
		// select picks at random when both cases are ready, so recheck ctx.
		if err := ctx.Err(); err != nil {
			<-t.slots
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *evaluationTracker) releaseSlot() {
	<-t.slots
}

// acquire returns (leader=true, nil) for the first caller per key (designID);
// subsequent callers get (false, waitCh) and must read one value from waitCh.
func (t *evaluationTracker) acquire(designID string) (leader bool, wait <-chan evalResult) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if _, exists := t.inFlight[designID]; exists {
		ch := make(chan evalResult, 1)
		t.inFlight[designID] = append(t.inFlight[designID], ch)
		return false, ch
	}
	t.inFlight[designID] = nil
	return true, nil
}

// publish broadcasts the result to all waiters. Idempotent: subsequent
// calls for the same key (designID) after the entry is cleared are no-ops.
func (t *evaluationTracker) publish(designID string, result evalResult) {
	t.mu.Lock()
	waiters, ok := t.inFlight[designID]
	if ok {
		delete(t.inFlight, designID)
	}
	t.mu.Unlock()

	for _, ch := range waiters {
		ch <- result
	}
}
