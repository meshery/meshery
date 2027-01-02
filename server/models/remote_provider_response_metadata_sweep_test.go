package models

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
)

// TestRemoteProviderCallsKeepBackendRetryAfter drives real remote calls from
// across the provider against a backend that answers 429 with Retry-After 7,
// with a full body and with a body cut short, and a 404 with a body cut short.
// The calls tagged the status but not the delay, so the handler answered a 429
// with the default Retry-After of 1, and a body that could not be read lost
// the status as well.
func TestRemoteProviderCallsKeepBackendRetryAfter(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	calls := []struct {
		name string
		call func(p *RemoteProvider, r *http.Request, token string) error
	}{
		{"list user keys", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetUsersKeys(token, "0", "10", "", "", "", id.String())
			return err
		}},
		{"get user", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetUserByID(r, id.String())
			return err
		}},
		{"list event types", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetEventTypes(token, id, id)
			return err
		}},
		{"list designs", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetMesheryPatterns(token, "0", "10", "", "", "", nil, "false", nil)
			return err
		}},
		{"get design", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetMesheryPattern(r, id.String(), "false")
			return err
		}},
		{"delete design", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteMesheryPattern(r, id.String())
			return err
		}},
		{"list filters", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetMesheryFilters(token, "0", "10", "", "", nil)
			return err
		}},
		{"get filter file", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetMesheryFilterFile(r, id.String())
			return err
		}},
		{"delete filter", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteMesheryFilter(r, id.String())
			return err
		}},
		{"list applications", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetMesheryApplications(token, "0", "10", "", "", "")
			return err
		}},
		{"list schedules", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetSchedules(r, "0", "10", "")
			return err
		}},
		{"delete schedule", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteSchedule(r, id.String())
			return err
		}},
		{"get performance profile", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetPerformanceProfile(r, id.String())
			return err
		}},
		{"list test configs", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.SMPTestConfigFetch(r, "0", "10", "", "")
			return err
		}},
		{"get test config", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.SMPTestConfigGet(r, id.String())
			return err
		}},
		{"delete connection", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteConnection(r, id)
			return err
		}},
		{"delete credential", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteUserCredential(r, id)
			return err
		}},
		{"publish design", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.PublishCatalogPattern(r, &MesheryCatalogPatternRequestBody{})
			return err
		}},
		{"unpublish design", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.UnPublishCatalogPattern(r, &MesheryCatalogPatternRequestBody{})
			return err
		}},
		{"publish filter", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.PublishCatalogFilter(r, &MesheryCatalogFilterRequestBody{})
			return err
		}},
		{"unpublish filter", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.UnPublishCatalogFilter(r, &MesheryCatalogFilterRequestBody{})
			return err
		}},
		{"clone filter", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.CloneMesheryFilter(r, id.String(), &MesheryCloneFilterRequestBody{Name: "copy"})
			return err
		}},
	}
	scenarios := []struct {
		name       string
		handler    http.HandlerFunc
		wantStatus int
		wantDelay  string
		wantCode   bool
	}{
		{
			name: "rate limited",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"slow down"}`))
			},
			wantStatus: http.StatusTooManyRequests,
			wantDelay:  "7",
		},
		{
			name: "rate limited with a body cut short",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "7")
				w.Header().Set("Content-Length", "100")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte("short"))
			},
			wantStatus: http.StatusTooManyRequests,
			wantDelay:  "7",
			wantCode:   true,
		},
		{
			name: "not found with a body cut short",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "100")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("short"))
			},
			wantStatus: http.StatusNotFound,
			wantCode:   true,
		},
	}

	for _, c := range calls {
		for _, sc := range scenarios {
			t.Run(c.name+"/"+sc.name, func(t *testing.T) {
				server := httptest.NewServer(sc.handler)
				defer server.Close()

				remote := newTestRemoteProvider(t, server.URL)
				remote.Capabilities = allTestCapabilities()
				req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})

				err := c.call(remote, req, "token")
				if err == nil {
					t.Fatal("expected an error")
				}
				if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != sc.wantStatus {
					t.Errorf("error maps to status %d, want %d (err: %v)", got, sc.wantStatus, err)
				}
				if delay, _ := httputil.ProviderRetryAfterSeconds(err); delay != sc.wantDelay {
					t.Errorf("retry after = %q, want %q", delay, sc.wantDelay)
				}
				if sc.wantCode {
					if code := errors.GetCode(err); code == "" || code == "None" {
						t.Errorf("error has no MeshKit code (err: %v)", err)
					}
				}
			})
		}
	}
}

// allTestCapabilities enables every feature the remote calls under test need,
// each on its own path of the test backend.
func allTestCapabilities() Capabilities {
	features := []Feature{
		UsersProfile, UsersIdentity, UsersKeys, PersistResults, PersistResult, PersistEvents,
		PersistMesheryPatterns, PersistMesheryFilters, PersistMesheryApplications,
		PersistSchedules, PersistPerformanceProfiles, PersistSMPTestProfile,
		PersistConnection, PersistCredentials, PersistOrganizations, PersistWorkspaces,
		MesheryPatternsCatalog, MesheryFiltersCatalog, CloneMesheryFilters,
	}
	caps := make(Capabilities, 0, len(features))
	for _, f := range features {
		caps = append(caps, Capability{Feature: f, Endpoint: "/api/" + string(f)})
	}
	return caps
}
