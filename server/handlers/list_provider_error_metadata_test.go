package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
)

type listFailingProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *listFailingProvider) GetEnvironments(_, _, _, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetOrganizations(_, _, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetWorkspaces(_, _, _, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func TestListHandlers_PreserveProviderErrorMetadata(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}

	endpoints := []struct {
		name        string
		path        string
		wantErrCode string
		wantErrMsg  string
		fn          func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider)
	}{
		{"GetEnvironments", "/api/environments?orgId=org-1", ErrGetEnvironmentsCode, "Unable to fetch environments", h.GetEnvironments},
		{"GetOrganizations", "/api/identity/orgs", ErrGetOrganizationsCode, "Unable to fetch organizations", h.GetOrganizations},
		{"GetWorkspacesHandler", "/api/workspaces?orgId=org-1", ErrGetWorkspacesCode, "Unable to fetch workspaces", h.GetWorkspacesHandler},
	}

	cases := []struct {
		name           string
		err            error
		wantStatus     int
		wantRetryAfter string
	}{
		{
			name:           "rate limited preserves Retry-After",
			err:            httputil.WithProviderRetryAfter(httputil.WithProviderStatus(errors.New("rate limited"), http.StatusTooManyRequests), "7"),
			wantStatus:     http.StatusTooManyRequests,
			wantRetryAfter: "7",
		},
		{
			name:           "rate limited without Retry-After defaults to 1",
			err:            httputil.WithProviderStatus(errors.New("rate limited"), http.StatusTooManyRequests),
			wantStatus:     http.StatusTooManyRequests,
			wantRetryAfter: "1",
		},
		{
			name:       "forbidden preserves status",
			err:        httputil.WithProviderStatus(errors.New("forbidden"), http.StatusForbidden),
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "untagged error falls back to 502",
			err:        errors.New("boom"),
			wantStatus: http.StatusBadGateway,
		},
	}

	for _, ep := range endpoints {
		for _, tc := range cases {
			t.Run(ep.name+"/"+tc.name, func(t *testing.T) {
				provider := &listFailingProvider{DefaultLocalProvider: base, err: tc.err}
				req := withTokenContext(httptest.NewRequest(http.MethodGet, ep.path, nil))
				rec := httptest.NewRecorder()

				ep.fn(rec, req, nil, nil, provider)

				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if got := rec.Header().Get("Retry-After"); got != tc.wantRetryAfter {
					t.Errorf("Retry-After = %q, want %q", got, tc.wantRetryAfter)
				}
				var body struct {
					Code  string `json:"code"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("decode error body: %v (body: %s)", err, rec.Body.String())
				}
				if body.Code != ep.wantErrCode {
					t.Errorf("body.code = %q, want %q (body: %s)", body.Code, ep.wantErrCode, rec.Body.String())
				}
				if !strings.Contains(body.Error, ep.wantErrMsg) {
					t.Errorf("body.error = %q, want substring %q", body.Error, ep.wantErrMsg)
				}
			})
		}
	}
}
