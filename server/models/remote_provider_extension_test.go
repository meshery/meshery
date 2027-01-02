package models

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshkit/errors"
	"golang.org/x/oauth2"
)

// TestExtensionProxy_InvalidPaths verifies that malformed paths or SSRF authority injection
// attempts are rejected with ErrInvalidExtensionProxyPathCode without crashing the server.
func TestExtensionProxy_InvalidPaths(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://remote.example")

	invalidPaths := []struct {
		name string
		path string
	}{
		{
			name: "missing prefix entirely",
			path: "/invalid/path",
		},
		{
			name: "empty path",
			path: "",
		},
		{
			name: "partial prefix match without boundary",
			path: "/api/extensionsfoo",
		},
		{
			name: "ssrf attempt with at-sign host",
			path: "/api/extensions@evil.com",
		},
		{
			name: "ssrf attempt with at-sign path",
			path: "/api/extensions@evil.com/subpath",
		},
		{
			name: "prefix in middle of path",
			path: "/other/api/extensions/users",
		},
		{
			name: "prefix matches only after decoding",
			path: "/api/%65xtensions/users",
		},
	}

	for _, tc := range invalidPaths {
		t.Run(tc.name, func(t *testing.T) {
			target := tc.path
			if target == "" {
				target = "/"
			}
			req := httptest.NewRequest("GET", target, nil)
			if tc.path == "" {
				req.URL.Path = ""
			}

			resp, err := provider.ExtensionProxy(req)
			if resp != nil {
				t.Fatalf("expected nil response, got %+v", resp)
			}
			if err == nil {
				t.Fatalf("expected error for path %q, got nil", tc.path)
			}

			code := errors.GetCode(err)
			if code != ErrInvalidExtensionProxyPathCode {
				t.Fatalf("expected error code %q, got %q (err: %v)", ErrInvalidExtensionProxyPathCode, code, err)
			}
		})
	}
}

// TestExtensionProxy_ValidPathPreservation asserts that valid extension proxy paths are
// correctly forwarded to the remote provider without truncation or corruption.
func TestExtensionProxy_ValidPathPreservation(t *testing.T) {
	receivedPaths := make(chan string, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// RequestURI is the raw request target, so escaping and query are checked as sent.
		receivedPaths <- r.RequestURI
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer ts.Close()

	provider := newTestRemoteProvider(t, ts.URL)

	validPaths := []struct {
		name         string
		path         string
		expectedPath string
	}{
		{
			name:         "exact extensions root",
			path:         "/api/extensions",
			expectedPath: "/",
		},
		{
			name:         "extensions trailing slash",
			path:         "/api/extensions/",
			expectedPath: "/",
		},
		{
			name:         "valid subpath",
			path:         "/api/extensions/users",
			expectedPath: "/users",
		},
		{
			name:         "nested extensions substring",
			path:         "/api/extensions/deep/api/extensions/sub",
			expectedPath: "/deep/api/extensions/sub",
		},
		{
			name:         "encoded question mark stays in the path",
			path:         "/api/extensions/x/a%3Fb",
			expectedPath: "/x/a%3Fb",
		},
		{
			name:         "encoded hash stays in the path",
			path:         "/api/extensions/x/a%23b",
			expectedPath: "/x/a%23b",
		},
		{
			name:         "encoded slash stays in the segment",
			path:         "/api/extensions/x/a%2Fb",
			expectedPath: "/x/a%2Fb",
		},
		{
			name:         "encoded question mark with a real query",
			path:         "/api/extensions/x/a%3Fb?x=1",
			expectedPath: "/x/a%3Fb?x=1",
		},
		{
			name:         "encoded percent followed by non-hex",
			path:         "/api/extensions/x/50%25zz",
			expectedPath: "/x/50%25zz",
		},
		{
			name:         "trailing encoded percent",
			path:         "/api/extensions/x/100%25",
			expectedPath: "/x/100%25",
		},
		{
			name:         "query forwarded as sent",
			path:         "/api/extensions/x?b=2&a=1&a=0",
			expectedPath: "/x?b=2&a=1&a=0",
		},
	}

	for _, tc := range validPaths {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tc.path, nil)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

			resp, err := provider.ExtensionProxy(req)
			if err != nil {
				t.Fatalf("unexpected error for path %q: %v", tc.path, err)
			}
			if resp == nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("expected status 200 OK, got %+v", resp)
			}

			select {
			case receivedPath := <-receivedPaths:
				if receivedPath != tc.expectedPath {
					t.Fatalf("expected upstream forwarded path %q, got %q", tc.expectedPath, receivedPath)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("timed out waiting for upstream request for path %q", tc.path)
			}
		})
	}
}

// TestExtensionProxy_RetriesBodyAfterTokenRefresh asserts that a request with a body
// is replayed with the refreshed token after the remote provider answers 401, instead
// of failing because the body was already consumed.
func TestExtensionProxy_RetriesBodyAfterTokenRefresh(t *testing.T) {
	const payload = `{"name":"extension-config"}`

	type retried struct {
		body          string
		authorization string
	}
	var resourceCalls, refreshCalls int32
	retriedRequest := make(chan retried, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/refresh":
			atomic.AddInt32(&refreshCalls, 1)
			_, _ = w.Write([]byte(`{"token":"refreshed-token"}`))
		case "/resource":
			if atomic.AddInt32(&resourceCalls, 1) == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			body, _ := io.ReadAll(r.Body)
			retriedRequest <- retried{body: string(body), authorization: r.Header.Get("Authorization")}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	provider := newTestRemoteProvider(t, ts.URL)
	token := encodeTestToken(t, oauth2.Token{
		AccessToken:  "expired-access-token",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
	})

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			atomic.StoreInt32(&resourceCalls, 0)
			atomic.StoreInt32(&refreshCalls, 0)
			provider.TokenStore = make(map[string]string)

			req := httptest.NewRequest(method, "/api/extensions/resource", strings.NewReader(payload))
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: token})

			resp, err := provider.ExtensionProxy(req)
			if err != nil {
				t.Fatalf("expected the request to be retried after the token refresh, got error: %v", err)
			}
			if resp == nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("expected status 200 OK after the retry, got %+v", resp)
			}

			select {
			case got := <-retriedRequest:
				if got.body != payload {
					t.Fatalf("expected the retried request to carry %q, got %q", payload, got.body)
				}
				if got.authorization != "bearer refreshed-token" {
					t.Fatalf("expected the retried request to use the refreshed token, got Authorization %q", got.authorization)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for the retried request")
			}
			if got := atomic.LoadInt32(&refreshCalls); got != 1 {
				t.Fatalf("expected exactly one token refresh, got %d", got)
			}
		})
	}
}

// closeRecorder is an incoming request body that records whether it was closed.
type closeRecorder struct {
	io.Reader
	once   sync.Once
	closed chan struct{}
}

func (c *closeRecorder) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

// TestExtensionProxy_ClosesTheBodyAndSendsItsLength asserts, for a body below and above the
// replay limit, that the remote provider receives the whole body with its real length (not
// chunked, and not a stale Content-Length header copied from the incoming request) and that
// the incoming request body is closed.
func TestExtensionProxy_ClosesTheBodyAndSendsItsLength(t *testing.T) {
	type received struct {
		contentLength    int64
		transferEncoding []string
		bytes            int64
	}
	for _, tc := range []struct {
		name string
		size int
	}{
		{name: "buffered for a retry", size: 1 << 10},
		{name: "over the replay limit, streamed", size: maxReplayableExtensionBody + 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := make(chan received, 1)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n, _ := io.Copy(io.Discard, r.Body)
				got <- received{contentLength: r.ContentLength, transferEncoding: r.TransferEncoding, bytes: n}
				w.WriteHeader(http.StatusOK)
			}))
			defer ts.Close()

			provider := newTestRemoteProvider(t, ts.URL)
			body := &closeRecorder{Reader: strings.NewReader(strings.Repeat("a", tc.size)), closed: make(chan struct{})}
			req := httptest.NewRequest(http.MethodPost, "/api/extensions/upload", body)
			req.ContentLength = int64(tc.size)
			req.Header.Set("Content-Length", "1") // stale on purpose: it must not reach the provider
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

			resp, err := provider.ExtensionProxy(req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if resp == nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("expected status 200 OK, got %+v", resp)
			}

			select {
			case r := <-got:
				if r.bytes != int64(tc.size) {
					t.Fatalf("expected the remote provider to receive %d bytes, got %d", tc.size, r.bytes)
				}
				if r.contentLength != int64(tc.size) || len(r.transferEncoding) != 0 {
					t.Fatalf("expected Content-Length %d and no Transfer-Encoding, got %d and %v", tc.size, r.contentLength, r.transferEncoding)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for the upstream request")
			}

			select {
			case <-body.closed:
			case <-time.After(5 * time.Second):
				t.Fatal("the incoming request body was not closed")
			}
		})
	}
}

// TestExtensionProxy_RefusesRedirectFromHTTPSToHTTP asserts that a request with a replayable
// body does not follow a remote provider redirect from https to plain http, where net/http
// would send the body and the Authorization header again in clear text, and that a redirect
// that stays on https is still followed with the body.
func TestExtensionProxy_RefusesRedirectFromHTTPSToHTTP(t *testing.T) {
	const payload = `{"name":"extension-config"}`

	var plainCalls int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&plainCalls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer plain.Close()

	followedBody := make(chan string, 1)
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-plain":
			http.Redirect(w, r, plain.URL+"/resource", http.StatusTemporaryRedirect)
		case "/to-secure":
			http.Redirect(w, r, "/resource", http.StatusTemporaryRedirect)
		case "/resource":
			body, _ := io.ReadAll(r.Body)
			followedBody <- string(body)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer secure.Close()

	provider := newTestRemoteProvider(t, secure.URL)
	provider.requestHTTPClient = secure.Client()
	token := encodeTestToken(t, oauth2.Token{AccessToken: "access-token", TokenType: "Bearer"})

	newRequest := func(path string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/extensions"+path, strings.NewReader(payload))
		req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: token})
		return req
	}

	t.Run("https to http is refused", func(t *testing.T) {
		resp, err := provider.ExtensionProxy(newRequest("/to-plain"))
		if err == nil {
			t.Fatalf("expected the redirect to plain http to be refused, got %+v", resp)
		}
		if got := atomic.LoadInt32(&plainCalls); got != 0 {
			t.Fatalf("expected the plain http server not to be called, got %d calls", got)
		}
	})

	t.Run("https to https is followed", func(t *testing.T) {
		resp, err := provider.ExtensionProxy(newRequest("/to-secure"))
		if err != nil {
			t.Fatalf("expected the redirect within https to be followed, got error: %v", err)
		}
		if resp == nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("expected status 200 OK after the redirect, got %+v", resp)
		}
		select {
		case got := <-followedBody:
			if got != payload {
				t.Fatalf("expected the redirected request to carry %q, got %q", payload, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for the redirected request")
		}
	})
}
