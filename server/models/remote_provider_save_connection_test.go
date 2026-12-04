package models

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
)

func TestRemoteProviderSaveConnectionTimesOutOnStalledServer(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	rp := &RemoteProvider{
		RemoteProviderURL:     srv.URL,
		Log:                   log,
		saveConnectionTimeout: 50 * time.Millisecond,
		ProviderProperties: ProviderProperties{
			ProviderName: "test-remote",
			Capabilities: Capabilities{
				{Feature: PersistConnection, Endpoint: "/api/integrations/connections"},
			},
		},
	}

	done := make(chan error, 1)
	go func() {
		_, callErr := rp.SaveConnection(&connections.ConnectionPayload{
			Name: "prom-conn",
			Kind: "prometheus",
		}, "test-token", true)
		done <- callErr
	}()

	select {
	case <-started:
	case callErr := <-done:
		t.Fatalf("SaveConnection returned before handler entry: %v", callErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SaveConnection to reach handler")
	}
	select {
	case callErr := <-done:
		if callErr == nil {
			t.Fatal("expected SaveConnection to time out when server stalls")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SaveConnection did not time out within expected bound")
	}
}

func TestRemoteProviderSaveConnectionTimesOutOnStalledRefresh(t *testing.T) {
	refreshStarted := make(chan struct{}, 1)
	release := make(chan struct{})
	var refreshCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/integrations/connections":
			w.WriteHeader(http.StatusUnauthorized)
		case "/refresh":
			refreshCalls.Add(1)
			select {
			case refreshStarted <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-release:
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	rp := &RemoteProvider{
		RemoteProviderURL:     srv.URL,
		TokenStore:            make(map[string]string),
		Log:                   log,
		saveConnectionTimeout: 50 * time.Millisecond,
		ProviderProperties: ProviderProperties{
			ProviderName: "test-remote",
			Capabilities: Capabilities{
				{Feature: PersistConnection, Endpoint: "/api/integrations/connections"},
			},
		},
	}

	token := encodeTestToken(t, oauth2.Token{
		AccessToken:  "expired-access",
		RefreshToken: "refresh-token",
	})

	done := make(chan error, 1)
	go func() {
		_, callErr := rp.SaveConnection(&connections.ConnectionPayload{
			Name: "prom-conn",
			Kind: "prometheus",
		}, token, true)
		done <- callErr
	}()

	select {
	case <-refreshStarted:
	case callErr := <-done:
		t.Fatalf("SaveConnection returned before /refresh entry: %v", callErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SaveConnection to reach /refresh")
	}
	select {
	case callErr := <-done:
		if callErr == nil {
			t.Fatal("expected SaveConnection to time out when /refresh stalls")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SaveConnection did not time out within expected bound when /refresh stalled")
	}

	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("expected 1 /refresh call, got %d", got)
	}
}

func TestRemoteProviderGetConnectionByIDTimesOutOnStalledServer(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	rp := &RemoteProvider{
		RemoteProviderURL:     srv.URL,
		Log:                   log,
		saveConnectionTimeout: 50 * time.Millisecond,
		ProviderProperties: ProviderProperties{
			ProviderName: "test-remote",
			Capabilities: Capabilities{
				{Feature: PersistConnection, Endpoint: "/api/integrations/connections"},
			},
		},
	}

	connID := uuid.Must(uuid.NewV4())
	done := make(chan error, 1)
	go func() {
		_, _, callErr := rp.GetConnectionByID("test-token", connID)
		done <- callErr
	}()

	select {
	case <-started:
	case callErr := <-done:
		t.Fatalf("GetConnectionByID returned before handler entry: %v", callErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for GetConnectionByID to reach handler")
	}

	select {
	case callErr := <-done:
		if callErr == nil {
			t.Fatal("expected GetConnectionByID to time out when server stalls")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("GetConnectionByID did not time out within expected bound")
	}
}
