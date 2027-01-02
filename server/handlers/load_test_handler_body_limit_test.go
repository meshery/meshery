package handlers

import (
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
)

// TestLoadTestHandlers_BoundedRequestBody verifies that LoadTestHandler
// and LoadTestUsingSMPHandler bound request-body reads to
// maxLoadTestPayloadSize: an oversized payload is rejected with 413, a
// payload exactly at the limit is read in full, and a body read error
// returns 400.
func TestLoadTestHandlers_BoundedRequestBody(t *testing.T) {
	const maxBytes = maxLoadTestPayloadSize
	if maxLoadTestPayloadSize != 4<<20 {
		t.Fatalf("maxLoadTestPayloadSize = %d, want 4 MiB", maxLoadTestPayloadSize)
	}
	readErr := stderrors.New("read failed")

	// Valid SMP JSON padded inside a string field so the closing braces
	// are the final bytes: a truncated read would fail JSON/YAML decoding
	// with ErrUnmarshalCode instead of reaching the blank-name check,
	// which is how the exact-limit case proves the whole body was read.
	prefix := `{"test":{"name":"","clients":[{"load_generator":"fortio"}],"pad":"`
	suffix := `"}}`
	exactLimit := prefix + strings.Repeat("a", maxBytes-len(prefix)-len(suffix)) + suffix

	handlers := []struct {
		name   string
		invoke func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, provider models.Provider)
	}{
		{
			name: "LoadTestHandler",
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, provider models.Provider) {
				h.LoadTestHandler(rec, req, nil, nil, provider)
			},
		},
		{
			name: "LoadTestUsingSMPHandler",
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, provider models.Provider) {
				h.LoadTestUsingSMPHandler(rec, req, nil, nil, provider)
			},
		},
	}

	for _, tc := range handlers {
		t.Run(tc.name+" reads payload at exact limit in full", func(t *testing.T) {
			h := &Handler{log: newTestLogger(t)}
			provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			req := httptest.NewRequest(http.MethodPost, "/api/perf/profile/run", strings.NewReader(exactLimit))
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d (body=%q)", http.StatusBadRequest, rec.Code, rec.Body.String())
			}
			assertMeshkitErrorBody(t, rec, ErrBlankNameCode)
		})

		t.Run(tc.name+" rejects oversized payload with 413", func(t *testing.T) {
			h := &Handler{log: newTestLogger(t)}
			provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			req := httptest.NewRequest(http.MethodPost, "/api/perf/profile/run", strings.NewReader(exactLimit+"a"))
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, provider)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, rec.Code)
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
		})

		t.Run(tc.name+" returns 400 on body read error", func(t *testing.T) {
			h := &Handler{log: newTestLogger(t)}
			provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			req := httptest.NewRequest(http.MethodPost, "/api/perf/profile/run", failingReadCloser{err: readErr})
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
		})
	}

	t.Run("LoadTestHandler rejects oversized cert payload with 413", func(t *testing.T) {
		h := &Handler{log: newTestLogger(t)}
		provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
		req := httptest.NewRequest(http.MethodPost, "/api/perf/profile?cert=true", strings.NewReader(exactLimit+"a"))
		rec := httptest.NewRecorder()
		h.LoadTestHandler(rec, req, nil, nil, provider)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, rec.Code)
		}
		assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
	})
}
