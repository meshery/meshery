package handlers

import (
	"encoding/json"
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

type mockNilConnectionProvider struct {
	*models.DefaultLocalProvider
	status int
}

func (m *mockNilConnectionProvider) GetConnectionByID(_ string, _ uuid.UUID) (*connections.Connection, int, error) {
	status := m.status
	if status == 0 {
		status = http.StatusOK
	}
	return nil, status, nil
}

type typedNilHandlerLogger struct {
	logger.Handler
}

func TestConsoleHandlers_NilUser_ReturnsUnauthorizedWithoutPanic(t *testing.T) {
	h := &Handler{log: nil}
	connID := uuid.Must(uuid.NewV4()).String()

	t.Run("terminal handler with nil user and nil logger", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/"+connID+"/console/terminal", nil)
		req = mux.SetURLVars(req, map[string]string{"connectionId": connID})
		rec := httptest.NewRecorder()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("TerminalConsoleHandler panicked on nil user: %v", r)
			}
		}()

		h.TerminalConsoleHandler(rec, req, nil, nil, nil)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 Unauthorized, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), ErrRetrieveUserTokenCode) {
			t.Errorf("expected response to contain %q, got %s", ErrRetrieveUserTokenCode, rec.Body.String())
		}
	})

	t.Run("log handler with nil user and invalid query returns 401 before parsing options", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/"+connID+"/console/logs?tailLines=abc", nil)
		req = mux.SetURLVars(req, map[string]string{"connectionId": connID})
		rec := httptest.NewRecorder()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("LogConsoleHandler panicked on nil user: %v", r)
			}
		}()

		h.LogConsoleHandler(rec, req, nil, nil, nil)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 Unauthorized, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), ErrRetrieveUserTokenCode) {
			t.Errorf("expected response to contain %q, got %s", ErrRetrieveUserTokenCode, rec.Body.String())
		}
	})

	t.Run("websocket terminal handler with nil user and nil logger sends coded auth error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = mux.SetURLVars(r, map[string]string{"connectionId": connID})
			h.TerminalConsoleHandler(w, r, nil, nil, nil)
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
		if msg.Type != console.ControlError || msg.Code != ErrRetrieveUserTokenCode {
			t.Fatalf("frame = %+v, want error frame with code %q", msg, ErrRetrieveUserTokenCode)
		}
	})
}

func TestFetchConnection_NilAndTypedNilProvider_ReturnsInternalServerError(t *testing.T) {
	connID := uuid.Must(uuid.NewV4()).String()
	var typedNilProvider *models.DefaultLocalProvider

	tests := []struct {
		name     string
		provider models.Provider
	}{
		{"untyped nil provider", nil},
		{"typed-nil provider", typedNilProvider},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/"+connID+"/console/capabilities", nil)
			req = mux.SetURLVars(req, map[string]string{"connectionId": connID})

			conn, status, err := fetchConnection(req, "test-token", tc.provider)
			if conn != nil {
				t.Fatalf("expected nil connection, got %+v", conn)
			}
			if status != http.StatusInternalServerError {
				t.Fatalf("expected status 500, got %d", status)
			}
			if got := mkerrors.GetCode(err); got != ErrNilProviderCode {
				t.Fatalf("expected error code %q, got %q (err: %v)", ErrNilProviderCode, got, err)
			}
		})
	}
}

func TestFetchConnection_NilConnection_PreservesFailureStatusAndDefaultsSuccessToNotFound(t *testing.T) {
	connID := uuid.Must(uuid.NewV4()).String()

	tests := []struct {
		name           string
		providerStatus int
		wantStatus     int
	}{
		{"success status defaults to 404", http.StatusOK, http.StatusNotFound},
		{"failure status 500 is preserved", http.StatusInternalServerError, http.StatusInternalServerError},
		{"failure status 403 is preserved", http.StatusForbidden, http.StatusForbidden},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/"+connID+"/console/capabilities", nil)
			req = mux.SetURLVars(req, map[string]string{"connectionId": connID})

			conn, status, err := fetchConnection(req, "test-token", &mockNilConnectionProvider{status: tc.providerStatus})
			if conn != nil {
				t.Fatalf("expected nil connection, got %+v", conn)
			}
			if status != tc.wantStatus {
				t.Fatalf("expected status %d, got %d", tc.wantStatus, status)
			}
			if got := mkerrors.GetCode(err); got != ErrGetConnectionsCode {
				t.Fatalf("expected error code %q, got %q (err: %v)", ErrGetConnectionsCode, got, err)
			}
		})
	}
}

func TestGetConsoleCapabilities_NilProviderAndNilLogger_DoesNotPanic(t *testing.T) {
	h := &Handler{log: nil}
	connID := uuid.Must(uuid.NewV4()).String()
	req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections/"+connID+"/console/capabilities", nil)
	req = mux.SetURLVars(req, map[string]string{"connectionId": connID})
	rec := httptest.NewRecorder()

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("GetConsoleCapabilities panicked: %v", r)
		}
	}()

	h.GetConsoleCapabilities(rec, req, nil, nil, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500 Internal Server Error, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrNilProviderCode) {
		t.Errorf("expected response to contain %q, got %s", ErrNilProviderCode, rec.Body.String())
	}
}

func TestLogConsoleError_NilLogger_DoesNotPanic(t *testing.T) {
	var typedNilLog *typedNilHandlerLogger
	tests := []struct {
		name string
		log  logger.Handler
	}{
		{"untyped nil logger", nil},
		{"typed-nil logger", typedNilLog},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{log: tc.log}
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("logConsoleError panicked with %s: %v", tc.name, r)
				}
			}()

			h.logConsoleError(ErrEmptyConnectionID(), http.StatusBadRequest)
			h.logConsoleError(ErrNilProvider(), http.StatusInternalServerError)
		})
	}
}
