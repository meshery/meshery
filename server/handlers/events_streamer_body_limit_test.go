package handlers

import (
	stderrors "errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
)

// TestEventHandlers_BoundedRequestBody verifies that the event handlers
// that read a request body bound the read to maxEventPayloadSize: an
// oversized payload is rejected with 413, a payload exactly at the limit
// is read in full and accepted, and a body read error returns 400.
func TestEventHandlers_BoundedRequestBody(t *testing.T) {
	const maxBytes = maxEventPayloadSize
	if maxEventPayloadSize != 4<<20 {
		t.Fatalf("maxEventPayloadSize = %d, want 4 MiB", maxEventPayloadSize)
	}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	eventID := uuid.Must(uuid.NewV4())
	readErr := stderrors.New("read failed")

	// Each exact-limit body is valid JSON padded inside a string field so
	// the closing brace is the final byte: a truncated read would fail
	// JSON decoding instead of succeeding, which is how the exact-limit
	// case proves the whole body was read.
	pad := func(prefix, suffix string) string {
		return prefix + strings.Repeat("a", maxBytes-len(prefix)-len(suffix)) + suffix
	}

	handlers := []struct {
		name       string
		method     string
		path       string
		exactLimit string
		success    int
		invoke     func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, spy *eventsSpyProvider)
		providerFn func(spy *eventsSpyProvider) bool
	}{
		{
			name:       "UpdateEventStatus",
			method:     http.MethodPut,
			path:       "/api/system/events/" + eventID.String(),
			exactLimit: pad(`{"status":"read","pad":"`, `"}`),
			success:    http.StatusOK,
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, spy *eventsSpyProvider) {
				req = mux.SetURLVars(req, map[string]string{"id": eventID.String()})
				h.UpdateEventStatus(rec, req, nil, user, spy)
			},
			providerFn: func(spy *eventsSpyProvider) bool { return spy.updateEventStatusCalled.Load() },
		},
		{
			name:       "BulkUpdateEventStatus",
			method:     http.MethodPut,
			path:       "/api/system/events",
			exactLimit: pad(fmt.Sprintf(`{"status":"read","ids":[%q],"pad":"`, eventID.String()), `"}`),
			success:    http.StatusOK,
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, spy *eventsSpyProvider) {
				h.BulkUpdateEventStatus(rec, req, nil, user, spy)
			},
			providerFn: func(spy *eventsSpyProvider) bool { return spy.bulkUpdateCalled.Load() },
		},
		{
			name:       "BulkDeleteEvent",
			method:     http.MethodDelete,
			path:       "/api/system/events",
			exactLimit: pad(fmt.Sprintf(`{"ids":[%q],"pad":"`, eventID.String()), `"}`),
			success:    http.StatusOK,
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, spy *eventsSpyProvider) {
				h.BulkDeleteEvent(rec, req, nil, user, spy)
			},
			providerFn: func(spy *eventsSpyProvider) bool { return spy.bulkDeleteCalled.Load() },
		},
		{
			name:       "ClientEventHandler",
			method:     http.MethodPost,
			path:       "/api/system/events",
			exactLimit: pad(fmt.Sprintf(`{"actedUpon":%q,"action":"view","category":"system","severity":"informational","description":"`, eventID.String()), `"}`),
			success:    http.StatusCreated,
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, spy *eventsSpyProvider) {
				h.ClientEventHandler(rec, req, nil, user, spy)
			},
			providerFn: func(spy *eventsSpyProvider) bool { return spy.persistClientEventCalled.Load() },
		},
	}

	for _, tc := range handlers {
		t.Run(tc.name+" accepts payload at exact limit", func(t *testing.T) {
			h := &Handler{log: newTestLogger(t)}
			spy := newEventsSpyProvider()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.exactLimit))
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, spy)

			if rec.Code != tc.success {
				t.Fatalf("expected status %d, got %d (body=%q)", tc.success, rec.Code, rec.Body.String())
			}
			if !tc.providerFn(spy) {
				t.Fatalf("provider was not invoked for exact-limit payload")
			}
		})

		t.Run(tc.name+" rejects oversized payload with 413", func(t *testing.T) {
			h := &Handler{log: newTestLogger(t)}
			spy := newEventsSpyProvider()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.exactLimit+"a"))
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, spy)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, rec.Code)
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
			if tc.providerFn(spy) {
				t.Fatalf("provider must not be invoked for oversized payload")
			}
		})

		t.Run(tc.name+" returns 400 on body read error", func(t *testing.T) {
			h := &Handler{log: newTestLogger(t)}
			spy := newEventsSpyProvider()
			req := httptest.NewRequest(tc.method, tc.path, failingReadCloser{err: readErr})
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, spy)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
			if tc.providerFn(spy) {
				t.Fatalf("provider must not be invoked on body read error")
			}
		})
	}
}
