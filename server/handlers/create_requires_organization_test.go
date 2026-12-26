package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"github.com/meshery/schemas/models/v1beta3/workspace"
)

// createRecordingProvider counts the create calls that reach the provider, so
// a test can tell a rejected request apart from one that was saved.
type createRecordingProvider struct {
	*models.DefaultLocalProvider
	environmentSaves int
	workspaceSaves   int
}

func newCreateRecordingProvider() *createRecordingProvider {
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	return &createRecordingProvider{DefaultLocalProvider: base}
}

func (p *createRecordingProvider) SaveEnvironment(_ *http.Request, _ *environment.EnvironmentPayload, _ string, _ bool) ([]byte, error) {
	p.environmentSaves++
	return []byte(`{}`), nil
}

func (p *createRecordingProvider) SaveWorkspace(_ *http.Request, _ *workspace.WorkspacePayload, _ string, _ bool) ([]byte, error) {
	p.workspaceSaves++
	return []byte(`{}`), nil
}

// The v1beta3 EnvironmentPayload and WorkspacePayload schemas list
// organizationId as required. A create without one used to answer 201 and
// save the record under the nil organization, where no organization's list
// ever shows it (#25411).
func TestCreateHandlers_RequireOrganizationID(t *testing.T) {
	const orgID = "11111111-1111-1111-1111-111111111111"
	cases := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{"missing organizationId", `{"name":"n","description":"d"}`, http.StatusBadRequest},
		{"nil organizationId", `{"name":"n","organizationId":"00000000-0000-0000-0000-000000000000"}`, http.StatusBadRequest},
		{"canonical organizationId", `{"name":"n","organizationId":"` + orgID + `"}`, http.StatusCreated},
		{"legacy organization_id", `{"name":"n","organization_id":"` + orgID + `"}`, http.StatusCreated},
	}

	handlers := []struct {
		name  string
		path  string
		call  func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider)
		saves func(p *createRecordingProvider) int
	}{
		{
			name: "environment",
			path: "/api/environments",
			call: func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
				h.SaveEnvironment(w, r, nil, nil, p)
			},
			saves: func(p *createRecordingProvider) int { return p.environmentSaves },
		},
		{
			name: "workspace",
			path: "/api/workspaces",
			call: func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
				h.SaveWorkspaceHandler(w, r, nil, nil, p)
			},
			saves: func(p *createRecordingProvider) int { return p.workspaceSaves },
		},
	}

	for _, hc := range handlers {
		for _, tc := range cases {
			t.Run(hc.name+"/"+tc.name, func(t *testing.T) {
				h := newTestHandler(t, map[string]models.Provider{}, "")
				provider := newCreateRecordingProvider()

				req := httptest.NewRequest(http.MethodPost, hc.path, strings.NewReader(tc.body))
				rec := httptest.NewRecorder()
				hc.call(h, rec, req, provider)

				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
				}
				wantSaves := 0
				if tc.wantStatus == http.StatusCreated {
					wantSaves = 1
				}
				if got := hc.saves(provider); got != wantSaves {
					t.Errorf("provider saves = %d, want %d", got, wantSaves)
				}
				if tc.wantStatus == http.StatusBadRequest && !strings.Contains(rec.Body.String(), "organizationId") {
					t.Errorf("error body should name organizationId, got %q", rec.Body.String())
				}
			})
		}
	}
}
