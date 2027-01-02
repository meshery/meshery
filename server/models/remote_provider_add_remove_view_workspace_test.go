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

type workspaceViewRoundTripFunc func(*http.Request) (*http.Response, error)

func (f workspaceViewRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type workspaceViewTrackingBody struct {
	io.Reader
	closed bool
}

func (b *workspaceViewTrackingBody) Close() error {
	b.closed = true
	return nil
}

func newTestRemoteProviderForWorkspaceView(t *testing.T, baseURL string) *RemoteProvider {
	t.Helper()

	rp := newTestRemoteProvider(t, baseURL)
	rp.Capabilities = Capabilities{{Feature: PersistWorkspaces, Endpoint: "/api/workspaces"}}
	return rp
}

func TestRemoteProviderAddViewToWorkspace_InvalidURLReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceView(t, "http://[::1]:namedport")

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/views/view-1", nil)
	_, err := rp.AddViewToWorkspace(req, "ws-1", "view-1")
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

func TestRemoteProviderAddViewToWorkspace_PropagatesRequestContext(t *testing.T) {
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

	rp := newTestRemoteProviderForWorkspaceView(t, srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/views/view-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.AddViewToWorkspace(req, "ws-1", "view-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("AddViewToWorkspace returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for AddViewToWorkspace to reach test server")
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
		t.Fatal("timed out waiting for AddViewToWorkspace to abort after context cancellation")
	}
}

func TestRemoteProviderAddViewToWorkspace_DoRequestErrorReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceView(t, "http://provider.local")

	called := false
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceViewRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return nil, stderrors.New("transport error")
		}),
	}

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/views/view-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.AddViewToWorkspace(req, "ws-1", "view-1")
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

func TestRemoteProviderAddViewToWorkspace_ClosesBodyOnServerError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceView(t, "http://provider.local")

	body := &workspaceViewTrackingBody{Reader: strings.NewReader(`{"error":"failed"}`)}
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceViewRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Body:       body,
				Header:     make(http.Header),
			}, nil
		}),
	}

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/views/view-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.AddViewToWorkspace(req, "ws-1", "view-1")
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

func TestRemoteProviderAddViewToWorkspace_SuccessAndError(t *testing.T) {
	statusCode := http.StatusOK
	body := `{"added":true}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST request, got %s", r.Method)
		}
		if r.URL.Path != "/api/workspaces/ws-1/views/view-1" {
			t.Errorf("expected path /api/workspaces/ws-1/views/view-1, got %s", r.URL.Path)
		}
		w.WriteHeader(statusCode)
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	rp := newTestRemoteProviderForWorkspaceView(t, srv.URL)
	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/views/view-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	gotBody, err := rp.AddViewToWorkspace(req, "ws-1", "view-1")
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if string(gotBody) != body {
		t.Fatalf("body = %q, want %q", string(gotBody), body)
	}

	statusCode = http.StatusNoContent
	body = ""
	if _, err := rp.AddViewToWorkspace(req, "ws-1", "view-1"); err != nil {
		t.Fatalf("expected nil error on 204 No Content, got: %v", err)
	}

	statusCode = http.StatusInternalServerError
	body = `{"error":"failed"}`
	_, err = rp.AddViewToWorkspace(req, "ws-1", "view-1")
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

func TestRemoteProviderRemoveViewFromWorkspace_InvalidURLReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceView(t, "http://[::1]:namedport")

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/views/view-1", nil)
	_, err := rp.RemoveViewFromWorkspace(req, "ws-1", "view-1")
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

func TestRemoteProviderRemoveViewFromWorkspace_PropagatesRequestContext(t *testing.T) {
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

	rp := newTestRemoteProviderForWorkspaceView(t, srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/views/view-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.RemoveViewFromWorkspace(req, "ws-1", "view-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("RemoveViewFromWorkspace returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RemoveViewFromWorkspace to reach test server")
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
		t.Fatal("timed out waiting for RemoveViewFromWorkspace to abort after context cancellation")
	}
}

func TestRemoteProviderRemoveViewFromWorkspace_DoRequestErrorReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceView(t, "http://provider.local")

	called := false
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceViewRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return nil, stderrors.New("transport error")
		}),
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/views/view-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.RemoveViewFromWorkspace(req, "ws-1", "view-1")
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

func TestRemoteProviderRemoveViewFromWorkspace_ClosesBodyOnServerError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspaceView(t, "http://provider.local")

	body := &workspaceViewTrackingBody{Reader: strings.NewReader(`{"error":"failed"}`)}
	rp.requestHTTPClient = &http.Client{
		Transport: workspaceViewRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Body:       body,
				Header:     make(http.Header),
			}, nil
		}),
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/views/view-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	_, err := rp.RemoveViewFromWorkspace(req, "ws-1", "view-1")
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

func TestRemoteProviderRemoveViewFromWorkspace_SuccessAndError(t *testing.T) {
	statusCode := http.StatusOK
	body := `{"removed":true}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE request, got %s", r.Method)
		}
		if r.URL.Path != "/api/workspaces/ws-1/views/view-1" {
			t.Errorf("expected path /api/workspaces/ws-1/views/view-1, got %s", r.URL.Path)
		}
		w.WriteHeader(statusCode)
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	rp := newTestRemoteProviderForWorkspaceView(t, srv.URL)
	req := httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-1/views/view-1", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	gotBody, err := rp.RemoveViewFromWorkspace(req, "ws-1", "view-1")
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if string(gotBody) != body {
		t.Fatalf("body = %q, want %q", string(gotBody), body)
	}

	statusCode = http.StatusNoContent
	body = ""
	if _, err := rp.RemoveViewFromWorkspace(req, "ws-1", "view-1"); err != nil {
		t.Fatalf("expected nil error on 204 No Content, got: %v", err)
	}

	statusCode = http.StatusInternalServerError
	body = `{"error":"failed"}`
	_, err = rp.RemoveViewFromWorkspace(req, "ws-1", "view-1")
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
