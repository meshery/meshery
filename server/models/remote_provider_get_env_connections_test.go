package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshkit/logger"
)

func TestRemoteProviderGetConnectionsOfEnvironment_InvalidURLReturnsError(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	rp := &RemoteProvider{
		RemoteProviderURL:  "http://[::1]:namedport",
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEnvironments, Endpoint: "/api/environments"}}},
		Log:                log,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/environments/env-1/connections", nil)
	if _, err := rp.GetConnectionsOfEnvironment(req, "env-1", "0", "10", "", "", ""); err == nil {
		t.Fatal("expected error for malformed RemoteProviderURL, got nil")
	}
}

func TestRemoteProviderGetConnectionsOfEnvironment_EscapesEnvironmentID(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	var gotEscapedPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEscapedPath = r.URL.EscapedPath()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"connections":[]}`))
	}))
	defer srv.Close()

	rp := &RemoteProvider{
		RemoteProviderURL:  srv.URL,
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEnvironments, Endpoint: "/api/environments"}}},
		Log:                log,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/environments/env-1/connections", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	if _, err := rp.GetConnectionsOfEnvironment(req, "../connections?x=1", "", "", "", "", ""); err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
	wantPath := "/api/environments/..%2Fconnections%3Fx=1/connections"
	if gotEscapedPath != wantPath {
		t.Fatalf("expected escaped path %q, got %q", wantPath, gotEscapedPath)
	}
}

func TestRemoteProviderGetConnectionsOfEnvironment_PropagatesRequestContext(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	started := make(chan struct{})
	var startOnce sync.Once
	cleanup := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		startOnce.Do(func() { close(started) })
		select {
		case <-r.Context().Done():
		case <-cleanup:
		}
	}))
	defer srv.Close()
	defer close(cleanup)

	rp := &RemoteProvider{
		RemoteProviderURL:  srv.URL,
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEnvironments, Endpoint: "/api/environments"}}},
		Log:                log,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/environments/env-1/connections", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.GetConnectionsOfEnvironment(req, "env-1", "0", "10", "", "", "")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("GetConnectionsOfEnvironment returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for GetConnectionsOfEnvironment to reach test server")
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error when request context is cancelled, got nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for GetConnectionsOfEnvironment to abort after context cancellation")
	}
}

func TestRemoteProviderGetConnectionsOfEnvironment_SuccessAndError(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	var statusCode atomic.Int32
	statusCode.Store(http.StatusOK)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("expected GET request, got %s", r.Method)
		}
		q := r.URL.Query()
		if q.Get("page") != "1" || q.Get("pagesize") != "25" || q.Get("search") != "k8s" || q.Get("order") != "name" || q.Get("filter") != "all" {
			t.Errorf("unexpected query params: %s", r.URL.RawQuery)
		}
		w.WriteHeader(int(statusCode.Load()))
		_, _ = w.Write([]byte(`{"connections":[]}`))
	}))
	defer srv.Close()

	rp := &RemoteProvider{
		RemoteProviderURL:  srv.URL,
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEnvironments, Endpoint: "/api/environments"}}},
		Log:                log,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/environments/env-1/connections", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	body, err := rp.GetConnectionsOfEnvironment(req, "env-1", "1", "25", "k8s", "name", "all")
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if string(body) != `{"connections":[]}` {
		t.Fatalf("expected body {\"connections\":[]}, got %q", string(body))
	}

	statusCode.Store(http.StatusInternalServerError)
	if body, err := rp.GetConnectionsOfEnvironment(req, "env-1", "1", "25", "k8s", "name", "all"); err == nil || body != nil {
		t.Fatalf("expected nil body and error on 500 Internal Server Error, got body=%v err=%v", body, err)
	}
}
