package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"github.com/meshery/schemas/models/v1beta3/workspace"
)

var errNameSpy = errors.New("stop after capturing the name")

// nameSpyProvider records the name each handler passes to the provider.
type nameSpyProvider struct {
	*models.DefaultLocalProvider
	names []string
}

func (p *nameSpyProvider) SaveEnvironment(_ *http.Request, payload *environment.EnvironmentPayload, _ string, _ bool) ([]byte, error) {
	p.names = append(p.names, payload.Name)
	return nil, errNameSpy
}

func (p *nameSpyProvider) UpdateEnvironment(_ *http.Request, payload *environment.EnvironmentPayload, _ string) (*environment.Environment, error) {
	p.names = append(p.names, payload.Name)
	return nil, errNameSpy
}

func (p *nameSpyProvider) SaveWorkspace(_ *http.Request, payload *workspace.WorkspacePayload, _ string, _ bool) ([]byte, error) {
	p.names = append(p.names, payload.Name)
	return nil, errNameSpy
}

func (p *nameSpyProvider) UpdateWorkspace(_ *http.Request, payload *workspace.WorkspaceUpdatePayload, _ string) (*workspace.Workspace, error) {
	p.names = append(p.names, payload.Name)
	return nil, errNameSpy
}

func callWithName(t *testing.T, resource, method, name string) (*httptest.ResponseRecorder, *nameSpyProvider) {
	t.Helper()
	const id = "11111111-1111-1111-1111-111111111111"
	h := newTestHandler(t, map[string]models.Provider{}, "")
	spy := &nameSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	body := `{"name":"` + name + `","organizationId":"` + id + `"}`
	req := httptest.NewRequest(method, "/api/"+resource, strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"id": id})
	rec := httptest.NewRecorder()

	switch {
	case resource == "environments" && method == http.MethodPost:
		h.SaveEnvironment(rec, req, nil, &models.User{}, spy)
	case resource == "environments":
		h.UpdateEnvironmentHandler(rec, req, nil, &models.User{}, spy)
	case method == http.MethodPost:
		h.SaveWorkspaceHandler(rec, req, nil, &models.User{}, spy)
	default:
		h.UpdateWorkspaceHandler(rec, req, nil, &models.User{}, spy)
	}
	return rec, spy
}

// Creating an environment or a workspace without a name must be refused before
// it reaches the provider, names are trimmed, and a blank name on update is
// passed on as omitted so the stored one is kept.
func TestEnvironmentAndWorkspaceNames(t *testing.T) {
	for _, resource := range []string{"environments", "workspaces"} {
		for _, name := range []string{"", "   "} {
			rec, spy := callWithName(t, resource, http.MethodPost, name)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "name is required") {
				t.Errorf("POST %s %q: got %d %q", resource, name, rec.Code, rec.Body.String())
			}
			if len(spy.names) != 0 {
				t.Errorf("POST %s %q reached the provider", resource, name)
			}
		}

		for method, cases := range map[string]map[string]string{
			http.MethodPost: {"  prod  ": "prod"},
			http.MethodPut:  {"  prod  ": "prod", "   ": ""},
		} {
			for name, want := range cases {
				_, spy := callWithName(t, resource, method, name)
				if len(spy.names) != 1 || spy.names[0] != want {
					t.Errorf("%s %s %q: provider got %q, want %q", method, resource, name, spy.names, want)
				}
			}
		}
	}
}

// An organization ID that is not a UUID fails to decode, so the message is not
// the missing-field one, but the provider must not be reached either.
func TestCreateEnvironmentAndWorkspaceRejectMalformedOrganization(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	for resource, create := range map[string]func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider){
		"environments": h.SaveEnvironment,
		"workspaces":   h.SaveWorkspaceHandler,
	} {
		spy := &nameSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
		req := httptest.NewRequest(http.MethodPost, "/api/"+resource, strings.NewReader(`{"name":"prod","organizationId":"not-a-uuid"}`))
		rec := httptest.NewRecorder()
		create(rec, req, nil, &models.User{}, spy)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST %s: got %d %s, want 400", resource, rec.Code, rec.Body.String())
		}
		if len(spy.names) != 0 {
			t.Errorf("POST %s reached the provider", resource)
		}
	}
}

// Creating an environment or a workspace without an organization must be
// refused before it reaches the provider: the record would not show in any
// organization's list. Every spelling the server reads is accepted.
func TestCreateEnvironmentAndWorkspaceRequireOrganization(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	cases := []struct {
		body    string
		refused bool
	}{
		{`{"name":"prod"}`, true},
		{`{"name":"prod","organizationId":"00000000-0000-0000-0000-000000000000"}`, true},
		{`{"name":"prod","organizationId":"` + id + `"}`, false},
		{`{"name":"prod","organization_id":"` + id + `"}`, false},
	}
	for _, resource := range []string{"environments", "workspaces"} {
		for _, tc := range cases {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			spy := &nameSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			req := httptest.NewRequest(http.MethodPost, "/api/"+resource, strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			if resource == "environments" {
				h.SaveEnvironment(rec, req, nil, &models.User{}, spy)
			} else {
				h.SaveWorkspaceHandler(rec, req, nil, &models.User{}, spy)
			}

			refused := rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "organizationId is required")
			if refused != tc.refused {
				t.Errorf("POST %s %s: refused = %v, want %v (%d %s)", resource, tc.body, refused, tc.refused, rec.Code, rec.Body.String())
			}
			if reached := len(spy.names) != 0; reached == tc.refused {
				t.Errorf("POST %s %s: reached the provider = %v", resource, tc.body, reached)
			}
		}
	}
}
