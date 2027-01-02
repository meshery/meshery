package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/meshery/meshkit/logger"
)

func TestRemoteProviderAddConnectionToEnvironment_InvalidURLReturnsError(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	rp := &RemoteProvider{
		RemoteProviderURL:  "http://[::1]:namedport",
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEnvironments, Endpoint: "/api/environments"}}},
		Log:                log,
	}

	req := httptest.NewRequest(http.MethodPost, "/api/environments/env-1/connections/conn-1", nil)
	if _, err := rp.AddConnectionToEnvironment(req, "env-1", "conn-1"); err == nil {
		t.Fatal("expected error for malformed RemoteProviderURL, got nil")
	}
}

func TestRemoteProviderAddConnectionToEnvironment_PropagatesRequestContext(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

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

	rp := &RemoteProvider{
		RemoteProviderURL:  srv.URL,
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEnvironments, Endpoint: "/api/environments"}}},
		Log:                log,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodPost, "/api/environments/env-1/connections/conn-1", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: "token", Value: "test-token"})

	done := make(chan error, 1)
	go func() {
		_, err := rp.AddConnectionToEnvironment(req, "env-1", "conn-1")
		done <- err
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("AddConnectionToEnvironment returned before hitting test server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for AddConnectionToEnvironment to reach test server")
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error when request context is cancelled, got nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for AddConnectionToEnvironment to abort after context cancellation")
	}
}

func TestRemoteProviderAddConnectionToEnvironment_SuccessAndError(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	statusCode := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST request, got %s", r.Method)
		}
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(`{"added":true}`))
	}))
	defer srv.Close()

	rp := &RemoteProvider{
		RemoteProviderURL:  srv.URL,
		ProviderProperties: ProviderProperties{Capabilities: Capabilities{{Feature: PersistEnvironments, Endpoint: "/api/environments"}}},
		Log:                log,
	}

	req := httptest.NewRequest(http.MethodPost, "/api/environments/env-1/connections/conn-1", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: "test-token"})

	if _, err := rp.AddConnectionToEnvironment(req, "env-1", "conn-1"); err != nil {
		t.Fatalf("expected nil error on 200 OK, got: %v", err)
	}

	statusCode = http.StatusInternalServerError
	if _, err := rp.AddConnectionToEnvironment(req, "env-1", "conn-1"); err == nil {
		t.Fatal("expected error on 500 Internal Server Error, got nil")
	}
}
