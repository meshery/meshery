package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/gorilla/websocket"
	"github.com/meshery/meshery/server/console"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
)

func newConsoleTestHandler(t *testing.T) *Handler {
	t.Helper()
	log, err := logger.New("console-test", logger.Options{})
	if err != nil {
		t.Fatalf("logger.New: %v", err)
	}
	return &Handler{log: log}
}

// A plain HTTP caller gets the MeshKit envelope with the mapped status.
func TestRejectConsoleHTTP(t *testing.T) {
	h := newConsoleTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/x/console/logs", nil)
	rec := httptest.NewRecorder()

	h.rejectConsole(rec, req, console.ErrConsoleLimit(2), http.StatusTooManyRequests)

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding body: %v", err)
	}
	if body.Code != console.ErrConsoleLimitCode {
		t.Errorf("code = %q, want %q", body.Code, console.ErrConsoleLimitCode)
	}
}

// A WebSocket client cannot read a refused handshake, so it is upgraded and
// told why with an error frame. An uncoded error is coded first, so the frame
// never carries MeshKit's "None" placeholder.
func TestRejectConsoleWebSocket(t *testing.T) {
	h := newConsoleTestHandler(t)

	tests := []struct {
		name     string
		err      error
		wantCode string
	}{
		{"coded error", console.ErrConsoleLimit(2), console.ErrConsoleLimitCode},
		{"uncoded error", http.ErrHandlerTimeout, ErrGetConnectionsCode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				h.rejectConsole(w, r, tt.err, http.StatusTooManyRequests)
			}))
			defer server.Close()

			client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			defer func() { _ = client.Close() }()
			_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))

			var msg console.ControlMessage
			if err := client.ReadJSON(&msg); err != nil {
				t.Fatalf("ReadJSON: %v", err)
			}
			if msg.Type != console.ControlError || msg.Code != tt.wantCode {
				t.Errorf("frame = %+v, want an error frame with code %q", msg, tt.wantCode)
			}
			if msg.Message == "" || msg.Message == "None" {
				t.Errorf("frame message = %q, want a short description", msg.Message)
			}
		})
	}
}

func TestLogOptionsFromQueryRejectsInvalidNumbers(t *testing.T) {
	for _, query := range []string{"tailLines=-1", "tailLines=abc", "sinceSeconds=1.5"} {
		req := httptest.NewRequest(http.MethodGet, "/logs?"+query, nil)
		_, err := logOptionsFromQuery(req)
		if got := consoleErrorStatus(err); got != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want %d", query, got, http.StatusBadRequest)
		}
		if code := mkerrors.GetCode(err); code != console.ErrInvalidLogOptionCode {
			t.Errorf("%s: error = %v, want code %s", query, err, console.ErrInvalidLogOptionCode)
		}
	}
}

type stubConsoleProvider struct {
	*models.DefaultLocalProvider
	connection *connections.Connection
}

func (p *stubConsoleProvider) GetConnectionByID(_ string, _ core.Uuid) (*connections.Connection, int, error) {
	return p.connection, http.StatusOK, nil
}

type stubConsoleFactory struct {
	kind   string
	driver console.Driver
}

func (f *stubConsoleFactory) Kind() string { return f.kind }
func (f *stubConsoleFactory) NewDriver(_ context.Context, _ console.ConnectionContext) (console.Driver, error) {
	return f.driver, nil
}

type stubConsoleDriver struct {
	caps console.Capabilities
}

func (d *stubConsoleDriver) Capabilities(_ context.Context, _ console.TargetRef) (console.Capabilities, error) {
	return d.caps, nil
}

func TestServeConsole_NilUser(t *testing.T) {
	t.Run("plain HTTP returns 401 unauthorized", func(t *testing.T) {
		h := newConsoleTestHandler(t)
		req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/x/console/logs", nil)
		rec := httptest.NewRecorder()

		h.serveConsole(rec, req, nil, nil, console.KindLogs, func(context.Context, console.Driver, console.TargetRef, *console.Socket) error {
			t.Fatal("run callback must not be invoked when user is nil")
			return nil
		})

		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
		var body struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decoding body: %v", err)
		}
		if body.Code != ErrGetUserDetailsCode {
			t.Errorf("code = %q, want %q", body.Code, ErrGetUserDetailsCode)
		}
	})

	t.Run("nil logger with nil user does not panic", func(t *testing.T) {
		h := &Handler{}
		req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/x/console/logs", nil)
		rec := httptest.NewRecorder()

		h.serveConsole(rec, req, nil, nil, console.KindLogs, func(context.Context, console.Driver, console.TargetRef, *console.Socket) error {
			t.Fatal("run callback must not be invoked when user is nil")
			return nil
		})

		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("WebSocket receives error control frame", func(t *testing.T) {
		h := newConsoleTestHandler(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.serveConsole(w, r, nil, nil, console.KindLogs, func(context.Context, console.Driver, console.TargetRef, *console.Socket) error {
				t.Fatal("run callback must not be invoked when user is nil")
				return nil
			})
		}))
		defer server.Close()

		client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		defer func() { _ = client.Close() }()
		_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))

		var msg console.ControlMessage
		if err := client.ReadJSON(&msg); err != nil {
			t.Fatalf("ReadJSON: %v", err)
		}
		if msg.Type != console.ControlError || msg.Code != ErrGetUserDetailsCode {
			t.Errorf("frame = %+v, want error frame with code %q", msg, ErrGetUserDetailsCode)
		}
	})
}

func TestServeConsole_NilLogger_UpgradeFailure(t *testing.T) {
	const testKind = "test-console-nil-logger"
	console.Default.Register(&stubConsoleFactory{
		kind:   testKind,
		driver: &stubConsoleDriver{caps: console.Capabilities{Logs: true}},
	})

	connID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	provider := &stubConsoleProvider{
		connection: &connections.Connection{
			ID:   connID,
			Kind: testKind,
		},
	}

	h := &Handler{log: nil}
	req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/"+connID.String()+"/console/logs?resource=pods&name=test-pod", nil)
	req = mux.SetURLVars(req, map[string]string{"connectionId": connID.String()})
	rec := httptest.NewRecorder()

	h.serveConsole(rec, req, user, provider, console.KindLogs, func(context.Context, console.Driver, console.TargetRef, *console.Socket) error {
		t.Fatal("run callback must not be invoked when WebSocket upgrade fails")
		return nil
	})

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d (from failed WebSocket upgrade)", rec.Code, http.StatusBadRequest)
	}
}

type failingConsoleResponseWriter struct {
	header http.Header
}

func (w *failingConsoleResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *failingConsoleResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func (w *failingConsoleResponseWriter) WriteHeader(int) {}

func TestGetConsoleCapabilities_NilLogger_EncodeFailure(t *testing.T) {
	const testKind = "test-console-caps-nil-logger"
	console.Default.Register(&stubConsoleFactory{
		kind:   testKind,
		driver: &stubConsoleDriver{caps: console.Capabilities{Logs: true}},
	})

	connID := uuid.Must(uuid.NewV4())
	provider := &stubConsoleProvider{
		connection: &connections.Connection{
			ID:   connID,
			Kind: testKind,
		},
	}

	h := &Handler{log: nil}
	req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/"+connID.String()+"/console/capabilities?resource=pods&name=test-pod", nil)
	req = mux.SetURLVars(req, map[string]string{"connectionId": connID.String()})
	w := &failingConsoleResponseWriter{}

	h.GetConsoleCapabilities(w, req, nil, nil, provider)
}
