package proxy_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/docker/meshery-extension/vm/proxy"
	"github.com/gorilla/websocket"
)

// GET /token must report only whether a token is stored, never the token.
func TestTokenEndpointNeverReturnsToken(t *testing.T) {
	const token = "sup3r-s3cret-token"
	p := newTestProxy()
	serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost/token/store?token="+token, nil))

	rec := serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost/token", nil))
	if strings.Contains(rec.Body.String(), token) {
		t.Fatalf("/token leaked the auth token: %q", rec.Body.String())
	}
	if !tokenState(t, rec) {
		t.Fatalf("expected stored=true, got %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("expected JSON content type, got %q", got)
	}

	rec = serveWithTimeout(t, p, withSecret(httptest.NewRequest(http.MethodDelete, "http://localhost/token", nil)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected status %d, got %d", http.StatusNoContent, rec.Code)
	}
	rec = serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost/token", nil))
	if tokenState(t, rec) {
		t.Fatalf("expected stored=false after logout, got %q", rec.Body.String())
	}
}

// A cross-origin fetch from another site and a programmatic POST are not the
// browser login navigation and must not be able to write the token.
func TestTokenStoreWithoutSecretRejected(t *testing.T) {
	p := newTestProxy()

	req := httptest.NewRequest(http.MethodGet, "http://localhost/token/store?token=evil", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	rec := serveWithTimeout(t, p, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin token write: expected status %d, got %d", http.StatusForbidden, rec.Code)
	}

	rec = serveWithTimeout(t, p, httptest.NewRequest(http.MethodPost, "http://localhost/token/store?token=evil", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("programmatic token write: expected status %d, got %d", http.StatusForbidden, rec.Code)
	}

	rec = serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost/token", nil))
	if tokenState(t, rec) {
		t.Fatalf("an unauthenticated caller overwrote the token: %q", rec.Body.String())
	}
}

// The provider redirect is a top-level navigation, so the browser flow must
// still work without a header, and its page must not show the token.
func TestTokenStoreBrowserNavigationAllowed(t *testing.T) {
	const token = "browser-flow-token"
	p := newTestProxy()
	req := httptest.NewRequest(http.MethodGet, "http://localhost/token/store?token="+token, nil)
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Site", "cross-site")

	rec := serveWithTimeout(t, p, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
	if strings.Contains(rec.Body.String(), token) {
		t.Fatalf("the success page leaked the auth token: %q", rec.Body.String())
	}
}

func TestTokenDeleteWithoutSecretRejected(t *testing.T) {
	p := newTestProxy()
	serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost/token/store?token=abc", nil))

	rec := serveWithTimeout(t, p, httptest.NewRequest(http.MethodDelete, "http://localhost/token", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, rec.Code)
	}

	rec = serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost/token", nil))
	if !tokenState(t, rec) {
		t.Fatalf("an unauthenticated caller logged the user out: %q", rec.Body.String())
	}
}

// The proxy itself is an authenticated API surface and must refuse callers
// that do not carry the secret, without contacting the backend at all.
func TestProxyWithoutSecretRejected(t *testing.T) {
	called := false
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
	}))
	defer backend.Close()
	old := proxy.MesheryServerHost
	proxy.MesheryServerHost = strings.TrimPrefix(backend.URL, "http://")
	t.Cleanup(func() { proxy.MesheryServerHost = old })

	rec := serveWithTimeout(t, newTestProxy(), httptest.NewRequest(http.MethodGet, "http://localhost/api/system/version", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, rec.Code)
	}
	if called {
		t.Fatal("the backend was reached without the extension secret")
	}
}

// The correct secret unlocks the proxy, which still injects the auth token
// cookie for the Meshery server.
func TestProxyWithSecretForwarded(t *testing.T) {
	const token = "proxy-token"
	var gotCookie string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if c, err := req.Cookie("token"); err == nil {
			gotCookie = c.Value
		}
		io.WriteString(w, "backend-ok")
	}))
	defer backend.Close()
	old := proxy.MesheryServerHost
	proxy.MesheryServerHost = strings.TrimPrefix(backend.URL, "http://")
	t.Cleanup(func() { proxy.MesheryServerHost = old })

	p := newTestProxy()
	serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost/token/store?token="+token, nil))

	rec := serveWithTimeout(t, p, withSecret(httptest.NewRequest(http.MethodGet, "http://localhost/api/system/version", nil)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
	if got := rec.Body.String(); got != "backend-ok" {
		t.Fatalf("expected the backend response, got %q", got)
	}
	if gotCookie != token {
		t.Fatalf("expected the token cookie %q to be injected, got %q", token, gotCookie)
	}
}

// CORS must be an explicit allowlist, never "*", and preflights must be
// answered locally.
func TestCORSNotWildcard(t *testing.T) {
	p := newTestProxy()

	req := httptest.NewRequest(http.MethodGet, "http://localhost/token", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("a foreign origin was granted CORS: %q", got)
	}

	req = httptest.NewRequest(http.MethodGet, "http://localhost/token", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3000" {
		t.Fatalf("expected the extension origin to be echoed, got %q", got)
	}

	req = httptest.NewRequest(http.MethodOptions, "http://localhost/token", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	req.Header.Set("Access-Control-Request-Method", "DELETE")
	req.Header.Set("Access-Control-Request-Headers", proxy.SecretHeader)
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected preflight status %d, got %d", http.StatusNoContent, rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(got, proxy.SecretHeader) {
		t.Fatalf("expected %q in the allowed headers, got %q", proxy.SecretHeader, got)
	}

	req = httptest.NewRequest(http.MethodOptions, "http://localhost/token", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected a foreign preflight to be refused, got %d", rec.Code)
	}
}

// The UI obtains the secret from a loopback-only route.
func TestSecretRoute(t *testing.T) {
	p := newTestProxy()
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost/secret", nil))
	if got := rec.Body.String(); got != testSecret {
		t.Fatalf("expected the secret, got %q", got)
	}

	req := httptest.NewRequest(http.MethodGet, "http://localhost/secret", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected a foreign origin to be refused, got %d", rec.Code)
	}
}

// A Host that is not loopback means the request came through a rebound DNS
// name, even though the listener itself is loopback-only.
func TestRejectsNonLoopbackHost(t *testing.T) {
	p := newTestProxy()
	req := httptest.NewRequest(http.MethodGet, "http://localhost/token", nil)
	req.Host = "attacker.example:7877"
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, rec.Code)
	}
}

// /ws only tells the UI about auth changes, but it must still require the
// secret.
func TestWSWithoutSecretRejected(t *testing.T) {
	srv := httptest.NewServer(newTestProxy())
	defer srv.Close()

	_, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err == nil {
		t.Fatal("expected the handshake to fail without the secret")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected a %d handshake response, got %+v", http.StatusForbidden, resp)
	}
}

// The launch flow hands the UI a single-use ticket instead of the token.
func TestLaunchTicket(t *testing.T) {
	const token = "launch-token"
	p := newTestProxy()

	rec := serveWithTimeout(t, p, withSecret(httptest.NewRequest(http.MethodGet, "http://localhost/token/launch", nil)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d without a stored token, got %d", http.StatusUnauthorized, rec.Code)
	}

	serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost/token/store?token="+token, nil))

	rec = serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost/token/launch", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d without the secret, got %d", http.StatusForbidden, rec.Code)
	}

	rec = serveWithTimeout(t, p, withSecret(httptest.NewRequest(http.MethodGet, "http://localhost/token/launch?provider=Meshery", nil)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
	var ticket struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ticket); err != nil {
		t.Fatalf("decode ticket: %v", err)
	}
	if !strings.HasPrefix(ticket.URL, "/token/launch/") {
		t.Fatalf("expected a launch ticket URL, got %q", ticket.URL)
	}
	if strings.Contains(ticket.URL, token) {
		t.Fatalf("the launch ticket leaked the auth token: %q", ticket.URL)
	}

	rec = serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost"+ticket.URL, nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("expected status %d, got %d", http.StatusFound, rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if got := loc.Query().Get("token"); got != token {
		t.Fatalf("expected the redirect to carry the token, got %q", got)
	}
	if got := loc.Query().Get("provider"); got != "Meshery" {
		t.Fatalf("expected the redirect to carry the provider, got %q", got)
	}

	// A ticket is single-use.
	rec = serveWithTimeout(t, p, httptest.NewRequest(http.MethodGet, "http://localhost"+ticket.URL, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected a reused ticket to be refused, got %d", rec.Code)
	}
}

// An empty secret must never match an empty header.
func TestEmptySecretNeverAccepted(t *testing.T) {
	p := proxy.New("")
	req := httptest.NewRequest(http.MethodGet, "http://localhost/token/launch", nil)
	req.Header.Set(proxy.SecretHeader, "")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, rec.Code)
	}
}
