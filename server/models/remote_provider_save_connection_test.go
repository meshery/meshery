package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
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
		select {
		case <-started:
			if callErr == nil {
				t.Fatal("expected SaveConnection to time out when server stalls")
			}
			return
		default:
			t.Fatalf("SaveConnection returned before handler entry: %v", callErr)
		}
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

	alreadyCompleted := false
	select {
	case <-refreshStarted:
	case callErr := <-done:
		select {
		case <-refreshStarted:
			if callErr == nil {
				t.Fatal("expected SaveConnection to time out when /refresh stalls")
			}
			alreadyCompleted = true
		default:
			t.Fatalf("SaveConnection returned before /refresh entry: %v", callErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SaveConnection to reach /refresh")
	}
	if !alreadyCompleted {
		select {
		case callErr := <-done:
			if callErr == nil {
				t.Fatal("expected SaveConnection to time out when /refresh stalls")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("SaveConnection did not time out within expected bound when /refresh stalled")
		}
	}

	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("expected 1 /refresh call, got %d", got)
	}
}
func TestRemoteProviderGetConnectionByIDPreservesResponseMetadata(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		retryAfter string
		truncated  bool
		wantDelay  string
	}{
		{
			name:       "rate limited",
			status:     http.StatusTooManyRequests,
			retryAfter: "7",
			wantDelay:  "7",
		},
		{
			name:       "rate limited with truncated body",
			status:     http.StatusTooManyRequests,
			retryAfter: "7",
			truncated:  true,
			wantDelay:  "7",
		},
		{
			name:   "not found",
			status: http.StatusNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}

				if tc.truncated {
					w.Header().Set("Content-Length", "100")
				}

				w.WriteHeader(tc.status)
				if tc.truncated {
					_, _ = w.Write([]byte("short"))
					return
				}

				_, _ = w.Write([]byte(`{"error":"provider request failed"}`))
			}))
			t.Cleanup(srv.Close)

			log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}

			rp := &RemoteProvider{
				RemoteProviderURL: srv.URL,
				Log:               log,
				ProviderProperties: ProviderProperties{
					ProviderName: "test-remote",
					Capabilities: Capabilities{
						{Feature: PersistConnection, Endpoint: "/api/integrations/connections"},
					},
				},
			}

			connID := uuid.Must(uuid.NewV4())
			_, status, callErr := rp.GetConnectionByID("test-token", connID)

			if callErr == nil {
				t.Fatal("expected GetConnectionByID to return an error")
			}

			if status != tc.status {
				t.Fatalf("status = %d, want %d", status, tc.status)
			}

			if got, ok := httputil.ProviderStatusCode(callErr); !ok || got != tc.status {
				t.Errorf("ProviderStatusCode = (%d, %t), want (%d, true)", got, ok, tc.status)
			}

			if got, ok := httputil.ProviderRetryAfterSeconds(callErr); ok != (tc.wantDelay != "") || got != tc.wantDelay {
				t.Errorf("ProviderRetryAfterSeconds = (%q, %t), want (%q, %t)",
					got, ok, tc.wantDelay, tc.wantDelay != "")
			}
		})
	}
}

func TestRemoteProviderGetConnectionByIDPreservesRefreshFailureMetadata(t *testing.T) {
	var resourceCalls atomic.Int32
	var refreshCalls atomic.Int32

	connID := uuid.Must(uuid.NewV4())
	resourcePath := "/api/integrations/connections/" + connID.String()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case resourcePath:
			resourceCalls.Add(1)
			w.WriteHeader(http.StatusUnauthorized)

		case "/refresh":
			refreshCalls.Add(1)
			w.Header().Set("Retry-After", "17")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	rp := &RemoteProvider{
		RemoteProviderURL: srv.URL,
		TokenStore:        make(map[string]string),
		Log:               log,
		ProviderProperties: ProviderProperties{
			ProviderName: "test-remote",
			Capabilities: Capabilities{
				{Feature: PersistConnection, Endpoint: "/api/integrations/connections"},
			},
		},
	}

	token := encodeTestToken(t, oauth2.Token{
		AccessToken:  "expired-access-token",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
	})

	_, status, callErr := rp.GetConnectionByID(token, connID)

	if callErr == nil {
		t.Fatal("expected GetConnectionByID to return an error")
	}

	if status != http.StatusTooManyRequests {
		t.Errorf("status = %d, want %d", status, http.StatusTooManyRequests)
	}

	if got, ok := httputil.ProviderStatusCode(callErr); !ok || got != http.StatusTooManyRequests {
		t.Errorf("ProviderStatusCode = (%d, %t), want (%d, true)",
			got, ok, http.StatusTooManyRequests)
	}

	if got, ok := httputil.ProviderRetryAfterSeconds(callErr); !ok || got != "17" {
		t.Errorf("ProviderRetryAfterSeconds = (%q, %t), want (17, true)", got, ok)
	}

	if got := resourceCalls.Load(); got != 1 {
		t.Errorf("connection request calls = %d, want 1", got)
	}

	if got := refreshCalls.Load(); got != 1 {
		t.Errorf("refresh calls = %d, want 1", got)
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
		select {
		case <-started:
			if callErr == nil {
				t.Fatal("expected GetConnectionByID to time out when server stalls")
			}
			return
		default:
			t.Fatalf("GetConnectionByID returned before handler entry: %v", callErr)
		}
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

func TestRemoteProviderUpdateConnectionByIdTimesOutOnStalledServer(t *testing.T) {
	putStarted := make(chan struct{}, 1)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{}"))
			return
		}
		if r.Method == http.MethodPut {
			select {
			case putStarted <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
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
		_, callErr := rp.UpdateConnectionById("test-token", &connections.ConnectionPayload{
			ID:     connID,
			Name:   "prom-conn",
			Kind:   "prometheus",
			Status: connections.CONNECTED,
		}, connID.String())
		done <- callErr
	}()

	select {
	case <-putStarted:
	case callErr := <-done:
		select {
		case <-putStarted:
			if callErr == nil {
				t.Fatal("expected UpdateConnectionById to time out when server stalls on PUT")
			}
			return
		default:
			t.Fatalf("UpdateConnectionById returned before PUT handler entry: %v", callErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for UpdateConnectionById to reach PUT handler")
	}

	select {
	case callErr := <-done:
		if callErr == nil {
			t.Fatal("expected UpdateConnectionById to time out when server stalls on PUT")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("UpdateConnectionById did not time out within expected bound")
	}
}

func TestRemoteProviderSaveUserCredentialTimesOutOnStalledServer(t *testing.T) {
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
				{Feature: PersistCredentials, Endpoint: "/api/user/credentials"},
			},
		},
	}

	done := make(chan error, 1)
	go func() {
		_, callErr := rp.SaveUserCredential("test-token", &Credential{
			Name: "prom-cred",
			Type: "prometheus",
		})
		done <- callErr
	}()

	select {
	case <-started:
	case callErr := <-done:
		select {
		case <-started:
			if callErr == nil {
				t.Fatal("expected SaveUserCredential to time out when server stalls")
			}
			return
		default:
			t.Fatalf("SaveUserCredential returned before handler entry: %v", callErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SaveUserCredential to reach handler")
	}

	select {
	case callErr := <-done:
		if callErr == nil {
			t.Fatal("expected SaveUserCredential to time out when server stalls")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SaveUserCredential did not time out within expected bound")
	}
}

func TestRemoteProviderGetSessionCancelsStalledRefreshAndReleasesTokenStoreMut(t *testing.T) {
	firstRefreshStarted := make(chan struct{}, 1)
	releaseStalledRefresh := make(chan struct{})
	var refreshCount atomic.Int32

	freshToken := encodeTestToken(t, oauth2.Token{
		AccessToken:  "fresh-access",
		RefreshToken: "refresh-2",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/introspect":
			w.WriteHeader(http.StatusUnauthorized)
		case "/refresh":
			if refreshCount.Add(1) == 1 {
				select {
				case firstRefreshStarted <- struct{}{}:
				default:
				}
				select {
				case <-r.Context().Done():
				case <-releaseStalledRefresh:
				}
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{TokenCookieName: freshToken})
		case "/api/integrations/connections":
			if r.Header.Get("Authorization") == "bearer "+freshToken {
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(connections.Connection{
					ID:   uuid.Must(uuid.NewV4()),
					Name: "prom-conn",
				})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(func() {
		close(releaseStalledRefresh)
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
		saveConnectionTimeout: 2 * time.Second,
		ProviderProperties: ProviderProperties{
			ProviderName: "test-remote",
			Capabilities: Capabilities{
				{Feature: PersistConnection, Endpoint: "/api/integrations/connections"},
			},
		},
	}

	reqCtx, cancelReq := context.WithCancel(context.Background())
	defer cancelReq()
	stalledToken := encodeTestToken(t, oauth2.Token{
		AccessToken:  "opaque-access",
		RefreshToken: "refresh-1",
	})
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://localhost/api/user/prefs", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: stalledToken})

	sessionErrCh := make(chan error, 1)
	go func() {
		sessionErrCh <- rp.GetSession(req)
	}()

	select {
	case <-firstRefreshStarted:
	case sessionErr := <-sessionErrCh:
		t.Fatalf("GetSession returned before entering /refresh: %v", sessionErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for GetSession to reach /refresh")
	}

	// Start a concurrent SaveConnection whose 401 refresh contends on TokenStoreMut.
	otherToken := encodeTestToken(t, oauth2.Token{
		AccessToken:  "other-expired",
		RefreshToken: "refresh-other",
	})
	saveErrCh := make(chan error, 1)
	go func() {
		_, saveErr := rp.SaveConnection(&connections.ConnectionPayload{
			Name: "prom-conn",
			Kind: "prometheus",
		}, otherToken, true)
		saveErrCh <- saveErr
	}()

	// Cancelling the GetSession request context must cancel /refresh and release TokenStoreMut
	// so the second call succeeds without waiting for the stalled server.
	cancelReq()

	select {
	case sessionErr := <-sessionErrCh:
		if sessionErr == nil {
			t.Fatal("expected GetSession to fail after request cancellation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("GetSession did not abort after request context cancellation")
	}

	select {
	case saveErr := <-saveErrCh:
		if saveErr != nil {
			t.Fatalf("expected SaveConnection to succeed once TokenStoreMut was released, got: %v", saveErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SaveConnection remained parked on TokenStoreMut after GetSession request cancellation")
	}
}
