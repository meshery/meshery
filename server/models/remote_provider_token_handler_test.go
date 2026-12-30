package models

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	meshkitErrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
)

// Fake remote provider: /introspect answers introspectStatus, capabilities 200.
func newTokenHandlerTestServer(t *testing.T, introspectStatus int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/introspect", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(introspectStatus)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/capabilities") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newTokenHandlerProvider(t *testing.T, srv *httptest.Server) *RemoteProvider {
	t.Helper()
	setViperKeyForRemoteAuthTest(t, "BUILD", "vTest")
	provider := newTestRemoteProvider(t, srv.URL)
	provider.RefCookieName = "test_ref"
	provider.LoginCookieDuration = time.Hour
	provider.CookieDuration = 24 * time.Hour
	return provider
}

func newTokenHandlerRequest(query url.Values, stateCookie string) *http.Request {
	target := "/api/user/token"
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	ctx := context.WithValue(req.Context(), MesheryServerURL, "http://localhost:9081")
	ctx = context.WithValue(ctx, MesheryServerCallbackURL, "http://localhost:9081/api/user/token")
	req = req.WithContext(ctx)
	if stateCookie != "" {
		req.AddCookie(&http.Cookie{Name: LoginStateCookieName, Value: stateCookie})
	}
	return req
}

// waitForPostLoginAsync blocks until TokenHandler's fire-and-forget
// goroutines finish, so their viper/config reads cannot race test cleanup.
func waitForPostLoginAsync(t *testing.T, provider *RemoteProvider) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		provider.postLoginWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("post-login goroutines did not finish")
	}
}

func findResponseCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

// Rejection paths must write no Set-Cookie at all.
func assertRejected(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d", rec.Code, want)
	}
	if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("rejected callback set cookies: %v", got)
	}
}

func TestTokenHandler_RejectsMissingToken(t *testing.T) {
	provider := newTokenHandlerProvider(t, newTokenHandlerTestServer(t, http.StatusOK))
	rec := httptest.NewRecorder()
	provider.TokenHandler(rec, newTokenHandlerRequest(url.Values{"state": {"test-state"}}, "test-state"), false)
	assertRejected(t, rec, http.StatusBadRequest)
}

func TestTokenHandler_RejectsCallbackWithoutLoginState(t *testing.T) {
	provider := newTokenHandlerProvider(t, newTokenHandlerTestServer(t, http.StatusOK))
	rec := httptest.NewRecorder()
	provider.TokenHandler(rec, newTokenHandlerRequest(url.Values{"token": {"forged-token"}}, ""), false)
	assertRejected(t, rec, http.StatusForbidden)
}

func TestTokenHandler_RejectsMismatchedState(t *testing.T) {
	provider := newTokenHandlerProvider(t, newTokenHandlerTestServer(t, http.StatusOK))
	rec := httptest.NewRecorder()
	req := newTokenHandlerRequest(url.Values{"token": {"forged-token"}, "state": {"someone-elses-state"}}, "test-state")
	provider.TokenHandler(rec, req, false)
	assertRejected(t, rec, http.StatusForbidden)
}

func TestTokenHandler_RejectsInvalidToken(t *testing.T) {
	provider := newTokenHandlerProvider(t, newTokenHandlerTestServer(t, http.StatusUnauthorized))
	rec := httptest.NewRecorder()
	req := newTokenHandlerRequest(url.Values{"token": {"forged-token"}, "session_cookie": {"s"}, "state": {"test-state"}}, "test-state")
	provider.TokenHandler(rec, req, false)
	assertRejected(t, rec, http.StatusUnauthorized)
}

func TestTokenHandler_PostLoginHandlesInvalidMesheryServerURL(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		set   bool
	}{
		{name: "missing"},
		{name: "empty", value: "", set: true},
		{name: "wrong type", value: 42, set: true},
		{name: "invalid derived URL", value: "://", set: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var connectionPosts atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("/introspect", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			})
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/capabilities") {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"capabilities":[{"feature":"persist-connection","endpoint":"/api/integrations/connections"}]}`))
					return
				}
				if r.Method == http.MethodPost && r.URL.Path == "/api/integrations/connections" {
					connectionPosts.Add(1)
					w.WriteHeader(http.StatusNoContent)
					return
				}
				w.WriteHeader(http.StatusNotFound)
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			provider := newTokenHandlerProvider(t, srv)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/user/token?token=provider-token&state=test-state", nil)
			ctx := context.WithValue(req.Context(), MesheryServerCallbackURL, "http://localhost:9081/api/user/token")
			if tc.set {
				ctx = context.WithValue(ctx, MesheryServerURL, tc.value)
			}
			req = req.WithContext(ctx)
			req.AddCookie(&http.Cookie{Name: LoginStateCookieName, Value: "test-state"})

			provider.TokenHandler(rec, req, false)
			waitForPostLoginAsync(t, provider)

			if !provider.GetProviderProperties().Capabilities.IsSupported(PersistConnection) {
				t.Fatal("test provider did not load the PersistConnection capability")
			}
			if got := connectionPosts.Load(); got != 0 {
				t.Errorf("connection persistence requests = %d, want 0 for invalid Meshery server URL", got)
			}
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
				t.Fatalf("status/location = %d/%q, want 302 /", rec.Code, rec.Header().Get("Location"))
			}
			if findResponseCookie(rec, TokenCookieName) == nil {
				t.Error("valid callback did not set token cookie")
			}
			if ck := findResponseCookie(rec, LoginStateCookieName); ck == nil || ck.MaxAge != -1 {
				t.Errorf("login state cookie was not redeemed: %v", ck)
			}
		})
	}
}

func TestInitiateLogin_RejectsInvalidCallbackURL(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		set   bool
	}{
		{name: "missing"},
		{name: "empty", value: "", set: true},
		{name: "wrong type", value: 42, set: true},
		{name: "malformed", value: "http://[::1", set: true},
		{name: "relative path", value: "/callback", set: true},
		{name: "scheme-less host", value: "example.com:8080", set: true},
		{name: "missing host", value: "https:///callback", set: true},
		{name: "unsupported scheme", value: "ftp://example.com/callback", set: true},
		{name: "scheme without authority", value: "http:example.com/callback", set: true},
		{name: "empty hostname", value: "http://:8080/callback", set: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := newTestRemoteProvider(t, "http://localhost:9876")
			req := httptest.NewRequest(http.MethodGet, "http://localhost:9081/user/login", nil)
			if tc.set {
				req = req.WithContext(context.WithValue(req.Context(), MesheryServerCallbackURL, tc.value))
			}
			rec := httptest.NewRecorder()

			provider.InitiateLogin(rec, req, false)

			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
			}
			if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "application/json") {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
		})
	}
}

func TestTokenHandler_AcceptsValidCallback(t *testing.T) {
	provider := newTokenHandlerProvider(t, newTokenHandlerTestServer(t, http.StatusOK))
	rec := httptest.NewRecorder()
	req := newTokenHandlerRequest(url.Values{
		"token": {"provider-token"}, "session_cookie": {"provider-session"}, "state": {"test-state"},
	}, "test-state")
	provider.TokenHandler(rec, req, false)
	waitForPostLoginAsync(t, provider)

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("status/location = %d/%q, want 302 /", rec.Code, rec.Header().Get("Location"))
	}
	tokenCookie := findResponseCookie(rec, TokenCookieName)
	if tokenCookie == nil || tokenCookie.Value != "provider-token" {
		t.Fatalf("token cookie = %v, want provider-token", tokenCookie)
	}
	if !tokenCookie.HttpOnly || tokenCookie.SameSite != http.SameSiteLaxMode || tokenCookie.Secure {
		t.Errorf("token cookie attrs HttpOnly=%v SameSite=%v Secure=%v, want true/Lax/false",
			tokenCookie.HttpOnly, tokenCookie.SameSite, tokenCookie.Secure)
	}
	if ck := findResponseCookie(rec, ProviderSessionCookieName); ck == nil || ck.Value != "provider-session" {
		t.Errorf("session cookie = %v, want provider-session", ck)
	}
	if ck := findResponseCookie(rec, LoginStateCookieName); ck == nil || ck.MaxAge != -1 {
		t.Errorf("login state cookie was not redeemed: %v", ck)
	}
}

func TestTokenHandler_DownloadsPackageForGraphQLExtensionWithoutNavigator(t *testing.T) {
	setTestHome(t, t.TempDir())

	originalSkip := viper.Get(SKIP_DOWNLOAD_EXTENSIONS_ENV)
	t.Cleanup(func() {
		viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, originalSkip)
	})
	viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, false)

	var packageRequests atomic.Int64

	mux := http.NewServeMux()
	mux.HandleFunc("/introspect", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	var server *httptest.Server
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/capabilities"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"providerName":"graphql-only-test","packageVersion":"v1","packageUrl":"` + server.URL + `/package.tar.gz","extensions":{"graphql":[{"component":"query","path":"graphql/plugin.so","type":"backend"}]}}`))
		case r.URL.Path == "/package.tar.gz":
			packageRequests.Add(1)
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(makeProviderPackageArchive("graphql-only-package"))
		default:
			http.NotFound(w, r)
		}
	})

	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)

	provider := newTokenHandlerProvider(t, server)
	rec := httptest.NewRecorder()
	req := newTokenHandlerRequest(url.Values{
		"token":          {"provider-token"},
		"session_cookie": {"provider-session"},
		"state":          {"test-state"},
	}, "test-state")

	provider.TokenHandler(rec, req, false)
	waitForPostLoginAsync(t, provider)

	if rec.Code != http.StatusFound {
		t.Fatalf("callback status = %d, want %d", rec.Code, http.StatusFound)
	}

	if got := packageRequests.Load(); got != 1 {
		t.Fatalf("provider package download requests = %d, want 1 for GraphQL extension without Navigator", got)
	}
}

func TestTokenHandler_SetsSecureCookieOverTLS(t *testing.T) {
	provider := newTokenHandlerProvider(t, newTokenHandlerTestServer(t, http.StatusOK))
	rec := httptest.NewRecorder()
	req := newTokenHandlerRequest(url.Values{"token": {"provider-token"}, "state": {"test-state"}}, "test-state")
	req.Header.Set("X-Forwarded-Proto", "https, http") // TLS-terminating ingress chain
	provider.TokenHandler(rec, req, false)
	waitForPostLoginAsync(t, provider)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if ck := findResponseCookie(rec, TokenCookieName); ck == nil || !ck.Secure {
		t.Errorf("token cookie = %v, want Secure over TLS", ck)
	}
}

func TestTokenHandler_AcceptsCallbackWhenProviderDoesNotEchoState(t *testing.T) {
	// Provider strips callback query: state cookie alone must suffice.
	provider := newTokenHandlerProvider(t, newTokenHandlerTestServer(t, http.StatusOK))
	rec := httptest.NewRecorder()
	provider.TokenHandler(rec, newTokenHandlerRequest(url.Values{"token": {"provider-token"}}, "test-state"), false)
	waitForPostLoginAsync(t, provider)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if findResponseCookie(rec, TokenCookieName) == nil {
		t.Error("no token cookie set for valid callback without echoed state")
	}
}

func TestInitiateLogin_IssuesLoginState(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	provider.RefCookieName = "localhost:9876_ref"
	provider.LoginCookieDuration = time.Hour
	setViperKeyForRemoteAuthTest(t, "BUILD", "vTest")

	req := newRemoteLoginRequest(t, "http://localhost:9081/user/login")
	req.Header.Set("X-Forwarded-Proto", "HTTPS")
	rec := httptest.NewRecorder()
	provider.InitiateLogin(rec, req, false)

	resp := rec.Result()
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusFound)
	}
	stateCookie := findResponseCookie(rec, LoginStateCookieName)
	if stateCookie == nil || stateCookie.Value == "" {
		t.Fatal("InitiateLogin set no login state cookie")
	}
	if !stateCookie.HttpOnly || stateCookie.SameSite != http.SameSiteLaxMode || !stateCookie.Secure {
		t.Errorf("state cookie attrs HttpOnly=%v SameSite=%v Secure=%v, want true/Lax/true",
			stateCookie.HttpOnly, stateCookie.SameSite, stateCookie.Secure)
	}
	source, err := base64.RawURLEncoding.DecodeString(redirectQuery(t, resp.Header.Get("Location")).Get("source"))
	if err != nil {
		t.Fatalf("source is not base64: %v", err)
	}
	sourceURL, err := url.Parse(string(source))
	if err != nil {
		t.Fatalf("source is not a URL: %v", err)
	}
	if got := sourceURL.Query().Get(LoginStateQueryParam); got != stateCookie.Value {
		t.Errorf("source carries state %q, want cookie value %q", got, stateCookie.Value)
	}
}

func TestRequestIsTLS(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{"https", true}, {"HTTPS", true}, {"https, http", true},
		{" https ,http", true}, {"http, https", false}, {"http", false}, {"", false},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-Forwarded-Proto", tc.header)
		if got := RequestIsTLS(req); got != tc.want {
			t.Errorf("RequestIsTLS(X-Forwarded-Proto=%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
	if RequestIsTLS(nil) {
		t.Error("RequestIsTLS(nil) = true, want false")
	}
}

func TestVerifyToken_RejectsTokenWithoutKid(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"exp": 9999999999})
	signed, err := token.SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatalf("sign test token: %v", err)
	}
	if _, err := provider.VerifyToken(signed); err == nil {
		t.Error("VerifyToken accepted a token without a kid header")
	}
}

func TestVerifyToken_RejectsNonNumericExpiry(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"exp": "tomorrow"})
	token.Header["kid"] = "test-key"
	signed, err := token.SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatalf("sign test token: %v", err)
	}
	if _, err := provider.VerifyToken(signed); err == nil {
		t.Error("VerifyToken accepted a token with a non-numeric exp claim")
	}
}

func TestVerifyToken_Base64URLClaims(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}

	provider := newTestRemoteProvider(t, "http://localhost:9876")
	provider.Keys = []map[string]string{{
		"kid": "test-key",
		"n":   base64.RawURLEncoding.EncodeToString(priv.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(priv.E)).Bytes()),
	}}

	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"sub": "~~~???",
		"exp": float64(time.Now().Add(time.Hour).Unix()),
	})
	token.Header["kid"] = "test-key"
	signed, err := token.SignedString(priv)
	if err != nil {
		t.Fatalf("sign test token: %v", err)
	}

	parts := strings.Split(signed, ".")
	if len(parts) != 3 || !strings.Contains(parts[1], "-") || !strings.Contains(parts[1], "_") {
		t.Fatalf("expected base64url payload with '-' and '_', got %q", signed)
	}

	claims, err := provider.VerifyToken(signed)
	if err != nil {
		t.Fatalf("VerifyToken rejected valid base64url JWT: %v", err)
	}
	if got, _ := (*claims)["sub"].(string); got != "~~~???" {
		t.Fatalf("sub claim = %q, want %q", got, "~~~???")
	}
}

func TestVerifyToken_RejectsInvalidBase64URLClaims(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"test-key","typ":"JWT"}`))
	invalidToken := header + ".not+valid+base64url.sig"
	_, err := provider.VerifyToken(invalidToken)
	if err == nil {
		t.Fatal("VerifyToken accepted a token with invalid base64url claims")
	}
	if got := meshkitErrors.GetCode(err); got != ErrPraseUnverifiedCode {
		t.Fatalf("error code = %q, want %q (err: %v)", got, ErrPraseUnverifiedCode, err)
	}
	if !strings.Contains(err.Error(), "illegal base64 data") {
		t.Fatalf("error = %q, want cause containing %q", err.Error(), "illegal base64 data")
	}
}

// A stale HttpOnly login-state cookie from a cancelled regular login cannot
// be replaced by the anonymous Sign In link's document.cookie write, so the
// anonymous exit must clear it server-side.
func TestInitiateLogin_AnonymousExitClearsStaleLoginState(t *testing.T) {
	provider := newAnonymousSessionProvider(t)
	provider.RefCookieName = "test_ref"
	provider.LoginCookieDuration = time.Hour
	setViperKeyForRemoteAuthTest(t, "BUILD", "vTest")

	req := newRemoteLoginRequest(t, "http://localhost:9081/user/login")
	req = req.WithContext(context.WithValue(req.Context(), MesheryServerURL, "http://localhost:9081"))
	req.AddCookie(&http.Cookie{Name: LoginStateCookieName, Value: "stale-state"})
	rec := httptest.NewRecorder()
	provider.InitiateLogin(rec, req, false)

	ck := findResponseCookie(rec, LoginStateCookieName)
	if ck == nil || ck.MaxAge != -1 {
		t.Errorf("anonymous exit did not clear stale login state cookie: %v", ck)
	}
}

// A provider that accepts the introspection connection and never responds
// must not hang login-token validation: the call is bounded by the
// introspection timeout (and the caller's context).
func TestValidateLoginToken_IntrospectionTimeout(t *testing.T) {
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/introspect", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})

	provider := newTokenHandlerProvider(t, srv)
	provider.introspectTimeout = 100 * time.Millisecond

	// Opaque token: local JWT verification fails, so validation falls back
	// to introspection against the hanging provider.
	token := base64.RawStdEncoding.EncodeToString([]byte(`{"access_token":"opaque-token"}`))

	start := time.Now()
	err := provider.ValidateLoginToken(context.Background(), token)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("ValidateLoginToken succeeded against a hanging introspection endpoint")
	}
	if elapsed > 5*time.Second {
		t.Errorf("ValidateLoginToken took %v against a hanging provider, want it bounded by the introspection timeout", elapsed)
	}
}
