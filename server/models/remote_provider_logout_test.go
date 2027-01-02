package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/meshkit/logger"
)

func TestRemoteProviderLogout_InvalidURLReturnsError(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	rp := &RemoteProvider{
		RemoteProviderURL: "http://[::1]:namedport",
		Log:               log,
	}

	req := httptest.NewRequest(http.MethodPost, "/api/user/logout", nil)
	rec := httptest.NewRecorder()

	if err := rp.Logout(rec, req); err == nil {
		t.Fatal("expected error for malformed RemoteProviderURL, got nil")
	}
}

func TestRemoteProviderLogout_PropagatesRequestContext(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()

	rp := &RemoteProvider{
		RemoteProviderURL: srv.URL,
		SessionName:       "meshery-provider",
		Log:               log,
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/api/user/logout", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: "token", Value: "test-token"})
	req.AddCookie(&http.Cookie{Name: "session_cookie", Value: "test-session"})
	rec := httptest.NewRecorder()

	done := make(chan error, 1)
	go func() {
		done <- rp.Logout(rec, req)
	}()

	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("Logout returned before hitting test server: %v", err)
	}

	if err := <-done; err == nil {
		t.Fatal("expected error when request context is cancelled, got nil")
	}
}
