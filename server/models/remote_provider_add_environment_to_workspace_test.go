package models

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/httputil"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newTestRemoteProviderForWorkspace(t *testing.T, baseURL string) *RemoteProvider {
	t.Helper()
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	return &RemoteProvider{
		RemoteProviderURL:  baseURL,
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistWorkspaces, Endpoint: "/api/workspaces"}}},
		Log:                log,
	}
}

func TestRemoteProviderAddEnvironmentToWorkspace_InvalidURLReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspace(t, "http://[::1]:namedport")

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/environments/env-1", nil)
	_, err := rp.AddEnvironmentToWorkspace(req, "ws-1", "env-1")
	if err == nil {
		t.Fatal("expected error for malformed RemoteProviderURL, got nil")
	}
	if got := mkerrors.GetCode(err); got != ErrFetchCode {
		t.Fatalf("expected error code %q, got %q (err: %v)", ErrFetchCode, got, err)
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusInternalServerError {
		t.Fatalf("expected status %d, got %d (err: %v)", http.StatusInternalServerError, got, err)
	}
}

func TestRemoteProviderAddEnvironmentToWorkspace_PropagatesRequestContext(t *testing.T) {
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

	rp := newTestRemoteProviderForWorkspace(t, srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/environments/env-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: "token", Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.AddEnvironmentToWorkspace(req, "ws-1", "env-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("AddEnvironmentToWorkspace returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for AddEnvironmentToWorkspace to reach test server")
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error when request context is cancelled, got nil")
		}
		if !strings.Contains(err.Error(), context.Canceled.Error()) {
			t.Fatalf("expected error to contain %q, got: %v", context.Canceled.Error(), err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for AddEnvironmentToWorkspace to abort after context cancellation")
	}
}

func TestRemoteProviderAddEnvironmentToWorkspace_DoRequestErrorReturnsError(t *testing.T) {
	rp := newTestRemoteProviderForWorkspace(t, "http://example.invalid")
	roundTripCalled := false
	rp.requestHTTPClient = &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			roundTripCalled = true
			return nil, errors.New("transport error")
		}),
	}

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/environments/env-1", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: "test-token"})

	_, err := rp.AddEnvironmentToWorkspace(req, "ws-1", "env-1")
	if err == nil {
		t.Fatal("expected error from DoRequest failure, got nil")
	}
	if !roundTripCalled {
		t.Fatal("expected RoundTrip to be called")
	}
	if got := mkerrors.GetCode(err); got != ErrUnreachableRemoteProviderCode {
		t.Fatalf("expected error code %q, got %q (err: %v)", ErrUnreachableRemoteProviderCode, got, err)
	}
	if !strings.Contains(err.Error(), "transport error") {
		t.Fatalf("expected error to contain %q, got: %v", "transport error", err)
	}
}

func TestRemoteProviderAddEnvironmentToWorkspace_SuccessAndError(t *testing.T) {
	statusCode := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST request, got %s", r.Method)
		}
		if r.URL.Path != "/api/workspaces/ws-1/environments/env-1" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(`{"added":true}`))
	}))
	defer srv.Close()

	rp := newTestRemoteProviderForWorkspace(t, srv.URL)

	req := httptest.NewRequest(http.MethodPost, "/api/workspaces/ws-1/environments/env-1", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: "test-token"})

	bdr, err := rp.AddEnvironmentToWorkspace(req, "ws-1", "env-1")
	if err != nil {
		t.Fatalf("unexpected error on 200 OK: %v", err)
	}
	if string(bdr) != `{"added":true}` {
		t.Fatalf("unexpected response body: %q", string(bdr))
	}

	statusCode = http.StatusInternalServerError
	_, err = rp.AddEnvironmentToWorkspace(req, "ws-1", "env-1")
	if err == nil {
		t.Fatal("expected error on 500 Internal Server Error, got nil")
	}
	if got := mkerrors.GetCode(err); got != ErrFetchCode {
		t.Fatalf("expected error code %q, got %q (err: %v)", ErrFetchCode, got, err)
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusInternalServerError {
		t.Fatalf("expected status %d, got %d (err: %v)", http.StatusInternalServerError, got, err)
	}
	if !strings.Contains(err.Error(), "failed to add environment to workspace") {
		t.Fatalf("expected error to mention adding environment to workspace, got: %v", err)
	}
}
