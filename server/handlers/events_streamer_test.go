package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	_events "github.com/meshery/meshkit/utils/events"
	"github.com/meshery/schemas/models/core"
	eventv1beta3 "github.com/meshery/schemas/models/v1beta3/event"
	"google.golang.org/grpc"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const testTimeout = time.Second

type markAllEventsReadErrorProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *markAllEventsReadErrorProvider) MarkAllEventsRead(context.Context, string, core.Uuid) error {
	return p.err
}

type updateEventStatusErrorProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *updateEventStatusErrorProvider) UpdateEventStatus(string, core.Uuid, string) error {
	return p.err
}

type testFlusher struct {
	flushes atomic.Int32
	flushCh chan struct{}
}

func (f *testFlusher) Flush() {
	f.flushes.Add(1)
	if f.flushCh != nil {
		select {
		case f.flushCh <- struct{}{}:
		default:
		}
	}
}

type safeBuffer struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	writeCh chan struct{}
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	n, err := b.buf.Write(p)
	if b.writeCh != nil {
		select {
		case b.writeCh <- struct{}{}:
		default:
		}
	}

	return n, err
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func waitForSignal(t *testing.T, ch <-chan struct{}, name string) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(testTimeout):
		t.Fatalf("timed out waiting for %s", name)
	}
}

type testAdapterEventStream struct {
	grpc.ServerStreamingClient[meshes.EventsResponse]
	ctx      context.Context
	event    *meshes.EventsResponse
	received chan struct{}
}

func (s *testAdapterEventStream) Recv() (*meshes.EventsResponse, error) {
	if s.event != nil {
		event := s.event
		s.event = nil
		select {
		case s.received <- struct{}{}:
		default:
		}
		return event, nil
	}
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}

type testAdapterMeshServiceClient struct {
	meshes.MeshServiceClient
	stream grpc.ServerStreamingClient[meshes.EventsResponse]
}

func (c *testAdapterMeshServiceClient) StreamEvents(context.Context, *meshes.EventsRequest, ...grpc.CallOption) (grpc.ServerStreamingClient[meshes.EventsResponse], error) {
	return c.stream, nil
}

func newTestLogger(t *testing.T) logger.Handler {
	t.Helper()

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	return log
}

func TestMarkAllEventsRead(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&events.Event{}); err != nil {
		t.Fatalf("failed to migrate event schema: %v", err)
	}

	userID := uuid.Must(uuid.NewV4())
	seededEvent := events.Event{Owner: &userID, Status: events.Unread}
	if err := db.Create(&seededEvent).Error; err != nil {
		t.Fatalf("failed to seed event: %v", err)
	}

	provider := &models.DefaultLocalProvider{
		EventsPersister: &models.EventsPersister{DB: &database.Handler{DB: db}},
	}
	handler := &Handler{log: newTestLogger(t)}
	req := httptest.NewRequest(http.MethodPost, "/api/events/mark-all-read", nil)
	req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
	recorder := httptest.NewRecorder()

	handler.MarkAllEventsRead(recorder, req, nil, &models.User{ID: userID}, provider)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	var response eventv1beta3.MarkAllEventsReadResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if response.Message == "" {
		t.Error("response message is empty")
	}

	var stored events.Event
	if err := db.First(&stored, "id = ?", seededEvent.ID).Error; err != nil {
		t.Fatalf("failed to load event: %v", err)
	}
	if stored.Status != events.Read {
		t.Errorf("event status = %q, want %q", stored.Status, events.Read)
	}
}

func TestMarkAllEventsReadPropagatesProviderStatus(t *testing.T) {
	tests := []struct {
		name           string
		providerErr    error
		wantStatus     int
		wantRetryAfter string
	}{
		{
			name:        "remote bad request",
			providerErr: models.ErrPost(stderrors.New("bad request"), "mark all events read", http.StatusBadRequest),
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "remote unauthorized",
			providerErr: models.ErrPost(stderrors.New("unauthorized"), "mark all events read", http.StatusUnauthorized),
			wantStatus:  http.StatusUnauthorized,
		},
		{
			name: "remote rate limited",
			providerErr: httputil.WithProviderRetryAfter(
				models.ErrPost(stderrors.New("rate limited"), "mark all events read", http.StatusTooManyRequests),
				"17",
			),
			wantStatus:     http.StatusTooManyRequests,
			wantRetryAfter: "17",
		},
		{
			name:        "local database failure",
			providerErr: stderrors.New("database unavailable"),
			wantStatus:  http.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := &markAllEventsReadErrorProvider{
				DefaultLocalProvider: &models.DefaultLocalProvider{},
				err:                  tc.providerErr,
			}
			handler := &Handler{log: newTestLogger(t)}
			req := httptest.NewRequest(http.MethodPost, "/api/events/mark-all-read", nil)
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			recorder := httptest.NewRecorder()

			handler.MarkAllEventsRead(recorder, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if got := recorder.Header().Get("Retry-After"); got != tc.wantRetryAfter {
				t.Fatalf("Retry-After = %q, want %q", got, tc.wantRetryAfter)
			}
		})
	}
}

func TestMarkAllEventsReadRejectsMissingDependencies(t *testing.T) {
	tests := []struct {
		name     string
		user     *models.User
		provider models.Provider
	}{
		{
			name: "missing provider",
			user: &models.User{ID: uuid.Must(uuid.NewV4())},
		},
		{
			name:     "missing user",
			provider: &models.DefaultLocalProvider{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			handler := &Handler{log: newTestLogger(t)}
			req := httptest.NewRequest(http.MethodPost, "/api/events/mark-all-read", nil)
			recorder := httptest.NewRecorder()

			handler.MarkAllEventsRead(recorder, req, nil, tc.user, tc.provider)

			if recorder.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500; body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestUpdateEventStatusRespondsNotFoundOnlyForMissingEvent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&events.Event{}); err != nil {
		t.Fatalf("failed to migrate event schema: %v", err)
	}
	seeded := events.Event{Status: events.Unread}
	if err := db.Create(&seeded).Error; err != nil {
		t.Fatalf("failed to seed event: %v", err)
	}

	provider := &models.DefaultLocalProvider{
		EventsPersister: &models.EventsPersister{DB: &database.Handler{DB: db}},
	}
	handler := &Handler{log: newTestLogger(t)}

	tests := []struct {
		name       string
		eventID    core.Uuid
		wantStatus int
	}{
		{name: "missing event", eventID: uuid.Must(uuid.NewV4()), wantStatus: http.StatusNotFound},
		{name: "existing event", eventID: seeded.ID, wantStatus: http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id := tc.eventID.String()
			req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/"+id, strings.NewReader(`{"status":"read"}`))
			req = mux.SetURLVars(req, map[string]string{"id": id})
			recorder := httptest.NewRecorder()

			handler.UpdateEventStatus(recorder, req, nil, &models.User{}, provider)

			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
		})
	}
}

func TestUpdateEventStatusPropagatesProviderStatus(t *testing.T) {
	tests := []struct {
		name        string
		providerErr error
		wantStatus  int
	}{
		{
			name:        "remote unauthorized",
			providerErr: models.ErrPost(stderrors.New("unauthorized"), "event status", http.StatusUnauthorized),
			wantStatus:  http.StatusUnauthorized,
		},
		{
			name:        "error without a status",
			providerErr: stderrors.New("database unavailable"),
			wantStatus:  http.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := &updateEventStatusErrorProvider{
				DefaultLocalProvider: &models.DefaultLocalProvider{},
				err:                  tc.providerErr,
			}
			handler := &Handler{log: newTestLogger(t)}
			id := uuid.Must(uuid.NewV4()).String()
			req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/"+id, strings.NewReader(`{"status":"read"}`))
			req = mux.SetURLVars(req, map[string]string{"id": id})
			recorder := httptest.NewRecorder()

			handler.UpdateEventStatus(recorder, req, nil, &models.User{}, provider)

			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
		})
	}
}

func waitForPayload(t *testing.T, ch <-chan []byte, name string) []byte {
	t.Helper()

	select {
	case payload := <-ch:
		return payload
	case <-time.After(testTimeout):
		t.Fatalf("timed out waiting for %s", name)
	}

	panic("unreachable")
}

func assertNoPayload(t *testing.T, ch <-chan []byte, name string) {
	t.Helper()

	select {
	case payload := <-ch:
		t.Fatalf("unexpected payload for %s: %s", name, payload)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestSendStreamEvent(t *testing.T) {
	tests := []struct {
		name        string
		setupCtx    func() (context.Context, context.CancelFunc)
		setupChan   func() chan []byte
		expectSent  bool
		expectValue []byte
	}{
		{
			name: "sends data when receiver is available",
			setupCtx: func() (context.Context, context.CancelFunc) {
				return context.WithCancel(context.Background())
			},
			setupChan: func() chan []byte {
				return make(chan []byte, 1)
			},
			expectSent:  true,
			expectValue: []byte("payload"),
		},
		{
			name: "returns false when context is cancelled",
			setupCtx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, func() {}
			},
			setupChan: func() chan []byte {
				return make(chan []byte)
			},
			expectSent: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := tt.setupCtx()
			defer cancel()

			respChan := tt.setupChan()
			sent := sendStreamEvent(ctx, respChan, []byte("payload"))
			if sent != tt.expectSent {
				t.Fatalf("expected sent=%v, got %v", tt.expectSent, sent)
			}

			if !tt.expectSent {
				return
			}

			select {
			case got := <-respChan:
				if string(got) != string(tt.expectValue) {
					t.Fatalf("expected %q, got %q", tt.expectValue, got)
				}
			case <-time.After(testTimeout):
				t.Fatal("timed out waiting for streamed payload")
			}
		})
	}
}

func TestWriteEventStream_StopsOnContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	log := newTestLogger(t)
	respChan := make(chan []byte, 1)
	flusher := &testFlusher{flushCh: make(chan struct{}, 1)}
	body := &safeBuffer{writeCh: make(chan struct{}, 1)}
	done := make(chan struct{})

	w := &sseRecorder{header: make(http.Header), body: body, testFlusher: flusher}
	go func() {
		writeEventStream(ctx, w, respChan, log, flusher, nil)
		close(done)
	}()

	respChan <- []byte(`{"status":"ok"}`)

	waitForSignal(t, body.writeCh, "stream write")
	waitForSignal(t, flusher.flushCh, "flush")

	if body.String() != "data: {\"status\":\"ok\"}\n\n" {
		t.Fatalf("unexpected stream output: %q", body.String())
	}

	if flusher.flushes.Load() != 1 {
		t.Fatalf("expected flusher to be called once, got %d", flusher.flushes.Load())
	}

	cancel()

	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("writeEventStream did not stop after context cancellation")
	}
}

func TestListenForCoreEvents_StopsBlockedSendOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	log := newTestLogger(t)
	eb := _events.NewEventStreamer()
	respChan := make(chan []byte, 1)
	respChan <- []byte("pre-filled to force a blocked send")
	done := make(chan struct{})
	subscribed := make(chan struct{}, 1)
	subscribe := func(eb *_events.EventStreamer, ch chan interface{}) {
		defaultSubscribeToEventStream(eb, ch)
		subscribed <- struct{}{}
	}

	go func() {
		listenForCoreEvents(ctx, eb, respChan, log, nil, subscribe)
		close(done)
	}()

	waitForSignal(t, subscribed, "event streamer subscription")
	eb.Publish(&meshes.EventsResponse{Summary: "stream event"})
	cancel()

	select {
	case <-done:
	case <-time.After(2 * testTimeout):
		t.Fatal("listenForCoreEvents remained blocked after cancellation")
	}
}

func TestListenForAdapterEvents_StopsBlockedSendOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	log := newTestLogger(t)
	respChan := make(chan []byte, 1)
	respChan <- []byte("pre-filled to force a blocked send")
	stream := &testAdapterEventStream{
		ctx:      ctx,
		event:    &meshes.EventsResponse{Summary: "blocked adapter event"},
		received: make(chan struct{}, 1),
	}
	client := &meshes.MeshClient{
		MClient: &testAdapterMeshServiceClient{stream: stream},
	}
	done := make(chan struct{})
	go func() {
		listenForAdapterEvents(ctx, client, respChan, log, nil, nil, core.Uuid{}, "test-user", nil)
		close(done)
	}()

	waitForSignal(t, stream.received, "adapter event receive")
	select {
	case <-done:
		t.Fatal("adapter listener exited before cancellation despite the full response channel")
	default:
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * testTimeout):
		t.Fatal("listenForAdapterEvents remained blocked after cancellation")
	}
}

func TestListenForCoreEvents_SingleUserReceivesAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	log := newTestLogger(t)
	eb := _events.NewEventStreamer()
	respChan := make(chan []byte, 1)
	done := make(chan struct{})
	subscribed := make(chan struct{}, 1)
	subscribe := func(eb *_events.EventStreamer, ch chan interface{}) {
		defaultSubscribeToEventStream(eb, ch)
		subscribed <- struct{}{}
	}

	go func() {
		listenForCoreEvents(ctx, eb, respChan, log, nil, subscribe)
		close(done)
	}()

	waitForSignal(t, subscribed, "single-user subscription")
	eb.Publish(&meshes.EventsResponse{Summary: "single-user event"})

	payload := waitForPayload(t, respChan, "single-user event")
	if !bytes.Contains(payload, []byte("single-user event")) {
		t.Fatalf("expected streamed payload to contain event summary, got %s", payload)
	}

	cancel()

	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("single-user listener did not stop after cancellation")
	}
}

func TestListenForCoreEvents_MultiUserBroadcast(t *testing.T) {
	log := newTestLogger(t)
	eb := _events.NewEventStreamer()
	respChans := []chan []byte{make(chan []byte, 1), make(chan []byte, 1)}
	done := []chan struct{}{make(chan struct{}), make(chan struct{})}
	subscribed := make(chan struct{}, len(respChans))
	cancels := make([]context.CancelFunc, 0, len(respChans))

	for i := range respChans {
		ctx, cancel := context.WithCancel(context.Background())
		cancels = append(cancels, cancel)

		go func(ctx context.Context, respChan chan []byte, done chan struct{}) {
			listenForCoreEvents(ctx, eb, respChan, log, nil, func(eb *_events.EventStreamer, ch chan interface{}) {
				defaultSubscribeToEventStream(eb, ch)
				subscribed <- struct{}{}
			})
			close(done)
		}(ctx, respChans[i], done[i])
	}

	for i := 0; i < len(respChans); i++ {
		waitForSignal(t, subscribed, "multi-user subscription")
	}

	eb.Publish(&meshes.EventsResponse{Summary: "broadcast event"})

	for i, respChan := range respChans {
		payload := waitForPayload(t, respChan, "multi-user event")
		if !bytes.Contains(payload, []byte("broadcast event")) {
			t.Fatalf("listener %d did not receive broadcast payload: %s", i, payload)
		}
	}

	for _, cancel := range cancels {
		cancel()
	}

	for i, doneChan := range done {
		select {
		case <-doneChan:
		case <-time.After(testTimeout):
			t.Fatalf("listener %d did not stop after cancellation", i)
		}
	}
}

func TestListenForCoreEvents_MultiUserBlockedSendsExitOnCancellation(t *testing.T) {
	log := newTestLogger(t)
	eb := _events.NewEventStreamer()
	const listeners = 3
	subscribed := make(chan struct{}, listeners)
	done := make([]chan struct{}, 0, listeners)
	cancels := make([]context.CancelFunc, 0, listeners)

	for range listeners {
		ctx, cancel := context.WithCancel(context.Background())
		respChan := make(chan []byte, 1)
		respChan <- []byte("pre-filled")
		doneChan := make(chan struct{})
		done = append(done, doneChan)
		cancels = append(cancels, cancel)

		go func(ctx context.Context, respChan chan []byte, done chan struct{}) {
			listenForCoreEvents(ctx, eb, respChan, log, nil, func(eb *_events.EventStreamer, ch chan interface{}) {
				defaultSubscribeToEventStream(eb, ch)
				subscribed <- struct{}{}
			})
			close(done)
		}(ctx, respChan, doneChan)
	}

	for range listeners {
		waitForSignal(t, subscribed, "blocked-send listener subscription")
	}

	eb.Publish(&meshes.EventsResponse{Summary: "blocked event"})

	for _, cancel := range cancels {
		cancel()
	}

	for i, doneChan := range done {
		select {
		case <-doneChan:
		case <-time.After(2 * testTimeout):
			t.Fatalf("blocked listener %d remained stuck after cancellation", i)
		}
	}
}

func TestListenForCoreEvents_UnsubscribesOnExit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	log := newTestLogger(t)
	eb := _events.NewEventStreamer()
	respChan := make(chan []byte, 1)
	done := make(chan struct{})
	subscribed := make(chan struct{}, 1)
	var subscribedChannel chan interface{}
	subscribe := func(eb *_events.EventStreamer, ch chan interface{}) {
		subscribedChannel = ch
		defaultSubscribeToEventStream(eb, ch)
		subscribed <- struct{}{}
	}

	go func() {
		listenForCoreEvents(ctx, eb, respChan, log, nil, subscribe)
		close(done)
	}()

	waitForSignal(t, subscribed, "unsubscribe test subscription")
	cancel()

	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("listener did not stop after cancellation")
	}

	eb.Publish(&meshes.EventsResponse{Summary: "post-cancel event"})

	select {
	case payload := <-subscribedChannel:
		t.Fatalf("unsubscribed channel unexpectedly received payload: %#v", payload)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestListenForCoreEvents_IgnoresUnexpectedPayloads(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	log := newTestLogger(t)
	eb := _events.NewEventStreamer()
	respChan := make(chan []byte, 1)
	done := make(chan struct{})
	subscribed := make(chan struct{}, 1)

	go func() {
		listenForCoreEvents(ctx, eb, respChan, log, nil, func(eb *_events.EventStreamer, ch chan interface{}) {
			defaultSubscribeToEventStream(eb, ch)
			subscribed <- struct{}{}
		})
		close(done)
	}()

	waitForSignal(t, subscribed, "edge-case subscription")
	eb.Publish("not a mesh event")
	assertNoPayload(t, respChan, "unexpected payload")

	eb.Publish(&meshes.EventsResponse{Summary: "valid event"})
	payload := waitForPayload(t, respChan, "valid edge-case event")
	if !bytes.Contains(payload, []byte("valid event")) {
		t.Fatalf("expected valid event payload after ignored message, got %s", payload)
	}

	cancel()

	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("edge-case listener did not stop after cancellation")
	}
}

// TestEventStreamHandler_FlushesHeadersBeforeFirstEvent verifies that the stream
// opens right away. A client doesn't see the response until the headers are
// sent, so without the flush mesheryctl adapter would wait with no timer running
// until an adapter sent its first event.
func TestEventStreamHandler_FlushesHeadersBeforeFirstEvent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	h := &Handler{log: newTestLogger(t), EventsBuffer: _events.NewEventStreamer()}
	req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	h.EventStreamHandler(rec, req, &models.Preference{}, nil, nil)

	if !rec.Flushed {
		t.Error("expected the response headers to be flushed before any event")
	}
	if got := rec.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("expected content type text/event-stream, got %q", got)
	}
}

// eventsSpyProvider mocks models.Provider to inspect event handling invocations and record arguments.
type eventsSpyProvider struct {
	*models.DefaultLocalProvider
	getEventsCalled          atomic.Bool
	getEventTypesCalled      atomic.Bool
	updateEventStatusCalled  atomic.Bool
	bulkUpdateCalled         atomic.Bool
	bulkDeleteCalled         atomic.Bool
	deleteEventCalled        atomic.Bool
	persistClientEventCalled atomic.Bool

	lastUserID core.Uuid
	lastSysID  core.Uuid

	getEventsFn func(token string, filter *events.EventsFilter, page int, userID core.Uuid, sysID core.Uuid) (*models.EventsResponse, error)
}

// newEventsSpyProvider instantiates a new eventsSpyProvider with an embedded DefaultLocalProvider.
func newEventsSpyProvider() *eventsSpyProvider {
	base := &models.DefaultLocalProvider{}
	return &eventsSpyProvider{DefaultLocalProvider: base}
}

// GetEvents mocks provider.GetEvents, capturing the user and system ID arguments.
func (s *eventsSpyProvider) GetEvents(token string, filter *events.EventsFilter, page int, userID core.Uuid, sysID core.Uuid) (*models.EventsResponse, error) {
	s.getEventsCalled.Store(true)
	s.lastUserID = userID
	s.lastSysID = sysID
	if s.getEventsFn != nil {
		return s.getEventsFn(token, filter, page, userID, sysID)
	}
	return &models.EventsResponse{Events: []*events.Event{}}, nil
}

// GetEventTypes mocks provider.GetEventTypes, returning an EventTypesResponse with category1.
func (s *eventsSpyProvider) GetEventTypes(token string, userID core.Uuid, sysID core.Uuid) (models.EventTypesResponse, error) {
	s.getEventTypesCalled.Store(true)
	s.lastUserID = userID
	s.lastSysID = sysID
	return models.EventTypesResponse{Category: []string{"category1"}}, nil
}

// UpdateEventStatus mocks provider.UpdateEventStatus, recording the call.
func (s *eventsSpyProvider) UpdateEventStatus(token string, eventID core.Uuid, status string) error {
	s.updateEventStatusCalled.Store(true)
	return nil
}

// BulkUpdateEventStatus mocks provider.BulkUpdateEventStatus, recording the call.
func (s *eventsSpyProvider) BulkUpdateEventStatus(token string, eventIDs []*core.Uuid, status string) error {
	s.bulkUpdateCalled.Store(true)
	return nil
}

// BulkDeleteEvent mocks provider.BulkDeleteEvent, recording the call.
func (s *eventsSpyProvider) BulkDeleteEvent(token string, eventIDs []*core.Uuid) error {
	s.bulkDeleteCalled.Store(true)
	return nil
}

// DeleteEvent mocks provider.DeleteEvent, recording the call.
func (s *eventsSpyProvider) DeleteEvent(token string, eventID core.Uuid) error {
	s.deleteEventCalled.Store(true)
	return nil
}

// GetProviderToken returns a mock provider token.
func (s *eventsSpyProvider) GetProviderToken(req *http.Request) (string, error) {
	return "test-token", nil
}

// PersistClientEvent mocks provider.PersistClientEvent, recording the call and returning a persisted event.
func (s *eventsSpyProvider) PersistClientEvent(event events.Event, token string) (models.PersistedEvent, error) {
	s.persistClientEventCalled.Store(true)
	return models.PersistedEvent{
		Event:       &event,
		Disposition: "created",
	}, nil
}

// TestGetAllEvents_NilUser verifies that GetAllEvents returns 401 Unauthorized when user is nil.
func TestGetAllEvents_NilUser(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	spy := newEventsSpyProvider()
	req := httptest.NewRequest(http.MethodGet, "/api/system/events", nil)
	rec := httptest.NewRecorder()

	h.GetAllEvents(rec, req, nil, nil, spy)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
	if spy.getEventsCalled.Load() {
		t.Fatal("provider.GetEvents should not be called when user is nil")
	}
}

// TestGetAllEvents_NilProvider verifies that GetAllEvents returns 500 when provider is nil.
func TestGetAllEvents_NilProvider(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	req := httptest.NewRequest(http.MethodGet, "/api/system/events", nil)
	rec := httptest.NewRecorder()

	h.GetAllEvents(rec, req, nil, user, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), ErrNilProviderCode) {
		t.Errorf("expected error body to contain %q, got %s", ErrNilProviderCode, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Provider not initialized") {
		t.Errorf("expected error body to contain %q, got %s", "Provider not initialized", rec.Body.String())
	}
}

// TestGetAllEvents_NilSystemID verifies that GetAllEvents safely defaults to uuid.Nil when h.SystemID is nil.
func TestGetAllEvents_NilSystemID(t *testing.T) {
	h := &Handler{log: newTestLogger(t), SystemID: nil}
	spy := newEventsSpyProvider()
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	req := httptest.NewRequest(http.MethodGet, "/api/system/events", nil)
	rec := httptest.NewRecorder()

	h.GetAllEvents(rec, req, nil, user, spy)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	if !spy.getEventsCalled.Load() {
		t.Fatal("provider.GetEvents should be called")
	}
	if spy.lastSysID != uuid.Nil {
		t.Fatalf("expected sysID to be uuid.Nil when h.SystemID is nil, got %v", spy.lastSysID)
	}
	if spy.lastUserID != user.ID {
		t.Fatalf("expected userID %v, got %v", user.ID, spy.lastUserID)
	}
}

// TestGetEventTypes_NilUser verifies that GetEventTypes returns 401 Unauthorized when user is nil.
func TestGetEventTypes_NilUser(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	spy := newEventsSpyProvider()
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/types", nil)
	rec := httptest.NewRecorder()

	h.GetEventTypes(rec, req, nil, nil, spy)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
	if spy.getEventTypesCalled.Load() {
		t.Fatal("provider.GetEventTypes should not be called when user is nil")
	}
}

// TestGetEventTypes_NilProvider verifies that GetEventTypes returns 500 when provider is nil.
func TestGetEventTypes_NilProvider(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/types", nil)
	rec := httptest.NewRecorder()

	h.GetEventTypes(rec, req, nil, user, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
}

// TestGetEventTypes_NilSystemID verifies that GetEventTypes safely defaults to uuid.Nil when h.SystemID is nil.
func TestGetEventTypes_NilSystemID(t *testing.T) {
	h := &Handler{log: newTestLogger(t), SystemID: nil}
	spy := newEventsSpyProvider()
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	req := httptest.NewRequest(http.MethodGet, "/api/system/events/types", nil)
	rec := httptest.NewRecorder()

	h.GetEventTypes(rec, req, nil, user, spy)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	if !spy.getEventTypesCalled.Load() {
		t.Fatal("provider.GetEventTypes should be called")
	}
	if spy.lastSysID != uuid.Nil {
		t.Fatalf("expected sysID to be uuid.Nil when h.SystemID is nil, got %v", spy.lastSysID)
	}
}

// TestUpdateEventStatus_NilProvider verifies that UpdateEventStatus returns 500 when provider is nil.
func TestUpdateEventStatus_NilProvider(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/123", nil)
	rec := httptest.NewRecorder()

	h.UpdateEventStatus(rec, req, nil, nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 for nil provider, got %d", rec.Code)
	}
}

// TestUpdateEventStatus_MalformedJSON verifies that UpdateEventStatus returns 400 Bad Request on invalid JSON.
func TestUpdateEventStatus_MalformedJSON(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	spy := newEventsSpyProvider()
	req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/123", bytes.NewBufferString("not valid json"))
	rec := httptest.NewRecorder()

	h.UpdateEventStatus(rec, req, nil, nil, spy)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed json, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	if spy.updateEventStatusCalled.Load() {
		t.Fatal("provider.UpdateEventStatus should not be called on malformed json")
	}
}

// TestUpdateEventStatus_MissingStatus verifies that UpdateEventStatus returns 400 Bad Request on empty status.
func TestUpdateEventStatus_MissingStatus(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	spy := newEventsSpyProvider()
	req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/123", bytes.NewBufferString(`{"status":""}`))
	rec := httptest.NewRecorder()

	h.UpdateEventStatus(rec, req, nil, nil, spy)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty status, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	if spy.updateEventStatusCalled.Load() {
		t.Fatal("provider.UpdateEventStatus should not be called on empty status")
	}
}

// TestUpdateEventStatus_UnsupportedStatus verifies that UpdateEventStatus returns
// 400 and saves nothing when the status is neither "read" nor "unread".
func TestUpdateEventStatus_UnsupportedStatus(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	spy := newEventsSpyProvider()
	eventID := uuid.Must(uuid.NewV4()).String()
	req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/"+eventID, bytes.NewBufferString(`{"status":"banana"}`))
	req = mux.SetURLVars(req, map[string]string{"id": eventID})
	rec := httptest.NewRecorder()

	h.UpdateEventStatus(rec, req, nil, nil, spy)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported status, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	if spy.updateEventStatusCalled.Load() {
		t.Fatal("provider.UpdateEventStatus should not be called on unsupported status")
	}
}

// TestUpdateEventStatus_SupportedStatuses verifies that both statuses understood
// by the read/unread filters are forwarded to the provider.
func TestUpdateEventStatus_SupportedStatuses(t *testing.T) {
	for _, status := range []string{"read", "unread"} {
		t.Run(status, func(t *testing.T) {
			h := &Handler{log: newTestLogger(t)}
			spy := newEventsSpyProvider()
			eventID := uuid.Must(uuid.NewV4()).String()
			req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/"+eventID, bytes.NewBufferString(fmt.Sprintf(`{"status":%q}`, status)))
			req = mux.SetURLVars(req, map[string]string{"id": eventID})
			rec := httptest.NewRecorder()

			h.UpdateEventStatus(rec, req, nil, nil, spy)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200 for %q, got %d (body=%q)", status, rec.Code, rec.Body.String())
			}
			if !spy.updateEventStatusCalled.Load() {
				t.Fatalf("provider.UpdateEventStatus should be called for %q", status)
			}
		})
	}
}

// TestBulkUpdateEventStatus_NilProvider verifies that BulkUpdateEventStatus returns 500 when provider is nil.
func TestBulkUpdateEventStatus_NilProvider(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/bulk", nil)
	rec := httptest.NewRecorder()

	h.BulkUpdateEventStatus(rec, req, nil, nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 for nil provider, got %d", rec.Code)
	}
}

func TestBulkUpdateEventStatusHTTPContract(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		ids                   func(string, string, string) string
		wantStatus            int
		wantCode              string
		wantFirst, wantSecond events.EventStatus
	}{
		{"unknown", func(_, _, missing string) string { return fmt.Sprintf(`[%q]`, missing) }, http.StatusNotFound, ErrBulkUpdateEventCode, events.Unread, events.Unread},
		{"mixed", func(first, _, missing string) string { return fmt.Sprintf(`[%q,%q]`, first, missing) }, http.StatusOK, "", events.Read, events.Unread},
		{"all existing", func(first, second, _ string) string { return fmt.Sprintf(`[%q,%q]`, first, second) }, http.StatusOK, "", events.Read, events.Read},
		{"idempotent", func(first, _, _ string) string { return fmt.Sprintf(`[%q]`, first) }, http.StatusOK, "", events.Read, events.Unread},
		{"duplicate", func(first, _, _ string) string { return fmt.Sprintf(`[%q,%q]`, first, first) }, http.StatusOK, "", events.Read, events.Unread},
		{"empty", func(_, _, _ string) string { return `[]` }, http.StatusBadRequest, models.ErrInvalidEventDataCode, events.Unread, events.Unread},
		{"nil", func(_, _, _ string) string { return `null` }, http.StatusBadRequest, models.ErrInvalidEventDataCode, events.Unread, events.Unread},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&events.Event{}); err != nil {
				t.Fatal(err)
			}
			first := events.Event{ID: uuid.Must(uuid.NewV4()), Status: events.Unread}
			second := events.Event{ID: uuid.Must(uuid.NewV4()), Status: events.Unread}
			if tc.name == "idempotent" {
				first.Status = events.Read
			}
			if err := db.Create(&[]events.Event{first, second}).Error; err != nil {
				t.Fatal(err)
			}
			provider := &models.DefaultLocalProvider{EventsPersister: &models.EventsPersister{DB: &database.Handler{DB: db}}}
			missing := uuid.Must(uuid.NewV4()).String()
			body := fmt.Sprintf(`{"status":"read","ids":%s}`, tc.ids(first.ID.String(), second.ID.String(), missing))
			req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/bulk", strings.NewReader(body))
			rec := httptest.NewRecorder()
			(&Handler{log: newTestLogger(t)}).BulkUpdateEventStatus(rec, req, nil, nil, provider)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantCode != "" {
				assertBulkStatusErrorBody(t, rec.Body.Bytes(), tc.wantCode)
			}
			for _, expected := range []struct {
				id     uuid.UUID
				status events.EventStatus
			}{{first.ID, tc.wantFirst}, {second.ID, tc.wantSecond}} {
				var stored events.Event
				if err := db.First(&stored, "id = ?", expected.id).Error; err != nil {
					t.Fatal(err)
				}
				if stored.Status != expected.status {
					t.Errorf("event %s status = %q, want %q", expected.id, stored.Status, expected.status)
				}
			}
		})
	}
}

// assertBulkStatusErrorBody pins the MeshKit code, message and remediation in the
// error body, so dropping any of them fails here instead of passing a status-only
// check. Every error these tests exercise carries remediation, so an empty list
// means the handler stopped propagating MeshKit metadata.
func assertBulkStatusErrorBody(t *testing.T, body []byte, wantCode string) {
	t.Helper()
	var got struct {
		Error                string   `json:"error"`
		Code                 string   `json:"code"`
		SuggestedRemediation []string `json:"suggestedRemediation"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode error body %q: %v", body, err)
	}
	if got.Code != wantCode {
		t.Errorf("error body code = %q, want %q (body=%s)", got.Code, wantCode, body)
	}
	if got.Error == "" {
		t.Errorf("error body has no error message (body=%s)", body)
	}
	if len(got.SuggestedRemediation) == 0 {
		t.Errorf("error body has no suggestedRemediation (body=%s)", body)
	}
}

type bulkStatusErrorProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *bulkStatusErrorProvider) BulkUpdateEventStatus(string, []*core.Uuid, string) error {
	return p.err
}

func TestBulkUpdateEventStatusUnrelatedProviderError(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"untagged database error", stderrors.New("database unavailable"), http.StatusInternalServerError},
		{"remote unauthorized", models.ErrPost(stderrors.New("unauthorized"), "bulk event status", http.StatusUnauthorized), http.StatusUnauthorized},
		{"remote throttled", models.ErrPost(stderrors.New("throttled"), "bulk event status", http.StatusTooManyRequests), http.StatusTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &bulkStatusErrorProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}, err: tc.err}
			req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/bulk", strings.NewReader(fmt.Sprintf(`{"status":"read","ids":[%q]}`, id.String())))
			rec := httptest.NewRecorder()
			(&Handler{log: newTestLogger(t)}).BulkUpdateEventStatus(rec, req, nil, nil, provider)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.want, rec.Body.String())
			}
			assertBulkStatusErrorBody(t, rec.Body.Bytes(), ErrBulkUpdateEventCode)
		})
	}
}

func TestBulkUpdateEventStatusDatabaseFailure(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	provider := &models.DefaultLocalProvider{EventsPersister: &models.EventsPersister{DB: &database.Handler{DB: db}}}
	id := uuid.Must(uuid.NewV4())
	req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/bulk", strings.NewReader(fmt.Sprintf(`{"status":"read","ids":[%q]}`, id.String())))
	rec := httptest.NewRecorder()
	(&Handler{log: newTestLogger(t)}).BulkUpdateEventStatus(rec, req, nil, nil, provider)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("database failure status = %d, want 500; body=%s", rec.Code, rec.Body.String())
	}
	assertBulkStatusErrorBody(t, rec.Body.Bytes(), ErrBulkUpdateEventCode)
}

// TestBulkUpdateEventStatus_EmptyOrMalformed verifies that BulkUpdateEventStatus returns 400 on malformed or empty payloads.
func TestBulkUpdateEventStatus_EmptyOrMalformed(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	spy := newEventsSpyProvider()

	// Malformed JSON
	req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/bulk", bytes.NewBufferString("not json"))
	rec := httptest.NewRecorder()
	h.BulkUpdateEventStatus(rec, req, nil, nil, spy)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed JSON, got %d", rec.Code)
	}

	// Empty IDs
	req = httptest.NewRequest(http.MethodPut, "/api/system/events/status/bulk", bytes.NewBufferString(`{"status":"read","ids":[]}`))
	rec = httptest.NewRecorder()
	h.BulkUpdateEventStatus(rec, req, nil, nil, spy)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty IDs, got %d", rec.Code)
	}

	// Empty Status with non-empty IDs
	validID := uuid.Must(uuid.NewV4()).String()
	req = httptest.NewRequest(http.MethodPut, "/api/system/events/status/bulk", bytes.NewBufferString(fmt.Sprintf(`{"status":"","ids":["%s"]}`, validID)))
	rec = httptest.NewRecorder()
	h.BulkUpdateEventStatus(rec, req, nil, nil, spy)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty status, got %d", rec.Code)
	}
	if spy.bulkUpdateCalled.Load() {
		t.Fatal("provider.BulkUpdateEventStatus should not be called on invalid input")
	}
}

// TestBulkUpdateEventStatus_UnsupportedStatus verifies that BulkUpdateEventStatus
// rejects statuses the read/unread filters do not understand.
func TestBulkUpdateEventStatus_UnsupportedStatus(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	spy := newEventsSpyProvider()
	validID := uuid.Must(uuid.NewV4()).String()
	req := httptest.NewRequest(http.MethodPut, "/api/system/events/status/bulk", bytes.NewBufferString(fmt.Sprintf(`{"status":"banana","ids":["%s"]}`, validID)))
	rec := httptest.NewRecorder()

	h.BulkUpdateEventStatus(rec, req, nil, nil, spy)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported status, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	if spy.bulkUpdateCalled.Load() {
		t.Fatal("provider.BulkUpdateEventStatus should not be called on unsupported status")
	}
}

// TestBulkDeleteEvent_NilProvider verifies that BulkDeleteEvent returns 500 when provider is nil.
func TestBulkDeleteEvent_NilProvider(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	req := httptest.NewRequest(http.MethodDelete, "/api/system/events/bulk", nil)
	rec := httptest.NewRecorder()

	h.BulkDeleteEvent(rec, req, nil, nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 for nil provider, got %d", rec.Code)
	}
}

// TestBulkDeleteEvent_EmptyOrMalformed verifies that BulkDeleteEvent returns 400 on malformed or empty payloads.
func TestBulkDeleteEvent_EmptyOrMalformed(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	spy := newEventsSpyProvider()

	// Malformed JSON
	req := httptest.NewRequest(http.MethodDelete, "/api/system/events/bulk", bytes.NewBufferString("{bad"))
	rec := httptest.NewRecorder()
	h.BulkDeleteEvent(rec, req, nil, nil, spy)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed JSON, got %d", rec.Code)
	}

	// Empty IDs
	req = httptest.NewRequest(http.MethodDelete, "/api/system/events/bulk", bytes.NewBufferString(`{"ids":[]}`))
	rec = httptest.NewRecorder()
	h.BulkDeleteEvent(rec, req, nil, nil, spy)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty IDs, got %d", rec.Code)
	}
	if spy.bulkDeleteCalled.Load() {
		t.Fatal("provider.BulkDeleteEvent should not be called on invalid input")
	}
}

// TestDeleteEvent_NilProvider verifies that DeleteEvent returns 500 when provider is nil.
func TestDeleteEvent_NilProvider(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	req := httptest.NewRequest(http.MethodDelete, "/api/system/events/123", nil)
	rec := httptest.NewRecorder()

	h.DeleteEvent(rec, req, nil, nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 for nil provider, got %d", rec.Code)
	}
}

// TestClientEventHandler_NilUser verifies that ClientEventHandler returns 401 Unauthorized when user is nil.
func TestClientEventHandler_NilUser(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	spy := newEventsSpyProvider()
	req := httptest.NewRequest(http.MethodPost, "/api/system/events", nil)
	rec := httptest.NewRecorder()

	h.ClientEventHandler(rec, req, nil, nil, spy)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
}

// TestClientEventHandler_NilProvider verifies that ClientEventHandler returns 500 when provider is nil.
func TestClientEventHandler_NilProvider(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	req := httptest.NewRequest(http.MethodPost, "/api/system/events", nil)
	rec := httptest.NewRecorder()

	h.ClientEventHandler(rec, req, nil, user, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
}

// TestClientEventHandler_SuccessWithNilSystemIDAndNilBroadcaster verifies that ClientEventHandler safely handles nil SystemID and nil EventBroadcaster.
func TestClientEventHandler_SuccessWithNilSystemIDAndNilBroadcaster(t *testing.T) {
	h := &Handler{
		log:      newTestLogger(t),
		SystemID: nil,
		config:   &models.HandlerConfig{EventBroadcaster: nil},
	}
	spy := newEventsSpyProvider()
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	targetID := uuid.Must(uuid.NewV4())

	validEventJSON := fmt.Sprintf(`{
		"actedUpon": "%s",
		"action": "view",
		"category": "system",
		"severity": "informational",
		"description": "test event"
	}`, targetID.String())

	req := httptest.NewRequest(http.MethodPost, "/api/system/events", strings.NewReader(validEventJSON))
	rec := httptest.NewRecorder()

	h.ClientEventHandler(rec, req, nil, user, spy)
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("expected 200/201, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	if !spy.persistClientEventCalled.Load() {
		t.Fatal("provider.PersistClientEvent should be called")
	}
}

type errResponseWriter struct {
	header http.Header
}

func (e *errResponseWriter) Header() http.Header {
	if e.header == nil {
		e.header = make(http.Header)
	}
	return e.header
}

func (e *errResponseWriter) Write([]byte) (int, error) {
	return 0, fmt.Errorf("broken pipe")
}

func (e *errResponseWriter) WriteHeader(int) {}

type testMeshEventService struct {
	meshes.UnimplementedMeshServiceServer
	eventSent    chan struct{}
	streamClosed chan struct{}
}

func (s *testMeshEventService) MeshName(context.Context, *meshes.MeshNameRequest) (*meshes.MeshNameResponse, error) {
	return &meshes.MeshNameResponse{}, nil
}

func (s *testMeshEventService) StreamEvents(_ *meshes.EventsRequest, stream grpc.ServerStreamingServer[meshes.EventsResponse]) error {
	if err := stream.Send(&meshes.EventsResponse{Summary: "adapter stream event"}); err != nil {
		close(s.streamClosed)
		return err
	}
	close(s.eventSent)
	<-stream.Context().Done()
	close(s.streamClosed)
	return stream.Context().Err()
}

type failingSSEResponseWriter struct {
	http.ResponseWriter
	writeFailed chan struct{}
	writeOnce   sync.Once
}

func (w *failingSSEResponseWriter) Write([]byte) (int, error) {
	if w.writeFailed != nil {
		w.writeOnce.Do(func() { close(w.writeFailed) })
	}
	return 0, fmt.Errorf("broken pipe")
}

func (w *failingSSEResponseWriter) Flush() {
	w.ResponseWriter.(http.Flusher).Flush()
}

func (w *failingSSEResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// TestWriteEventStream_WriteErrorCancelsStream verifies that a write failure in
// writeEventStream cancels the shared stream context so producer goroutines
// stop without waiting for the outer request context to cancel.
func TestWriteEventStream_WriteErrorCancelsStream(t *testing.T) {
	log := newTestLogger(t)
	reqCtx, reqCancel := context.WithCancel(context.Background())
	defer reqCancel()

	streamCtx, cancelStream := context.WithCancel(reqCtx)
	defer cancelStream()

	eb := _events.NewEventStreamer()
	respChan := make(chan []byte)

	listenerDone := make(chan struct{})
	subscribed := make(chan struct{})
	go func() {
		defer close(listenerDone)
		listenForCoreEvents(streamCtx, eb, respChan, log, nil, func(streamer *_events.EventStreamer, ch chan interface{}) {
			streamer.Subscribe(ch)
			close(subscribed)
		})
	}()

	waitForSignal(t, subscribed, "core event subscription")

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		writeEventStream(streamCtx, &errResponseWriter{}, respChan, log, nil, cancelStream)
	}()

	// Publish an event; writeEventStream will fail on Write and cancel streamCtx,
	// which must unblock listenForCoreEvents even though reqCtx is still active.
	eb.Publish(&meshes.EventsResponse{Summary: "test"})

	waitForSignal(t, writerDone, "writeEventStream exit on write error")
	waitForSignal(t, listenerDone, "listenForCoreEvents exit after stream cancellation")
}

func TestEventStreamHandler_WriteErrorStopsAdapterProducer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for local adapter: %v", err)
	}
	grpcServer := grpc.NewServer()
	adapter := &testMeshEventService{
		eventSent:    make(chan struct{}),
		streamClosed: make(chan struct{}),
	}
	meshes.RegisterMeshServiceServer(grpcServer, adapter)
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		_ = grpcServer.Serve(listener)
	}()
	defer func() {
		grpcServer.Stop()
		<-serveDone
	}()

	log := newTestLogger(t)
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	pref := &models.Preference{MeshAdapters: []*models.Adapter{{Location: listener.Addr().String()}}}
	h := &Handler{
		config:       &models.HandlerConfig{},
		log:          log,
		SystemID:     &systemID,
		EventsBuffer: _events.NewEventStreamer(),
	}
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.EventStreamHandler(&failingSSEResponseWriter{ResponseWriter: w}, r, pref, user, nil)
	}))
	defer httpServer.Close()

	client := &http.Client{Timeout: 5 * testTimeout}
	response, err := client.Get(httpServer.URL)
	if err != nil {
		t.Fatalf("request local event stream: %v", err)
	}
	defer func() {
		_ = response.Body.Close()
	}()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("event stream status = %d, want %d", response.StatusCode, http.StatusOK)
	}

	waitForSignal(t, adapter.eventSent, "local adapter event through event stream handler")
	waitForSignal(t, adapter.streamClosed, "adapter stream cancellation after HTTP writer failure")
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatalf("read completed event stream response: %v", err)
	}
}

func TestEventStreamHandler_WriteErrorStopsCoreProducer(t *testing.T) {
	log := newTestLogger(t)
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	h := &Handler{
		config:       &models.HandlerConfig{},
		log:          log,
		SystemID:     &systemID,
		EventsBuffer: _events.NewEventStreamer(),
	}
	writeFailed := make(chan struct{})
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.EventStreamHandler(&failingSSEResponseWriter{
			ResponseWriter: w,
			writeFailed:    writeFailed,
		}, r, &models.Preference{}, user, nil)
	}))
	defer httpServer.Close()

	client := &http.Client{Timeout: 5 * testTimeout}
	response, err := client.Get(httpServer.URL)
	if err != nil {
		t.Fatalf("request local event stream: %v", err)
	}
	defer func() {
		_ = response.Body.Close()
	}()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("event stream status = %d, want %d", response.StatusCode, http.StatusOK)
	}

	publishDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-writeFailed:
				return
			case <-publishDone:
				return
			case <-ticker.C:
				h.EventsBuffer.Publish(&meshes.EventsResponse{Summary: "core stream event"})
			}
		}
	}()
	defer close(publishDone)

	waitForSignal(t, writeFailed, "core event causes HTTP writer failure")
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatalf("read completed event stream response: %v", err)
	}
}

func TestErrGetEventsAndFailToSave_NilError_DoNotPanic(t *testing.T) {
	if err := ErrGetEvents(nil); err == nil {
		t.Fatal("ErrGetEvents(nil) returned nil, want non-nil error")
	} else if got := meshkiterrors.GetCode(err); got != ErrGetEventsCode {
		t.Fatalf("ErrGetEvents(nil) code = %q, want %q", got, ErrGetEventsCode)
	}

	if err := ErrFailToSave(nil, "connection"); err == nil {
		t.Fatal("ErrFailToSave(nil, ...) returned nil, want non-nil error")
	} else if got := meshkiterrors.GetCode(err); got != ErrFailToSaveCode {
		t.Fatalf("ErrFailToSave(nil, ...) code = %q, want %q", got, ErrFailToSaveCode)
	}
}

func TestGetAllEvents_ProviderReturnsNilEventsAndNilError_DoesNotPanic(t *testing.T) {
	for _, withLogger := range []bool{true, false} {
		name := "with_logger"
		if !withLogger {
			name = "nil_logger"
		}
		t.Run(name, func(t *testing.T) {
			h := &Handler{}
			if withLogger {
				h.log = newTestLogger(t)
			}
			spy := newEventsSpyProvider()
			spy.getEventsFn = func(string, *events.EventsFilter, int, core.Uuid, core.Uuid) (*models.EventsResponse, error) {
				return nil, nil
			}
			user := &models.User{ID: uuid.Must(uuid.NewV4())}
			req := httptest.NewRequest(http.MethodGet, "/api/system/events", nil)
			rec := httptest.NewRecorder()

			h.GetAllEvents(rec, req, nil, user, spy)

			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), ErrGetEventsCode) {
				t.Errorf("expected response body to contain %s, got: %s", ErrGetEventsCode, rec.Body.String())
			}
		})
	}
}

// TestWriteEventStream_SkipsQueuedEventsAfterCancellation verifies that once
// the stream context is cancelled, writeEventStream does not drain buffered
// respChan frames into w even when both respChan and ctx.Done() are ready.
func TestWriteEventStream_SkipsQueuedEventsAfterCancellation(t *testing.T) {
	log := newTestLogger(t)

	for i := 0; i < 32; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		respChan := make(chan []byte, 4)
		for j := 0; j < 4; j++ {
			respChan <- []byte(`{"status":"queued"}`)
		}

		flusher := &testFlusher{}
		body := &safeBuffer{}
		w := &sseRecorder{header: make(http.Header), body: body, testFlusher: flusher}

		writeEventStream(ctx, w, respChan, log, flusher, nil)

		if body.String() != "" {
			t.Fatalf("trial %d: wrote %q after context cancellation", i, body.String())
		}
		if flusher.flushes.Load() != 0 {
			t.Fatalf("trial %d: flushed %d times after context cancellation", i, flusher.flushes.Load())
		}
	}
}

type lifecycleGuardWriter struct {
	header          http.Header
	flushCount      atomic.Int32
	inEventFlush    chan struct{}
	releaseFlush    chan struct{}
	handlerReturned atomic.Bool
	usedAfterReturn atomic.Bool
}

func (w *lifecycleGuardWriter) Header() http.Header {
	return w.header
}

func (w *lifecycleGuardWriter) Write(p []byte) (int, error) {
	if w.handlerReturned.Load() {
		w.usedAfterReturn.Store(true)
	}
	return len(p), nil
}

func (w *lifecycleGuardWriter) WriteHeader(int) {}

func (w *lifecycleGuardWriter) Flush() {
	if w.handlerReturned.Load() {
		w.usedAfterReturn.Store(true)
	}
	// Flush #1 is the header flush inside EventStreamHandler; Flush #2 is the
	// first event frame inside writeEventStream.
	if w.flushCount.Add(1) == 2 {
		close(w.inEventFlush)
		<-w.releaseFlush
		if w.handlerReturned.Load() {
			w.usedAfterReturn.Store(true)
		}
	}
}

// TestEventStreamHandler_WaitsForWriteGoroutineOnTeardown verifies that
// EventStreamHandler does not return while writeEventStream is mid-write/flush
// or processing queued events, preventing use-after-return on net/http's
// ResponseWriter.
func TestEventStreamHandler_WaitsForWriteGoroutineOnTeardown(t *testing.T) {
	eb := _events.NewEventStreamer()
	h := &Handler{log: newTestLogger(t), EventsBuffer: eb}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil).WithContext(ctx)
	w := &lifecycleGuardWriter{
		header:       make(http.Header),
		inEventFlush: make(chan struct{}),
		releaseFlush: make(chan struct{}),
	}

	handlerDone := make(chan struct{})
	go func() {
		defer close(handlerDone)
		h.EventStreamHandler(w, req, &models.Preference{}, nil, nil)
		w.handlerReturned.Store(true)
	}()

	stopPublishing := make(chan struct{})
	pubDone := make(chan struct{})
	go func() {
		defer close(pubDone)
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		for {
			eb.Publish(&meshes.EventsResponse{Summary: "burst"})
			select {
			case <-stopPublishing:
				return
			case <-ticker.C:
			}
		}
	}()

	waitForSignal(t, w.inEventFlush, "writeEventStream entering Flush")

	// Cancel the request context while writeEventStream is inside Flush() and
	// additional events are being queued. EventStreamHandler must not return
	// until writeEventStream exits.
	cancel()

	select {
	case <-handlerDone:
		close(w.releaseFlush)
		close(stopPublishing)
		<-pubDone
		t.Fatal("EventStreamHandler returned while writeEventStream was still flushing")
	case <-time.After(30 * time.Millisecond):
	}

	close(w.releaseFlush)
	close(stopPublishing)
	<-pubDone

	waitForSignal(t, handlerDone, "EventStreamHandler teardown")

	if w.usedAfterReturn.Load() {
		t.Fatal("ResponseWriter/Flusher was accessed after EventStreamHandler returned")
	}
}

// TestEventStreamHandler_HTTPDisconnectWithQueuedEvents exercises live net/http
// response recycling while disconnecting clients mid-burst on EventStreamHandler.
func TestEventStreamHandler_HTTPDisconnectWithQueuedEvents(t *testing.T) {
	eb := _events.NewEventStreamer()
	h := &Handler{log: newTestLogger(t), EventsBuffer: eb}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.EventStreamHandler(w, r, &models.Preference{}, nil, nil)
	}))
	defer ts.Close()

	for i := 0; i < 15; i++ {
		resp, err := ts.Client().Get(ts.URL)
		if err != nil {
			t.Fatalf("iteration %d: GET failed: %v", i, err)
		}

		// Queue a burst of events while closing the client socket.
		for j := 0; j < 20; j++ {
			eb.Publish(&meshes.EventsResponse{Summary: fmt.Sprintf("evt-%d-%d", i, j)})
		}
		_ = resp.Body.Close()
	}
}

type bufferedFlushErrWriter struct {
	header      http.Header
	body        safeBuffer
	flushErr    error
	flushCalled atomic.Int32
}

func (w *bufferedFlushErrWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *bufferedFlushErrWriter) Write(p []byte) (int, error) {
	return w.body.Write(p)
}

func (w *bufferedFlushErrWriter) WriteHeader(int) {}

func (w *bufferedFlushErrWriter) Flush() {
	w.flushCalled.Add(1)
}

func (w *bufferedFlushErrWriter) FlushError() error {
	w.flushCalled.Add(1)
	return w.flushErr
}

// TestWriteEventStream_FlushErrorCancelsStream verifies that when a small SSE
// frame succeeds against a buffered writer and the subsequent FlushError fails,
// writeEventStream tears down the stream and cancels streamCtx immediately.
func TestWriteEventStream_FlushErrorCancelsStream(t *testing.T) {
	log := newTestLogger(t)
	reqCtx, reqCancel := context.WithCancel(context.Background())
	defer reqCancel()

	streamCtx, cancelStream := context.WithCancel(reqCtx)
	defer cancelStream()

	eb := _events.NewEventStreamer()
	respChan := make(chan []byte, 4)

	listenerDone := make(chan struct{})
	subscribed := make(chan struct{})
	go func() {
		defer close(listenerDone)
		listenForCoreEvents(streamCtx, eb, respChan, log, nil, func(streamer *_events.EventStreamer, ch chan interface{}) {
			streamer.Subscribe(ch)
			close(subscribed)
		})
	}()

	waitForSignal(t, subscribed, "core event subscription")

	w := &bufferedFlushErrWriter{flushErr: fmt.Errorf("write tcp: broken pipe")}
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		writeEventStream(streamCtx, w, respChan, log, w, cancelStream)
	}()

	eb.Publish(&meshes.EventsResponse{Summary: "buffered-frame"})

	waitForSignal(t, writerDone, "writeEventStream exit on flush error")
	waitForSignal(t, listenerDone, "listenForCoreEvents exit after flush error cancellation")

	if w.flushCalled.Load() != 1 {
		t.Fatalf("expected FlushError to be called once, got %d", w.flushCalled.Load())
	}
}

// TestEventStreamHandler_HeaderFlushErrorReturns verifies that EventStreamHandler
// returns immediately when flushing the initial SSE response headers fails.
func TestEventStreamHandler_HeaderFlushErrorReturns(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h := &Handler{log: newTestLogger(t), EventsBuffer: _events.NewEventStreamer()}
	req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil).WithContext(ctx)
	w := &bufferedFlushErrWriter{flushErr: fmt.Errorf("write tcp: broken pipe")}

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.EventStreamHandler(w, req, &models.Preference{}, nil, nil)
	}()

	waitForSignal(t, done, "EventStreamHandler exit on header flush error")

	if w.flushCalled.Load() != 1 {
		t.Fatalf("expected header FlushError to be called once, got %d", w.flushCalled.Load())
	}
}
