package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

func TestSavePerformanceProfileHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	body := []byte(`{"name":"test-profile"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/perf/profile", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	h.SavePerformanceProfileHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500 Internal Server Error, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "provider not initialized") {
		t.Errorf("expected 'provider not initialized', got %s", rec.Body.String())
	}
}

func TestGetPerformanceProfilesHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	req := httptest.NewRequest(http.MethodGet, "/api/perf/profile", nil)
	rec := httptest.NewRecorder()

	h.GetPerformanceProfilesHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500 Internal Server Error, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "provider not initialized") {
		t.Errorf("expected 'provider not initialized', got %s", rec.Body.String())
	}
}

func TestDeletePerformanceProfileHandler_MissingID_ReturnsBadRequest(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	req := httptest.NewRequest(http.MethodDelete, "/api/perf/profile/", nil)
	rec := httptest.NewRecorder()

	h.DeletePerformanceProfileHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 Bad Request, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "performanceProfileId is required") {
		t.Errorf("expected 'performanceProfileId is required', got %s", rec.Body.String())
	}
}

func TestDeletePerformanceProfileHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	req := httptest.NewRequest(http.MethodDelete, "/api/perf/profile/profile-123", nil)
	req = mux.SetURLVars(req, map[string]string{"performanceProfileId": "profile-123"})
	rec := httptest.NewRecorder()

	h.DeletePerformanceProfileHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500 Internal Server Error, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "provider not initialized") {
		t.Errorf("expected 'provider not initialized', got %s", rec.Body.String())
	}
}

func TestDeletePerformanceProfileHandler_InvalidUUID_ReturnsBadRequest(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()

	req := httptest.NewRequest(http.MethodDelete, "/api/user/performance/profiles/not-a-valid-uuid", nil)
	req = mux.SetURLVars(req, map[string]string{"performanceProfileId": "not-a-valid-uuid"})
	rec := httptest.NewRecorder()

	h.DeletePerformanceProfileHandler(rec, req, nil, nil, base)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 Bad Request on invalid UUID, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
		t.Errorf("expected error body to contain %s, got: %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
	}
}

// deletePerfProfileErrProvider fails performance profile deletes with err.
type deletePerfProfileErrProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *deletePerfProfileErrProvider) DeletePerformanceProfile(_ *http.Request, _ string) ([]byte, error) {
	return nil, p.err
}

func TestDeletePerformanceProfileHandler_NotFoundIs404(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode int
	}{
		{"local provider not found", models.ErrResultNotFound(fmt.Errorf("performance profile not found")), http.StatusNotFound},
		{"remote provider 404", models.ErrFetch(fmt.Errorf("failed to delete the profile"), "not found", http.StatusNotFound), http.StatusNotFound},
		{"other failure", fmt.Errorf("database is locked"), http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			base := &models.DefaultLocalProvider{}
			base.Initialize()
			provider := &deletePerfProfileErrProvider{DefaultLocalProvider: base, err: tc.err}

			id := "abcdefab-abcd-abcd-abcd-abcdefabcdef"
			req := httptest.NewRequest(http.MethodDelete, "/api/user/performance/profiles/"+id, nil)
			req = mux.SetURLVars(req, map[string]string{"performanceProfileId": id})
			rec := httptest.NewRecorder()

			h.DeletePerformanceProfileHandler(rec, req, nil, nil, provider)

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantCode, rec.Body.String())
			}

			// The body must be a MeshKit error, not just carry the right status.
			// A not-found error is written as is; anything else is wrapped in
			// ErrFailToDelete.
			wantErrCode := mkerrors.GetCode(tc.err)
			if tc.wantCode == http.StatusInternalServerError {
				wantErrCode = mkerrors.GetCode(ErrFailToDelete(tc.err, "performance profile"))
			}
			var body struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("response body is not a JSON error: %v (body=%q)", err, rec.Body.String())
			}
			if body.Code != wantErrCode {
				t.Errorf("error code = %q, want %q", body.Code, wantErrCode)
			}
			if body.Error == "" {
				t.Errorf("error message is empty (body=%q)", rec.Body.String())
			}
		})
	}
}

// A failure the remote provider answered with an HTTP status must reach the
// client with that status, not a flattened 500. Only a failure that carries no
// status (unreachable provider, local error) falls back to 500.
func TestDeletePerformanceProfileHandler_PreservesProviderStatus(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode int
	}{
		{"remote provider 403", models.ErrDelete(fmt.Errorf("forbidden"), "Perf Profile :id", http.StatusForbidden), http.StatusForbidden},
		{"remote provider 409", models.ErrDelete(fmt.Errorf("conflict"), "Perf Profile :id", http.StatusConflict), http.StatusConflict},
		{"remote provider 500", models.ErrDelete(fmt.Errorf("boom"), "Perf Profile :id", http.StatusInternalServerError), http.StatusInternalServerError},
		{"provider unreachable, no status", models.ErrUnreachableRemoteProvider(fmt.Errorf("dial tcp: connection refused")), http.StatusInternalServerError},
		{"plain error, no status", fmt.Errorf("database is locked"), http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			base := &models.DefaultLocalProvider{}
			base.Initialize()
			provider := &deletePerfProfileErrProvider{DefaultLocalProvider: base, err: tc.err}

			id := "abcdefab-abcd-abcd-abcd-abcdefabcdef"
			req := httptest.NewRequest(http.MethodDelete, "/api/user/performance/profiles/"+id, nil)
			req = mux.SetURLVars(req, map[string]string{"performanceProfileId": id})
			rec := httptest.NewRecorder()

			h.DeletePerformanceProfileHandler(rec, req, nil, nil, provider)

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantCode, rec.Body.String())
			}

			// Whatever the status, the body is the ErrFailToDelete MeshKit error.
			var body struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("response body is not a JSON error: %v (body=%q)", err, rec.Body.String())
			}
			if want := mkerrors.GetCode(ErrFailToDelete(tc.err, "performance profile")); body.Code != want {
				t.Errorf("error code = %q, want %q", body.Code, want)
			}
		})
	}
}

func TestGetPerformanceProfileHandler_MissingID_ReturnsBadRequest(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	req := httptest.NewRequest(http.MethodGet, "/api/perf/profile/", nil)
	rec := httptest.NewRecorder()

	h.GetPerformanceProfileHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 Bad Request, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "performanceProfileId is required") {
		t.Errorf("expected 'performanceProfileId is required', got %s", rec.Body.String())
	}
}

func TestGetPerformanceProfileHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	req := httptest.NewRequest(http.MethodGet, "/api/perf/profile/profile-123", nil)
	req = mux.SetURLVars(req, map[string]string{"performanceProfileId": "profile-123"})
	rec := httptest.NewRecorder()

	h.GetPerformanceProfileHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500 Internal Server Error, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "provider not initialized") {
		t.Errorf("expected 'provider not initialized', got %s", rec.Body.String())
	}
}

func TestGetPerformanceProfileHandler_InvalidUUID_ReturnsBadRequest(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()

	req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/not-a-valid-uuid", nil)
	req = mux.SetURLVars(req, map[string]string{"performanceProfileId": "not-a-valid-uuid"})
	rec := httptest.NewRecorder()

	h.GetPerformanceProfileHandler(rec, req, nil, nil, base)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 Bad Request on invalid UUID, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
		t.Errorf("expected error body to contain %s, got: %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
	}
}

// getPerfProfileMockProvider stubs GetPerformanceProfile.
type getPerfProfileMockProvider struct {
	*models.DefaultLocalProvider
	resp []byte
	err  error
}

func (p *getPerfProfileMockProvider) GetPerformanceProfile(_ *http.Request, _ string) ([]byte, error) {
	return p.resp, p.err
}

func TestGetPerformanceProfileHandler_NotFoundIs404(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode int
	}{
		{"local provider ErrResultNotFound", models.ErrResultNotFound(fmt.Errorf("performance profile not found")), http.StatusNotFound},
		{"gorm record not found", gorm.ErrRecordNotFound, http.StatusNotFound},
		{"remote provider 404", models.ErrFetch(fmt.Errorf("profile not found"), "not found", http.StatusNotFound), http.StatusNotFound},
		{"other failure", fmt.Errorf("database connection failed"), http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			base := &models.DefaultLocalProvider{}
			base.Initialize()
			provider := &getPerfProfileMockProvider{DefaultLocalProvider: base, err: tc.err}

			id := "abcdefab-abcd-abcd-abcd-abcdefabcdef"
			req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+id, nil)
			req = mux.SetURLVars(req, map[string]string{"performanceProfileId": id})
			rec := httptest.NewRecorder()

			h.GetPerformanceProfileHandler(rec, req, nil, nil, provider)

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantCode, rec.Body.String())
			}

			var body struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("response body is not a JSON error: %v (body=%q)", err, rec.Body.String())
			}
			if body.Error == "" {
				t.Errorf("error message is empty (body=%q)", rec.Body.String())
			}
		})
	}
}

func TestGetPerformanceProfileHandler_PreservesProviderStatus(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode int
	}{
		{"remote provider 403", models.ErrFetch(fmt.Errorf("forbidden"), "profile", http.StatusForbidden), http.StatusForbidden},
		{"remote provider 409", models.ErrFetch(fmt.Errorf("conflict"), "profile", http.StatusConflict), http.StatusConflict},
		{"remote provider 500", models.ErrFetch(fmt.Errorf("internal"), "profile", http.StatusInternalServerError), http.StatusInternalServerError},
		{"plain error", fmt.Errorf("database timeout"), http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			base := &models.DefaultLocalProvider{}
			base.Initialize()
			provider := &getPerfProfileMockProvider{DefaultLocalProvider: base, err: tc.err}

			id := "abcdefab-abcd-abcd-abcd-abcdefabcdef"
			req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+id, nil)
			req = mux.SetURLVars(req, map[string]string{"performanceProfileId": id})
			rec := httptest.NewRecorder()

			h.GetPerformanceProfileHandler(rec, req, nil, nil, provider)

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
}

func TestGetPerformanceProfileHandler_Success(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	mockResp := []byte(`{"id":"abcdefab-abcd-abcd-abcd-abcdefabcdef","name":"profile-test"}`)
	provider := &getPerfProfileMockProvider{DefaultLocalProvider: base, resp: mockResp}

	id := "abcdefab-abcd-abcd-abcd-abcdefabcdef"
	req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+id, nil)
	req = mux.SetURLVars(req, map[string]string{"performanceProfileId": id})
	rec := httptest.NewRecorder()

	h.GetPerformanceProfileHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != string(mockResp) {
		t.Errorf("expected body %s, got %s", string(mockResp), rec.Body.String())
	}
}

type perfProfilesMockProvider struct {
	*models.DefaultLocalProvider
	getProfilesFn func(tokenVal, page, pageSize, search, order string) ([]byte, error)
	getProfileFn  func(req *http.Request, id string) ([]byte, error)
	saveProfileFn func(tokenVal string, profile *models.PerformanceProfile) ([]byte, error)
}

func (p *perfProfilesMockProvider) GetPerformanceProfiles(tokenVal, page, pageSize, search, order string) ([]byte, error) {
	if p.getProfilesFn != nil {
		return p.getProfilesFn(tokenVal, page, pageSize, search, order)
	}
	return p.DefaultLocalProvider.GetPerformanceProfiles(tokenVal, page, pageSize, search, order)
}

func (p *perfProfilesMockProvider) GetPerformanceProfile(req *http.Request, id string) ([]byte, error) {
	if p.getProfileFn != nil {
		return p.getProfileFn(req, id)
	}
	return p.DefaultLocalProvider.GetPerformanceProfile(req, id)
}

func (p *perfProfilesMockProvider) SavePerformanceProfile(tokenVal string, profile *models.PerformanceProfile) ([]byte, error) {
	if p.saveProfileFn != nil {
		return p.saveProfileFn(tokenVal, profile)
	}
	return p.DefaultLocalProvider.SavePerformanceProfile(tokenVal, profile)
}

type remotePerfProfilesMockProvider struct {
	*models.DefaultLocalProvider
	getProfilesFn func(tokenVal, page, pageSize, search, order string) ([]byte, error)
}

func (p *remotePerfProfilesMockProvider) GetProviderType() models.ProviderType {
	return models.RemoteProviderType
}

func (p *remotePerfProfilesMockProvider) GetPerformanceProfiles(tokenVal, page, pageSize, search, order string) ([]byte, error) {
	if p.getProfilesFn != nil {
		return p.getProfilesFn(tokenVal, page, pageSize, search, order)
	}
	return []byte(`{"profiles":[],"total_count":0}`), nil
}

func TestGetPerformanceProfilesHandler_LocalProvider_EmptyToken_Success(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	mockResp := []byte(`{"profiles":[],"total_count":0}`)
	provider := &perfProfilesMockProvider{
		DefaultLocalProvider: base,
		getProfilesFn: func(tokenVal, page, pageSize, search, order string) ([]byte, error) {
			return mockResp, nil
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/perf/profile", nil)
	ctx := context.WithValue(req.Context(), models.TokenCtxKey, "")
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()

	h.GetPerformanceProfilesHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK for local provider with empty token, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != string(mockResp) {
		t.Errorf("expected body %s, got %s", string(mockResp), rec.Body.String())
	}
}

func TestGetPerformanceProfilesHandler_RemoteProvider_MissingToken(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	provider := &remotePerfProfilesMockProvider{DefaultLocalProvider: base}

	req := httptest.NewRequest(http.MethodGet, "/api/perf/profile", nil)
	rec := httptest.NewRecorder()

	h.GetPerformanceProfilesHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401 Unauthorized for remote provider without token, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrFetchTokenCode) {
		t.Errorf("expected error body to contain %s, got: %s", ErrFetchTokenCode, rec.Body.String())
	}
}

func TestGetPerformanceProfilesHandler_RemoteProvider_EmptyToken(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	provider := &remotePerfProfilesMockProvider{DefaultLocalProvider: base}

	req := httptest.NewRequest(http.MethodGet, "/api/perf/profile", nil)
	ctx := context.WithValue(req.Context(), models.TokenCtxKey, "")
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()

	h.GetPerformanceProfilesHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401 Unauthorized for remote provider with empty token, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrFetchTokenCode) {
		t.Errorf("expected error body to contain %s, got: %s", ErrFetchTokenCode, rec.Body.String())
	}
}

func TestGetPerformanceProfilesHandler_Success(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	mockResp := []byte(`{"profiles":[],"total_count":0}`)
	provider := &perfProfilesMockProvider{
		DefaultLocalProvider: base,
		getProfilesFn: func(tokenVal, page, pageSize, search, order string) ([]byte, error) {
			return mockResp, nil
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/perf/profile", nil)
	ctx := context.WithValue(req.Context(), models.TokenCtxKey, "valid-token")
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()

	h.GetPerformanceProfilesHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != string(mockResp) {
		t.Errorf("expected body %s, got %s", string(mockResp), rec.Body.String())
	}
}

func TestGetPerformanceProfilesHandler_InvalidPagination_ReturnsBadRequest(t *testing.T) {
	cases := []struct {
		name     string
		query    string
		provider error
	}{
		{"page", "page=-1", models.ErrPageNumber(fmt.Errorf("bad page"))},
		{"pagesize", "pagesize=abc", models.ErrPageSize(fmt.Errorf("bad pagesize"))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			base := &models.DefaultLocalProvider{}
			base.Initialize()
			provider := &perfProfilesMockProvider{
				DefaultLocalProvider: base,
				getProfilesFn: func(tokenVal, page, pageSize, search, order string) ([]byte, error) {
					return nil, tc.provider
				},
			}

			req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles?"+tc.query, nil)
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "valid-token"))
			rec := httptest.NewRecorder()

			h.GetPerformanceProfilesHandler(rec, req, nil, nil, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status 400 Bad Request, got %d (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestSavePerformanceProfileHandler_MalformedJSON_ReturnsBadRequest(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()

	req := httptest.NewRequest(http.MethodPost, "/api/perf/profile", bytes.NewReader([]byte("{invalid-json")))
	rec := httptest.NewRecorder()

	h.SavePerformanceProfileHandler(rec, req, nil, nil, base)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 Bad Request, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrRequestBodyCode) {
		t.Errorf("expected error body to contain %s, got: %s", ErrRequestBodyCode, rec.Body.String())
	}
}

func TestSavePerformanceProfileHandler_WithUserOwner(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	mockResp := []byte(`{"id":"abcdefab-abcd-abcd-abcd-abcdefabcdef","name":"profile-test"}`)
	var capturedProfile *models.PerformanceProfile
	provider := &perfProfilesMockProvider{
		DefaultLocalProvider: base,
		saveProfileFn: func(tokenVal string, profile *models.PerformanceProfile) ([]byte, error) {
			capturedProfile = profile
			return mockResp, nil
		},
	}

	userID, _ := uuid.FromString("11111111-2222-3333-4444-555555555555")
	user := &models.User{ID: userID}
	body := []byte(`{"name":"profile-test"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/perf/profile", bytes.NewReader(body))
	rec := httptest.NewRecorder()

	h.SavePerformanceProfileHandler(rec, req, nil, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if capturedProfile == nil || capturedProfile.Owner != userID {
		t.Errorf("expected parsedBody.Owner to match user.ID (%v), got %v", userID, capturedProfile)
	}
}

func TestSavePerformanceProfileHandler_PreservesProviderStatus(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode int
	}{
		{"remote provider 403", models.ErrPost(fmt.Errorf("forbidden"), "perf profile", http.StatusForbidden), http.StatusForbidden},
		{"remote provider 409", models.ErrPost(fmt.Errorf("conflict"), "perf profile", http.StatusConflict), http.StatusConflict},
		{"remote provider 500", models.ErrPost(fmt.Errorf("internal"), "perf profile", http.StatusInternalServerError), http.StatusInternalServerError},
		{"plain error", fmt.Errorf("storage failure"), http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			base := &models.DefaultLocalProvider{}
			base.Initialize()
			provider := &perfProfilesMockProvider{
				DefaultLocalProvider: base,
				saveProfileFn: func(tokenVal string, profile *models.PerformanceProfile) ([]byte, error) {
					return nil, tc.err
				},
			}

			body := []byte(`{"name":"profile-test"}`)
			req := httptest.NewRequest(http.MethodPost, "/api/perf/profile", bytes.NewReader(body))
			rec := httptest.NewRecorder()

			h.SavePerformanceProfileHandler(rec, req, nil, nil, provider)

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
}

func TestSavePerformanceProfileHandler_BodyExceedsLimit_ReturnsRequestEntityTooLarge(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	called := false
	provider := &perfProfilesMockProvider{
		DefaultLocalProvider: base,
		saveProfileFn: func(tokenVal string, profile *models.PerformanceProfile) ([]byte, error) {
			called = true
			return []byte(`{}`), nil
		},
	}

	const maxBodyLimit = 4 << 20 // 4MB
	oversizedBody := bytes.Repeat([]byte("a"), maxBodyLimit+10)
	req := httptest.NewRequest(http.MethodPost, "/api/perf/profile", bytes.NewReader(oversizedBody))
	rec := httptest.NewRecorder()

	h.SavePerformanceProfileHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected status 413 Request Entity Too Large, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if called {
		t.Error("provider.SavePerformanceProfile must NOT be called when body exceeds maxBodyLimit")
	}
}

func TestPerformanceProfileCertDataGatedByTestRunFlag(t *testing.T) {
	profileID := "abcdefab-abcd-abcd-abcd-abcdefabcdef"
	certSecret := "-----BEGIN CERTIFICATE-----\nSECRET-CERT-DATA\n-----END CERTIFICATE-----"
	singlePayload := []byte(fmt.Sprintf(
		`{"id":%q,"name":"tls-profile","metadata":{"additional_options":["-k"],"ca_certificate":{"name":"ca.crt","file":%q}}}`,
		profileID, certSecret,
	))
	pagePayload := []byte(fmt.Sprintf(
		`{"page":0,"page_size":10,"total_count":1,"profiles":[%s]}`,
		singlePayload,
	))

	newProvider := func(t *testing.T) *perfProfilesMockProvider {
		t.Helper()
		base := &models.DefaultLocalProvider{}
		base.Initialize()
		return &perfProfilesMockProvider{
			DefaultLocalProvider: base,
			getProfilesFn: func(tokenVal, page, pageSize, search, order string) ([]byte, error) {
				return pagePayload, nil
			},
			getProfileFn: func(req *http.Request, id string) ([]byte, error) {
				return singlePayload, nil
			},
		}
	}

	for _, query := range []string{"", "?cert=false"} {
		t.Run("list hides cert file without cert=true "+query, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles"+query, nil)
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "valid-token"))
			rec := httptest.NewRecorder()

			h.GetPerformanceProfilesHandler(rec, req, nil, nil, newProvider(t))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "SECRET-CERT-DATA") {
				t.Fatalf("expected certificate file data to be redacted, got: %s", rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"ca.crt"`) {
				t.Fatalf("expected certificate name to be preserved, got: %s", rec.Body.String())
			}
		})
	}

	t.Run("list redacts cert file even with cert=true", func(t *testing.T) {
		h := newTestHandler(t, map[string]models.Provider{}, "")
		req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles?cert=true", nil)
		req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "valid-token"))
		rec := httptest.NewRecorder()

		h.GetPerformanceProfilesHandler(rec, req, nil, nil, newProvider(t))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "SECRET-CERT-DATA") {
			t.Fatalf("expected certificate file data redacted with cert=true, got: %s", rec.Body.String())
		}
	})

	t.Run("single profile redacts cert file even with cert=true", func(t *testing.T) {
		h := newTestHandler(t, map[string]models.Provider{}, "")
		provider := newProvider(t)

		reqDefault := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+profileID, nil)
		reqDefault = mux.SetURLVars(reqDefault, map[string]string{"performanceProfileId": profileID})
		recDefault := httptest.NewRecorder()
		h.GetPerformanceProfileHandler(recDefault, reqDefault, nil, nil, provider)
		if recDefault.Code != http.StatusOK {
			t.Fatalf("default status = %d, want 200", recDefault.Code)
		}
		if strings.Contains(recDefault.Body.String(), "SECRET-CERT-DATA") {
			t.Fatalf("expected certificate file data omitted by default, got: %s", recDefault.Body.String())
		}
		if !strings.Contains(recDefault.Body.String(), `"ca.crt"`) {
			t.Fatalf("expected certificate name preserved, got: %s", recDefault.Body.String())
		}

		reqCert := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+profileID+"?cert=true", nil)
		reqCert = mux.SetURLVars(reqCert, map[string]string{"performanceProfileId": profileID})
		recCert := httptest.NewRecorder()
		h.GetPerformanceProfileHandler(recCert, reqCert, nil, nil, provider)
		if recCert.Code != http.StatusOK {
			t.Fatalf("cert=true status = %d, want 200", recCert.Code)
		}
		if strings.Contains(recCert.Body.String(), "SECRET-CERT-DATA") {
			t.Fatalf("expected certificate file data redacted with cert=true, got: %s", recCert.Body.String())
		}
	})

	t.Run("save forwards full cert to provider while redacting log and default response", func(t *testing.T) {
		h := newTestHandler(t, map[string]models.Provider{}, "")
		var logBuf bytes.Buffer
		bufLog, logErr := logger.New("perf-save-test", logger.Options{Output: &logBuf, LogLevel: int(logrus.InfoLevel)})
		if logErr != nil {
			t.Fatalf("logger.New: %v", logErr)
		}
		h.log = bufLog

		base := &models.DefaultLocalProvider{}
		base.Initialize()
		var savedFile string
		provider := &perfProfilesMockProvider{
			DefaultLocalProvider: base,
			saveProfileFn: func(_ string, profile *models.PerformanceProfile) ([]byte, error) {
				if caCert, ok := profile.Metadata["ca_certificate"].(map[string]interface{}); ok {
					savedFile, _ = caCert["file"].(string)
				}
				return singlePayload, nil
			},
		}

		req := httptest.NewRequest(http.MethodPost, "/api/user/performance/profiles", bytes.NewReader(singlePayload))
		rec := httptest.NewRecorder()
		h.SavePerformanceProfileHandler(rec, req, nil, nil, provider)
		if rec.Code != http.StatusOK {
			t.Fatalf("save status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		if savedFile != certSecret {
			t.Fatalf("expected provider to receive unredacted cert file, got %q", savedFile)
		}
		if !strings.Contains(logBuf.String(), "performance profile is") {
			t.Fatalf("expected handler to log the saved profile, got log: %s", logBuf.String())
		}
		if strings.Contains(logBuf.String(), "SECRET-CERT-DATA") {
			t.Fatalf("expected logged profile to redact certificate file, got log: %s", logBuf.String())
		}
		if strings.Contains(rec.Body.String(), "SECRET-CERT-DATA") {
			t.Fatalf("expected save response to redact certificate file by default, got: %s", rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"ca.crt"`) {
			t.Fatalf("expected save response to preserve certificate name, got: %s", rec.Body.String())
		}

		reqCert := httptest.NewRequest(http.MethodPost, "/api/user/performance/profiles?cert=true", bytes.NewReader(singlePayload))
		recCert := httptest.NewRecorder()
		h.SavePerformanceProfileHandler(recCert, reqCert, nil, nil, provider)
		if recCert.Code != http.StatusOK {
			t.Fatalf("save ?cert=true status = %d, want 200 (body=%s)", recCert.Code, recCert.Body.String())
		}
		if strings.Contains(recCert.Body.String(), "SECRET-CERT-DATA") {
			t.Fatalf("expected save response with ?cert=true to redact certificate file, got: %s", recCert.Body.String())
		}
	})

	t.Run("malformed provider response fails closed without leaking raw bytes", func(t *testing.T) {
		h := newTestHandler(t, map[string]models.Provider{}, "")
		base := &models.DefaultLocalProvider{}
		base.Initialize()
		malformedWithSecret := []byte(`{"metadata":{"ca_certificate":{"file":"SECRET-CERT-DATA"`)
		provider := &perfProfilesMockProvider{
			DefaultLocalProvider: base,
			getProfilesFn: func(tokenVal, page, pageSize, search, order string) ([]byte, error) {
				return malformedWithSecret, nil
			},
			getProfileFn: func(req *http.Request, id string) ([]byte, error) {
				return malformedWithSecret, nil
			},
			saveProfileFn: func(_ string, _ *models.PerformanceProfile) ([]byte, error) {
				return malformedWithSecret, nil
			},
		}

		reqList := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles", nil)
		reqList = reqList.WithContext(context.WithValue(reqList.Context(), models.TokenCtxKey, "valid-token"))
		recList := httptest.NewRecorder()
		h.GetPerformanceProfilesHandler(recList, reqList, nil, nil, provider)
		if recList.Code != http.StatusInternalServerError || strings.Contains(recList.Body.String(), "SECRET-CERT-DATA") {
			t.Fatalf("list handler did not fail closed safely: code=%d body=%s", recList.Code, recList.Body.String())
		}

		reqGet := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+profileID, nil)
		reqGet = mux.SetURLVars(reqGet, map[string]string{"performanceProfileId": profileID})
		recGet := httptest.NewRecorder()
		h.GetPerformanceProfileHandler(recGet, reqGet, nil, nil, provider)
		if recGet.Code != http.StatusInternalServerError || strings.Contains(recGet.Body.String(), "SECRET-CERT-DATA") {
			t.Fatalf("get handler did not fail closed safely: code=%d body=%s", recGet.Code, recGet.Body.String())
		}

		reqSave := httptest.NewRequest(http.MethodPost, "/api/user/performance/profiles", bytes.NewReader(singlePayload))
		recSave := httptest.NewRecorder()
		h.SavePerformanceProfileHandler(recSave, reqSave, nil, nil, provider)
		if recSave.Code != http.StatusInternalServerError || strings.Contains(recSave.Body.String(), "SECRET-CERT-DATA") {
			t.Fatalf("save handler did not fail closed safely: code=%d body=%s", recSave.Code, recSave.Body.String())
		}
	})
}

type deletePerfProfileResponseProvider struct {
	*models.DefaultLocalProvider
	response []byte
}

func (p *deletePerfProfileResponseProvider) DeletePerformanceProfile(_ *http.Request, _ string) ([]byte, error) {
	return p.response, nil
}

func TestDeletePerformanceProfileHandler_RedactsCertificateFile(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	provider := &deletePerfProfileResponseProvider{
		DefaultLocalProvider: base,
		response:             []byte(`{"id":"profile","metadata":{"ca_certificate":{"name":"ca.crt","file":"SECRET-CERT-DATA"},"label":"kept"}}`),
	}
	id := "abcdefab-abcd-abcd-abcd-abcdefabcdef"
	req := httptest.NewRequest(http.MethodDelete, "/api/user/performance/profiles/"+id, nil)
	req = mux.SetURLVars(req, map[string]string{"performanceProfileId": id})
	rec := httptest.NewRecorder()

	h.DeletePerformanceProfileHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "SECRET-CERT-DATA") || !strings.Contains(rec.Body.String(), `"ca.crt"`) || !strings.Contains(rec.Body.String(), `"kept"`) {
		t.Fatalf("DELETE response was not safely sanitized: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPerformanceProfileCertSanitizationHelpers(t *testing.T) {
	t.Run("redactMetadataCertData handles nil metadata and missing file", func(t *testing.T) {
		if got, changed := models.RedactPerformanceProfileCertMetadata(nil); changed || got != nil {
			t.Fatalf("expected (nil, false), got (%v, %v)", got, changed)
		}
		metaNoFile := map[string]interface{}{"ca_certificate": map[string]interface{}{"name": "ca.crt"}}
		if got, changed := models.RedactPerformanceProfileCertMetadata(metaNoFile); changed || got == nil {
			t.Fatalf("expected unchanged when file absent, got (%v, %v)", got, changed)
		}
	})

	t.Run("sanitizePerformanceProfileCertData preserves 64-bit numbers in page responses", func(t *testing.T) {
		pageJSON := []byte(`{"profiles":[{"id":"1","qps":9007199254740993,"metadata":{"ca_certificate":{"name":"ca.crt","file":"SECRET"}}}]}`)
		sanitized, err := models.SanitizePerformanceProfileCertData(pageJSON)
		if err != nil {
			t.Fatalf("sanitize page unexpected error: %v", err)
		}
		if strings.Contains(string(sanitized), "SECRET") || !strings.Contains(string(sanitized), "9007199254740993") || !strings.Contains(string(sanitized), `"ca.crt"`) {
			t.Fatalf("page response did not preserve the public contract: %s", sanitized)
		}

		if _, err := models.SanitizePerformanceProfileCertData([]byte(`{not-json`)); err == nil {
			t.Fatalf("expected error on malformed JSON")
		}
	})

	t.Run("sanitizePerformanceProfileCertData rejects trailing JSON with certificate data", func(t *testing.T) {
		trailing := []byte(`{} {"metadata":{"ca_certificate":{"name":"ca.crt","file":"SECRET"}}}`)
		if _, err := models.SanitizePerformanceProfileCertData(trailing); err == nil {
			t.Fatal("expected trailing JSON values to be rejected")
		}

		valid := []byte(`{"metadata":{"ca_certificate":{"name":"ca.crt","file":"SECRET"}}}`)
		sanitized, err := models.SanitizePerformanceProfileCertData(valid)
		if err != nil {
			t.Fatalf("unexpected error for valid single-object JSON: %v", err)
		}
		if strings.Contains(string(sanitized), "SECRET") {
			t.Fatalf("expected certificate file removed from valid single-object JSON, got %s", sanitized)
		}
	})
}
