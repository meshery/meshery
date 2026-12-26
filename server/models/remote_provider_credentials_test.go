package models

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type failingReadCloser struct {
	err error
}

func (f failingReadCloser) Read([]byte) (int, error) {
	return 0, f.err
}

func (f failingReadCloser) Close() error {
	return nil
}

type staticRoundTripper func(*http.Request) (*http.Response, error)

func (f staticRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newTestCredentialsProvider(t *testing.T, baseURL string, rt http.RoundTripper) *RemoteProvider {
	t.Helper()
	p := newTestRemoteProvider(t, baseURL)
	p.Capabilities = Capabilities{
		{Feature: PersistCredentials, Endpoint: "/api/integrations/credentials"},
	}
	if rt != nil {
		p.requestHTTPClient = &http.Client{Transport: rt}
	}
	return p
}

func TestGetUserCredentials_ErrorHandling(t *testing.T) {
	t.Run("invalid remote provider URL returns error instead of panicking", func(t *testing.T) {
		p := newTestCredentialsProvider(t, "http://[::1]:namedport", nil)
		req := httptest.NewRequest(http.MethodGet, "/api/integrations/credentials", nil)
		_, err := p.GetUserCredentials(req, "", 0, 10, "", "")
		require.Error(t, err)
	})

	t.Run("body read failure returns error", func(t *testing.T) {
		readErr := errors.New("boom read error")
		p := newTestCredentialsProvider(t, "http://example.invalid", staticRoundTripper(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       failingReadCloser{err: readErr},
				Header:     make(http.Header),
			}, nil
		}))
		req := httptest.NewRequest(http.MethodGet, "/api/integrations/credentials", nil)
		req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "tok"})
		_, err := p.GetUserCredentials(req, "", 0, 10, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), readErr.Error())
	})

	t.Run("non-200 error mentions credentials instead of test profiles", func(t *testing.T) {
		p := newTestCredentialsProvider(t, "http://example.invalid", staticRoundTripper(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       io.NopCloser(http.NoBody),
				Header:     make(http.Header),
			}, nil
		}))
		req := httptest.NewRequest(http.MethodGet, "/api/integrations/credentials", nil)
		req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "tok"})
		_, err := p.GetUserCredentials(req, "", 0, 10, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "credentials")
		assert.NotContains(t, err.Error(), "test profiles")
	})

	t.Run("non-200 with body read failure preserves status code", func(t *testing.T) {
		readErr := errors.New("boom read error")
		p := newTestCredentialsProvider(t, "http://example.invalid", staticRoundTripper(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       failingReadCloser{err: readErr},
				Header:     make(http.Header),
			}, nil
		}))
		req := httptest.NewRequest(http.MethodGet, "/api/integrations/credentials", nil)
		req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "tok"})
		_, err := p.GetUserCredentials(req, "", 0, 10, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "502")
		assert.Contains(t, err.Error(), readErr.Error())
	})
}

func TestGetCredentialByID_ErrorHandling(t *testing.T) {
	id := uuid.Must(uuid.NewV4())

	t.Run("invalid remote provider URL returns error instead of panicking", func(t *testing.T) {
		p := newTestCredentialsProvider(t, "http://[::1]:namedport", nil)
		_, status, err := p.GetCredentialByID("tok", id)
		require.Error(t, err)
		assert.Equal(t, http.StatusInternalServerError, status)
	})

	t.Run("body read failure returns error", func(t *testing.T) {
		readErr := errors.New("boom read error")
		p := newTestCredentialsProvider(t, "http://example.invalid", staticRoundTripper(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       failingReadCloser{err: readErr},
				Header:     make(http.Header),
			}, nil
		}))
		_, status, err := p.GetCredentialByID("tok", id)
		require.Error(t, err)
		assert.Equal(t, http.StatusInternalServerError, status)
		assert.Contains(t, err.Error(), readErr.Error())
	})

	t.Run("non-200 with body read failure preserves status code", func(t *testing.T) {
		readErr := errors.New("boom read error")
		p := newTestCredentialsProvider(t, "http://example.invalid", staticRoundTripper(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       failingReadCloser{err: readErr},
				Header:     make(http.Header),
			}, nil
		}))
		_, status, err := p.GetCredentialByID("tok", id)
		require.Error(t, err)
		assert.Equal(t, http.StatusBadGateway, status)
		assert.Contains(t, err.Error(), readErr.Error())
	})
}

// Connect and auto-registration read the linked credential while they hold the
// connection's machine, so a provider that never answers must not hold it.
func TestGetCredentialByIDTimesOutOnAStalledProvider(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	p := newTestCredentialsProvider(t, srv.URL, nil)
	p.saveConnectionTimeout = 50 * time.Millisecond

	done := make(chan error, 1)
	go func() {
		_, _, err := p.GetCredentialByID("tok", uuid.Must(uuid.NewV4()))
		done <- err
	}()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("GetCredentialByID did not give up on a provider that never answers")
	}
}
