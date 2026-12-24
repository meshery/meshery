package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
)

// sseRecorder is an http.ResponseWriter that also satisfies http.Flusher, so
// SubscribeEventsHandler takes its streaming path. Writes are funnelled through
// a safeBuffer because the handler writes from its own goroutine while the test
// reads the captured body.
type sseRecorder struct {
	header    http.Header
	body      *safeBuffer
	readyCh   chan struct{}
	readyOnce sync.Once
	*testFlusher
}

func newSSERecorder(writeCh chan struct{}) *sseRecorder {
	return &sseRecorder{
		header:      make(http.Header),
		body:        &safeBuffer{writeCh: writeCh},
		readyCh:     make(chan struct{}),
		testFlusher: &testFlusher{},
	}
}

func (r *sseRecorder) Header() http.Header         { return r.header }
func (r *sseRecorder) Write(p []byte) (int, error) { return r.body.Write(p) }
func (r *sseRecorder) WriteHeader(int)             { r.readyOnce.Do(func() { close(r.readyCh) }) }

func newEventsTestHandler(t *testing.T) *Handler {
	t.Helper()
	return &Handler{
		config: &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("Events")},
		log:    newTestLogger(t),
	}
}

func TestSubscribeEventsHandler_StreamsPublishedEvent(t *testing.T) {
	h := newEventsTestHandler(t)
	userID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: userID}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx)

	writeCh := make(chan struct{}, 8)
	rec := newSSERecorder(writeCh)

	done := make(chan struct{})
	go func() {
		h.SubscribeEventsHandler(rec, req, nil, user, nil)
		close(done)
	}()

	event := events.NewEvent().
		FromOwner(userID).
		WithCategory("test").
		WithAction("streamed").
		WithSeverity(events.Informational).
		WithDescription("a thing happened").
		Build()

	// The handler subscribes after writing the initial headers, so a single
	// Publish can race the Subscribe. Retry until the framed event lands in the
	// body (or the test times out).
	deadline := time.After(testTimeout)
	for !strings.Contains(rec.body.String(), "a thing happened") {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for event frame; got: %q", rec.body.String())
		default:
		}
		h.config.EventBroadcaster.Publish(userID, event)
		select {
		case <-writeCh:
		case <-time.After(20 * time.Millisecond):
		}
	}

	body := rec.body.String()
	if !strings.Contains(body, "data: ") || !strings.Contains(body, "\n\n") {
		t.Fatalf("event not framed as SSE data message: %q", body)
	}
	if got := rec.header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("handler did not return after context cancellation")
	}
}

func TestSubscribeEventsHandler_StopsOnContextCancellation(t *testing.T) {
	h := newEventsTestHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx)
	rec := newSSERecorder(nil)

	done := make(chan struct{})
	go func() {
		h.SubscribeEventsHandler(rec, req, nil, user, nil)
		close(done)
	}()

	cancel()
	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("handler did not return after context cancellation")
	}
}

func newTestEventWithID(userID uuid.UUID, desc string) *events.Event {
	ev := events.NewEvent().
		FromOwner(userID).
		WithCategory("test").
		WithAction("streamed").
		WithSeverity(events.Informational).
		WithDescription(desc).
		Build()
	ev.ID = uuid.Must(uuid.NewV4())
	return ev
}

func waitForBodyContains(t *testing.T, rec *sseRecorder, writeCh chan struct{}, substr string) {
	t.Helper()
	deadline := time.After(testTimeout)
	for !strings.Contains(rec.body.String(), substr) {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %q in SSE body; got: %q", substr, rec.body.String())
		case <-writeCh:
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestSubscribeEventsHandler_FramesEventID(t *testing.T) {
	h := newEventsTestHandler(t)
	userID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: userID}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx)

	writeCh := make(chan struct{}, 16)
	rec := newSSERecorder(writeCh)

	done := make(chan struct{})
	go func() {
		h.SubscribeEventsHandler(rec, req, nil, user, nil)
		close(done)
	}()

	eventWithID := newTestEventWithID(userID, "with-id-event")
	deadline := time.After(testTimeout)
	for !strings.Contains(rec.body.String(), "with-id-event") {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for event; got: %q", rec.body.String())
		default:
		}
		h.config.EventBroadcaster.Publish(userID, eventWithID)
		select {
		case <-writeCh:
		case <-time.After(20 * time.Millisecond):
		}
	}

	wantIDLine := fmt.Sprintf("id: %s:", eventWithID.ID.String())
	if !strings.Contains(rec.body.String(), wantIDLine) {
		t.Fatalf("expected SSE frame to contain %q, got: %q", wantIDLine, rec.body.String())
	}

	// An event with uuid.Nil ID must omit the `id:` line.
	nilIDEvent := events.NewEvent().
		FromOwner(userID).
		WithCategory("test").
		WithAction("streamed").
		WithSeverity(events.Informational).
		WithDescription("nil-id-event").
		Build()
	nilIDEvent.ID = uuid.Nil
	h.config.EventBroadcaster.Publish(userID, nilIDEvent)
	waitForBodyContains(t, rec, writeCh, "nil-id-event")

	for _, frame := range strings.Split(rec.body.String(), "\n\n") {
		if strings.Contains(frame, "nil-id-event") {
			if strings.Contains(frame, "id: ") {
				t.Fatalf("expected nil-ID event to omit id: line, got frame %q", frame)
			}
			break
		}
	}

	cancel()
	<-done
}

func TestSubscribeEventsHandler_ReplaysMissedEventsOnLastEventID(t *testing.T) {
	h := newEventsTestHandler(t)
	userID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: userID}

	e1 := newTestEventWithID(userID, "event-one")
	e2 := newTestEventWithID(userID, "event-two")
	e3 := newTestEventWithID(userID, "event-three")

	// Published before the client reconnects with Last-Event-ID = e1.ID.
	h.config.EventBroadcaster.Publish(userID, e1)
	h.config.EventBroadcaster.Publish(userID, e2)
	h.config.EventBroadcaster.Publish(userID, e3)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx)
	req.Header.Set("Last-Event-ID", e1.ID.String())

	writeCh := make(chan struct{}, 16)
	rec := newSSERecorder(writeCh)

	done := make(chan struct{})
	go func() {
		h.SubscribeEventsHandler(rec, req, nil, user, nil)
		close(done)
	}()

	waitForBodyContains(t, rec, writeCh, "event-three")

	body := rec.body.String()
	if strings.Contains(body, "event-one") {
		t.Fatalf("did not expect Last-Event-ID anchor event-one to be replayed; got: %q", body)
	}
	idx2 := strings.Index(body, "event-two")
	idx3 := strings.Index(body, "event-three")
	if idx2 == -1 || idx3 == -1 || idx2 >= idx3 {
		t.Fatalf("expected event-two before event-three in replay; got: %q", body)
	}
	if !strings.Contains(body, fmt.Sprintf("id: %s:", e2.ID.String())) ||
		!strings.Contains(body, fmt.Sprintf("id: %s:", e3.ID.String())) {
		t.Fatalf("replayed events missing id: framing; got: %q", body)
	}

	// Subsequent live event still streams after replay.
	e4 := newTestEventWithID(userID, "event-four")
	h.config.EventBroadcaster.Publish(userID, e4)
	waitForBodyContains(t, rec, writeCh, "event-four")

	body = rec.body.String()
	if strings.Index(body, "event-three") >= strings.Index(body, "event-four") {
		t.Fatalf("expected live event-four after replayed event-three; got: %q", body)
	}

	cancel()
	<-done
}

func TestSubscribeEventsHandler_LastEventIDEdgeCases(t *testing.T) {
	cases := []struct {
		name         string
		lastEventID  string
		expectReplay bool
	}{
		{name: "malformed", lastEventID: "not-a-uuid", expectReplay: false},
		{name: "unknown", lastEventID: uuid.Must(uuid.NewV4()).String(), expectReplay: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newEventsTestHandler(t)
			userID := uuid.Must(uuid.NewV4())
			user := &models.User{ID: userID}

			prior := newTestEventWithID(userID, "prior-event")
			h.config.EventBroadcaster.Publish(userID, prior)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx)
			req.Header.Set("Last-Event-ID", tc.lastEventID)

			writeCh := make(chan struct{}, 8)
			rec := newSSERecorder(writeCh)

			done := make(chan struct{})
			go func() {
				h.SubscribeEventsHandler(rec, req, nil, user, nil)
				close(done)
			}()

			// Wait for SubscribeFrom to register the listener before publishing live once.
			select {
			case <-rec.readyCh:
			case <-time.After(testTimeout):
				t.Fatalf("timed out waiting for SSE handler subscription")
			}

			live := newTestEventWithID(userID, "live-event")
			h.config.EventBroadcaster.Publish(userID, live)
			waitForBodyContains(t, rec, writeCh, "live-event")

			hasPrior := strings.Contains(rec.body.String(), "prior-event")
			if hasPrior != tc.expectReplay {
				t.Fatalf("prior-event replay = %v, want %v for %s Last-Event-ID; got: %q",
					hasPrior, tc.expectReplay, tc.name, rec.body.String())
			}

			cancel()
			<-done
		})
	}
}

func TestSubscribeEventsHandler_RepeatedEventIDsReplay(t *testing.T) {
	h := newEventsTestHandler(t)
	userID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: userID}

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	req1 := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx1)
	writeCh1 := make(chan struct{}, 8)
	rec1 := newSSERecorder(writeCh1)

	done1 := make(chan struct{})
	go func() {
		h.SubscribeEventsHandler(rec1, req1, nil, user, nil)
		close(done1)
	}()

	// Wait for SubscribeFrom to register the listener before publishing firstA once.
	select {
	case <-rec1.readyCh:
	case <-time.After(testTimeout):
		t.Fatalf("timed out waiting for SSE handler subscription")
	}

	sharedID := uuid.Must(uuid.NewV4())
	firstA := newTestEventWithID(userID, "first-A")
	firstA.ID = sharedID
	h.config.EventBroadcaster.Publish(userID, firstA)
	waitForBodyContains(t, rec1, writeCh1, "first-A")

	var firstCursor string
	for _, frame := range strings.Split(rec1.body.String(), "\n\n") {
		if strings.Contains(frame, "first-A") {
			for _, line := range strings.Split(frame, "\n") {
				if strings.HasPrefix(line, "id: ") {
					firstCursor = strings.TrimPrefix(line, "id: ")
					break
				}
			}
			break
		}
	}
	if firstCursor == "" {
		t.Fatalf("failed to extract SSE id cursor from first-A frame: %q", rec1.body.String())
	}

	cancel1()
	<-done1

	// Publish B and a second A with the same UUID while the client is disconnected.
	eventB := newTestEventWithID(userID, "event-B")
	secondA := newTestEventWithID(userID, "second-A")
	secondA.ID = sharedID
	h.config.EventBroadcaster.Publish(userID, eventB)
	h.config.EventBroadcaster.Publish(userID, secondA)

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	req2 := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx2)
	req2.Header.Set("Last-Event-ID", firstCursor)
	writeCh2 := make(chan struct{}, 8)
	rec2 := newSSERecorder(writeCh2)

	done2 := make(chan struct{})
	go func() {
		h.SubscribeEventsHandler(rec2, req2, nil, user, nil)
		close(done2)
	}()

	waitForBodyContains(t, rec2, writeCh2, "second-A")
	body := rec2.body.String()
	if strings.Contains(body, "first-A") {
		t.Fatalf("did not expect first-A to be replayed; got: %q", body)
	}
	idxB := strings.Index(body, "event-B")
	idxA2 := strings.Index(body, "second-A")
	if idxB == -1 || idxA2 == -1 || idxB >= idxA2 {
		t.Fatalf("expected event-B before second-A on replay; got: %q", body)
	}

	cancel2()
	<-done2
}

func waitForBodyFlushed(t *testing.T, rec *sseRecorder, substr string) {
	t.Helper()
	deadline := time.After(testTimeout)
	for {
		select {
		case <-rec.flushCh:
			if strings.Contains(rec.body.String(), substr) {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for flushed %q in SSE body; flushes=%d", substr, rec.flushes.Load())
		}
	}
}

func TestSubscribeEventsHandler_BatchesBurstInSingleFlush(t *testing.T) {
	h := newEventsTestHandler(t)
	userID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: userID}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx)

	writeCh := make(chan struct{}, 16)
	rec := newSSERecorder(writeCh)
	rec.flushCh = make(chan struct{}, 32)

	done := make(chan struct{})
	go func() {
		h.SubscribeEventsHandler(rec, req, nil, user, nil)
		close(done)
	}()

	select {
	case <-rec.readyCh:
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for SSE handler subscription")
	}

	const burst = 10
	evs := make([]*events.Event, burst)
	for i := 0; i < burst; i++ {
		evs[i] = newTestEventWithID(userID, fmt.Sprintf("burst-%d", i))
		h.config.EventBroadcaster.Publish(userID, evs[i])
	}

	waitForBodyFlushed(t, rec, fmt.Sprintf("burst-%d", burst-1))

	body := rec.body.String()
	for i, ev := range evs {
		wantID := fmt.Sprintf("id: %s:", ev.ID.String())
		if !strings.Contains(body, wantID) {
			t.Fatalf("event %d missing cursor framing %q", i, wantID)
		}
		if !strings.Contains(body, fmt.Sprintf("burst-%d", i)) {
			t.Fatalf("event %d missing from body", i)
		}
	}

	// 1 header flush + coalesced batch flush(es); well below one flush per event.
	if got := rec.flushes.Load(); got < 2 || got >= burst {
		t.Fatalf("flushes = %d, want in [2, %d) (header + coalesced burst)", got, burst)
	}

	cancel()
	<-done
}

func TestSubscribeEventsHandler_ReplaysBatchInSingleFlush(t *testing.T) {
	h := newEventsTestHandler(t)
	userID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: userID}

	anchor := newTestEventWithID(userID, "anchor")
	h.config.EventBroadcaster.Publish(userID, anchor)
	const replayed = 8
	for i := 0; i < replayed; i++ {
		h.config.EventBroadcaster.Publish(userID, newTestEventWithID(userID, fmt.Sprintf("replay-%d", i)))
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx)
	req.Header.Set("Last-Event-ID", anchor.ID.String())

	writeCh := make(chan struct{}, 16)
	rec := newSSERecorder(writeCh)
	rec.flushCh = make(chan struct{}, 32)

	done := make(chan struct{})
	go func() {
		h.SubscribeEventsHandler(rec, req, nil, user, nil)
		close(done)
	}()

	waitForBodyFlushed(t, rec, fmt.Sprintf("replay-%d", replayed-1))

	// 1 header flush + 1 replay batch flush.
	if got := rec.flushes.Load(); got != 2 {
		t.Fatalf("flushes = %d, want 2 (1 header + 1 replay batch)", got)
	}

	cancel()
	<-done
}

func TestSubscribeEventsHandler_RespectsMaxBatchSize(t *testing.T) {
	h := newEventsTestHandler(t)
	userID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: userID}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx)

	writeCh := make(chan struct{}, 32)
	rec := newSSERecorder(writeCh)
	rec.flushCh = make(chan struct{}, 128)

	done := make(chan struct{})
	go func() {
		h.SubscribeEventsHandler(rec, req, nil, user, nil)
		close(done)
	}()

	select {
	case <-rec.readyCh:
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for SSE handler subscription")
	}

	total := eventStreamMaxBatchSize + 5
	for i := 0; i < total; i++ {
		h.config.EventBroadcaster.Publish(userID, newTestEventWithID(userID, fmt.Sprintf("cap-%d", i)))
	}

	waitForBodyFlushed(t, rec, fmt.Sprintf("cap-%d", total-1))

	// 1 header flush + at least 2 batch flushes (due to maxBatchSize), well below one flush per event.
	if got := rec.flushes.Load(); got < 3 || got >= int32(total) {
		t.Fatalf("flushes = %d, want in [3, %d) (header + bounded batches)", got, total)
	}

	cancel()
	<-done
}

func TestSubscribeEventsHandler_RespectsMaxBatchBytes(t *testing.T) {
	h := newEventsTestHandler(t)
	userID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: userID}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/subscribe", nil).WithContext(ctx)

	writeCh := make(chan struct{}, 16)
	rec := newSSERecorder(writeCh)
	rec.flushCh = make(chan struct{}, 32)

	done := make(chan struct{})
	go func() {
		h.SubscribeEventsHandler(rec, req, nil, user, nil)
		close(done)
	}()

	select {
	case <-rec.readyCh:
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for SSE handler subscription")
	}

	largeDesc := strings.Repeat("x", eventStreamMaxBatchBytes/2)
	for i := 0; i < 3; i++ {
		h.config.EventBroadcaster.Publish(userID, newTestEventWithID(userID, fmt.Sprintf("big-%d-%s", i, largeDesc)))
	}

	waitForBodyFlushed(t, rec, "big-2-")

	body := rec.body.String()
	for i := 0; i < 3; i++ {
		if !strings.Contains(body, fmt.Sprintf("big-%d-", i)) {
			t.Fatalf("missing large event %d in SSE output", i)
		}
	}
	if got := rec.flushes.Load(); got < 3 {
		t.Fatalf("flushes = %d, want >= 3 (header + split byte-cap batches)", got)
	}

	cancel()
	<-done
}
