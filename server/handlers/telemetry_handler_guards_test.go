package handlers

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/schemas/models/core"
)

type failingResponseWriter struct {
	header http.Header
}

func (f *failingResponseWriter) Header() http.Header {
	if f.header == nil {
		f.header = make(http.Header)
	}
	return f.header
}

func (f *failingResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func (f *failingResponseWriter) WriteHeader(int) {}

func newTelemetryRequest(method, connectionID string, body []byte, nilBody bool) *http.Request {
	var req *http.Request
	if nilBody {
		req = httptest.NewRequest(method, "/api/telemetry/test", nil)
		req.Body = nil
	} else {
		req = httptest.NewRequest(method, "/api/telemetry/test", bytes.NewReader(body))
	}
	req = mux.SetURLVars(req, map[string]string{"connectionID": connectionID})
	req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
	return req
}

func TestTelemetryHandlers_NilAndOversizedBody(t *testing.T) {
	validID := uuid.Must(uuid.NewV4())
	oversized := bytes.Repeat([]byte("a"), maxTelemetryPayloadSize+1)

	promProvider := newTelemetrySpyProvider()
	promProvider.getConnectionFn = func(_ string, id core.Uuid) (*connections.Connection, int, error) {
		return &connections.Connection{ID: id, Kind: "prometheus", Name: "prom", Status: connections.CONNECTED}, http.StatusOK, nil
	}
	grafProvider := newTelemetrySpyProvider()
	grafProvider.getConnectionFn = func(_ string, id core.Uuid) (*connections.Connection, int, error) {
		return &connections.Connection{ID: id, Kind: "grafana", Name: "graf", Status: connections.CONNECTED}, http.StatusOK, nil
	}

	h := &Handler{}

	cases := []struct {
		name     string
		nilBody  bool
		body     []byte
		wantCode int
		call     func(w http.ResponseWriter, r *http.Request)
	}{
		{
			name:     "prometheus batch nil body",
			nilBody:  true,
			wantCode: http.StatusBadRequest,
			call: func(w http.ResponseWriter, r *http.Request) {
				h.PrometheusTelemetryQueryRangeBatchHandler(w, r, nil, nil, promProvider)
			},
		},
		{
			name:     "prometheus batch oversized body",
			body:     oversized,
			wantCode: http.StatusRequestEntityTooLarge,
			call: func(w http.ResponseWriter, r *http.Request) {
				h.PrometheusTelemetryQueryRangeBatchHandler(w, r, nil, nil, promProvider)
			},
		},
		{
			name:     "prometheus panels nil body",
			nilBody:  true,
			wantCode: http.StatusBadRequest,
			call: func(w http.ResponseWriter, r *http.Request) {
				h.PrometheusTelemetryPanelsHandler(w, r, nil, nil, promProvider)
			},
		},
		{
			name:     "prometheus panels oversized body",
			body:     oversized,
			wantCode: http.StatusRequestEntityTooLarge,
			call: func(w http.ResponseWriter, r *http.Request) {
				h.PrometheusTelemetryPanelsHandler(w, r, nil, nil, promProvider)
			},
		},
		{
			name:     "grafana batch nil body",
			nilBody:  true,
			wantCode: http.StatusBadRequest,
			call: func(w http.ResponseWriter, r *http.Request) {
				h.GrafanaTelemetryQueryRangeBatchHandler(w, r, nil, nil, grafProvider)
			},
		},
		{
			name:     "grafana batch oversized body",
			body:     oversized,
			wantCode: http.StatusRequestEntityTooLarge,
			call: func(w http.ResponseWriter, r *http.Request) {
				h.GrafanaTelemetryQueryRangeBatchHandler(w, r, nil, nil, grafProvider)
			},
		},
		{
			name:     "grafana pinned nil body",
			nilBody:  true,
			wantCode: http.StatusBadRequest,
			call: func(w http.ResponseWriter, r *http.Request) {
				h.GrafanaTelemetryPinnedBoardsHandler(w, r, nil, nil, grafProvider)
			},
		},
		{
			name:     "grafana pinned oversized body",
			body:     oversized,
			wantCode: http.StatusRequestEntityTooLarge,
			call: func(w http.ResponseWriter, r *http.Request) {
				h.GrafanaTelemetryPinnedBoardsHandler(w, r, nil, nil, grafProvider)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := newTelemetryRequest(http.MethodPost, validID.String(), tc.body, tc.nilBody)
			tc.call(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
}

func TestTelemetryHandlers_NilLoggerAndSystemIDDoNotPanic(t *testing.T) {
	h := &Handler{} // nil log, nil SystemID
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	validID := uuid.Must(uuid.NewV4())
	failProvider := newTelemetrySpyProvider()
	failProvider.getConnectionFn = func(_ string, _ core.Uuid) (*connections.Connection, int, error) {
		return nil, http.StatusNotFound, errors.New("not found")
	}

	t.Run("writeJSON with nil handler and nil logger", func(t *testing.T) {
		var nilHandler *Handler
		nilHandler.writeJSON(&failingResponseWriter{}, map[string]string{"ok": "1"})
		h.writeJSON(&failingResponseWriter{}, map[string]string{"ok": "1"})
	})

	t.Run("prometheus ping invalid UUID", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := newTelemetryRequest(http.MethodGet, "not-a-uuid", nil, true)
		h.PrometheusTelemetryPingHandler(rec, req, nil, user, failProvider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("prometheus ping failure", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := newTelemetryRequest(http.MethodGet, validID.String(), nil, true)
		h.PrometheusTelemetryPingHandler(rec, req, nil, user, failProvider)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
		}
	})

	t.Run("grafana ping invalid UUID", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := newTelemetryRequest(http.MethodGet, "not-a-uuid", nil, true)
		h.GrafanaTelemetryPingHandler(rec, req, nil, user, failProvider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("grafana ping failure", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := newTelemetryRequest(http.MethodGet, validID.String(), nil, true)
		h.GrafanaTelemetryPingHandler(rec, req, nil, user, failProvider)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
		}
	})

	t.Run("prometheus batch and panels invalid UUID", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.PrometheusTelemetryQueryRangeBatchHandler(rec, newTelemetryRequest(http.MethodPost, "bad", nil, true), nil, nil, failProvider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("batch status = %d, want %d", rec.Code, http.StatusBadRequest)
		}

		rec = httptest.NewRecorder()
		h.PrometheusTelemetryPanelsHandler(rec, newTelemetryRequest(http.MethodPost, "bad", nil, true), nil, nil, failProvider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("panels status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("grafana batch and pinned invalid UUID", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.GrafanaTelemetryQueryRangeBatchHandler(rec, newTelemetryRequest(http.MethodPost, "bad", nil, true), nil, nil, failProvider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("batch status = %d, want %d", rec.Code, http.StatusBadRequest)
		}

		rec = httptest.NewRecorder()
		h.GrafanaTelemetryPinnedBoardsHandler(rec, newTelemetryRequest(http.MethodPost, "bad", nil, true), nil, nil, failProvider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("pinned status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})
}
