package models

import (
	"context"
	stderrors "errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
)

type workspaceTeamTrackingBody struct {
	io.Reader
	closed bool
}

func (b *workspaceTeamTrackingBody) Close() error {
	b.closed = true
	return nil
}

type workspaceTeamOp struct {
	name    string
	method  string
	success string
	call    func(*RemoteProvider, *http.Request, string, string) ([]byte, error)
}

var workspaceTeamOps = []workspaceTeamOp{
	{
		name:    "AddTeamToWorkspace",
		method:  http.MethodPost,
		success: `{"added":true}`,
		call: func(rp *RemoteProvider, req *http.Request, wsID, teamID string) ([]byte, error) {
			return rp.AddTeamToWorkspace(req, wsID, teamID)
		},
	},
	{
		name:    "RemoveTeamFromWorkspace",
		method:  http.MethodDelete,
		success: `{"removed":true}`,
		call: func(rp *RemoteProvider, req *http.Request, wsID, teamID string) ([]byte, error) {
			return rp.RemoveTeamFromWorkspace(req, wsID, teamID)
		},
	},
}

func newTestRemoteProviderForWorkspaceTeam(t *testing.T, baseURL string) *RemoteProvider {
	t.Helper()

	rp := newTestRemoteProvider(t, baseURL)
	rp.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/api/workspaces"}}
	return rp
}

func TestRemoteProviderWorkspaceTeamOperations(t *testing.T) {
	for _, op := range workspaceTeamOps {
		t.Run(op.name, func(t *testing.T) {
			t.Run("missing capability returns error without calling provider", func(t *testing.T) {
				rp := newTestRemoteProvider(t, "http://provider.local")
				called := false
				rp.requestHTTPClient = &http.Client{
					Transport: staticRoundTripper(func(*http.Request) (*http.Response, error) {
						called = true
						return nil, stderrors.New("unexpected network call")
					}),
				}

				req := httptest.NewRequest(op.method, "/api/workspaces/ws-1/teams/team-1", nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

				_, err := op.call(rp, req, "ws-1", "team-1")
				if called {
					t.Fatal("expected no outbound request when capability is missing")
				}
				if got := errors.GetCode(err); got != ErrInvalidCapabilityCode {
					t.Fatalf("error code = %q, want %q", got, ErrInvalidCapabilityCode)
				}
			})

			t.Run("missing token cookie returns error without calling provider", func(t *testing.T) {
				rp := newTestRemoteProviderForWorkspaceTeam(t, "http://provider.local")
				called := false
				rp.requestHTTPClient = &http.Client{
					Transport: staticRoundTripper(func(*http.Request) (*http.Response, error) {
						called = true
						return nil, stderrors.New("unexpected network call")
					}),
				}

				req := httptest.NewRequest(op.method, "/api/workspaces/ws-1/teams/team-1", nil)
				_, err := op.call(rp, req, "ws-1", "team-1")
				if called {
					t.Fatal("expected no outbound request when token cookie is missing")
				}
				if got := errors.GetCode(err); got != ErrGetTokenCode {
					t.Fatalf("error code = %q, want %q", got, ErrGetTokenCode)
				}
			})

			// Regression pin: fails with nil-pointer panic on base.
			t.Run("invalid URL returns ErrFetch 500", func(t *testing.T) {
				rp := newTestRemoteProviderForWorkspaceTeam(t, "http://[::1]:namedport")
				req := httptest.NewRequest(op.method, "/api/workspaces/ws-1/teams/team-1", nil)

				_, err := op.call(rp, req, "ws-1", "team-1")
				if err == nil {
					t.Fatal("expected error for malformed RemoteProviderURL, got nil")
				}
				if got := errors.GetCode(err); got != ErrFetchCode {
					t.Fatalf("error code = %q, want %q", got, ErrFetchCode)
				}
				if got := httputil.StatusForProviderError(err, 0); got != http.StatusInternalServerError {
					t.Fatalf("status = %d, want %d", got, http.StatusInternalServerError)
				}
			})

			// Regression pin: times out after 5s on base because req.Context() was dropped.
			t.Run("propagates request context cancellation", func(t *testing.T) {
				started := make(chan struct{})
				cleanup := make(chan struct{})

				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					close(started)
					select {
					case <-r.Context().Done():
					case <-cleanup:
					}
				}))
				defer srv.Close()
				defer close(cleanup)

				rp := newTestRemoteProviderForWorkspaceTeam(t, srv.URL)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()

				req := httptest.NewRequest(op.method, "/api/workspaces/ws-1/teams/team-1", nil).WithContext(ctx)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

				done := make(chan error, 1)
				go func() {
					_, err := op.call(rp, req, "ws-1", "team-1")
					done <- err
				}()

				select {
				case <-started:
					cancel()
				case err := <-done:
					t.Fatalf("%s returned before hitting test server: %v", op.name, err)
				case <-time.After(5 * time.Second):
					t.Fatalf("timed out waiting for %s to reach test server", op.name)
				}

				select {
				case err := <-done:
					if err == nil {
						t.Fatal("expected error when request context is cancelled, got nil")
					}
					if !strings.Contains(err.Error(), context.Canceled.Error()) {
						t.Fatalf("expected error containing %q, got %v", context.Canceled.Error(), err)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("timed out waiting for %s to abort after context cancellation", op.name)
				}
			})

			// Regression pin: unescaped IDs would split the path segments.
			t.Run("escapes workspaceID and teamID path segments", func(t *testing.T) {
				type capturedRequest struct {
					method      string
					escapedPath string
				}
				captured := make(chan capturedRequest, 1)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					select {
					case captured <- capturedRequest{
						method:      r.Method,
						escapedPath: r.URL.EscapedPath(),
					}:
					default:
					}
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(op.success))
				}))
				defer srv.Close()

				rp := newTestRemoteProviderForWorkspaceTeam(t, srv.URL)
				req := httptest.NewRequest(op.method, "/api/workspaces/ws/teams/team", nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

				if _, err := op.call(rp, req, "ws/1", "team/2"); err != nil {
					t.Fatalf("expected nil error, got %v", err)
				}
				var got capturedRequest
				select {
				case got = <-captured:
				default:
					t.Fatal("expected request to reach test server")
				}
				if got.method != op.method {
					t.Fatalf("method = %q, want %q", got.method, op.method)
				}
				const wantPath = "/api/workspaces/ws%2F1/teams/team%2F2"
				if got.escapedPath != wantPath {
					t.Fatalf("escaped path = %q, want %q", got.escapedPath, wantPath)
				}
			})

			// Guard test: DoRequest returns (nil, ErrDoRequest) on transport errors.
			t.Run("DoRequest transport error returns unreachable error", func(t *testing.T) {
				rp := newTestRemoteProviderForWorkspaceTeam(t, "http://provider.local")
				called := false
				rp.requestHTTPClient = &http.Client{
					Transport: staticRoundTripper(func(*http.Request) (*http.Response, error) {
						called = true
						return nil, stderrors.New("transport error")
					}),
				}

				req := httptest.NewRequest(op.method, "/api/workspaces/ws-1/teams/team-1", nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

				_, err := op.call(rp, req, "ws-1", "team-1")
				if !called {
					t.Fatal("expected custom RoundTripper to be called")
				}
				if got := errors.GetCode(err); got != ErrUnreachableRemoteProviderCode {
					t.Fatalf("error code = %q, want %q", got, ErrUnreachableRemoteProviderCode)
				}
				if !strings.Contains(err.Error(), "transport error") {
					t.Fatalf("expected error containing %q, got %v", "transport error", err)
				}
			})

			// Guard test: verifies resp.Body.Close() runs on HTTP 500 responses.
			t.Run("closes response body on HTTP 500", func(t *testing.T) {
				rp := newTestRemoteProviderForWorkspaceTeam(t, "http://provider.local")
				body := &workspaceTeamTrackingBody{Reader: strings.NewReader(`{"error":"failed"}`)}
				rp.requestHTTPClient = &http.Client{
					Transport: staticRoundTripper(func(*http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: http.StatusInternalServerError,
							Body:       body,
							Header:     make(http.Header),
						}, nil
					}),
				}

				req := httptest.NewRequest(op.method, "/api/workspaces/ws-1/teams/team-1", nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

				_, err := op.call(rp, req, "ws-1", "team-1")
				if !body.closed {
					t.Fatal("expected response body to be closed on 500 response")
				}
				if got := errors.GetCode(err); got != ErrFetchCode {
					t.Fatalf("error code = %q, want %q", got, ErrFetchCode)
				}
				if got := httputil.StatusForProviderError(err, 0); got != http.StatusInternalServerError {
					t.Fatalf("status = %d, want %d", got, http.StatusInternalServerError)
				}
			})

			statusCases := []struct {
				name       string
				statusCode int
				respBody   string
				wantErr    bool
			}{
				{name: "200 OK returns body", statusCode: http.StatusOK, respBody: op.success},
				{name: "204 No Content succeeds", statusCode: http.StatusNoContent},
				{name: "500 returns ErrFetch 500", statusCode: http.StatusInternalServerError, respBody: `{"error":"failed"}`, wantErr: true},
			}
			for _, sc := range statusCases {
				t.Run(sc.name, func(t *testing.T) {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.Method != op.method {
							t.Errorf("expected %s request, got %s", op.method, r.Method)
						}
						if r.URL.Path != "/api/workspaces/ws-1/teams/team-1" {
							t.Errorf("expected path /api/workspaces/ws-1/teams/team-1, got %s", r.URL.Path)
						}
						w.WriteHeader(sc.statusCode)
						if sc.respBody != "" {
							_, _ = w.Write([]byte(sc.respBody))
						}
					}))
					defer srv.Close()

					rp := newTestRemoteProviderForWorkspaceTeam(t, srv.URL)
					req := httptest.NewRequest(op.method, "/api/workspaces/ws-1/teams/team-1", nil)
					req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

					gotBody, err := op.call(rp, req, "ws-1", "team-1")
					if sc.wantErr {
						if err == nil {
							t.Fatalf("expected error on %d, got nil", sc.statusCode)
						}
						if got := errors.GetCode(err); got != ErrFetchCode {
							t.Fatalf("error code = %q, want %q", got, ErrFetchCode)
						}
						if got := httputil.StatusForProviderError(err, 0); got != sc.statusCode {
							t.Fatalf("status = %d, want %d", got, sc.statusCode)
						}
						return
					}
					if err != nil {
						t.Fatalf("expected nil error on %d, got %v", sc.statusCode, err)
					}
					if string(gotBody) != sc.respBody {
						t.Fatalf("body = %q, want %q", string(gotBody), sc.respBody)
					}
				})
			}
		})
	}
}
