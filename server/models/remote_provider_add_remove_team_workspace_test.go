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

type workspaceTeamRoundTripFunc func(*http.Request) (*http.Response, error)

func (f workspaceTeamRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type workspaceTeamTrackingBody struct {
	io.Reader
	closed bool
}

func (b *workspaceTeamTrackingBody) Close() error {
	b.closed = true
	return nil
}

func newTestRemoteProviderForWorkspaceTeam(t *testing.T, baseURL string) *RemoteProvider {
	t.Helper()

	rp := newTestRemoteProvider(t, baseURL)
	rp.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/api/workspaces"}}
	return rp
}

func TestRemoteProviderAddTeamToWorkspace_InvalidURLReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceTeam(t, "http://[::1]:namedport")

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/teams/team-1", nil)
	_, err := rp.AddTeamToWorkspace(req, "ws-1", "team-1")
	if err == nil {
		t.Fatal("expected error for malformed RemoteProviderURL, got nil")
	}
	if got := errors.GetCode(err); got != ErrFetchCode {
		t.Fatalf("error code = %q, want %q", got, ErrFetchCode)
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", got, http.StatusInternalServerError)
	}
}

func TestRemoteProviderAddTeamToWorkspace_PropagatesRequestContext(t *testing.T) {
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

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/teams/team-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.AddTeamToWorkspace(req, "ws-1", "team-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("AddTeamToWorkspace returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for AddTeamToWorkspace to reach test server")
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
		t.Fatal("timed out waiting for AddTeamToWorkspace to abort after context cancellation")
	}
}

func TestRemoteProviderAddTeamToWorkspace_DoRequestErrorReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceTeam(t, "http://provider.local")

	called := false
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceTeamRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return nil, stderrors.New("transport error")
		}),
	}

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/teams/team-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.AddTeamToWorkspace(req, "ws-1", "team-1")
	if !called {
		t.Fatal("expected custom RoundTripper to be called")
	}
	if err == nil {
		t.Fatal("expected error on transport failure, got nil")
	}
	if got := errors.GetCode(err); got != ErrUnreachableRemoteProviderCode {
		t.Fatalf("error code = %q, want %q", got, ErrUnreachableRemoteProviderCode)
	}
	if !strings.Contains(err.Error(), "transport error") {
		t.Fatalf("expected error containing %q, got %v", "transport error", err)
	}
}

func TestRemoteProviderAddTeamToWorkspace_ClosesBodyOnServerError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceTeam(t, "http://provider.local")

	body := &workspaceTeamTrackingBody{Reader: strings.NewReader(`{"error":"failed"}`)}
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceTeamRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Body:       body,
				Header:     make(http.Header),
			}, nil
		}),
	}

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/teams/team-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.AddTeamToWorkspace(req, "ws-1", "team-1")
	if err == nil {
		t.Fatal("expected error on 500 Internal Server Error, got nil")
	}
	if !body.closed {
		t.Fatal("expected response body to be closed on 500 response")
	}
	if got := errors.GetCode(err); got != ErrFetchCode {
		t.Fatalf("error code = %q, want %q", got, ErrFetchCode)
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", got, http.StatusInternalServerError)
	}
}

func TestRemoteProviderAddTeamToWorkspace_SuccessAndError(t *testing.T) {
	statusCode := http.StatusOK
	body := `{"added":true}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST request, got %s", r.Method)
		}
		if r.URL.Path != "/api/workspaces/ws-1/teams/team-1" {
			t.Errorf("expected path /api/workspaces/ws-1/teams/team-1, got %s", r.URL.Path)
		}
		w.WriteHeader(statusCode)
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	rp := newTestRemoteProviderForWorkspaceTeam(t, srv.URL)
	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/teams/team-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	gotBody, err := rp.AddTeamToWorkspace(req, "ws-1", "team-1")
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if string(gotBody) != body {
		t.Fatalf("body = %q, want %q", string(gotBody), body)
	}

	statusCode = http.StatusNoContent
	body = ""
	if _, err := rp.AddTeamToWorkspace(req, "ws-1", "team-1"); err != nil {
		t.Fatalf("expected nil error on 204 No Content, got: %v", err)
	}

	statusCode = http.StatusInternalServerError
	body = `{"error":"failed"}`
	_, err = rp.AddTeamToWorkspace(req, "ws-1", "team-1")
	if err == nil {
		t.Fatal("expected error on 500 Internal Server Error, got nil")
	}
	if got := errors.GetCode(err); got != ErrFetchCode {
		t.Fatalf("error code = %q, want %q", got, ErrFetchCode)
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", got, http.StatusInternalServerError)
	}
}

func TestRemoteProviderRemoveTeamFromWorkspace_InvalidURLReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceTeam(t, "http://[::1]:namedport")

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/teams/team-1", nil)
	_, err := rp.RemoveTeamFromWorkspace(req, "ws-1", "team-1")
	if err == nil {
		t.Fatal("expected error for malformed RemoteProviderURL, got nil")
	}
	if got := errors.GetCode(err); got != ErrFetchCode {
		t.Fatalf("error code = %q, want %q", got, ErrFetchCode)
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", got, http.StatusInternalServerError)
	}
}

func TestRemoteProviderRemoveTeamFromWorkspace_PropagatesRequestContext(t *testing.T) {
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

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/teams/team-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.RemoveTeamFromWorkspace(req, "ws-1", "team-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("RemoveTeamFromWorkspace returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RemoveTeamFromWorkspace to reach test server")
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
		t.Fatal("timed out waiting for RemoveTeamFromWorkspace to abort after context cancellation")
	}
}

func TestRemoteProviderRemoveTeamFromWorkspace_DoRequestErrorReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceTeam(t, "http://provider.local")

	called := false
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceTeamRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return nil, stderrors.New("transport error")
		}),
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/teams/team-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.RemoveTeamFromWorkspace(req, "ws-1", "team-1")
	if !called {
		t.Fatal("expected custom RoundTripper to be called")
	}
	if err == nil {
		t.Fatal("expected error on transport failure, got nil")
	}
	if got := errors.GetCode(err); got != ErrUnreachableRemoteProviderCode {
		t.Fatalf("error code = %q, want %q", got, ErrUnreachableRemoteProviderCode)
	}
	if !strings.Contains(err.Error(), "transport error") {
		t.Fatalf("expected error containing %q, got %v", "transport error", err)
	}
}

func TestRemoteProviderRemoveTeamFromWorkspace_ClosesBodyOnServerError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceTeam(t, "http://provider.local")

	body := &workspaceTeamTrackingBody{Reader: strings.NewReader(`{"error":"failed"}`)}
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceTeamRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Body:       body,
				Header:     make(http.Header),
			}, nil
		}),
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/teams/team-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.RemoveTeamFromWorkspace(req, "ws-1", "team-1")
	if err == nil {
		t.Fatal("expected error on 500 Internal Server Error, got nil")
	}
	if !body.closed {
		t.Fatal("expected response body to be closed on 500 response")
	}
	if got := errors.GetCode(err); got != ErrFetchCode {
		t.Fatalf("error code = %q, want %q", got, ErrFetchCode)
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", got, http.StatusInternalServerError)
	}
}

func TestRemoteProviderRemoveTeamFromWorkspace_SuccessAndError(t *testing.T) {
	statusCode := http.StatusOK
	body := `{"removed":true}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE request, got %s", r.Method)
		}
		if r.URL.Path != "/api/workspaces/ws-1/teams/team-1" {
			t.Errorf("expected path /api/workspaces/ws-1/teams/team-1, got %s", r.URL.Path)
		}
		w.WriteHeader(statusCode)
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	rp := newTestRemoteProviderForWorkspaceTeam(t, srv.URL)
	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/teams/team-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	gotBody, err := rp.RemoveTeamFromWorkspace(req, "ws-1", "team-1")
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if string(gotBody) != body {
		t.Fatalf("body = %q, want %q", string(gotBody), body)
	}

	statusCode = http.StatusNoContent
	body = ""
	if _, err := rp.RemoveTeamFromWorkspace(req, "ws-1", "team-1"); err != nil {
		t.Fatalf("expected nil error on 204 No Content, got: %v", err)
	}

	statusCode = http.StatusInternalServerError
	body = `{"error":"failed"}`
	_, err = rp.RemoveTeamFromWorkspace(req, "ws-1", "team-1")
	if err == nil {
		t.Fatal("expected error on 500 Internal Server Error, got nil")
	}
	if got := errors.GetCode(err); got != ErrFetchCode {
		t.Fatalf("error code = %q, want %q", got, ErrFetchCode)
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", got, http.StatusInternalServerError)
	}
}
