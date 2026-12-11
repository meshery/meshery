package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// newUnresponsiveProvider returns a RemoteProvider whose remote provider accepts a
// request and then never answers it, and swaps in a client with a short timeout so
// the test does not wait for the production value or mutate the shared client.
func newUnresponsiveProvider(t *testing.T) (*RemoteProvider, <-chan struct{}) {
	t.Helper()

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}))
	// Cleanups run last in, first out: free the blocked handler before Close waits for it.
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	previous := remoteAuthClient
	remoteAuthClient = &http.Client{
		Timeout:   200 * time.Millisecond,
		Transport: previous.Transport,
	}
	t.Cleanup(func() { remoteAuthClient = previous })

	return newTestRemoteProvider(t, srv.URL), started
}

// callWithin runs fn and fails the test if it has not returned within d.
func callWithin(t *testing.T, d time.Duration, what string, fn func() error) error {
	t.Helper()

	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		t.Fatalf("%s did not return within %s: the remote provider request has no timeout", what, d)
		return nil
	}
}

func assertTimesOut(t *testing.T, what string, fn func(*RemoteProvider) error) *RemoteProvider {
	t.Helper()

	provider, started := newUnresponsiveProvider(t)
	err := callWithin(t, 5*time.Second, what, func() error {
		return fn(provider)
	})
	select {
	case <-started:
	default:
		t.Fatalf("%s never reached the remote provider (err=%v)", what, err)
	}
	if err == nil {
		t.Fatalf("%s: expected an error from an unresponsive remote provider", what)
	}
	if !strings.Contains(err.Error(), "Timeout") && !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("%s: expected timeout error, got: %v", what, err)
	}
	return provider
}

// refreshToken holds TokenStoreMut while it calls the remote provider. Without a
// timeout, one unresponsive provider would hold the lock forever and block every
// other token refresh.
func TestRefreshToken_UnresponsiveProviderTimesOut(t *testing.T) {
	provider := assertTimesOut(t, "refreshToken", func(p *RemoteProvider) error {
		_, err := p.refreshToken(context.Background(), "old-token")
		return err
	})
	if !provider.TokenStoreMut.TryLock() {
		t.Fatal("TokenStoreMut is still held after refreshToken failed")
	}
	provider.TokenStoreMut.Unlock()
}

func TestUpdateJWKs_UnresponsiveProviderTimesOut(t *testing.T) {
	assertTimesOut(t, "UpdateJWKs", (*RemoteProvider).UpdateJWKs)
}

func TestRevokeToken_UnresponsiveProviderTimesOut(t *testing.T) {
	token := encodeTestToken(t, oauth2.Token{RefreshToken: "refresh-token"})
	assertTimesOut(t, "revokeToken", func(p *RemoteProvider) error {
		return p.revokeToken(context.Background(), token)
	})
}

func TestIntrospectToken_UnresponsiveProviderTimesOut(t *testing.T) {
	token := encodeTestToken(t, oauth2.Token{AccessToken: "access-token"})
	assertTimesOut(t, "introspectToken", func(p *RemoteProvider) error {
		return p.introspectToken(context.Background(), token)
	})
}
