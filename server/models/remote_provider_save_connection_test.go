package models

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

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

	<-started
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

	<-refreshStarted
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
