package models

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta3/workspace"
)

type workspaceCRUDRoundTripFunc func(*http.Request) (*http.Response, error)

func (f workspaceCRUDRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newTestRemoteProviderForWorkspaceCRUD(t *testing.T, baseURL string) *RemoteProvider {
	t.Helper()

	rp := newTestRemoteProvider(t, baseURL)
	rp.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/api/workspaces"}}
	return rp
}

func TestRemoteProviderDeleteWorkspace_InvalidURLReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceCRUD(t, "http://[::1]:namedport")

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1", nil)
	_, err := rp.DeleteWorkspace(req, "ws-1")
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

func TestRemoteProviderDeleteWorkspace_PropagatesRequestContext(t *testing.T) {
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

	rp := newTestRemoteProviderForWorkspaceCRUD(t, srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.DeleteWorkspace(req, "ws-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("DeleteWorkspace returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for DeleteWorkspace to reach test server")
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
		t.Fatal("timed out waiting for DeleteWorkspace to abort after context cancellation")
	}
}

func TestRemoteProviderDeleteWorkspace_DoRequestErrorReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceCRUD(t, "http://provider.local")

	called := false
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceCRUDRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return nil, stderrors.New("transport error")
		}),
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.DeleteWorkspace(req, "ws-1")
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

func TestRemoteProviderDeleteWorkspace_SuccessAndError(t *testing.T) {
	statusCode := http.StatusOK
	body := `{"deleted":true}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE request, got %s", r.Method)
		}
		if r.URL.Path != "/api/workspaces/ws-1" {
			t.Errorf("expected path /api/workspaces/ws-1, got %s", r.URL.Path)
		}
		w.WriteHeader(statusCode)
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	rp := newTestRemoteProviderForWorkspaceCRUD(t, srv.URL)
	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	gotBody, err := rp.DeleteWorkspace(req, "ws-1")
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if string(gotBody) != body {
		t.Fatalf("body = %q, want %q", string(gotBody), body)
	}

	statusCode = http.StatusNoContent
	body = ""
	if _, err := rp.DeleteWorkspace(req, "ws-1"); err != nil {
		t.Fatalf("expected nil error on 204 No Content, got: %v", err)
	}

	statusCode = http.StatusInternalServerError
	body = `{"error":"failed"}`
	_, err = rp.DeleteWorkspace(req, "ws-1")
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

func TestRemoteProviderUpdateWorkspace_InvalidURLReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceCRUD(t, "http://[::1]:namedport")

	req := httptest.NewRequest(http.MethodPut, "/api/workspaces/ws-1", nil)
	_, err := rp.UpdateWorkspace(req, &workspace.WorkspaceUpdatePayload{Name: "updated-ws"}, "ws-1")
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

func TestRemoteProviderUpdateWorkspace_PropagatesRequestContext(t *testing.T) {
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

	rp := newTestRemoteProviderForWorkspaceCRUD(t, srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodPut, "/api/workspaces/ws-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.UpdateWorkspace(req, &workspace.WorkspaceUpdatePayload{Name: "updated-ws"}, "ws-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("UpdateWorkspace returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for UpdateWorkspace to reach test server")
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
		t.Fatal("timed out waiting for UpdateWorkspace to abort after context cancellation")
	}
}

func TestRemoteProviderUpdateWorkspace_DoRequestErrorReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceCRUD(t, "http://provider.local")

	called := false
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceCRUDRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return nil, stderrors.New("transport error")
		}),
	}

	req := httptest.NewRequest(http.MethodPut, "/api/workspaces/ws-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.UpdateWorkspace(req, &workspace.WorkspaceUpdatePayload{Name: "updated-ws"}, "ws-1")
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

func TestRemoteProviderUpdateWorkspace_SuccessAndError(t *testing.T) {
	statusCode := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("expected PUT request, got %s", r.Method)
		}
		if r.URL.Path != "/api/workspaces/ws-1" {
			t.Errorf("expected path /api/workspaces/ws-1, got %s", r.URL.Path)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read request body: %v", err)
		}
		var payload workspace.WorkspaceUpdatePayload
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Errorf("failed to unmarshal request body: %v", err)
		} else if payload.Name != "updated-ws" {
			t.Errorf("payload name = %q, want %q", payload.Name, "updated-ws")
		}
		w.WriteHeader(statusCode)
		if statusCode == http.StatusOK {
			_, _ = w.Write([]byte(`{"name":"updated-ws"}`))
		} else {
			_, _ = w.Write([]byte(`{"error":"failed"}`))
		}
	}))
	defer srv.Close()

	rp := newTestRemoteProviderForWorkspaceCRUD(t, srv.URL)
	req := httptest.NewRequest(http.MethodPut, "/api/workspaces/ws-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	ws, err := rp.UpdateWorkspace(req, &workspace.WorkspaceUpdatePayload{Name: "updated-ws"}, "ws-1")
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if ws == nil || ws.Name != "updated-ws" {
		t.Fatalf("expected workspace name updated-ws, got %+v", ws)
	}

	statusCode = http.StatusInternalServerError
	_, err = rp.UpdateWorkspace(req, &workspace.WorkspaceUpdatePayload{Name: "updated-ws"}, "ws-1")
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
