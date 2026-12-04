package router

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	_events "github.com/meshery/meshkit/utils/events"
	"github.com/meshery/schemas/models/core"
	"github.com/spf13/viper"
)

// sseRoutes lists every Server-Sent Events route NewRouter serves whose
// handler serves until its client leaves. Each must end when the server
// starts shutting down.
var sseRoutes = []string{
	"/api/providers/stream",
	"/api/system/adapter/events",
	"/api/system/events/subscribe",
	"/api/system/controllers/status/subscribe",
}

// loadTestRoutes stream a load-test run until it ends. They must be drained
// on shutdown, not cut off, because the run saves its result as it ends.
// Sorted, to compare with streamingHandlers.openStreams.
var loadTestRoutes = []string{
	"/api/perf/profile",
	"/api/user/performance/profiles/1/run",
}

// streamingHandlers stands in for the real handlers behind NewRouter. Its
// middlewares pass requests straight through. As in the real handlers, an
// SSE handler serves until its request context is done, and a load-test
// handler serves until its run ends (here, until release is closed) or its
// request context is done.
type streamingHandlers struct {
	*handlers.Handler

	mu            sync.Mutex
	open          map[string]bool
	release       chan struct{}
	onEventStream func(http.ResponseWriter, *http.Request)
}

func newStreamingHandlers() *streamingHandlers {
	return &streamingHandlers{
		Handler: &handlers.Handler{},
		open:    map[string]bool{},
		release: make(chan struct{}),
	}
}

type sessionHandlerFunc = func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider)

func (s *streamingHandlers) ProviderMiddleware(next http.Handler) http.Handler { return next }

func (s *streamingHandlers) AuthMiddleware(next http.Handler, _ models.AuthenticationMechanism) http.Handler {
	return next
}

func (s *streamingHandlers) SessionInjectorMiddleware(next sessionHandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { next(w, r, nil, nil, nil) })
}

func (s *streamingHandlers) KubernetesMiddleware(next sessionHandlerFunc) sessionHandlerFunc {
	return next
}

func (s *streamingHandlers) ProvidersStreamHandler(w http.ResponseWriter, r *http.Request) {
	s.serveStream(w, r, nil)
}

func (s *streamingHandlers) EventStreamHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	if s.onEventStream != nil {
		s.onEventStream(w, r)
		return
	}
	s.serveStream(w, r, nil)
}

func (s *streamingHandlers) SubscribeEventsHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	s.serveStream(w, r, nil)
}

func (s *streamingHandlers) SubscribeMesheryControllersStatusHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	s.serveStream(w, r, nil)
}

func (s *streamingHandlers) LoadTestHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	s.serveStream(w, r, s.release)
}

// serveStream opens an SSE response and holds it until the request context is
// done or, when runEnded is not nil, until runEnded is closed.
func (s *streamingHandlers) serveStream(w http.ResponseWriter, r *http.Request, runEnded <-chan struct{}) {
	s.setOpen(r.URL.Path, true)
	defer s.setOpen(r.URL.Path, false)

	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	select {
	case <-r.Context().Done():
	case <-runEnded:
	}
}

func (s *streamingHandlers) setOpen(path string, open bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if open {
		s.open[path] = true
	} else {
		delete(s.open, path)
	}
}

func (s *streamingHandlers) openStreams() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	paths := make([]string, 0, len(s.open))
	for path := range s.open {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

// TestNewRouterEndsStreamsOnShutdown opens every SSE route NewRouter serves,
// plus both load-test routes with a run in progress, then shuts the router
// down.
//
// http.Server.Shutdown waits for active connections to go idle but never
// cancels their request contexts, and an SSE handler that serves until its
// client leaves ends only when its request context does. Every Meshery UI tab
// holds such a stream for as long as it is open, so an unwrapped stream holds
// Shutdown for its full timeout. Those streams must end as soon as Shutdown
// starts. A load-test run must still be drained, because it saves its result
// as it ends: Shutdown returns only once the runs finish.
func TestNewRouterEndsStreamsOnShutdown(t *testing.T) {
	h := newStreamingHandlers()
	endRuns := sync.OnceFunc(func() { close(h.release) })

	port, err := freePort()
	if err != nil {
		t.Fatalf("freePort() failed with error: %v", err)
	}
	r := NewRouter(context.Background(), h, port, http.NotFoundHandler(), http.NotFoundHandler())
	go func() { _ = r.Run() }()
	t.Cleanup(func() {
		// Only does anything if the test failed partway.
		endRuns()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = r.Shutdown(ctx)
	})
	addr := waitForListener(t, port)

	all := append(slices.Clone(sseRoutes), loadTestRoutes...)
	for _, path := range all {
		openStream(t, addr, path)
	}
	if got := h.openStreams(); len(got) != len(all) {
		t.Fatalf("open streams = %v, want all of %v", got, all)
	}

	shutdownErr := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		shutdownErr <- r.Shutdown(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !slices.Equal(h.openStreams(), loadTestRoutes) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if open := h.openStreams(); !slices.Equal(open, loadTestRoutes) {
		t.Fatalf("open streams 2s after Shutdown started = %v, want %v: SSE streams must end when Shutdown starts, and load-test runs must be drained", open, loadTestRoutes)
	}

	select {
	case err := <-shutdownErr:
		t.Fatalf("Shutdown returned (%v) while load-test runs were still in progress, want them drained", err)
	case <-time.After(200 * time.Millisecond):
	}

	endRuns()
	select {
	case err := <-shutdownErr:
		if err != nil {
			t.Fatalf("Shutdown() failed with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown() did not return after the load-test runs ended")
	}
	if open := h.openStreams(); len(open) > 0 {
		t.Fatalf("streams %v still open after Shutdown returned", open)
	}
}

// TestRouterShutdownClosesConnectionsOnTimeout holds a request that ends only
// when its context does, on a route that is not wrapped with endOnShutdown,
// past the Shutdown deadline. http.Server.Shutdown returns at the deadline but
// leaves that connection open and its handler running, while the caller goes
// on to close the provider session and database the handler uses.
// Router.Shutdown must close the connection, which cancels the request
// context.
func TestRouterShutdownClosesConnectionsOnTimeout(t *testing.T) {
	handlerDone := make(chan struct{})
	entered := make(chan struct{})
	gMux := mux.NewRouter()
	gMux.HandleFunc("/hold", func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		close(entered)
		<-r.Context().Done()
	})

	port, err := freePort()
	if err != nil {
		t.Fatalf("freePort() failed with error: %v", err)
	}
	r := &Router{S: gMux, port: port, srv: newHTTPServer(port, gMux)}
	go func() { _ = r.Run() }()
	addr := waitForListener(t, port)

	openStream(t, addr, "/hold")
	<-entered

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := r.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() = %v, want %v", err, context.DeadlineExceeded)
	}

	select {
	case <-handlerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("handler still running 2s after Shutdown returned, want its connection closed and its request context cancelled")
	}
}

// openStream sends GET path on a new connection and waits for a 200 response
// header, leaving the response body open. The connection is closed when the
// test ends.
func openStream(t *testing.T, addr, path string) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nAccept: text/event-stream\r\n\r\n", path, addr); err != nil {
		t.Fatalf("writing GET %s: %v", path, err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("reading GET %s response: %v", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s returned %d, want %d", path, resp.StatusCode, http.StatusOK)
	}
	_ = conn.SetReadDeadline(time.Time{})
}

type routerFlushErrWriter struct {
	mu               sync.Mutex
	header           http.Header
	flushErr         error
	onFlushError     func(call int) error
	flushErrCalls    int
	writeHeaderCalls int
	lastStatus       int
	writeDeadlineSet bool
}

func (w *routerFlushErrWriter) Header() http.Header {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *routerFlushErrWriter) Write(p []byte) (int, error) { return len(p), nil }

func (w *routerFlushErrWriter) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writeHeaderCalls++
	w.lastStatus = code
}

func (w *routerFlushErrWriter) Flush() {}

func (w *routerFlushErrWriter) FlushError() error {
	w.mu.Lock()
	w.flushErrCalls++
	call := w.flushErrCalls
	fn := w.onFlushError
	err := w.flushErr
	w.mu.Unlock()
	if fn != nil {
		return fn(call)
	}
	return err
}

func (w *routerFlushErrWriter) SetWriteDeadline(time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writeDeadlineSet = true
	return nil
}

type nonFlushingFlushErrRecorder struct {
	nonFlushingWriter
	statuses []int
	flushErr error
}

func (w *nonFlushingFlushErrRecorder) WriteHeader(code int) {
	w.statuses = append(w.statuses, code)
	w.nonFlushingWriter.WriteHeader(code)
}

func (w *nonFlushingFlushErrRecorder) FlushError() error {
	return w.flushErr
}

func TestNewRouter_FlushErrorPassesThrough(t *testing.T) {
	sentinelErr := fmt.Errorf("write tcp: broken pipe")

	t.Run("propagates FlushError and SetWriteDeadline through otelmux and recovery", func(t *testing.T) {
		h := newStreamingHandlers()
		var gotFlushErr, gotDeadlineErr error
		var gotFlusher bool
		h.onEventStream = func(w http.ResponseWriter, _ *http.Request) {
			_, gotFlusher = w.(http.Flusher)
			rc := http.NewResponseController(w)
			gotDeadlineErr = rc.SetWriteDeadline(time.Now().Add(time.Second))
			w.WriteHeader(http.StatusOK)
			gotFlushErr = rc.Flush()
		}

		r := NewRouter(context.Background(), h, 0, http.NotFoundHandler(), http.NotFoundHandler())
		w := &routerFlushErrWriter{flushErr: sentinelErr}
		req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil)
		r.S.ServeHTTP(w, req)

		if !gotFlusher {
			t.Fatal("expected wrapped writer to implement http.Flusher")
		}
		if gotDeadlineErr != nil {
			t.Fatalf("SetWriteDeadline() error = %v, want nil", gotDeadlineErr)
		}
		if !w.writeDeadlineSet {
			t.Fatal("expected SetWriteDeadline to reach underlying writer")
		}
		if !errors.Is(gotFlushErr, sentinelErr) {
			t.Fatalf("ResponseController.Flush() error = %v, want %v", gotFlushErr, sentinelErr)
		}
		if w.flushErrCalls != 1 {
			t.Fatalf("FlushError calls = %d, want 1", w.flushErrCalls)
		}
		if w.writeHeaderCalls != 1 || w.lastStatus != http.StatusOK {
			t.Fatalf("WriteHeader calls = %d (status %d), want 1 (200)", w.writeHeaderCalls, w.lastStatus)
		}
	})

	t.Run("commits implicit 200 status before FlushError when WriteHeader was not called", func(t *testing.T) {
		h := newStreamingHandlers()
		var gotFlushErr error
		h.onEventStream = func(w http.ResponseWriter, _ *http.Request) {
			gotFlushErr = http.NewResponseController(w).Flush()
		}

		r := NewRouter(context.Background(), h, 0, http.NotFoundHandler(), http.NotFoundHandler())
		w := &routerFlushErrWriter{flushErr: sentinelErr}
		req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil)
		r.S.ServeHTTP(w, req)

		if !errors.Is(gotFlushErr, sentinelErr) {
			t.Fatalf("ResponseController.Flush() error = %v, want %v", gotFlushErr, sentinelErr)
		}
		if w.writeHeaderCalls != 1 || w.lastStatus != http.StatusOK {
			t.Fatalf("WriteHeader calls = %d (status %d), want 1 (200)", w.writeHeaderCalls, w.lastStatus)
		}
	})

	t.Run("falls back to Flusher when underlying writer has no FlushError", func(t *testing.T) {
		h := newStreamingHandlers()
		var gotFlushErr error
		h.onEventStream = func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			gotFlushErr = http.NewResponseController(w).Flush()
		}

		r := NewRouter(context.Background(), h, 0, http.NotFoundHandler(), http.NotFoundHandler())
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil)
		r.S.ServeHTTP(rec, req)

		if gotFlushErr != nil {
			t.Fatalf("ResponseController.Flush() error = %v, want nil", gotFlushErr)
		}
		if !rec.Flushed {
			t.Fatal("expected underlying ResponseRecorder.Flush to be called")
		}
	})

	t.Run("propagates FlushError without Flusher through otelmux and recovery", func(t *testing.T) {
		h := newStreamingHandlers()
		var gotFlushErr error
		h.onEventStream = func(w http.ResponseWriter, _ *http.Request) {
			gotFlushErr = http.NewResponseController(w).Flush()
		}

		r := NewRouter(context.Background(), h, 0, http.NotFoundHandler(), http.NotFoundHandler())
		w := &nonFlushingFlushErrRecorder{flushErr: sentinelErr}
		req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil)
		r.S.ServeHTTP(w, req)

		if !errors.Is(gotFlushErr, sentinelErr) {
			t.Fatalf("ResponseController.Flush() error = %v, want %v", gotFlushErr, sentinelErr)
		}
	})

	t.Run("does not commit 200 on ErrNotSupported without Flusher and answers 500 on panic", func(t *testing.T) {
		h := newStreamingHandlers()
		var gotFlushErr error
		h.onEventStream = func(w http.ResponseWriter, _ *http.Request) {
			gotFlushErr = http.NewResponseController(w).Flush()
			panic("boom after unsupported FlushError")
		}

		r := NewRouter(context.Background(), h, 0, http.NotFoundHandler(), http.NotFoundHandler())
		w := &nonFlushingFlushErrRecorder{flushErr: http.ErrNotSupported}
		req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil)
		r.S.ServeHTTP(w, req)

		if !errors.Is(gotFlushErr, http.ErrNotSupported) {
			t.Fatalf("ResponseController.Flush() error = %v, want %v", gotFlushErr, http.ErrNotSupported)
		}
		if !slices.Equal(w.statuses, []int{http.StatusInternalServerError}) {
			t.Fatalf("WriteHeader statuses = %v, want [500]", w.statuses)
		}
		if w.body.Len() == 0 {
			t.Fatal("expected structured 500 body, got empty body")
		}
	})

	t.Run("does not mark non-Flusher writer started on Flusher.Flush and answers 500 on panic", func(t *testing.T) {
		h := newStreamingHandlers()
		h.onEventStream = func(w http.ResponseWriter, _ *http.Request) {
			w.(http.Flusher).Flush()
			panic("boom after void Flush on non-Flusher")
		}

		r := NewRouter(context.Background(), h, 0, http.NotFoundHandler(), http.NotFoundHandler())
		w := &nonFlushingFlushErrRecorder{flushErr: http.ErrNotSupported}
		req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil)
		r.S.ServeHTTP(w, req)

		if !slices.Equal(w.statuses, []int{http.StatusInternalServerError}) {
			t.Fatalf("WriteHeader statuses = %v, want [500]", w.statuses)
		}
		if w.body.Len() == 0 {
			t.Fatal("expected structured 500 body, got empty body")
		}
	})
}

func TestNewRouter_EventStreamHandler_FlushErrorTearsDown(t *testing.T) {
	sentinelErr := fmt.Errorf("write tcp: broken pipe")

	newRealRouter := func(t *testing.T) (models.HandlerInterface, *Router, *_events.EventStreamer, *lockedBuffer) {
		t.Helper()
		prevID := viper.Get("INSTANCE_ID")
		id := core.Uuid(uuid.Must(uuid.NewV4()))
		viper.Set("INSTANCE_ID", &id)
		t.Cleanup(func() { viper.Set("INSTANCE_ID", prevID) })

		log, logBuf := capturingLogger(t)
		eb := _events.NewEventStreamer()
		realH := handlers.NewHandlerInstance(
			&models.HandlerConfig{},
			make(chan struct{}),
			log,
			nil,
			nil,
			nil,
			nil,
			eb,
			nil,
			"",
			nil,
			nil,
			connections.MeshsyncDeploymentModeDefault,
		)

		sh := newStreamingHandlers()
		sh.onEventStream = func(w http.ResponseWriter, r *http.Request) {
			realH.EventStreamHandler(w, r, &models.Preference{}, &models.User{}, nil)
		}
		r := NewRouter(context.Background(), sh, 0, http.NotFoundHandler(), http.NotFoundHandler(), WithLogger(log))
		return realH, r, eb, logBuf
	}

	t.Run("header FlushError returns immediately through full router stack", func(t *testing.T) {
		_, r, _, logBuf := newRealRouter(t)

		w := &routerFlushErrWriter{flushErr: sentinelErr}
		req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil)

		done := make(chan struct{})
		go func() {
			defer close(done)
			r.S.ServeHTTP(w, req)
		}()

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("EventStreamHandler did not exit on header FlushError through NewRouter")
		}

		if w.flushErrCalls != 1 {
			t.Fatalf("FlushError calls = %d, want 1", w.flushErrCalls)
		}
		if !strings.Contains(logBuf.String(), "failed to flush event stream headers") {
			t.Fatalf("expected header flush error log, got:\n%s", logBuf.String())
		}
	})

	t.Run("buffered frame FlushError tears down EventStreamHandler through full router stack", func(t *testing.T) {
		_, r, eb, logBuf := newRealRouter(t)

		headersFlushed := make(chan struct{})
		var headerOnce sync.Once
		var flushCount atomic.Int32
		w := &routerFlushErrWriter{
			onFlushError: func(call int) error {
				if call == 1 {
					headerOnce.Do(func() { close(headersFlushed) })
					return nil
				}
				flushCount.Store(int32(call))
				return sentinelErr
			},
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req := httptest.NewRequest(http.MethodGet, "/api/system/adapter/events", nil).WithContext(ctx)

		done := make(chan struct{})
		go func() {
			defer close(done)
			r.S.ServeHTTP(w, req)
		}()

		select {
		case <-headersFlushed:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for SSE header flush")
		}

		// Poll Publish briefly until listenForCoreEvents finishes registering its
		// subscription and writeEventStream attempts the first frame flush.
		deadline := time.Now().Add(3 * time.Second)
	publishLoop:
		for time.Now().Before(deadline) {
			eb.Publish(&meshes.EventsResponse{Summary: "buffered-frame"})
			select {
			case <-done:
				break publishLoop
			case <-time.After(15 * time.Millisecond):
			}
		}

		select {
		case <-done:
		default:
			t.Fatal("EventStreamHandler did not tear down on buffered frame FlushError through NewRouter")
		}

		if flushCount.Load() != 2 {
			t.Fatalf("expected 2 FlushError calls (header + 1 failed frame), got %d", flushCount.Load())
		}
		if !strings.Contains(logBuf.String(), "failed to flush event stream") {
			t.Fatalf("expected frame flush error log, got:\n%s", logBuf.String())
		}
	})
}
