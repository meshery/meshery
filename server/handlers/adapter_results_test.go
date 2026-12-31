package handlers

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
	_events "github.com/meshery/meshkit/utils/events"
	"github.com/meshery/schemas/models/core"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// resultAdapter behaves like the real adapters: it accepts an operation at
// once and sends the result later, only to clients that are subscribed.
type resultAdapter struct {
	meshes.UnimplementedMeshServiceServer
	mu          sync.Mutex
	subscribers map[chan *meshes.EventsResponse]struct{}
	result      *meshes.EventsResponse
	// hold keeps the result back until it is closed.
	hold chan struct{}
	// accepted counts the operations.
	accepted int
	// notReady is how many calls fail before the adapter is up.
	notReady int
	// slow delays a subscription, and replies by twice as long.
	slow time.Duration
	// legacy is an adapter that doesn't confirm subscriptions.
	legacy bool
	// streams counts the calls to StreamEvents.
	streams int
	// onStream, if set, decides when the nth stream subscribes.
	onStream func(n int, subscribe func())
}

func (a *resultAdapter) MeshName(ctx context.Context, _ *meshes.MeshNameRequest) (*meshes.MeshNameResponse, error) {
	time.Sleep(2 * a.slow)
	if !a.legacy {
		if err := grpc.SetHeader(ctx, metadata.Pairs(adapterSubscriptionAckHeader, "true")); err != nil {
			return nil, err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.notReady > 0 {
		a.notReady--
		return nil, status.Error(codes.Unavailable, "starting")
	}
	return &meshes.MeshNameResponse{}, nil
}

func (a *resultAdapter) StreamEvents(_ *meshes.EventsRequest, stream grpc.ServerStreamingServer[meshes.EventsResponse]) error {
	time.Sleep(a.slow)
	ch := make(chan *meshes.EventsResponse, 10)
	a.mu.Lock()
	a.streams++
	n := a.streams
	a.mu.Unlock()
	var ackErr error
	subscribe := func() {
		a.mu.Lock()
		a.subscribers[ch] = struct{}{}
		a.mu.Unlock()
		if !a.legacy {
			ackErr = stream.SendHeader(metadata.Pairs(adapterSubscriptionAckHeader, "true"))
		}
	}
	if a.onStream != nil {
		a.onStream(n, subscribe)
	} else {
		subscribe()
	}
	defer func() {
		a.mu.Lock()
		delete(a.subscribers, ch)
		a.mu.Unlock()
	}()
	if ackErr != nil {
		return ackErr
	}
	for {
		select {
		case event := <-ch:
			if err := stream.Send(event); err != nil {
				return err
			}
		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

func (a *resultAdapter) ApplyOperation(_ context.Context, req *meshes.ApplyRuleRequest) (*meshes.ApplyRuleResponse, error) {
	event := &meshes.EventsResponse{
		OperationId:   req.OperationId,
		EventType:     a.result.EventType,
		Summary:       a.result.Summary,
		Details:       a.result.Details,
		ComponentName: "ISTIO",
	}
	a.mu.Lock()
	a.accepted++
	a.mu.Unlock()
	go func() {
		if a.hold != nil {
			<-a.hold
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		for ch := range a.subscribers {
			ch <- event
		}
	}()
	return &meshes.ApplyRuleResponse{OperationId: req.OperationId}, nil
}

func (a *resultAdapter) acceptedCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.accepted
}

func (a *resultAdapter) subscriberCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.subscribers)
}

// serve starts the adapter on addr and returns its address and a stop function.
func (a *resultAdapter) serve(t *testing.T, addr string) (string, func()) {
	t.Helper()
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	meshes.RegisterMeshServiceServer(srv, a)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return lis.Addr().String(), srv.Stop
}

func newResultAdapter(eventType meshes.EventType, summary string) *resultAdapter {
	return &resultAdapter{
		subscribers: map[chan *meshes.EventsResponse]struct{}{},
		result:      &meshes.EventsResponse{EventType: eventType, Summary: summary, Details: summary},
	}
}

type savedEvent struct {
	event events.Event
	token string
}

type resultSpyProvider struct {
	*models.DefaultLocalProvider
	mu    sync.Mutex
	saved []savedEvent
	// stalledToken makes saves with this token hang until release is closed.
	stalledToken string
	release      chan struct{}
}

func (p *resultSpyProvider) PersistEvent(event events.Event, token string) (models.PersistedEvent, error) {
	if p.stalledToken != "" && token == p.stalledToken {
		<-p.release
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saved = append(p.saved, savedEvent{event: event, token: token})
	return models.PersistedEvent{Event: &event, Disposition: models.EventCreated}, nil
}

func (p *resultSpyProvider) savedEvents() []savedEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]savedEvent(nil), p.saved...)
}

// streamRecorder records an event stream that is read while it is written.
type streamRecorder struct {
	mu   sync.Mutex
	head http.Header
	body strings.Builder
}

func (r *streamRecorder) Header() http.Header { return r.head }
func (r *streamRecorder) WriteHeader(int)     {}
func (r *streamRecorder) Flush()              {}

func (r *streamRecorder) Write(data []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.body.Write(data)
}

func (r *streamRecorder) received(text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Contains(r.body.String(), text)
}

func newResultHandler(t *testing.T) (*Handler, *resultSpyProvider) {
	t.Helper()
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))
	h := &Handler{
		config:            &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("test")},
		log:               newTestLogger(t),
		SystemID:          &systemID,
		EventsBuffer:      _events.NewEventStreamer(),
		adapterOperations: newAdapterOperationOwners(),
	}
	return h, &resultSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
}

func runAdapterOperation(h *Handler, p models.Provider, user *models.User, location string) int {
	form := url.Values{"adapter": {location}, "query": {"istio"}}
	req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/operation", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	ctx = context.WithValue(ctx, models.TokenCtxKey, "token-of-"+user.ID.String())
	ctx = context.WithValue(ctx, models.KubeClustersKey, []models.K8sContext{{
		ID: "c", Name: "c", Cluster: map[string]any{"name": "c"}, Auth: map[string]any{"name": "c"},
	}})
	rec := httptest.NewRecorder()
	pref := &models.Preference{MeshAdapters: []*models.Adapter{{Location: location}}}
	h.MeshOpsHandler(rec, req.WithContext(ctx), pref, user, p)
	return rec.Code
}

func eventually(t *testing.T, what string, timeout time.Duration, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(timeout); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// TestAdapterResultSavedOnce verifies that the result of an operation is saved
// and published exactly once, however many clients have the event stream open.
func TestAdapterResultSavedOnce(t *testing.T) {
	tests := []struct {
		name         string
		streams      int
		eventType    meshes.EventType
		wantSeverity events.EventSeverity
	}{
		{"no stream open", 0, meshes.EventType_INFO, events.Informational},
		{"one stream open", 1, meshes.EventType_INFO, events.Informational},
		{"two streams open", 2, meshes.EventType_INFO, events.Informational},
		{"warning", 0, meshes.EventType_WARN, events.Warning},
		{"failure", 0, meshes.EventType_ERROR, events.Error},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter := newResultAdapter(tt.eventType, "the result")
			adapter.hold = make(chan struct{})
			location, _ := adapter.serve(t, "127.0.0.1:0")
			h, p := newResultHandler(t)
			user := &models.User{ID: uuid.Must(uuid.NewV4())}
			published, unsubscribe := h.config.EventBroadcaster.Subscribe(user.ID)
			defer unsubscribe()

			ctx, cancel := context.WithCancel(context.Background())
			var wg sync.WaitGroup
			defer wg.Wait()
			defer cancel()
			pref := &models.Preference{MeshAdapters: []*models.Adapter{{Location: location}}}
			recorders := make([]*streamRecorder, tt.streams)
			for i := range recorders {
				recorders[i] = &streamRecorder{head: http.Header{}}
				wg.Add(1)
				go func() {
					defer wg.Done()
					req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil).WithContext(ctx)
					h.EventStreamHandler(recorders[i], req, pref, user, p)
				}()
			}
			eventually(t, "streams to subscribe", 5*testTimeout, func() bool { return adapter.subscriberCount() == tt.streams })

			if code := runAdapterOperation(h, p, user, location); code != http.StatusOK {
				t.Fatalf("operation status = %d, want 200", code)
			}
			// The request is over, and its context cancelled, when the result arrives.
			close(adapter.hold)
			// mesheryctl still reads the raw event from the stream. Once every
			// stream has sent it, none of them can still save a duplicate.
			for _, rec := range recorders {
				eventually(t, "the stream to get the result", 5*testTimeout, func() bool { return rec.received("the result") })
			}
			eventually(t, "the result to be published", 5*testTimeout, func() bool { return len(published) > 0 })

			saved := p.savedEvents()
			if len(saved) != 1 {
				t.Fatalf("saved %d events, want 1", len(saved))
			}
			if got := len(published); got != 1 {
				t.Errorf("published %d events, want 1", got)
			}
			got := saved[0]
			if got.event.Severity != tt.wantSeverity {
				t.Errorf("severity = %q, want %q", got.event.Severity, tt.wantSeverity)
			}
			if got.event.Owner == nil || *got.event.Owner != user.ID {
				t.Errorf("saved for user %v, want %v", got.event.Owner, user.ID)
			}
			if tt.eventType != meshes.EventType_INFO && got.event.Metadata["error"] == nil {
				t.Error("saved without the details of the problem")
			}
			if want := "token-of-" + user.ID.String(); got.token != want {
				t.Errorf("saved with token %q, want %q", got.token, want)
			}
		})
	}
}

// TestAdapterResultsShareOneListener verifies that operations of different
// users share one subscription, and each user gets only their own result.
// Adapters never drop a subscriber, so one per operation would pile up there.
func TestAdapterResultsShareOneListener(t *testing.T) {
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
	adapter.hold = make(chan struct{})
	location, _ := adapter.serve(t, "127.0.0.1:0")
	h, p := newResultHandler(t)
	users := []*models.User{{ID: uuid.Must(uuid.NewV4())}, {ID: uuid.Must(uuid.NewV4())}}

	var wg sync.WaitGroup
	for _, user := range users {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runAdapterOperation(h, p, user, location)
		}()
	}
	wg.Wait()
	close(adapter.hold)
	eventually(t, "both results", 5*testTimeout, func() bool { return len(p.savedEvents()) == 2 })

	owners := map[core.Uuid]int{}
	for _, saved := range p.savedEvents() {
		owners[*saved.event.Owner]++
	}
	for _, user := range users {
		if owners[user.ID] != 1 {
			t.Errorf("user %s got %d results, want 1", user.ID, owners[user.ID])
		}
	}
	if got := adapter.subscriberCount(); got != 1 {
		t.Errorf("adapter has %d subscribers, want 1", got)
	}
}

// TestAdapterResultAfterAdapterRestart verifies that results are saved again
// after the adapter restarts.
func TestAdapterResultAfterAdapterRestart(t *testing.T) {
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
	location, stop := adapter.serve(t, "127.0.0.1:0")
	h, p := newResultHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	runAdapterOperation(h, p, user, location)
	eventually(t, "the first result", 5*testTimeout, func() bool { return len(p.savedEvents()) == 1 })

	stop()
	eventually(t, "the listener to notice", 5*testTimeout, func() bool {
		h.adapterResults.mu.Lock()
		defer h.adapterResults.mu.Unlock()
		select {
		case <-h.adapterResults.byLocation[location].attempt.done:
			return false
		default:
			return true
		}
	})
	if code := runAdapterOperation(h, p, user, location); code == http.StatusOK {
		t.Fatal("operation succeeded while the adapter was down")
	}

	adapter.serve(t, location)
	if code := runAdapterOperation(h, p, user, location); code != http.StatusOK {
		t.Fatalf("operation status = %d after the restart, want 200", code)
	}
	eventually(t, "the second result", 5*testTimeout, func() bool { return len(p.savedEvents()) == 2 })
}

// TestAdapterResultWithTwoAddresses verifies that a result is saved once when
// the same adapter is known under two addresses, and so has two listeners.
func TestAdapterResultWithTwoAddresses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, p := newResultHandler(t)
		h.adapterOperations.record("op", adapterOperationOwner{
			userID: uuid.Must(uuid.NewV4()).String(), location: "localhost:10000", provider: p,
		})
		event := &meshes.EventsResponse{OperationId: "op", Summary: "done"}

		h.saveAdapterResult(event, "127.0.0.1:10000")
		synctest.Wait()
		if got := len(p.savedEvents()); got != 0 {
			t.Fatalf("the other address's listener saved %d events, want 0", got)
		}
		h.saveAdapterResult(event, "localhost:10000")
		synctest.Wait()
		if got := len(p.savedEvents()); got != 1 {
			t.Fatalf("saved %d events, want 1", got)
		}
	})
}

// TestAdapterResultWithStalledProvider verifies that a save that hangs doesn't
// hold up the results of other users of the same adapter.
func TestAdapterResultWithStalledProvider(t *testing.T) {
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
	location, _ := adapter.serve(t, "127.0.0.1:0")
	h, p := newResultHandler(t)
	stalled := &models.User{ID: uuid.Must(uuid.NewV4())}
	other := &models.User{ID: uuid.Must(uuid.NewV4())}
	p.stalledToken = "token-of-" + stalled.ID.String()
	p.release = make(chan struct{})

	runAdapterOperation(h, p, stalled, location)
	runAdapterOperation(h, p, other, location)
	eventually(t, "the other user's result", 5*testTimeout, func() bool { return len(p.savedEvents()) == 1 })

	close(p.release)
	eventually(t, "the stalled result", 5*testTimeout, func() bool { return len(p.savedEvents()) == 2 })
}

// TestAdapterResultWhileAdapterStarts verifies that an operation doesn't go
// ahead unheard when the try to subscribe it waited for was too early.
func TestAdapterResultWhileAdapterStarts(t *testing.T) {
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
	adapter.notReady = 1
	adapter.slow = 50 * time.Millisecond
	location, _ := adapter.serve(t, "127.0.0.1:0")
	h, p := newResultHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	runAdapterOperation(h, p, user, location)
	eventually(t, "the result", 5*testTimeout, func() bool { return len(p.savedEvents()) == 1 })
}

// TestAdapterResultWithSlowSubscription verifies that an operation isn't sent
// before the adapter has subscribed the server, even if the adapter already
// replies to other calls.
func TestAdapterResultWithSlowSubscription(t *testing.T) {
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
	acceptedEarly := 0
	adapter.onStream = func(_ int, subscribe func()) {
		// Time for the server to send the operation if it doesn't wait.
		time.Sleep(100 * time.Millisecond)
		acceptedEarly = adapter.acceptedCount()
		subscribe()
	}
	location, _ := adapter.serve(t, "127.0.0.1:0")
	h, p := newResultHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	if code := runAdapterOperation(h, p, user, location); code != http.StatusOK {
		t.Fatalf("operation status = %d, want 200", code)
	}
	eventually(t, "the result", 5*testTimeout, func() bool { return len(p.savedEvents()) == 1 })
	if acceptedEarly != 0 {
		t.Error("the operation was sent before the server was subscribed")
	}
}

// TestAdapterResultWithMissingSubscriptionAck verifies that a confirming
// adapter cannot accept an operation when the stream never confirms its
// subscription within the wait limit.
func TestAdapterResultWithMissingSubscriptionAck(t *testing.T) {
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	adapter.onStream = func(n int, _ func()) {
		if n == 1 {
			close(started)
		}
		<-release
	}
	location, stop := adapter.serve(t, "127.0.0.1:0")
	defer stop()
	h, p := newResultHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	code := make(chan int, 1)
	go func() { code <- runAdapterOperation(h, p, user, location) }()
	select {
	case <-started:
	case <-time.After(5 * testTimeout):
		t.Fatal("timed out waiting for the event stream")
	}

	select {
	case got := <-code:
		if got != http.StatusInternalServerError {
			t.Fatalf("operation status = %d, want 500", got)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("operation did not fail after the subscription acknowledgment timeout")
	}
	if got := adapter.acceptedCount(); got != 0 {
		t.Fatalf("adapter accepted %d operations, want 0", got)
	}
}

// TestAdapterResultAfterReconnect verifies that a late confirmation of a lost
// stream doesn't count for the stream that replaced it.
func TestAdapterResultAfterReconnect(t *testing.T) {
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
	startedA, releaseA, confirmedA := make(chan struct{}), make(chan struct{}), make(chan struct{})
	startedB, releaseB := make(chan struct{}), make(chan struct{})
	adapter.onStream = func(n int, subscribe func()) {
		switch n {
		case 1:
			close(startedA)
			<-releaseA
			subscribe()
			close(confirmedA)
			return
		case 2:
			close(startedB)
		}
		<-releaseB
		subscribe()
	}
	location, stop := adapter.serve(t, "127.0.0.1:0")
	h, p := newResultHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	operation := func() <-chan int {
		code := make(chan int, 1)
		go func() { code <- runAdapterOperation(h, p, user, location) }()
		return code
	}
	wait := func(what string, ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * testTimeout):
			t.Fatalf("timed out waiting for %s", what)
		}
	}

	first := operation()
	wait("stream A", startedA)
	stop()
	if code := <-first; code != http.StatusInternalServerError {
		t.Fatalf("operation status = %d without a subscription, want 500", code)
	}

	adapter.serve(t, location)
	second := operation()
	wait("stream B", startedB)
	close(releaseA)
	wait("the confirmation of stream A", confirmedA)
	select {
	case code := <-second:
		t.Fatalf("operation returned %d before stream B was subscribed", code)
	case <-time.After(100 * time.Millisecond):
	}
	if got := adapter.acceptedCount(); got != 0 {
		t.Fatalf("adapter accepted %d operations before stream B was subscribed", got)
	}

	close(releaseB)
	if code := <-second; code != http.StatusOK {
		t.Fatalf("operation status = %d, want 200", code)
	}
	eventually(t, "the result", 5*testTimeout, func() bool { return len(p.savedEvents()) > 0 })
	if got := len(p.savedEvents()); got != 1 {
		t.Errorf("saved %d events, want 1", got)
	}
}

// TestAdapterResultFromLegacyAdapter verifies that operations still work with
// an adapter that doesn't confirm subscriptions.
func TestAdapterResultFromLegacyAdapter(t *testing.T) {
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
	adapter.legacy = true
	adapter.hold = make(chan struct{})
	location, _ := adapter.serve(t, "127.0.0.1:0")
	h, p := newResultHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	if code := runAdapterOperation(h, p, user, location); code != http.StatusOK {
		t.Fatalf("operation status = %d, want 200", code)
	}
	// Nothing tells the server when it is subscribed, so wait for it here.
	eventually(t, "the subscription", 5*testTimeout, func() bool { return adapter.subscriberCount() == 1 })
	close(adapter.hold)
	eventually(t, "the result", 5*testTimeout, func() bool { return len(p.savedEvents()) == 1 })
}

// TestAdapterOperationWithoutListener verifies that an operation isn't sent
// when its result would be lost.
func TestAdapterOperationWithoutListener(t *testing.T) {
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
	adapter.notReady = 2
	location, _ := adapter.serve(t, "127.0.0.1:0")
	h, p := newResultHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	if code := runAdapterOperation(h, p, user, location); code != http.StatusInternalServerError {
		t.Errorf("operation status = %d, want 500", code)
	}
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	if adapter.accepted != 0 {
		t.Error("the operation was sent to the adapter")
	}
}

// TestAdapterResultListenerRetries verifies that a listener that lost its
// adapter keeps trying while an operation has no result yet, and then stops.
func TestAdapterResultListenerRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const location = "unix:///no-such-adapter.sock"
		h, p := newResultHandler(t)
		h.adapterOperations.record("op", adapterOperationOwner{
			userID: uuid.Must(uuid.NewV4()).String(), location: location, provider: p,
		})
		listening := func() bool {
			h.adapterResults.mu.Lock()
			defer h.adapterResults.mu.Unlock()
			return h.adapterResults.byLocation[location] != nil
		}

		if err := h.listenForAdapterResults(t.Context(), location); err == nil {
			t.Fatal("subscribed to an adapter that doesn't exist")
		}
		time.Sleep(10 * time.Minute)
		if !listening() {
			t.Fatal("stopped while the operation has no result")
		}

		h.saveAdapterResult(&meshes.EventsResponse{OperationId: "op"}, location)
		time.Sleep(10 * time.Minute)
		if listening() {
			t.Fatal("still trying after the operation got its result")
		}
	})
}
