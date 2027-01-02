package models

import (
	"context"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
)

type workspaceRemoveRoundTripFunc func(*http.Request) (*http.Response, error)

func (f workspaceRemoveRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newTestRemoteProviderForWorkspaceRemove(t *testing.T, baseURL string) *RemoteProvider {
	t.Helper()

	rp := newTestRemoteProvider(t, baseURL)
	rp.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/api/workspaces"}}
	return rp
}

func TestRemoteProviderRemoveEnvironmentFromWorkspace_InvalidURLReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceRemove(t, "http://[::1]:namedport")

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/environments/env-1", nil)
	_, err := rp.RemoveEnvironmentFromWorkspace(req, "ws-1", "env-1")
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

func TestRemoteProviderRemoveEnvironmentFromWorkspace_PropagatesRequestContext(t *testing.T) {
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

	rp := newTestRemoteProviderForWorkspaceRemove(t, srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/environments/env-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.RemoveEnvironmentFromWorkspace(req, "ws-1", "env-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("RemoveEnvironmentFromWorkspace returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RemoveEnvironmentFromWorkspace to reach test server")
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
		t.Fatal("timed out waiting for RemoveEnvironmentFromWorkspace to abort after context cancellation")
	}
}

func TestRemoteProviderRemoveEnvironmentFromWorkspace_DoRequestErrorReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceRemove(t, "http://provider.local")

	called := false
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceRemoveRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return nil, stderrors.New("transport error")
		}),
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/environments/env-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.RemoveEnvironmentFromWorkspace(req, "ws-1", "env-1")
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

func TestRemoteProviderRemoveEnvironmentFromWorkspace_SuccessAndError(t *testing.T) {
	statusCode := http.StatusOK
	body := `{"removed":true}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE request, got %s", r.Method)
		}
		if r.URL.Path != "/api/workspaces/ws-1/environments/env-1" {
			t.Errorf("expected path /api/workspaces/ws-1/environments/env-1, got %s", r.URL.Path)
		}
		w.WriteHeader(statusCode)
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	rp := newTestRemoteProviderForWorkspaceRemove(t, srv.URL)
	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/environments/env-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	gotBody, err := rp.RemoveEnvironmentFromWorkspace(req, "ws-1", "env-1")
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if string(gotBody) != body {
		t.Fatalf("body = %q, want %q", string(gotBody), body)
	}

	statusCode = http.StatusNoContent
	body = ""
	if _, err := rp.RemoveEnvironmentFromWorkspace(req, "ws-1", "env-1"); err != nil {
		t.Fatalf("expected nil error on 204 No Content, got: %v", err)
	}

	statusCode = http.StatusInternalServerError
	body = `{"error":"failed"}`
	_, err = rp.RemoveEnvironmentFromWorkspace(req, "ws-1", "env-1")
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

func TestRemoteProviderRemoveDesignFromWorkspace_InvalidURLReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceRemove(t, "http://[::1]:namedport")

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/designs/design-1", nil)
	_, err := rp.RemoveDesignFromWorkspace(req, "ws-1", "design-1")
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

func TestRemoteProviderRemoveDesignFromWorkspace_PropagatesRequestContext(t *testing.T) {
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

	rp := newTestRemoteProviderForWorkspaceRemove(t, srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/designs/design-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.RemoveDesignFromWorkspace(req, "ws-1", "design-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("RemoveDesignFromWorkspace returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RemoveDesignFromWorkspace to reach test server")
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
		t.Fatal("timed out waiting for RemoveDesignFromWorkspace to abort after context cancellation")
	}
}

func TestRemoteProviderRemoveDesignFromWorkspace_DoRequestErrorReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceRemove(t, "http://provider.local")

	called := false
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceRemoveRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return nil, stderrors.New("transport error")
		}),
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/designs/design-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.RemoveDesignFromWorkspace(req, "ws-1", "design-1")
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

func TestRemoteProviderRemoveDesignFromWorkspace_SuccessAndError(t *testing.T) {
	statusCode := http.StatusOK
	body := `{"removed":true}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE request, got %s", r.Method)
		}
		if r.URL.Path != "/api/workspaces/ws-1/designs/design-1" {
			t.Errorf("expected path /api/workspaces/ws-1/designs/design-1, got %s", r.URL.Path)
		}
		w.WriteHeader(statusCode)
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	rp := newTestRemoteProviderForWorkspaceRemove(t, srv.URL)
	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/designs/design-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	gotBody, err := rp.RemoveDesignFromWorkspace(req, "ws-1", "design-1")
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if string(gotBody) != body {
		t.Fatalf("body = %q, want %q", string(gotBody), body)
	}

	statusCode = http.StatusNoContent
	body = ""
	if _, err := rp.RemoveDesignFromWorkspace(req, "ws-1", "design-1"); err != nil {
		t.Fatalf("expected nil error on 204 No Content, got: %v", err)
	}

	statusCode = http.StatusInternalServerError
	body = `{"error":"failed"}`
	_, err = rp.RemoveDesignFromWorkspace(req, "ws-1", "design-1")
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
