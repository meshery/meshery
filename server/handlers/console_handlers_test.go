package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/meshery/meshery/server/console"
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
