package handlers

import (
	"context"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
)

// TestCredentialHandlers_BoundedRequestBody verifies that SaveUserCredential
// and UpdateUserCredential bound request-body reads to
// maxCredentialPayloadSize: an oversized payload is rejected with 413, a
// payload exactly at the limit is read in full and accepted, and a body
// read error returns 400.
func TestCredentialHandlers_BoundedRequestBody(t *testing.T) {
	const maxBytes = maxCredentialPayloadSize
	if maxCredentialPayloadSize != 4<<20 {
		t.Fatalf("maxCredentialPayloadSize = %d, want 4 MiB", maxCredentialPayloadSize)
	}
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	// Valid credential JSON padded inside the name field so the closing
	// brace is the final byte: a truncated read would fail JSON decoding
	// instead of succeeding, which is how the exact-limit case proves the
	// whole body was read.
	prefix := `{"name":"`
	suffix := `","type":"token","secret":{}}`
	exactLimit := prefix + strings.Repeat("a", maxBytes-len(prefix)-len(suffix)) + suffix
	oversized := exactLimit + "a"
	readErr := stderrors.New("read failed")

	handlers := []struct {
		name       string
		method     string
		success    int
		invoke     func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, p *credentialSpyProvider)
		providerFn func(p *credentialSpyProvider) bool
	}{
		{
			name:    "SaveUserCredential",
			method:  http.MethodPost,
			success: http.StatusCreated,
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, p *credentialSpyProvider) {
				h.SaveUserCredential(rec, req, nil, authUser, p)
			},
			providerFn: func(p *credentialSpyProvider) bool { return p.observedSave.Load() != nil },
		},
		{
			name:    "UpdateUserCredential",
			method:  http.MethodPut,
			success: http.StatusOK,
			invoke: func(h *Handler, rec *httptest.ResponseRecorder, req *http.Request, p *credentialSpyProvider) {
				h.UpdateUserCredential(rec, req, nil, authUser, p)
			},
			providerFn: func(p *credentialSpyProvider) bool { return p.observedUpdate.Load() != nil },
		},
	}

	for _, tc := range handlers {
		t.Run(tc.name+" accepts payload at exact limit", func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			p := newCredentialSpyProvider()
			req := httptest.NewRequest(tc.method, "/api/integrations/credentials", strings.NewReader(exactLimit))
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, p)

			if rec.Code != tc.success {
				t.Fatalf("expected status %d, got %d (body=%q)", tc.success, rec.Code, rec.Body.String())
			}
			if !tc.providerFn(p) {
				t.Fatalf("provider was not invoked for exact-limit payload")
			}
		})

		t.Run(tc.name+" rejects oversized payload with 413", func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			p := newCredentialSpyProvider()
			req := httptest.NewRequest(tc.method, "/api/integrations/credentials", strings.NewReader(oversized))
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, p)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, rec.Code)
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
			if tc.providerFn(p) {
				t.Fatalf("provider must not be invoked for oversized payload")
			}
		})

		t.Run(tc.name+" returns 400 on body read error", func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			p := newCredentialSpyProvider()
			req := httptest.NewRequest(tc.method, "/api/integrations/credentials", failingReadCloser{err: readErr})
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			rec := httptest.NewRecorder()

			tc.invoke(h, rec, req, p)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
			if tc.providerFn(p) {
				t.Fatalf("provider must not be invoked on body read error")
			}
		})
	}
}
