package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
)

func TestPageSizeQueryParam(t *testing.T) {
	tests := []struct {
		name  string
		query url.Values
		want  string
	}{
		{"canonical", url.Values{"pageSize": {"5"}}, "5"},
		{"legacy", url.Values{"pagesize": {"7"}}, "7"},
		{"canonical wins", url.Values{"pageSize": {"5"}, "pagesize": {"7"}}, "5"},
		{"absent", url.Values{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pageSizeQueryParam(tt.query); got != tt.want {
				t.Errorf("pageSizeQueryParam() = %q, want %q", got, tt.want)
			}
		})
	}
}

// pageSizeRecorder records the page size each list handler passes to the provider.
type pageSizeRecorder struct {
	*models.DefaultLocalProvider
	got string
}

func (p *pageSizeRecorder) record(pageSize string) ([]byte, error) {
	p.got = pageSize
	return []byte(`{}`), nil
}

func (p *pageSizeRecorder) GetK8sContexts(_, _, pageSize, _, _, _ string, _ bool) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetEnvironments(_, _, pageSize, _, _, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetConnectionsOfEnvironment(_ *http.Request, _, _, pageSize, _, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) FetchResults(_, _, pageSize, _, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) FetchAllResults(_, _, pageSize, _, _, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) FetchSmiResults(_ *http.Request, _, pageSize, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetUsersKeys(_, _, pageSize, _, _, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) SMPTestConfigFetch(_ *http.Request, _, pageSize, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetPerformanceProfiles(_, _, pageSize, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetSchedules(_ *http.Request, _, pageSize, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetUsers(_, _, pageSize, _, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetWorkspaces(_, _, pageSize, _, _, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetEnvironmentsOfWorkspace(_ *http.Request, _, _, pageSize, _, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetDesignsOfWorkspace(_ *http.Request, _, _, pageSize, _, _, _ string, _ []string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetViewsOfWorkspace(_ *http.Request, _, _, pageSize, _, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

func (p *pageSizeRecorder) GetTeamsOfWorkspace(_ *http.Request, _, _, pageSize, _, _, _ string) ([]byte, error) {
	return p.record(pageSize)
}

// TestListHandlers_ForwardPageSize asserts that each list handler hands the
// provider the page size from either spelling, with pageSize taking precedence.
func TestListHandlers_ForwardPageSize(t *testing.T) {
	type call func(*Handler, http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider)

	const id = "11111111-1111-1111-1111-111111111111"
	user := userMemberOfOrg(t, id)

	handlers := []struct {
		name string
		call call
	}{
		{"GetAllContexts", (*Handler).GetAllContexts},
		{"GetEnvironments", (*Handler).GetEnvironments},
		{"GetConnectionsOfEnvironmentHandler", (*Handler).GetConnectionsOfEnvironmentHandler},
		{"FetchResultsHandler", (*Handler).FetchResultsHandler},
		{"FetchAllResultsHandler", (*Handler).FetchAllResultsHandler},
		{"FetchSmiResultsHandler", (*Handler).FetchSmiResultsHandler},
		{"GetUsersKeys", (*Handler).GetUsersKeys},
		{"UserTestPreferenceGet", (*Handler).UserTestPreferenceGet},
		{"GetPerformanceProfilesHandler", (*Handler).GetPerformanceProfilesHandler},
		{"GetSchedulesHandler", (*Handler).GetSchedulesHandler},
		{"GetUsers", (*Handler).GetUsers},
		{"GetWorkspacesHandler", (*Handler).GetWorkspacesHandler},
		{"GetEnvironmentsOfWorkspaceHandler", (*Handler).GetEnvironmentsOfWorkspaceHandler},
		{"GetDesignsOfWorkspaceHandler", (*Handler).GetDesignsOfWorkspaceHandler},
		{"GetViewsOfWorkspaceHandler", (*Handler).GetViewsOfWorkspaceHandler},
		{"GetTeamsOfWorkspaceHandler", (*Handler).GetTeamsOfWorkspaceHandler},
	}
	queries := []struct {
		name, query, want string
	}{
		{"canonical", "pageSize=5", "5"},
		{"legacy", "pagesize=7", "7"},
		{"canonical wins", "pageSize=5&pagesize=7", "5"},
	}

	for _, hc := range handlers {
		for _, qc := range queries {
			t.Run(hc.name+"/"+qc.name, func(t *testing.T) {
				h := newTestHandler(t, map[string]models.Provider{}, "")
				provider := &pageSizeRecorder{DefaultLocalProvider: &models.DefaultLocalProvider{}}

				req := httptest.NewRequest(http.MethodGet, "/api/test?orgId="+id+"&"+qc.query, nil)
				req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
				req = mux.SetURLVars(req, map[string]string{"id": id, "environmentID": id, "orgID": id})
				rec := httptest.NewRecorder()

				hc.call(h, rec, req, nil, user, provider)

				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusOK, rec.Body.String())
				}
				if provider.got != qc.want {
					t.Errorf("provider received page size %q, want %q", provider.got, qc.want)
				}
			})
		}
	}
}
