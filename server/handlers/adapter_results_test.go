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
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
	_events "github.com/meshery/meshkit/utils/events"
	"github.com/meshery/schemas/models/core"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// resultAdapter behaves like the real adapters: it accepts an operation at
// once and sends the result later, only to clients that are subscribed.
type resultAdapter struct {
	meshes.UnimplementedMeshServiceServer
	mu          sync.Mutex
	subscribers map[chan *meshes.EventsResponse]struct{}
	result      *meshes.EventsResponse
	// notReady is how many calls fail before the adapter is up.
	notReady int
	// slow delays a subscription, and replies by twice as long.
	slow time.Duration
}

func (a *resultAdapter) MeshName(context.Context, *meshes.MeshNameRequest) (*meshes.MeshNameResponse, error) {
	time.Sleep(2 * a.slow)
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
	a.subscribers[ch] = struct{}{}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.subscribers, ch)
		a.mu.Unlock()
	}()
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
	go func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		for ch := range a.subscribers {
			ch <- event
		}
	}()
	return &meshes.ApplyRuleResponse{OperationId: req.OperationId}, nil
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
}

func (p *resultSpyProvider) PersistEvent(event events.Event, token string) (models.PersistedEvent, error) {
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
	// The request is over, and its context cancelled, before the result arrives.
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
			recorders := make([]*httptest.ResponseRecorder, tt.streams)
			for i := range recorders {
				recorders[i] = httptest.NewRecorder()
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
			eventually(t, "the result to be saved", 5*testTimeout, func() bool { return len(p.savedEvents()) > 0 })
			time.Sleep(200 * time.Millisecond) // let a duplicate show up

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
			if want := "token-of-" + user.ID.String(); got.token != want {
				t.Errorf("saved with token %q, want %q", got.token, want)
			}

			// mesheryctl still reads the raw event from the stream.
			cancel()
			wg.Wait()
			for i, rec := range recorders {
				if !strings.Contains(rec.Body.String(), "the result") {
					t.Errorf("stream %d did not get the result", i)
				}
			}
		})
	}
}

// TestAdapterResultsShareOneListener verifies that operations of different
// users share one subscription, and each user gets only their own result.
// Adapters never drop a subscriber, so one per operation would pile up there.
func TestAdapterResultsShareOneListener(t *testing.T) {
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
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
	eventually(t, "the listener to leave", 5*testTimeout, func() bool { return adapter.subscriberCount() == 0 })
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
	adapter := newResultAdapter(meshes.EventType_INFO, "done")
	location, _ := adapter.serve(t, "127.0.0.1:0")
	h, p := newResultHandler(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	runAdapterOperation(h, p, user, location)
	eventually(t, "the first result", 5*testTimeout, func() bool { return len(p.savedEvents()) == 1 })
	runAdapterOperation(h, p, user, "passthrough:///"+location)
	eventually(t, "the second result", 5*testTimeout, func() bool { return len(p.savedEvents()) >= 2 })
	time.Sleep(200 * time.Millisecond) // let a duplicate show up

	if got := len(p.savedEvents()); got != 2 {
		t.Errorf("saved %d events for 2 operations, want 2", got)
	}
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
