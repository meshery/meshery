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

func TestRemoteProviderRemoveConnectionFromEnvironment_InvalidURLReturnsError(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	rp := &RemoteProvider{
		RemoteProviderURL:  "http://[::1]:namedport",
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEnvironments, Endpoint: "/api/environments"}}},
		Log:                log,
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/environments/env-1/connections/conn-1", nil)
	if _, err := rp.RemoveConnectionFromEnvironment(req, "env-1", "conn-1"); err == nil {
		t.Fatal("expected error for malformed RemoteProviderURL, got nil")
	}
}

func TestRemoteProviderRemoveConnectionFromEnvironment_PropagatesRequestContext(t *testing.T) {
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

	req := httptest.NewRequest(http.MethodDelete, "/api/environments/env-1/connections/conn-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: "token", Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.RemoveConnectionFromEnvironment(req, "env-1", "conn-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("RemoveConnectionFromEnvironment returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RemoveConnectionFromEnvironment to reach test server")
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error when request context is cancelled, got nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RemoveConnectionFromEnvironment to abort after context cancellation")
	}
}

func TestRemoteProviderRemoveConnectionFromEnvironment_SuccessAndError(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	var statusCode atomic.Int32
	statusCode.Store(http.StatusOK)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE request, got %s", r.Method)
		}
		w.WriteHeader(int(statusCode.Load()))
		_, _ = w.Write([]byte(`{"removed":true}`))
	}))
	defer srv.Close()

	rp := &RemoteProvider{
		RemoteProviderURL:  srv.URL,
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEnvironments, Endpoint: "/api/environments"}}},
		Log:                log,
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/environments/env-1/connections/conn-1", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: "test-token"})

	body, err := rp.RemoveConnectionFromEnvironment(req, "env-1", "conn-1")
	if err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}
	if string(body) != `{"removed":true}` {
		t.Fatalf("expected body {\"removed\":true}, got %q", string(body))
	}

	statusCode.Store(http.StatusInternalServerError)
	if _, err := rp.RemoveConnectionFromEnvironment(req, "env-1", "conn-1"); err == nil {
		t.Fatal("expected error on 500 Internal Server Error, got nil")
	}
}
