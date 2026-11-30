package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"

	"github.com/meshery/meshery/server/models"
)

// recordingKeysProvider scripts GetUsersKeys and records the arguments the
// handler passed through, so the tests can assert both the response mapping and
// that validation did not alter a valid request. called distinguishes "the
// handler never reached the provider" from "the handler called it with an empty
// organization ID", which a gotOrgID == "" assertion cannot tell apart.
type recordingKeysProvider struct {
	*models.DefaultLocalProvider
	resp     []byte
	err      error
	called   bool
	gotToken string
	gotOrgID string
}

func newRecordingKeysProvider(resp []byte, err error) *recordingKeysProvider {
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	return &recordingKeysProvider{DefaultLocalProvider: base, resp: resp, err: err}
}

func (p *recordingKeysProvider) GetUsersKeys(token, _, _, _, _, _ string, orgID string) ([]byte, error) {
	p.called = true
	p.gotToken = token
	p.gotOrgID = orgID
	return p.resp, p.err
}

// TestGetUsersKeys_NilProviderIsServerError pins the guard: a nil provider used
// to be dereferenced directly, so a provider that failed to initialize took the
// whole server down with a SIGSEGV instead of failing the one request.
func TestGetUsersKeys_NilProviderIsServerError(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	req := withTokenContext(httptest.NewRequest(http.MethodGet, "/api/identity/orgs/"+uuid.Must(uuid.NewV4()).String()+"/users/keys", nil))
	rec := httptest.NewRecorder()

	h.GetUsersKeys(rec, req, nil, nil, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	if decoded := decodeErrorBody(t, rec.Body.Bytes()); decoded.Code != ErrNilProviderCode {
		t.Errorf("code = %q, want %q", decoded.Code, ErrNilProviderCode)
	}
}

// TestGetUsersKeys_InvalidOrganizationIDIsBadRequest verifies that a malformed
// organization identifier is rejected at the boundary instead of being handed
// to the provider, where it surfaced as an unclassified downstream error.
func TestGetUsersKeys_InvalidOrganizationIDIsBadRequest(t *testing.T) {
	for _, orgID := range []string{"not-a-uuid", "12345", "abc/def", uuid.Nil.String()} {
		t.Run(orgID, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			provider := newRecordingKeysProvider([]byte(`{"keys":[]}`), nil)

			req := withTokenContext(httptest.NewRequest(http.MethodGet, "/api/identity/orgs/"+orgID+"/users/keys", nil))
			req = mux.SetURLVars(req, map[string]string{"orgID": orgID})
			rec := httptest.NewRecorder()

			h.GetUsersKeys(rec, req, nil, nil, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			if decoded := decodeErrorBody(t, rec.Body.Bytes()); decoded.Code != models.ErrInvalidUUIDValueCode {
				t.Errorf("code = %q, want %q", decoded.Code, models.ErrInvalidUUIDValueCode)
			}
			if provider.called {
				t.Error("provider was called, want no call at all")
			}
		})
	}
}

// TestGetUsersKeys_ValidOrganizationIDReachesProvider keeps the validation
// honest: a well-formed identifier must pass through untouched, together with
// the request token.
func TestGetUsersKeys_ValidOrganizationIDReachesProvider(t *testing.T) {
	tests := []struct {
		name  string
		orgID string
	}{
		{name: "organization id", orgID: uuid.Must(uuid.NewV4()).String()},
		{name: "no organization id", orgID: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			provider := newRecordingKeysProvider([]byte(`{"keys":[]}`), nil)

			req := withTokenContext(httptest.NewRequest(http.MethodGet, "/api/identity/orgs/"+tc.orgID+"/users/keys", nil))
			req = mux.SetURLVars(req, map[string]string{"orgID": tc.orgID})
			rec := httptest.NewRecorder()

			h.GetUsersKeys(rec, req, nil, nil, provider)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusOK, rec.Body.String())
			}
			if got := rec.Body.String(); got != `{"keys":[]}` {
				t.Errorf("body = %q, want the provider payload verbatim", got)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("content-type = %q, want application/json", ct)
			}
			if provider.gotOrgID != tc.orgID {
				t.Errorf("provider got orgID %q, want %q", provider.gotOrgID, tc.orgID)
			}
			if provider.gotToken != "test-token" {
				t.Errorf("provider got token %q, want %q", provider.gotToken, "test-token")
			}
		})
	}
}

// TestGetUsersKeys_NotFoundIs404 pins the status this endpoint returns when the
// organization does not exist, for both shapes the provider layer reports it.
//
// No branch in the handler is needed for this. models.ErrResultNotFound tags the
// error with httputil.WithProviderStatus(..., http.StatusNotFound)
// (server/models/error.go), and providerStatus (server/handlers/utils.go) reads
// that tag back through httputil.StatusForProviderError, so the status survives
// the ErrGetUsersKeys envelope. The test pins that so a later change to either
// piece cannot silently turn a missing organization into a 502.
func TestGetUsersKeys_NotFoundIs404(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "local provider reports the record is missing", err: models.ErrResultNotFound(errors.New("organization not found"))},
		{name: "remote provider answers 404", err: models.ErrFetch(errors.New("failed to fetch keys"), "not found", http.StatusNotFound)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			provider := newRecordingKeysProvider(nil, tc.err)

			orgID := uuid.Must(uuid.NewV4()).String()
			req := withTokenContext(httptest.NewRequest(http.MethodGet, "/api/identity/orgs/"+orgID+"/users/keys", nil))
			req = mux.SetURLVars(req, map[string]string{"orgID": orgID})
			rec := httptest.NewRecorder()

			h.GetUsersKeys(rec, req, nil, nil, provider)

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusNotFound, rec.Body.String())
			}
		})
	}
}

// TestGetUsersKeys_NilLogger_DoesNotPanic ensures that error paths and success paths
// do not panic when the handler logger is nil.
func TestGetUsersKeys_NilLogger_DoesNotPanic(t *testing.T) {
	tests := []struct {
		name       string
		token      bool
		provider   models.Provider
		orgID      string
		wantStatus int
	}{
		{
			name:       "missing token",
			token:      false,
			provider:   newRecordingKeysProvider([]byte(`{"keys":[]}`), nil),
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "nil provider",
			token:      true,
			provider:   nil,
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "invalid orgID",
			token:      true,
			provider:   newRecordingKeysProvider([]byte(`{"keys":[]}`), nil),
			orgID:      "invalid-uuid",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "nil orgID UUID",
			token:      true,
			provider:   newRecordingKeysProvider([]byte(`{"keys":[]}`), nil),
			orgID:      uuid.Nil.String(),
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "provider error",
			token:      true,
			provider:   newRecordingKeysProvider(nil, errors.New("upstream failure")),
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "success",
			token:      true,
			provider:   newRecordingKeysProvider([]byte(`{"keys":[]}`), nil),
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{
				config: &models.HandlerConfig{
					Providers:          map[string]models.Provider{},
					ProviderCookieName: "meshery-provider",
				},
				log: nil,
			}

			req := httptest.NewRequest(http.MethodGet, "/api/identity/orgs/"+tc.orgID+"/users/keys", nil)
			if tc.token {
				req = withTokenContext(req)
			}
			if tc.orgID != "" {
				req = mux.SetURLVars(req, map[string]string{"orgID": tc.orgID})
			}
			rec := httptest.NewRecorder()

			// Must not panic with nil logger
			h.GetUsersKeys(rec, req, nil, nil, tc.provider)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

// TestGetUsersKeys_NilReceiver verifies that a nil *Handler receiver does not panic.
func TestGetUsersKeys_NilReceiver(t *testing.T) {
	var h *Handler

	t.Run("nil receiver with nil provider error", func(t *testing.T) {
		req := withTokenContext(httptest.NewRequest(http.MethodGet, "/api/identity/orgs/11111111-1111-1111-1111-111111111111/users/keys", nil))
		req = mux.SetURLVars(req, map[string]string{"orgID": "11111111-1111-1111-1111-111111111111"})
		rec := httptest.NewRecorder()

		assert.NotPanics(t, func() {
			h.GetUsersKeys(rec, req, nil, nil, nil)
		})
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})

	t.Run("nil receiver with invalid orgID", func(t *testing.T) {
		req := withTokenContext(httptest.NewRequest(http.MethodGet, "/api/identity/orgs/invalid-uuid/users/keys", nil))
		req = mux.SetURLVars(req, map[string]string{"orgID": "invalid-uuid"})
		rec := httptest.NewRecorder()

		assert.NotPanics(t, func() {
			h.GetUsersKeys(rec, req, nil, nil, newRecordingKeysProvider([]byte(`{"keys":[]}`), nil))
		})
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("nil receiver with nil orgID UUID", func(t *testing.T) {
		req := withTokenContext(httptest.NewRequest(http.MethodGet, "/api/identity/orgs/"+uuid.Nil.String()+"/users/keys", nil))
		req = mux.SetURLVars(req, map[string]string{"orgID": uuid.Nil.String()})
		rec := httptest.NewRecorder()

		assert.NotPanics(t, func() {
			h.GetUsersKeys(rec, req, nil, nil, newRecordingKeysProvider([]byte(`{"keys":[]}`), nil))
		})
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})
}

