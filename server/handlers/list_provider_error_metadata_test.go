package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"github.com/meshery/schemas/models/v1beta3/workspace"
)

// listFailingProvider fails every provider call this suite exercises, so each
// handler's error path can be reached in isolation. It embeds the local
// provider to satisfy the rest of the Provider interface.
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

func (p *listFailingProvider) GetUserByID(_ *http.Request, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetUsers(_, _, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetUsersKeys(_, _, _, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetEnvironmentByID(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) SaveEnvironment(_ *http.Request, _ *environment.EnvironmentPayload, _ string, _ bool) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) DeleteEnvironment(_ *http.Request, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) UpdateEnvironment(_ *http.Request, _ *environment.EnvironmentPayload, _ string) (*environment.Environment, error) {
	return nil, p.err
}

func (p *listFailingProvider) AddConnectionToEnvironment(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) RemoveConnectionFromEnvironment(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetConnectionsOfEnvironment(_ *http.Request, _, _, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetWorkspaceByID(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) SaveWorkspace(_ *http.Request, _ *workspace.WorkspacePayload, _ string, _ bool) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) DeleteWorkspace(_ *http.Request, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) UpdateWorkspace(_ *http.Request, _ *workspace.WorkspaceUpdatePayload, _ string) (*workspace.Workspace, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetEnvironmentsOfWorkspace(_ *http.Request, _, _, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) AddEnvironmentToWorkspace(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) RemoveEnvironmentFromWorkspace(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetDesignsOfWorkspace(_ *http.Request, _, _, _, _, _, _ string, _ []string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) AddDesignToWorkspace(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) RemoveDesignFromWorkspace(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetViewsOfWorkspace(_ *http.Request, _, _, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) AddViewToWorkspace(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) RemoveViewFromWorkspace(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) GetTeamsOfWorkspace(_ *http.Request, _, _, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) AddTeamToWorkspace(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *listFailingProvider) RemoveTeamFromWorkspace(_ *http.Request, _, _ string) ([]byte, error) {
	return nil, p.err
}

// TestListHandlers_PreserveProviderErrorMetadata pins that every handler in the
// user, environment and workspace families wraps its provider error with
// httputil.PreserveProviderResponseMetadata before handing it to
// writeMeshkitError. Without the wrap the provider status still reaches the
// response via providerStatus(err), but the Retry-After metadata on a 429 is
// dropped and the response falls back to the default retry interval.
func TestListHandlers_PreserveProviderErrorMetadata(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	base := &models.DefaultLocalProvider{}

	resID := uuid.Must(uuid.NewV4()).String()
	orgID := uuid.Must(uuid.NewV4()).String()
	member := userMemberOfOrg(t, orgID)

	endpoints := []struct {
		name        string
		method      string
		path        string
		body        string
		vars        map[string]string
		user        *models.User
		wantErrCode string
		wantErrMsg  string
		fn          func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider)
	}{
		{name: "GetEnvironments", path: "/api/environments?orgId=org-1", wantErrCode: "meshery-server-1446", wantErrMsg: "Unable to fetch environments", fn: h.GetEnvironments},
		{name: "GetEnvironmentByID", path: "/api/environments/" + resID + "?orgId=org-1", vars: map[string]string{"id": resID}, wantErrCode: ErrGetEnvironmentCode, wantErrMsg: "Unable to fetch the environment", fn: h.GetEnvironmentByIDHandler},
		{name: "SaveEnvironment", method: http.MethodPost, path: "/api/environments", body: `{"name":"env-1"}`, wantErrCode: ErrSaveEnvironmentCode, wantErrMsg: "Unable to create the environment", fn: h.SaveEnvironment},
		{name: "UpdateEnvironment", method: http.MethodPut, path: "/api/environments/" + resID, body: `{"name":"env-1"}`, vars: map[string]string{"id": resID}, wantErrCode: ErrUpdateEnvironmentCode, wantErrMsg: "Unable to update the environment", fn: h.UpdateEnvironmentHandler},
		{name: "DeleteEnvironment", method: http.MethodDelete, path: "/api/environments/" + resID, vars: map[string]string{"id": resID}, wantErrCode: ErrDeleteEnvironmentCode, wantErrMsg: "Unable to delete the environment", fn: h.DeleteEnvironmentHandler},
		{name: "AddConnectionToEnvironment", method: http.MethodPost, path: "/api/environments/" + resID + "/connections/" + resID, vars: map[string]string{"environmentID": resID, "connectionID": resID}, wantErrCode: ErrEnvironmentConnectionCode, wantErrMsg: "Unable to assign connection to environment", fn: h.AddConnectionToEnvironmentHandler},
		{name: "RemoveConnectionFromEnvironment", method: http.MethodDelete, path: "/api/environments/" + resID + "/connections/" + resID, vars: map[string]string{"environmentID": resID, "connectionID": resID}, wantErrCode: ErrEnvironmentConnectionCode, wantErrMsg: "Unable to remove connection from environment", fn: h.RemoveConnectionFromEnvironmentHandler},
		{name: "GetConnectionsOfEnvironment", path: "/api/environments/" + resID + "/connections", vars: map[string]string{"environmentID": resID}, wantErrCode: ErrEnvironmentConnectionCode, wantErrMsg: "Unable to list the connections of environment", fn: h.GetConnectionsOfEnvironmentHandler},
		{name: "GetOrganizations", path: "/api/identity/orgs", wantErrCode: "meshery-server-1458", wantErrMsg: "Unable to fetch organizations", fn: h.GetOrganizations},
		{name: "GetUserByID", path: "/api/users/" + resID, vars: map[string]string{"id": resID}, wantErrCode: ErrGetUserCode, wantErrMsg: "Unable to fetch the user", fn: h.GetUserByIDHandler},
		{name: "GetUsers", path: "/api/users?page=0&pagesize=10", wantErrCode: ErrGetUsersCode, wantErrMsg: "Unable to fetch users", fn: h.GetUsers},
		{name: "GetUsersKeys", path: "/api/identity/orgs/" + orgID + "/users/keys", vars: map[string]string{"orgID": orgID}, user: member, wantErrCode: ErrGetUsersKeysCode, wantErrMsg: "Unable to fetch API keys", fn: h.GetUsersKeys},
		{name: "GetWorkspacesHandler", path: "/api/workspaces?orgId=org-1", wantErrCode: "meshery-server-1452", wantErrMsg: "Unable to fetch workspaces", fn: h.GetWorkspacesHandler},
		{name: "GetWorkspaceById", path: "/api/workspaces/" + resID + "?orgId=org-1", vars: map[string]string{"id": resID}, wantErrCode: ErrGetWorkspaceCode, wantErrMsg: "Unable to fetch the workspace", fn: h.GetWorkspaceByIdHandler},
		{name: "SaveWorkspace", method: http.MethodPost, path: "/api/workspaces", body: `{"name":"ws-1"}`, wantErrCode: ErrSaveWorkspaceCode, wantErrMsg: "Unable to create the workspace", fn: h.SaveWorkspaceHandler},
		{name: "UpdateWorkspace", method: http.MethodPut, path: "/api/workspaces/" + resID, body: `{"name":"ws-1"}`, vars: map[string]string{"id": resID}, wantErrCode: ErrUpdateWorkspaceCode, wantErrMsg: "Unable to update the workspace", fn: h.UpdateWorkspaceHandler},
		{name: "DeleteWorkspace", method: http.MethodDelete, path: "/api/workspaces/" + resID, vars: map[string]string{"id": resID}, wantErrCode: ErrDeleteWorkspaceCode, wantErrMsg: "Unable to delete the workspace", fn: h.DeleteWorkspaceHandler},
		{name: "GetEnvironmentsOfWorkspace", path: "/api/workspaces/" + resID + "/environments", vars: map[string]string{"id": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to list the environments of workspace", fn: h.GetEnvironmentsOfWorkspaceHandler},
		{name: "AddEnvironmentToWorkspace", method: http.MethodPost, path: "/api/workspaces/" + resID + "/environments/" + resID, vars: map[string]string{"id": resID, "environmentID": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to assign an environment to workspace", fn: h.AddEnvironmentToWorkspaceHandler},
		{name: "RemoveEnvironmentFromWorkspace", method: http.MethodDelete, path: "/api/workspaces/" + resID + "/environments/" + resID, vars: map[string]string{"id": resID, "environmentID": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to remove an environment from workspace", fn: h.RemoveEnvironmentFromWorkspaceHandler},
		{name: "GetDesignsOfWorkspace", path: "/api/workspaces/" + resID + "/designs", vars: map[string]string{"id": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to list the designs of workspace", fn: h.GetDesignsOfWorkspaceHandler},
		{name: "AddDesignToWorkspace", method: http.MethodPost, path: "/api/workspaces/" + resID + "/designs/" + resID, vars: map[string]string{"id": resID, "designID": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to assign a design to workspace", fn: h.AddDesignToWorkspaceHandler},
		{name: "RemoveDesignFromWorkspace", method: http.MethodDelete, path: "/api/workspaces/" + resID + "/designs/" + resID, vars: map[string]string{"id": resID, "designID": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to remove a design from workspace", fn: h.RemoveDesignFromWorkspaceHandler},
		{name: "GetViewsOfWorkspace", path: "/api/workspaces/" + resID + "/views", vars: map[string]string{"id": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to list the views of workspace", fn: h.GetViewsOfWorkspaceHandler},
		{name: "AddViewToWorkspace", method: http.MethodPost, path: "/api/workspaces/" + resID + "/views/" + resID, vars: map[string]string{"id": resID, "viewID": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to assign a view to workspace", fn: h.AddViewToWorkspaceHandler},
		{name: "RemoveViewFromWorkspace", method: http.MethodDelete, path: "/api/workspaces/" + resID + "/views/" + resID, vars: map[string]string{"id": resID, "viewID": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to remove a view from workspace", fn: h.RemoveViewFromWorkspaceHandler},
		{name: "GetTeamsOfWorkspace", path: "/api/workspaces/" + resID + "/teams", vars: map[string]string{"id": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to list the teams of workspace", fn: h.GetTeamsOfWorkspaceHandler},
		{name: "AddTeamToWorkspace", method: http.MethodPost, path: "/api/workspaces/" + resID + "/teams/" + resID, vars: map[string]string{"id": resID, "teamID": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to assign a team to workspace", fn: h.AddTeamToWorkspaceHandler},
		{name: "RemoveTeamFromWorkspace", method: http.MethodDelete, path: "/api/workspaces/" + resID + "/teams/" + resID, vars: map[string]string{"id": resID, "teamID": resID}, wantErrCode: ErrWorkspaceResourceCode, wantErrMsg: "Unable to remove a team from workspace", fn: h.RemoveTeamFromWorkspaceHandler},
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
				method := ep.method
				if method == "" {
					method = http.MethodGet
				}
				req := withTokenContext(httptest.NewRequest(method, ep.path, strings.NewReader(ep.body)))
				if len(ep.vars) > 0 {
					req = mux.SetURLVars(req, ep.vars)
				}
				rec := httptest.NewRecorder()

				ep.fn(rec, req, nil, ep.user, provider)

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
				if body.Error != ep.wantErrMsg {
					t.Errorf("body.error = %q, want %q", body.Error, ep.wantErrMsg)
				}
			})
		}
	}
}
