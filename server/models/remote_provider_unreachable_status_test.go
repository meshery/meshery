package models

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
	"golang.org/x/oauth2"
)

// TestErrUnreachableRemoteProviderKeepsProviderMetadata pins that the error
// every remote call returns for a failed DoRequest keeps the status and
// Retry-After DoRequest preserved, and is unchanged when there are none.
func TestErrUnreachableRemoteProviderKeepsProviderMetadata(t *testing.T) {
	plain := ErrUnreachableRemoteProvider(fmt.Errorf("connection refused"))
	if got := errors.GetCode(plain); got != ErrUnreachableRemoteProviderCode {
		t.Errorf("code = %q, want %q", got, ErrUnreachableRemoteProviderCode)
	}
	if _, ok := httputil.ProviderStatusCode(plain); ok {
		t.Error("an error with no provider status gained one")
	}

	refresh := httputil.WithProviderRetryAfter(httputil.WithProviderStatus(fmt.Errorf("refresh failed"), http.StatusTooManyRequests), "29")
	tagged := ErrUnreachableRemoteProvider(refresh)
	if got := httputil.StatusForProviderError(tagged, http.StatusInternalServerError); got != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", got)
	}
	if got, _ := httputil.ProviderRetryAfterSeconds(tagged); got != "29" {
		t.Errorf("retry after = %q, want 29", got)
	}
}

// TestRemoteProviderCallsKeepRefreshMetadata drives real remote calls from
// several areas against a backend that answers 401 and a token refresh that
// answers 429 with Retry-After 29. DoRequest returns a nil response for that
// failure, so each call builds its error from the one DoRequest returned, which
// kept only the text and turned the 429 into a 500.
func TestRemoteProviderCallsKeepRefreshMetadata(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	calls := []struct {
		name string
		call func(p *RemoteProvider, r *http.Request, token string) error
	}{
		{"list designs", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetMesheryPatterns(token, "0", "10", "", "", "", nil, "false", nil)
			return err
		}},
		{"list filters", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetMesheryFilters(token, "0", "10", "", "", nil)
			return err
		}},
		{"list catalog filters", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetCatalogMesheryFilters(token, "0", "10", "", "")
			return err
		}},
		{"delete event", func(p *RemoteProvider, _ *http.Request, token string) error {
			return p.DeleteEvent(token, id)
		}},
		{"list event types", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.GetEventTypes(token, id, id)
			return err
		}},
		{"list connections", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetConnections(r, id.String(), 0, 10, "", "", "", nil, nil, nil, "")
			return err
		}},
		{"update connection", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.UpdateConnection(r, &connections.Connection{ID: id})
			return err
		}},
		{"delete connection", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteConnection(r, id)
			return err
		}},
		{"save credential", func(p *RemoteProvider, _ *http.Request, token string) error {
			_, err := p.SaveUserCredential(token, &Credential{Name: "c"})
			return err
		}},
		{"list credentials", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetUserCredentials(r, id.String(), 0, 10, "", "")
			return err
		}},
		{"get credential", func(p *RemoteProvider, _ *http.Request, token string) error {
			// The handler answers with the status returned next to the error.
			_, status, err := p.GetCredentialByID(token, id)
			if err != nil && status != http.StatusTooManyRequests {
				return fmt.Errorf("returned status %d next to the error: %v", status, err)
			}
			return err
		}},
		{"update credential", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.UpdateUserCredential(r, &Credential{Name: "c"})
			return err
		}},
		{"delete credential", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.DeleteUserCredential(r, id)
			return err
		}},
		{"list workspace environments", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetEnvironmentsOfWorkspace(r, id.String(), "0", "10", "", "", "")
			return err
		}},
		{"add design to workspace", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.AddDesignToWorkspace(r, id.String(), id.String())
			return err
		}},
		{"list workspace designs", func(p *RemoteProvider, r *http.Request, _ string) error {
			_, err := p.GetDesignsOfWorkspace(r, id.String(), "0", "10", "", "", "", nil)
			return err
		}},
	}

	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/refresh" {
					w.Header().Set("Retry-After", "29")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer server.Close()

			remote := newTestRemoteProvider(t, server.URL)
			remote.Capabilities = allTestCapabilities()
			token := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})
			req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: token})

			err := c.call(remote, req, token)
			if err == nil {
				t.Fatal("expected an error for a failed token refresh")
			}
			if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != http.StatusTooManyRequests {
				t.Errorf("status = %d, want the refresh's 429 (err: %v)", got, err)
			}
			if got, _ := httputil.ProviderRetryAfterSeconds(err); got != "29" {
				t.Errorf("retry after = %q, want 29", got)
			}
		})
	}
}
