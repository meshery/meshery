package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

type failingLogLevelResponseWriter struct {
	*httptest.ResponseRecorder
	writeErr error
}

func (w *failingLogLevelResponseWriter) Write(_ []byte) (int, error) {
	return 0, w.writeErr
}

func TestServerEventConfiguration_NilReceiverAndNilLoggerDoNotPanic(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler *Handler
	}{
		{name: "nil handler", handler: nil},
		{name: "nil logger", handler: &Handler{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("GET", func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/api/system/event/level", nil)
				rec := httptest.NewRecorder()
				tc.handler.ServerEventConfigurationGet(rec, req, nil, nil, nil)
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200", rec.Code)
				}
				var resp LogLevelResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
					t.Fatalf("unmarshal response: %v", err)
				}
				if resp.LogLevel != "" {
					t.Fatalf("logLevel = %q, want empty", resp.LogLevel)
				}
			})

			t.Run("PUT nil body", func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPut, "/api/system/event/level", nil)
				req.Body = nil
				rec := httptest.NewRecorder()
				tc.handler.ServerEventConfigurationSet(rec, req, nil, nil, nil)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400", rec.Code)
				}
			})

			t.Run("PUT nil request", func(t *testing.T) {
				rec := httptest.NewRecorder()
				tc.handler.ServerEventConfigurationSet(rec, nil, nil, nil, nil)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400", rec.Code)
				}
			})

			t.Run("PUT invalid JSON", func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPut, "/api/system/event/level", strings.NewReader(`{invalid`))
				rec := httptest.NewRecorder()
				tc.handler.ServerEventConfigurationSet(rec, req, nil, nil, nil)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400", rec.Code)
				}
			})

			t.Run("PUT invalid level", func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPut, "/api/system/event/level", strings.NewReader(`{"eventLogLevel":"not-a-level"}`))
				rec := httptest.NewRecorder()
				tc.handler.ServerEventConfigurationSet(rec, req, nil, nil, nil)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400", rec.Code)
				}
			})

			t.Run("PUT valid level", func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPut, "/api/system/event/level", strings.NewReader(`{"eventLogLevel":"debug"}`))
				rec := httptest.NewRecorder()
				tc.handler.ServerEventConfigurationSet(rec, req, nil, nil, nil)
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200", rec.Code)
				}
			})

			t.Run("encode error with nil logger", func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/api/system/event/level", nil)
				rec := httptest.NewRecorder()
				w := &failingLogLevelResponseWriter{ResponseRecorder: rec, writeErr: fmt.Errorf("write failed")}
				tc.handler.ServerEventConfigurationGet(w, req, nil, nil, nil)
			})
		})
	}
}

func TestServerEventConfiguration_SetsAndGetsLevel(t *testing.T) {
	t.Run("PUT canonical key updates level", func(t *testing.T) {
		h := &Handler{log: newTestLogger(t)}
		h.log.SetLevel(logrus.InfoLevel)

		req := httptest.NewRequest(http.MethodPut, "/api/system/event/level", strings.NewReader(`{"eventLogLevel":"debug"}`))
		rec := httptest.NewRecorder()
		h.ServerEventConfigurationHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
		if h.log.GetLevel() != logrus.DebugLevel {
			t.Fatalf("logger level = %v, want %v", h.log.GetLevel(), logrus.DebugLevel)
		}
	})

	t.Run("PUT oversized body returns 413 and leaves level unchanged", func(t *testing.T) {
		h := &Handler{log: newTestLogger(t)}
		h.log.SetLevel(logrus.InfoLevel)

		base := `{"eventLogLevel":"debug"}`
		body := base + strings.Repeat(" ", maxServerEventConfigurationPayloadSize-len(base)+1)
		req := httptest.NewRequest(http.MethodPut, "/api/system/event/level", strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServerEventConfigurationHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413; body: %s", rec.Code, rec.Body.String())
		}
		if h.log.GetLevel() != logrus.InfoLevel {
			t.Fatalf("logger level = %v, want %v", h.log.GetLevel(), logrus.InfoLevel)
		}
	})

	t.Run("PUT body just under cap succeeds and applies level", func(t *testing.T) {
		h := &Handler{log: newTestLogger(t)}
		h.log.SetLevel(logrus.InfoLevel)

		base := `{"eventLogLevel":"debug"}`
		body := base + strings.Repeat(" ", maxServerEventConfigurationPayloadSize-len(base)-1)
		req := httptest.NewRequest(http.MethodPut, "/api/system/event/level", strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServerEventConfigurationHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
		if h.log.GetLevel() != logrus.DebugLevel {
			t.Fatalf("logger level = %v, want %v", h.log.GetLevel(), logrus.DebugLevel)
		}
	})

	t.Run("PUT trailing JSON data returns 400 and leaves level unchanged", func(t *testing.T) {
		h := &Handler{log: newTestLogger(t)}
		h.log.SetLevel(logrus.InfoLevel)

		req := httptest.NewRequest(http.MethodPut, "/api/system/event/level", strings.NewReader(`{"eventLogLevel":"debug"}{"eventLogLevel":"warn"}`))
		rec := httptest.NewRecorder()
		h.ServerEventConfigurationHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body: %s", rec.Code, rec.Body.String())
		}
		if h.log.GetLevel() != logrus.InfoLevel {
			t.Fatalf("logger level = %v, want %v", h.log.GetLevel(), logrus.InfoLevel)
		}
	})

	t.Run("GET returns configured level", func(t *testing.T) {
		h := &Handler{log: newTestLogger(t)}
		h.log.SetLevel(logrus.DebugLevel)

		req := httptest.NewRequest(http.MethodGet, "/api/system/event/level", nil)
		rec := httptest.NewRecorder()
		h.ServerEventConfigurationHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var resp LogLevelResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if resp.LogLevel != "debug" {
			t.Fatalf("logLevel = %q, want %q", resp.LogLevel, "debug")
		}
	})

	t.Run("POST returns 405 MethodNotAllowed", func(t *testing.T) {
		h := &Handler{log: newTestLogger(t)}
		req := httptest.NewRequest(http.MethodPost, "/api/system/event/level", nil)
		rec := httptest.NewRecorder()
		h.ServerEventConfigurationHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want 405", rec.Code)
		}
	})
}
