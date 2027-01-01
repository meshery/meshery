package models

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
	"golang.org/x/oauth2"
)

// TestRemoteProviderCatalogAndFilterCloneKeepProviderMetadata pins that the
// catalog publish and unpublish calls and the filter clone keep the backend's
// status and a 429's Retry-After on every error path that has them: a non-200
// response, a non-200 response whose body is cut short, and a failed token
// refresh (DoRequest returns a nil response for it). Without them the handlers
// answered 500, or the default delay of 1 for a 429. A body that is cut short
// returns ErrDataRead, so the 404 branch of the filter clone handler still
// answers with a MeshKit error, and a 200 cut short still answers 500.
func TestRemoteProviderCatalogAndFilterCloneKeepProviderMetadata(t *testing.T) {
	calls := []struct {
		name string
		call func(*RemoteProvider, *http.Request) error
	}{
		{"publish design", func(p *RemoteProvider, r *http.Request) error {
			_, err := p.PublishCatalogPattern(r, &MesheryCatalogPatternRequestBody{})
			return err
		}},
		{"unpublish design", func(p *RemoteProvider, r *http.Request) error {
			_, err := p.UnPublishCatalogPattern(r, &MesheryCatalogPatternRequestBody{})
			return err
		}},
		{"publish filter", func(p *RemoteProvider, r *http.Request) error {
			_, err := p.PublishCatalogFilter(r, &MesheryCatalogFilterRequestBody{})
			return err
		}},
		{"unpublish filter", func(p *RemoteProvider, r *http.Request) error {
			_, err := p.UnPublishCatalogFilter(r, &MesheryCatalogFilterRequestBody{})
			return err
		}},
		{"clone filter", func(p *RemoteProvider, r *http.Request) error {
			_, err := p.CloneMesheryFilter(r, "11111111-1111-1111-1111-111111111111", &MesheryCloneFilterRequestBody{Name: "copy"})
			return err
		}},
	}
	refreshable := oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"}
	scenarios := []struct {
		name       string
		handler    http.HandlerFunc
		token      func(*testing.T) string
		wantStatus int
		wantDelay  string
		wantCode   string
	}{
		{
			name: "forbidden",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"forbidden"}`))
			},
			wantStatus: http.StatusForbidden,
		},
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
			wantCode:   ErrDataReadCode,
		},
		{
			name: "not found with a body cut short",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "100")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("short"))
			},
			wantStatus: http.StatusNotFound,
			wantCode:   ErrDataReadCode,
		},
		{
			name: "ok with a body cut short",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "100")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("short"))
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   ErrDataReadCode,
		},
		{
			name: "token refresh rate limited",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/refresh" {
					w.Header().Set("Retry-After", "29")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				w.WriteHeader(http.StatusUnauthorized)
			},
			token:      func(t *testing.T) string { return encodeTestToken(t, refreshable) },
			wantStatus: http.StatusTooManyRequests,
			wantDelay:  "29",
		},
	}

	for _, c := range calls {
		for _, sc := range scenarios {
			t.Run(c.name+"/"+sc.name, func(t *testing.T) {
				server := httptest.NewServer(sc.handler)
				defer server.Close()

				remote := newTestRemoteProvider(t, server.URL)
				remote.Capabilities = Capabilities{
					{Feature: MesheryPatternsCatalog, Endpoint: "/api/catalog/content/pattern"},
					{Feature: MesheryFiltersCatalog, Endpoint: "/api/catalog/content/filter"},
					{Feature: CloneMesheryFilters, Endpoint: "/api/content/filters/clone"},
				}
				token := "token"
				if sc.token != nil {
					token = sc.token(t)
				}
				req := httptest.NewRequest(http.MethodPost, "/api/x", nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: token})

				err := c.call(remote, req)
				if err == nil {
					t.Fatal("expected an error")
				}
				if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != sc.wantStatus {
					t.Errorf("error maps to status %d, want %d (err: %v)", got, sc.wantStatus, err)
				}
				delay, _ := httputil.ProviderRetryAfterSeconds(err)
				if delay != sc.wantDelay {
					t.Errorf("retry after = %q, want %q", delay, sc.wantDelay)
				}
				if sc.wantCode != "" {
					if got := errors.GetCode(err); got != sc.wantCode {
						t.Errorf("error code = %q, want %q (err: %v)", got, sc.wantCode, err)
					}
				}
			})
		}
	}
}

// TestWithRemoteResponseMetadataIgnoresNilInput pins that a nil response or a
// nil error is returned as it is instead of panicking or gaining a status.
func TestWithRemoteResponseMetadataIgnoresNilInput(t *testing.T) {
	err := fmt.Errorf("request failed")
	if got := withRemoteResponseMetadata(err, nil); got != err {
		t.Errorf("nil response: got %v, want the error unchanged", got)
	}
	if got := withRemoteResponseMetadata(nil, &http.Response{StatusCode: http.StatusTooManyRequests}); got != nil {
		t.Errorf("nil error: got %v, want nil", got)
	}
}
