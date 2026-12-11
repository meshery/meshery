package models

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/logger"
	"github.com/spf13/viper"
	"golang.org/x/oauth2"
)

func newTestRemoteProvider(t *testing.T, remoteProviderURL string) *RemoteProvider {
	t.Helper()

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	return &RemoteProvider{
		RemoteProviderURL: remoteProviderURL,
		TokenStore:        make(map[string]string),
		Log:               log,
	}
}

func encodeTestToken(t *testing.T, token oauth2.Token) string {
	t.Helper()

	data, err := json.Marshal(token)
	if err != nil {
		t.Fatalf("failed to marshal test token: %v", err)
	}

	return base64.RawStdEncoding.EncodeToString(data)
}

func setViperKeyForRemoteAuthTest(t *testing.T, key string, value any) {
	t.Helper()

	hadPrevious := viper.IsSet(key)
	previous := viper.Get(key)
	viper.Set(key, value)

	t.Cleanup(func() {
		if hadPrevious {
			viper.Set(key, previous)
			return
		}
		viper.Set(key, nil)
	})
}

func newRemoteLoginRequest(t *testing.T, rawURL string) *http.Request {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, rawURL, nil)
	ctx := context.WithValue(req.Context(), MesheryServerCallbackURL, "http://localhost:9081/api/user/token")
	return req.WithContext(ctx)
}

func redirectQuery(t *testing.T, location string) url.Values {
	t.Helper()

	redirectURL, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parse redirect location %q: %v", location, err)
	}

	return redirectURL.Query()
}

func TestRemoteProviderInitiateLogin_OmitsPlaceholderVersions(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	provider.RefCookieName = "localhost:9876_ref"
	provider.LoginCookieDuration = time.Hour
	provider.ProviderVersion = "Not Set"

	setViperKeyForRemoteAuthTest(t, "BUILD", "Not Set")

	req := newRemoteLoginRequest(t, "http://localhost:9081/user/login")
	rec := httptest.NewRecorder()

	provider.InitiateLogin(rec, req, false)

	resp := rec.Result()
	t.Cleanup(func() {
		_ = resp.Body.Close()
	})

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected %d, got %d", http.StatusFound, resp.StatusCode)
	}

	query := redirectQuery(t, resp.Header.Get("Location"))
	if got := query.Get("meshery_version"); got != "" {
		t.Fatalf("expected meshery_version to be omitted, got %q", got)
	}
	if got := query.Get("provider_version"); got != "" {
		t.Fatalf("expected provider_version to be omitted, got %q", got)
	}
	if got := query.Get("source"); got == "" {
		t.Fatal("expected source to be present")
	}
}

func TestRemoteProviderInitiateLogin_PropagatesKnownVersions(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	provider.RefCookieName = "localhost:9876_ref"
	provider.LoginCookieDuration = time.Hour
	provider.ProviderVersion = "v0.8.0"

	setViperKeyForRemoteAuthTest(t, "BUILD", "v0.8.0")

	req := newRemoteLoginRequest(t, "http://localhost:9081/user/login")
	rec := httptest.NewRecorder()

	provider.InitiateLogin(rec, req, false)

	resp := rec.Result()
	t.Cleanup(func() {
		_ = resp.Body.Close()
	})

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected %d, got %d", http.StatusFound, resp.StatusCode)
	}

	query := redirectQuery(t, resp.Header.Get("Location"))
	if got := query.Get("meshery_version"); got != "v0.8.0" {
		t.Fatalf("expected meshery_version %q, got %q", "v0.8.0", got)
	}
	if got := query.Get("provider_version"); got != "v0.8.0" {
		t.Fatalf("expected provider_version %q, got %q", "v0.8.0", got)
	}
}

func TestRemoteProviderDoRequest_DoesNotRefreshAnonymousToken(t *testing.T) {
	var resourceCalls int32
	var refreshCalls int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/resource":
			atomic.AddInt32(&resourceCalls, 1)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("unauthorized"))
		case "/refresh":
			atomic.AddInt32(&refreshCalls, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"token":"should-not-be-used"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)

	req, err := http.NewRequest(http.MethodPost, server.URL+"/resource", bytes.NewBufferString(`{}`))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	resp, err := provider.DoRequest(req, GlobalTokenForAnonymousResults)
	if err != nil {
		t.Fatalf("expected anonymous token request to return original 401 response, got error: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, resp.StatusCode)
	}

	if got := atomic.LoadInt32(&resourceCalls); got != 1 {
		t.Fatalf("expected one request attempt, got %d", got)
	}

	if got := atomic.LoadInt32(&refreshCalls); got != 0 {
		t.Fatalf("expected anonymous token request not to hit /refresh, got %d calls", got)
	}
}

func TestRemoteProviderDoRequest_RejectsNonOKRefreshResponses(t *testing.T) {
	var resourceCalls int32
	var refreshCalls int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/resource":
			atomic.AddInt32(&resourceCalls, 1)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("unauthorized"))
		case "/refresh":
			atomic.AddInt32(&refreshCalls, 1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"bad refresh"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	token := encodeTestToken(t, oauth2.Token{
		AccessToken:  "expired-access-token",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
	})

	req, err := http.NewRequest(http.MethodPost, server.URL+"/resource", bytes.NewBufferString(`{}`))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	resp, err := provider.DoRequest(req, token)
	if resp != nil {
		t.Fatal("expected DoRequest to fail before retrying the protected request")
	}
	if err == nil {
		t.Fatal("expected refresh failure to return an error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "status code 400") {
		t.Fatalf("expected error to mention refresh status code, got: %v", err)
	}

	if got := atomic.LoadInt32(&resourceCalls); got != 1 {
		t.Fatalf("expected one protected request before refresh failure, got %d", got)
	}

	if got := atomic.LoadInt32(&refreshCalls); got != 1 {
		t.Fatalf("expected exactly one refresh attempt, got %d", got)
	}
}

func TestRemoteProviderDoRequest_RejectsRefreshResponsesWithoutToken(t *testing.T) {
	var resourceCalls int32
	var refreshCalls int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/resource":
			atomic.AddInt32(&resourceCalls, 1)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("unauthorized"))
		case "/refresh":
			atomic.AddInt32(&refreshCalls, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"error":"missing token field"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	token := encodeTestToken(t, oauth2.Token{
		AccessToken:  "expired-access-token",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
	})

	req, err := http.NewRequest(http.MethodPost, server.URL+"/resource", bytes.NewBufferString(`{}`))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	resp, err := provider.DoRequest(req, token)
	if resp != nil {
		t.Fatal("expected DoRequest to stop when refresh response omits token")
	}
	if err == nil {
		t.Fatal("expected missing token in refresh response to return an error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "missing \"token\"") {
		t.Fatalf("expected error to mention missing token field, got: %v", err)
	}

	if got := atomic.LoadInt32(&resourceCalls); got != 1 {
		t.Fatalf("expected one protected request before refresh validation failed, got %d", got)
	}

	if got := atomic.LoadInt32(&refreshCalls); got != 1 {
		t.Fatalf("expected exactly one refresh attempt, got %d", got)
	}
}

func TestRemoteProviderDoRequest_RetriesWithFreshBodyAfterRefresh(t *testing.T) {
	var resourceCalls int32
	var refreshCalls int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/resource":
			call := atomic.AddInt32(&resourceCalls, 1)
			if call == 1 {
				// Simulate auth middleware rejecting the request before the body is read.
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte("unauthorized"))
				return
			}

			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("failed to read retried request body: %v", err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if string(body) != `{"kind":"event"}` {
				t.Errorf("expected retried request body to be preserved, got %q", string(body))
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		case "/refresh":
			atomic.AddInt32(&refreshCalls, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"token":"refreshed-token"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	token := encodeTestToken(t, oauth2.Token{
		AccessToken:  "expired-access-token",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
	})

	req, err := http.NewRequest(http.MethodPost, server.URL+"/resource", bytes.NewBufferString(`{"kind":"event"}`))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	resp, err := provider.DoRequest(req, token)
	if err != nil {
		t.Fatalf("expected retried request to succeed after refresh, got error: %v", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status %d after retry, got %d", http.StatusOK, resp.StatusCode)
	}

	if got := atomic.LoadInt32(&resourceCalls); got != 2 {
		t.Fatalf("expected the protected endpoint to be called twice, got %d", got)
	}

	if got := atomic.LoadInt32(&refreshCalls); got != 1 {
		t.Fatalf("expected exactly one refresh request, got %d", got)
	}
}

// TestRemoteProviderDoRequest_XAPIKeyAnonymousOnly guards the anonymous
// passphrase contract: X-API-Key MUST only be set when the outbound request
// is being made with the global anonymous token, never with a real user JWT.
// Setting X-API-Key with a user JWT pollutes the cloud's static-token
// fallback path and broke anonymous flows. The test also
// covers the defensive Del path: a caller-supplied X-API-Key on a
// non-anonymous outbound request must be stripped before reaching cloud.
func TestRemoteProviderDoRequest_XAPIKeyAnonymousOnly(t *testing.T) {
	var (
		mu      sync.Mutex
		headers = map[string]string{}
	)
	record := func(label, value string) {
		mu.Lock()
		defer mu.Unlock()
		headers[label] = value
	}
	read := func(label string) string {
		mu.Lock()
		defer mu.Unlock()
		return headers[label]
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/anon":
			record("anon", r.Header.Get("X-API-Key"))
			w.WriteHeader(http.StatusOK)
		case "/user":
			record("user", r.Header.Get("X-API-Key"))
			w.WriteHeader(http.StatusOK)
		case "/user-with-stale-api-key":
			record("stale", r.Header.Get("X-API-Key"))
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)

	assertOK := func(resp *http.Response, label string) {
		t.Helper()
		defer func() {
			if cerr := resp.Body.Close(); cerr != nil {
				t.Logf("%s: error closing response body: %v", label, cerr)
			}
		}()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("%s: status %d, body: %s", label, resp.StatusCode, strings.TrimSpace(string(body)))
		}
	}

	anonReq, err := http.NewRequest(http.MethodGet, server.URL+"/anon", nil)
	if err != nil {
		t.Fatalf("failed to build anonymous request: %v", err)
	}
	resp, err := provider.DoRequest(anonReq, GlobalTokenForAnonymousResults)
	if err != nil {
		t.Fatalf("anon request failed: %v", err)
	}
	assertOK(resp, "anon request")

	userToken := encodeTestToken(t, oauth2.Token{AccessToken: "real-user-jwt", TokenType: "Bearer"})
	userReq, err := http.NewRequest(http.MethodGet, server.URL+"/user", nil)
	if err != nil {
		t.Fatalf("failed to build user request: %v", err)
	}
	resp, err = provider.DoRequest(userReq, userToken)
	if err != nil {
		t.Fatalf("user request failed: %v", err)
	}
	assertOK(resp, "user request")

	// Inbound proxy header that should be stripped, not forwarded.
	staleReq, err := http.NewRequest(http.MethodGet, server.URL+"/user-with-stale-api-key", nil)
	if err != nil {
		t.Fatalf("failed to build stale request: %v", err)
	}
	staleReq.Header.Set("X-API-Key", "leaked-from-inbound-request")
	resp, err = provider.DoRequest(staleReq, userToken)
	if err != nil {
		t.Fatalf("stale request failed: %v", err)
	}
	assertOK(resp, "stale request")

	if got := read("anon"); got != GlobalTokenForAnonymousResults {
		t.Fatalf("anonymous request must carry X-API-Key=%q, got %q", GlobalTokenForAnonymousResults, got)
	}
	if got := read("user"); got != "" {
		t.Fatalf("authenticated request must NOT set X-API-Key, got %q", got)
	}
	if got := read("stale"); got != "" {
		t.Fatalf("authenticated request with inbound X-API-Key must strip it, got %q", got)
	}
}

func refCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// The ref cookie is the post-login destination Meshery owns on its own domain,
// and TokenHandler prefers it over the ?ref= a provider sends back. Only the
// Cloud-bound exit returns through TokenHandler to redeem and clear it, so only
// that exit writes one - carrying this attempt's ref, or deleted when there is
// none. The anonymous exit resolves its destination from the request itself and
// leaves nothing behind. A cookie that outlives its attempt shadows the ?ref= a
// later Sign In carries for the whole LoginCookieDuration, whether it was
// written empty or written with an abandoned attempt's destination, and that is
// how mode=design was dropped from the return address.
func TestRemoteProviderInitiateLogin_RefCookieCarriesOnlyThisAttemptsDestination(t *testing.T) {
	const refCookieName = "cloud.layer5.io_ref"
	refValue := base64.RawURLEncoding.EncodeToString([]byte("/extension/meshmap?mode=design"))
	staleValue := base64.RawURLEncoding.EncodeToString([]byte("/extension/meshmap?mode=abandoned"))

	// l.ProviderProperties is replaced at runtime by TokenHandler, so one
	// deployment does cross between these two shapes from one login to the next
	// - which is why the anonymous exit has to delete a cookie it never writes.
	shapes := []struct {
		name        string
		newProvider func(*testing.T) *RemoteProvider
		keepsRef    bool
	}{
		{
			name: "cloud-bound login",
			newProvider: func(t *testing.T) *RemoteProvider {
				return newTestRemoteProvider(t, "http://localhost:9876")
			},
			keepsRef: true,
		},
		{
			name:        "anonymous session",
			newProvider: newAnonymousSessionProvider,
		},
	}

	tests := []struct {
		name        string
		requestURL  string
		staleCookie string
		expected    string
	}{
		{
			name:       "no ref query deletes the ref cookie",
			requestURL: "http://localhost:9081/user/login",
		},
		{
			name:       "empty ref query deletes the ref cookie",
			requestURL: "http://localhost:9081/user/login?ref=",
		},
		{
			name:        "a login with no ref deletes a stale ref cookie",
			requestURL:  "http://localhost:9081/user/login",
			staleCookie: staleValue,
		},
		{
			name:       "ref query is captured in the cookie",
			requestURL: "http://localhost:9081/user/login?ref=" + refValue,
			expected:   refValue,
		},
		{
			name:        "ref query overwrites a stale ref cookie",
			requestURL:  "http://localhost:9081/user/login?ref=" + refValue,
			staleCookie: staleValue,
			expected:    refValue,
		},
	}

	for _, shape := range shapes {
		shape := shape
		t.Run(shape.name, func(t *testing.T) {
			for _, tc := range tests {
				tc := tc
				t.Run(tc.name, func(t *testing.T) {
					provider := shape.newProvider(t)
					provider.RefCookieName = refCookieName
					provider.LoginCookieDuration = time.Hour

					req := newRemoteLoginRequest(t, tc.requestURL)
					req = req.WithContext(context.WithValue(req.Context(), MesheryServerURL, "http://localhost:9081"))
					if tc.staleCookie != "" {
						req.AddCookie(&http.Cookie{Name: refCookieName, Value: tc.staleCookie})
					}

					rec := httptest.NewRecorder()
					provider.InitiateLogin(rec, req, false)

					if rec.Code != http.StatusFound {
						t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
					}

					want := tc.expected
					if !shape.keepsRef {
						want = ""
					}

					ck := refCookie(rec, refCookieName)
					if ck == nil {
						t.Fatal("expected a ref cookie header, got none")
					}
					if want == "" {
						if ck.Value != "" || ck.MaxAge >= 0 {
							t.Fatalf("expected the ref cookie to be deleted, got value %q with MaxAge %d", ck.Value, ck.MaxAge)
						}
						return
					}
					if ck.Value != want {
						t.Fatalf("ref cookie = %q, want %q", ck.Value, want)
					}
					if ck.MaxAge < 0 {
						t.Fatalf("ref cookie carrying %q was emitted as a deletion", ck.Value)
					}
				})
			}
		})
	}
}

// Tests for RemoteProvider.VerifyToken input validation: it runs before
// authentication, so every field read from the unverified JWT must be
// checked, and a malformed token must yield an error, never a panic.

func buildUnsignedTestJWT(t *testing.T, header, claims map[string]interface{}) string {
	t.Helper()

	h, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("failed to marshal test JWT header: %v", err)
	}
	c, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("failed to marshal test JWT claims: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c) + ".c2ln"
}

func TestVerifyToken_RejectsTokenWithoutKid(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	tok := buildUnsignedTestJWT(t,
		map[string]interface{}{"alg": "RS256", "typ": "JWT"},
		map[string]interface{}{"sub": "x"},
	)
	_, err := provider.VerifyToken(tok)
	if err == nil {
		t.Fatal("expected an error for a token without a kid header, got nil")
	}
	if !strings.Contains(err.Error(), "kid") {
		t.Fatalf("expected error to mention the missing kid, got: %v", err)
	}
}

func TestVerifyToken_RejectsNonStringKid(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	tok := buildUnsignedTestJWT(t,
		map[string]interface{}{"alg": "RS256", "typ": "JWT", "kid": 123},
		map[string]interface{}{"sub": "x"},
	)
	if _, err := provider.VerifyToken(tok); err == nil {
		t.Fatal("expected an error for a token with a non-string kid header, got nil")
	}
}

func TestVerifyToken_RejectsNonNumericExp(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	tok := buildUnsignedTestJWT(t,
		map[string]interface{}{"alg": "RS256", "typ": "JWT", "kid": "k1"},
		map[string]interface{}{"sub": "x", "exp": "tomorrow"},
	)
	if _, err := provider.VerifyToken(tok); err == nil {
		t.Fatal("expected an error for a token with a non-numeric exp claim, got nil")
	}
}

func TestVerifyToken_RejectsExpiredToken(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	tok := buildUnsignedTestJWT(t,
		map[string]interface{}{"alg": "RS256", "typ": "JWT", "kid": "k1"},
		map[string]interface{}{"sub": "x", "exp": time.Now().Add(-time.Hour).Unix()},
	)
	_, err := provider.VerifyToken(tok)
	if !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("expected ErrTokenExpired, got: %v", err)
	}
}

func TestVerifyToken_RejectsExpiredTokenWithBase64URLPayload(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://localhost:9876")
	// Find an expired token whose base64url payload segment contains '-'
	// or '_': JWTs use base64url, so decoding the payload with
	// base64.RawStdEncoding silently failed and the expiry was missed.
	var tok string
	found := false
	for i := 0; i < 100; i++ {
		claims := map[string]interface{}{"sub": strings.Repeat("~", i+1) + "?>", "exp": time.Now().Add(-time.Hour).Unix()}
		tok = buildUnsignedTestJWT(t,
			map[string]interface{}{"alg": "RS256", "kid": "k1"},
			claims,
		)
		if strings.ContainsAny(strings.Split(tok, ".")[1], "-_") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("could not build an expired token whose base64url payload contains '-' or '_'")
	}
	_, err := provider.VerifyToken(tok)
	if !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("expected ErrTokenExpired for expired token with base64url payload, got: %v", err)
	}
}

func TestVerifyToken_RejectsZeroExp(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("failed to generate test RSA key: %v", err)
	}
	jwk := map[string]string{
		"kid": "test-key",
		"kty": "RSA",
		"n":   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e":   "AQAB",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/keys" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"keys": []map[string]string{jwk}})
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	// exp 0 means expired at the epoch, but jwt's GetExpirationTime
	// reports it as absent and the validator treats zero the same way,
	// so without an explicit check this signed token would verify.
	claims := jwt.MapClaims{"sub": "user-1", "exp": 0}
	signedToken := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	signedToken.Header["kid"] = "test-key"
	signed, err := signedToken.SignedString(key)
	if err != nil {
		t.Fatalf("failed to sign test token: %v", err)
	}

	_, err = provider.VerifyToken(signed)
	if !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("expected ErrTokenExpired for token with exp 0, got: %v", err)
	}
}

func TestVerifyToken_AcceptsValidToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("failed to generate test RSA key: %v", err)
	}
	jwk := map[string]string{
		"kid": "test-key",
		"kty": "RSA",
		"n":   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e":   "AQAB",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/keys" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"keys": []map[string]string{jwk}})
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	claims := jwt.MapClaims{"sub": "user-1", "exp": time.Now().Add(time.Hour).Unix()}
	signedToken := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	signedToken.Header["kid"] = "test-key"
	signed, err := signedToken.SignedString(key)
	if err != nil {
		t.Fatalf("failed to sign test token: %v", err)
	}

	got, err := provider.VerifyToken(signed)
	if err != nil {
		t.Fatalf("expected valid token to verify, got error: %v", err)
	}
	if (*got)["sub"] != "user-1" {
		t.Fatalf("expected sub %q, got %q", "user-1", (*got)["sub"])
	}
}

// initialErrObservedContext signals when the refresh caller performs its
// initial cancellation check, before it attempts to acquire TokenStoreMut.
type initialErrObservedContext struct {
	context.Context
	checked chan struct{}
	once    sync.Once
}

func (c *initialErrObservedContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.checked) })
	return err
}

// doneObservedContext signals when the caller begins waiting on an existing
// refresh operation. It makes waiter-cancellation tests deterministic.
type doneObservedContext struct {
	context.Context
	observed chan struct{}
	once     sync.Once
}

func (c *doneObservedContext) Done() <-chan struct{} {
	c.once.Do(func() {
		close(c.observed)
	})
	return c.Context.Done()
}

// controlledDeadlineContext lets the test trigger a deadline only after the
// refresh owner and a second waiter are both known to be waiting.
type controlledDeadlineContext struct {
	context.Context
	done chan struct{}
	mu   sync.Mutex
	err  error
	once sync.Once
}

func newControlledDeadlineContext() *controlledDeadlineContext {
	return &controlledDeadlineContext{
		Context: context.Background(),
		done:    make(chan struct{}),
	}
}

func (c *controlledDeadlineContext) Done() <-chan struct{} { return c.done }

func (c *controlledDeadlineContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *controlledDeadlineContext) expire() {
	c.once.Do(func() {
		c.mu.Lock()
		c.err = context.DeadlineExceeded
		c.mu.Unlock()
		close(c.done)
	})
}

func TestRemoteProviderRefreshTokenCoalescesConcurrentCalls(t *testing.T) {
	var (
		refreshCalls int32
		release      = make(chan struct{})
		requestStart = make(chan struct{})
		releaseOnce  sync.Once
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCalls, 1)
		close(requestStart)
		<-release

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"refreshed-token"}`)
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)

	type result struct {
		token string
		err   error
	}

	ownerResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(context.Background(), "original-token")
		ownerResult <- result{token: token, err: err}
	}()

	select {
	case <-requestStart:
	case <-time.After(3 * time.Second):
		t.Fatal("owner refresh request did not start")
	}

	waiterCtx := &doneObservedContext{
		Context:  context.Background(),
		observed: make(chan struct{}),
	}
	waiterResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(waiterCtx, "original-token")
		waiterResult <- result{token: token, err: err}
	}()

	select {
	case <-waiterCtx.observed:
	case <-time.After(3 * time.Second):
		t.Fatal("second caller did not join the in-flight refresh")
	}

	releaseOnce.Do(func() { close(release) })

	for name, resultCh := range map[string]<-chan result{
		"owner":  ownerResult,
		"waiter": waiterResult,
	} {
		select {
		case got := <-resultCh:
			if got.err != nil {
				t.Errorf("%s refresh returned error: %v", name, got.err)
			}
			if got.token != "refreshed-token" {
				t.Errorf("%s refresh returned token %q, want %q", name, got.token, "refreshed-token")
			}
		case <-time.After(3 * time.Second):
			t.Errorf("%s refresh did not complete", name)
		}
	}

	if got := atomic.LoadInt32(&refreshCalls); got != 1 {
		t.Errorf("expected exactly one HTTP refresh request, got %d", got)
	}
}

func TestRemoteProviderUpdateTokenWaitsForInFlightRefresh(t *testing.T) {
	release := make(chan struct{})
	requestStart := make(chan struct{})
	var releaseOnce sync.Once

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStart)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"refreshed-token"}`)
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)

	type refreshResult struct {
		token string
		err   error
	}
	ownerResult := make(chan refreshResult, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(context.Background(), "original-token")
		ownerResult <- refreshResult{token: token, err: err}
	}()

	select {
	case <-requestStart:
	case <-time.After(3 * time.Second):
		t.Fatal("owner refresh request did not start")
	}

	waiterCtx := &doneObservedContext{
		Context:  context.Background(),
		observed: make(chan struct{}),
	}
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/user/token", nil).WithContext(waiterCtx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "original-token"})

	exportResult := make(chan refreshResult, 1)
	go func() {
		token, err := provider.UpdateTokenWithError(recorder, req)
		exportResult <- refreshResult{token: token, err: err}
	}()

	select {
	case <-waiterCtx.observed:
	case <-time.After(3 * time.Second):
		t.Fatal("token export did not wait on the in-flight refresh")
	}

	releaseOnce.Do(func() { close(release) })

	select {
	case got := <-ownerResult:
		if got.err != nil {
			t.Fatalf("owner refresh returned error: %v", got.err)
		}
		if got.token != "refreshed-token" {
			t.Fatalf("owner refresh returned %q, want refreshed-token", got.token)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("owner refresh did not complete")
	}

	select {
	case got := <-exportResult:
		if got.err != nil {
			t.Fatalf("token export returned error: %v", got.err)
		}
		if got.token != "refreshed-token" {
			t.Fatalf("token export returned %q, want refreshed-token", got.token)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("token export did not complete")
	}

	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != TokenCookieName || cookies[0].Value != "refreshed-token" {
		t.Fatalf("token export cookie = %#v, want refreshed token cookie", cookies)
	}
}

func TestRemoteProviderUpdateTokenDoesNotExportAfterAmbiguousRefreshFailure(t *testing.T) {
	release := make(chan struct{})
	requestStart := make(chan struct{})
	var releaseOnce sync.Once

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStart)
		<-release
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("refresh outcome unavailable"))
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)

	ownerResult := make(chan error, 1)
	go func() {
		_, err := provider.refreshTokenWithContext(context.Background(), "original-token")
		ownerResult <- err
	}()

	select {
	case <-requestStart:
	case <-time.After(3 * time.Second):
		t.Fatal("owner refresh request did not start")
	}

	waiterCtx := &doneObservedContext{
		Context:  context.Background(),
		observed: make(chan struct{}),
	}
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/user/token", nil).WithContext(waiterCtx)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "original-token"})

	type exportResult struct {
		token string
		err   error
	}
	result := make(chan exportResult, 1)
	go func() {
		token, err := provider.UpdateTokenWithError(recorder, req)
		result <- exportResult{token: token, err: err}
	}()

	select {
	case <-waiterCtx.observed:
	case <-time.After(3 * time.Second):
		t.Fatal("token export did not wait on the in-flight refresh")
	}

	releaseOnce.Do(func() { close(release) })

	select {
	case err := <-ownerResult:
		if err == nil {
			t.Fatal("owner refresh unexpectedly succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("owner refresh did not complete")
	}

	select {
	case got := <-result:
		if got.err == nil {
			t.Fatal("token export unexpectedly succeeded after ambiguous refresh failure")
		}
		if got.token != "" {
			t.Fatalf("token export returned stale token %q", got.token)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("token export did not return after refresh failure")
	}

	if cookies := recorder.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("token export set cookies after refresh failure: %#v", cookies)
	}
}

func TestRemoteProviderRefreshTokenWaiterCanCancelIndependently(t *testing.T) {
	var (
		refreshCalls int32
		release      = make(chan struct{})
		requestStart = make(chan struct{})
		releaseOnce  sync.Once
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCalls, 1)
		close(requestStart)
		<-release

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"refreshed-token"}`)
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)

	type result struct {
		token string
		err   error
	}

	ownerResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(context.Background(), "original-token")
		ownerResult <- result{token: token, err: err}
	}()

	select {
	case <-requestStart:
	case <-time.After(3 * time.Second):
		t.Fatal("owner refresh request did not start")
	}

	waiterBaseCtx, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()

	waiterCtx := &doneObservedContext{
		Context:  waiterBaseCtx,
		observed: make(chan struct{}),
	}
	waiterResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(waiterCtx, "original-token")
		waiterResult <- result{token: token, err: err}
	}()

	select {
	case <-waiterCtx.observed:
	case <-time.After(3 * time.Second):
		t.Fatal("second caller did not join the in-flight refresh")
	}

	cancelWaiter()

	select {
	case got := <-waiterResult:
		if got.err != context.Canceled {
			t.Fatalf("waiter error = %v, want %v", got.err, context.Canceled)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled waiter did not return")
	}

	// The owner's HTTP request remains blocked until explicitly released.
	releaseOnce.Do(func() { close(release) })

	select {
	case got := <-ownerResult:
		if got.err != nil {
			t.Fatalf("owner refresh returned error: %v", got.err)
		}
		if got.token != "refreshed-token" {
			t.Fatalf("owner refresh returned token %q, want %q", got.token, "refreshed-token")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("owner refresh did not complete after waiter cancellation")
	}

	if got := atomic.LoadInt32(&refreshCalls); got != 1 {
		t.Errorf("expected exactly one HTTP refresh request, got %d", got)
	}
}

func TestRemoteProviderRefreshTokenInitiatingCallerCancelDoesNotCancelSharedRefresh(t *testing.T) {
	var (
		refreshCalls int32
		release      = make(chan struct{})
		requestStart = make(chan struct{})
		releaseOnce  sync.Once
		reqCtxErr    atomic.Value
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCalls, 1)
		close(requestStart)
		<-release
		if err := r.Context().Err(); err != nil {
			reqCtxErr.Store(err)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"refreshed-token"}`)
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)

	type result struct {
		token string
		err   error
	}

	ownerBaseCtx, cancelOwner := context.WithCancel(context.Background())
	defer cancelOwner()

	ownerCtx := &doneObservedContext{
		Context:  ownerBaseCtx,
		observed: make(chan struct{}),
	}
	ownerResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(ownerCtx, "original-token")
		ownerResult <- result{token: token, err: err}
	}()

	select {
	case <-requestStart:
	case <-time.After(3 * time.Second):
		t.Fatal("owner refresh request did not start")
	}

	select {
	case <-ownerCtx.observed:
	case <-time.After(3 * time.Second):
		t.Fatal("owner did not start waiting on shared refresh")
	}

	waiterCtx := &doneObservedContext{
		Context:  context.Background(),
		observed: make(chan struct{}),
	}
	waiterResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(waiterCtx, "original-token")
		waiterResult <- result{token: token, err: err}
	}()

	select {
	case <-waiterCtx.observed:
	case <-time.After(3 * time.Second):
		t.Fatal("second caller did not join the in-flight refresh")
	}

	cancelOwner()

	select {
	case got := <-ownerResult:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("owner refresh error = %v, want %v", got.err, context.Canceled)
		}
		if got.token != "" {
			t.Fatalf("owner refresh returned token %q after cancellation", got.token)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled owner did not return")
	}

	releaseOnce.Do(func() { close(release) })

	select {
	case got := <-waiterResult:
		if got.err != nil {
			t.Fatalf("waiter refresh returned error: %v", got.err)
		}
		if got.token != "refreshed-token" {
			t.Fatalf("waiter refresh returned token %q, want %q", got.token, "refreshed-token")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiter refresh did not complete after owner cancellation")
	}

	if got := reqCtxErr.Load(); got != nil {
		t.Fatalf("expected server refresh request context to remain active, got %v", got)
	}
	if got := atomic.LoadInt32(&refreshCalls); got != 1 {
		t.Fatalf("expected exactly one HTTP refresh request, got %d", got)
	}

	provider.TokenStoreMut.Lock()
	_, callStillPresent := provider.refreshCalls[tokenRefreshKey("original-token")]
	cachedToken := provider.TokenStore["original-token"]
	provider.TokenStoreMut.Unlock()
	if callStillPresent {
		t.Error("in-flight refresh entry was not cleaned up")
	}
	if cachedToken != "refreshed-token" {
		t.Errorf("cached token = %q, want %q", cachedToken, "refreshed-token")
	}
}

func TestRemoteProviderRefreshTokenInitiatingCallerDeadlineDoesNotTruncateSharedRefresh(t *testing.T) {
	var (
		refreshCalls int32
		release      = make(chan struct{})
		requestStart = make(chan struct{})
		releaseOnce  sync.Once
		requestOnce  sync.Once
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCalls, 1)
		requestOnce.Do(func() { close(requestStart) })
		<-release

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"refreshed-token"}`)
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)

	type result struct {
		token string
		err   error
	}

	ownerCtx := newControlledDeadlineContext()

	ownerResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(ownerCtx, "original-token")
		ownerResult <- result{token: token, err: err}
	}()

	select {
	case <-requestStart:
	case <-time.After(3 * time.Second):
		t.Fatal("owner refresh request did not start")
	}

	waiterCtx := &doneObservedContext{
		Context:  context.Background(),
		observed: make(chan struct{}),
	}
	waiterResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(waiterCtx, "original-token")
		waiterResult <- result{token: token, err: err}
	}()

	select {
	case <-waiterCtx.observed:
	case <-time.After(3 * time.Second):
		t.Fatal("second caller did not join the in-flight refresh")
	}

	ownerCtx.expire()

	select {
	case got := <-ownerResult:
		if !errors.Is(got.err, context.DeadlineExceeded) {
			t.Fatalf("owner refresh error = %v, want %v", got.err, context.DeadlineExceeded)
		}
		if got.token != "" {
			t.Fatalf("owner refresh returned token %q after deadline", got.token)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("owner did not return after its deadline expired")
	}

	releaseOnce.Do(func() { close(release) })

	select {
	case got := <-waiterResult:
		if got.err != nil {
			t.Fatalf("waiter refresh returned error: %v", got.err)
		}
		if got.token != "refreshed-token" {
			t.Fatalf("waiter refresh returned token %q, want %q", got.token, "refreshed-token")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiter refresh did not complete after owner deadline expired")
	}

	if got := atomic.LoadInt32(&refreshCalls); got != 1 {
		t.Fatalf("expected exactly one HTTP refresh request, got %d", got)
	}
}

func TestRemoteProviderRefreshTokenAllCallersCanCancelIndependently(t *testing.T) {
	var (
		refreshCalls int32
		release      = make(chan struct{})
		requestStart = make(chan struct{})
		releaseOnce  sync.Once
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCalls, 1)
		close(requestStart)
		<-release

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"refreshed-token"}`)
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)

	type result struct {
		token string
		err   error
	}

	ownerBaseCtx, cancelOwner := context.WithCancel(context.Background())
	defer cancelOwner()

	ownerCtx := &doneObservedContext{
		Context:  ownerBaseCtx,
		observed: make(chan struct{}),
	}
	ownerResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(ownerCtx, "original-token")
		ownerResult <- result{token: token, err: err}
	}()

	select {
	case <-requestStart:
	case <-time.After(3 * time.Second):
		t.Fatal("owner refresh request did not start")
	}

	select {
	case <-ownerCtx.observed:
	case <-time.After(3 * time.Second):
		t.Fatal("owner did not start waiting on shared refresh")
	}

	waiterBaseCtx, cancelWaiter := context.WithCancel(context.Background())
	defer cancelWaiter()

	waiterCtx := &doneObservedContext{
		Context:  waiterBaseCtx,
		observed: make(chan struct{}),
	}
	waiterResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(waiterCtx, "original-token")
		waiterResult <- result{token: token, err: err}
	}()

	select {
	case <-waiterCtx.observed:
	case <-time.After(3 * time.Second):
		t.Fatal("second caller did not join the in-flight refresh")
	}

	provider.TokenStoreMut.Lock()
	call := provider.refreshCalls[tokenRefreshKey("original-token")]
	provider.TokenStoreMut.Unlock()
	if call == nil {
		t.Fatal("expected in-flight refresh entry to be registered")
	}

	cancelOwner()
	cancelWaiter()

	for name, resultCh := range map[string]<-chan result{
		"owner":  ownerResult,
		"waiter": waiterResult,
	} {
		select {
		case got := <-resultCh:
			if !errors.Is(got.err, context.Canceled) {
				t.Errorf("%s refresh error = %v, want %v", name, got.err, context.Canceled)
			}
			if got.token != "" {
				t.Errorf("%s refresh returned token %q after cancellation", name, got.token)
			}
		case <-time.After(3 * time.Second):
			t.Errorf("%s refresh did not return after cancellation", name)
		}
	}

	releaseOnce.Do(func() { close(release) })

	select {
	case <-call.done:
	case <-time.After(3 * time.Second):
		t.Fatal("background shared refresh did not complete and close call.done")
	}

	provider.TokenStoreMut.Lock()
	_, callStillPresent := provider.refreshCalls[tokenRefreshKey("original-token")]
	cachedToken := provider.TokenStore["original-token"]
	provider.TokenStoreMut.Unlock()
	if callStillPresent {
		t.Error("in-flight refresh entry was not cleaned up after all callers canceled")
	}
	if cachedToken != "refreshed-token" {
		t.Errorf("cached token = %q, want %q", cachedToken, "refreshed-token")
	}
	if got := atomic.LoadInt32(&refreshCalls); got != 1 {
		t.Errorf("expected exactly one HTTP refresh request, got %d", got)
	}
}

func TestRemoteProviderRefreshTokenCanceledWhileWaitingForMutexSkipsRefresh(t *testing.T) {
	var refreshCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"unexpected-token"}`)
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)

	// Hold the mutex so the refresh caller cannot pass its second check
	// until after cancellation.
	provider.TokenStoreMut.Lock()

	baseCtx, cancel := context.WithCancel(context.Background())
	ctx := &initialErrObservedContext{
		Context: baseCtx,
		checked: make(chan struct{}),
	}

	type result struct {
		token string
		err   error
	}
	resultCh := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(ctx, "original-token")
		resultCh <- result{token: token, err: err}
	}()

	select {
	case <-ctx.checked:
	case <-time.After(3 * time.Second):
		cancel()
		provider.TokenStoreMut.Unlock()
		t.Fatal("refresh caller did not perform its initial cancellation check")
	}

	cancel()
	provider.TokenStoreMut.Unlock()

	select {
	case got := <-resultCh:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("refresh error = %v, want context.Canceled", got.err)
		}
		if got.token != "" {
			t.Fatalf("refresh returned token %q, want empty token", got.token)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled refresh caller did not return")
	}

	if got := refreshCalls.Load(); got != 0 {
		t.Fatalf("HTTP refresh requests = %d, want 0", got)
	}

	provider.TokenStoreMut.Lock()
	call := provider.refreshCalls[tokenRefreshKey("original-token")]
	provider.TokenStoreMut.Unlock()
	if call != nil {
		t.Fatal("canceled caller unexpectedly created a refresh operation")
	}
}

func TestRemoteProviderRefreshTokenCanceledCallerSkipsRefreshAndPreservesContextValues(t *testing.T) {
	var refreshCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCalls, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"refreshed-token"}`)
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	token, err := provider.refreshTokenWithContext(canceledCtx, "original-token")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("refresh with canceled context error = %v, want %v", err, context.Canceled)
	}
	if token != "" {
		t.Fatalf("refresh with canceled context returned token %q", token)
	}
	if got := atomic.LoadInt32(&refreshCalls); got != 0 {
		t.Fatalf("expected zero HTTP refresh requests for canceled caller, got %d", got)
	}

	var traceObserved atomic.Bool
	tracedCtx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) {
			traceObserved.Store(true)
		},
	})

	token, err = provider.refreshTokenWithContext(tracedCtx, "original-token")
	if err != nil {
		t.Fatalf("refresh with traced context returned error: %v", err)
	}
	if token != "refreshed-token" {
		t.Fatalf("refresh returned token %q, want %q", token, "refreshed-token")
	}
	if !traceObserved.Load() {
		t.Fatal("expected request context values (ClientTrace) to propagate to detached refresh request")
	}
	if got := atomic.LoadInt32(&refreshCalls); got != 1 {
		t.Fatalf("expected one HTTP refresh request, got %d", got)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestRemoteProviderRefreshRetriesOnlyPreConnectDialFailure(t *testing.T) {
	var attempts atomic.Int32
	provider := newTestRemoteProvider(t, "https://remote.example.com")
	provider.refreshHTTPClient = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if attempts.Add(1) == 1 {
			return nil, &url.Error{
				Op:  http.MethodPost,
				URL: req.URL.String(),
				Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("temporary dial failure")},
			}
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"token":"retried-token"}`)),
			Request:    req,
		}, nil
	})}

	token, err := provider.refreshTokenWithContext(context.Background(), "original-token")
	if err != nil {
		t.Fatalf("refresh after a pre-connect dial failure returned error: %v", err)
	}
	if token != "retried-token" {
		t.Fatalf("refresh token = %q, want %q", token, "retried-token")
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("HTTP attempts = %d, want exactly 2", got)
	}
}

func TestRemoteProviderConcurrentWaitersSharePreConnectRetry(t *testing.T) {
	firstAttemptStarted := make(chan struct{})
	releaseFirstAttempt := make(chan struct{})
	var releaseOnce sync.Once
	var attempts atomic.Int32

	provider := newTestRemoteProvider(t, "https://remote.example.com")
	provider.refreshHTTPClient = &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if attempts.Add(1) == 1 {
				close(firstAttemptStarted)
				<-releaseFirstAttempt
				return nil, &url.Error{
					Op:  http.MethodPost,
					URL: req.URL.String(),
					Err: &net.OpError{
						Op:  "dial",
						Net: "tcp",
						Err: errors.New("temporary dial failure"),
					},
				}
			}

			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"token":"shared-retry-token"}`)),
				Request:    req,
			}, nil
		}),
	}
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(releaseFirstAttempt) })
	})

	const callers = 3
	type result struct {
		token string
		err   error
	}
	results := make(chan result, callers)
	callerCtxs := make([]*doneObservedContext, callers)

	for i := 0; i < callers; i++ {
		callerCtxs[i] = &doneObservedContext{
			Context:  context.Background(),
			observed: make(chan struct{}),
		}
		go func(ctx context.Context) {
			token, err := provider.refreshTokenWithContext(ctx, "original-token")
			results <- result{token: token, err: err}
		}(callerCtxs[i])
	}

	select {
	case <-firstAttemptStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("first refresh attempt did not start")
	}

	for i, callerCtx := range callerCtxs {
		select {
		case <-callerCtx.observed:
		case <-time.After(3 * time.Second):
			t.Fatalf("caller %d did not join the shared refresh", i+1)
		}
	}

	releaseOnce.Do(func() { close(releaseFirstAttempt) })

	for i := 0; i < callers; i++ {
		select {
		case got := <-results:
			if got.err != nil {
				t.Errorf("caller %d received error: %v", i+1, got.err)
			}
			if got.token != "shared-retry-token" {
				t.Errorf("caller %d received token %q, want %q", i+1, got.token, "shared-retry-token")
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("caller %d did not receive the shared retry result", i+1)
		}
	}

	if got := attempts.Load(); got != 2 {
		t.Fatalf("HTTP attempts = %d, want exactly 2 (one initial attempt and one shared retry)", got)
	}
}

func TestRemoteProviderRefreshRetriesDialFailureOnlyOnce(t *testing.T) {
	var attempts atomic.Int32
	provider := newTestRemoteProvider(t, "https://remote.example.com")
	provider.refreshHTTPClient = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		attempts.Add(1)
		return nil, &url.Error{
			Op:  http.MethodPost,
			URL: req.URL.String(),
			Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("dial unavailable")},
		}
	})}

	_, err := provider.refreshTokenWithContext(context.Background(), "original-token")
	if err == nil {
		t.Fatal("expected refresh to fail after both dial attempts failed")
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("HTTP attempts = %d, want exactly 2 (one initial attempt and one retry)", got)
	}
}

func TestRemoteProviderRefreshDoesNotRetryAmbiguousHTTPFailure(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("gateway response"))
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)
	_, err := provider.refreshTokenWithContext(context.Background(), "original-token")
	if err == nil {
		t.Fatal("expected refresh to fail on HTTP 502")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("HTTP attempts = %d, want exactly 1 for an ambiguous response", got)
	}

	// The first request may have reached the provider even though the gateway
	// returned an error. Reusing the original refresh token must not send a
	// second request after the shared call has completed.
	_, secondErr := provider.refreshTokenWithContext(context.Background(), "original-token")
	if !errors.Is(secondErr, errTokenRefreshOutcomeUnknown) {
		t.Fatalf("second refresh error = %v, want unknown-outcome error", secondErr)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("HTTP attempts after second caller = %d, want exactly 1", got)
	}
}

func TestRemoteProviderRefreshDoesNotRetryDialErrorAfterConnectionAcquired(t *testing.T) {
	var attempts atomic.Int32

	provider := newTestRemoteProvider(t, "https://remote.example.com")
	provider.refreshHTTPClient = &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			attempts.Add(1)
			trace := httptrace.ContextClientTrace(req.Context())
			if trace != nil && trace.GotConn != nil {
				trace.GotConn(httptrace.GotConnInfo{})
			}
			return nil, &url.Error{
				Op:  http.MethodPost,
				URL: req.URL.String(),
				Err: &net.OpError{
					Op:  "dial",
					Net: "tcp",
					Err: errors.New("dial-shaped error after connection acquisition"),
				},
			}
		}),
	}

	_, err := provider.refreshTokenWithContext(context.Background(), "original-token")
	if err == nil {
		t.Fatal("expected refresh to fail")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("HTTP attempts = %d, want exactly 1 after connection acquisition", got)
	}

	_, secondErr := provider.refreshTokenWithContext(context.Background(), "original-token")
	if !errors.Is(secondErr, errTokenRefreshOutcomeUnknown) {
		t.Fatalf("second refresh error = %v, want unknown-outcome error", secondErr)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("HTTP attempts after second caller = %d, want exactly 1", got)
	}
}

func TestRemoteProviderRefreshNormalizesTrailingSlash(t *testing.T) {
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"refreshed-token"}`)
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL+"/")
	token, err := provider.refreshTokenWithContext(context.Background(), "original-token")
	if err != nil {
		t.Fatalf("refresh with trailing slash in provider URL failed: %v", err)
	}
	if token != "refreshed-token" {
		t.Fatalf("refreshed token = %q, want %q", token, "refreshed-token")
	}
	if gotPath != "/refresh" {
		t.Fatalf("refresh request path = %q, want %q", gotPath, "/refresh")
	}
}

func TestRemoteProviderRefreshDoesNotFollowRedirects(t *testing.T) {
	var destinationRequests atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destinationRequests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"unexpected-token"}`)
	}))
	defer destination.Close()

	var sourceRequests atomic.Int32
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sourceRequests.Add(1)
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()

	provider := newTestRemoteProvider(t, source.URL)
	_, err := provider.refreshTokenWithContext(context.Background(), "original-token")
	if err == nil {
		t.Fatal("expected refresh to fail on redirect response")
	}
	if got := sourceRequests.Load(); got != 1 {
		t.Fatalf("source requests = %d, want exactly 1", got)
	}
	if got := destinationRequests.Load(); got != 0 {
		t.Fatalf("redirect destination requests = %d, want 0", got)
	}
}

func TestRemoteProviderRefreshAbandonedCallDoesNotStartDuplicateRequest(t *testing.T) {
	requestStarted := make(chan struct{})
	release := make(chan struct{})
	var requestOnce sync.Once
	var releaseOnce sync.Once
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		requestOnce.Do(func() { close(requestStarted) })
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"late-success-token"}`)
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)
	ownerBase, cancelOwner := context.WithCancel(context.Background())
	ownerResult := make(chan error, 1)
	go func() {
		_, err := provider.refreshTokenWithContext(ownerBase, "original-token")
		ownerResult <- err
	}()

	select {
	case <-requestStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("refresh request did not start")
	}
	cancelOwner()
	select {
	case err := <-ownerResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("owner error = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled owner did not return")
	}

	type result struct {
		token string
		err   error
	}
	waiterCtx := &doneObservedContext{
		Context:  context.Background(),
		observed: make(chan struct{}),
	}
	waiterResult := make(chan result, 1)
	go func() {
		token, err := provider.refreshTokenWithContext(waiterCtx, "original-token")
		waiterResult <- result{token: token, err: err}
	}()

	select {
	case <-waiterCtx.observed:
	case <-time.After(3 * time.Second):
		t.Fatal("new caller did not join the in-flight refresh")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("HTTP attempts = %d, want 1; duplicate refresh must not be sent", got)
	}
	provider.TokenStoreMut.Lock()
	call := provider.refreshCalls[tokenRefreshKey("original-token")]
	provider.TokenStoreMut.Unlock()
	if call == nil {
		t.Fatal("abandoned refresh must remain registered until its outcome is known")
	}

	releaseOnce.Do(func() { close(release) })
	select {
	case got := <-waiterResult:
		if got.err != nil {
			t.Fatalf("new caller returned error: %v", got.err)
		}
		if got.token != "late-success-token" {
			t.Fatalf("new caller token = %q, want %q", got.token, "late-success-token")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("new caller did not receive late refresh result")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("HTTP attempts = %d, want exactly 1", got)
	}

	token, err := provider.refreshTokenWithContext(context.Background(), "original-token")
	if err != nil {
		t.Fatalf("cached late refresh result returned error: %v", err)
	}
	if token != "late-success-token" {
		t.Fatalf("cached token = %q, want %q", token, "late-success-token")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("HTTP attempts = %d, want exactly 1", got)
	}
}

func TestRemoteProviderGetJWKConcurrentAccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/keys" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"keys":[{"kid":"kid-1","n":"abc","e":"AQAB"}]}`)
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)

	const workers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers*2)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			jwk, err := provider.GetJWK("kid-1")
			if err != nil {
				errs <- err
				return
			}
			// Mutating the returned map must not affect provider state or race.
			jwk["n"] = "mutated"
		}()
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := provider.UpdateJWKs(); err != nil {
				errs <- err
			}
		}()
	}

	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("unexpected error during concurrent GetJWK/UpdateJWKs: %v", err)
	}

	jwk, err := provider.GetJWK("kid-1")
	if err != nil {
		t.Fatalf("GetJWK after concurrent updates failed: %v", err)
	}
	if jwk["n"] != "abc" {
		t.Fatalf("returned JWK was mutated through caller copy: n=%q, want %q", jwk["n"], "abc")
	}
	jwk["n"] = "mutated-after-concurrency"
	again, err := provider.GetJWK("kid-1")
	if err != nil {
		t.Fatalf("second GetJWK after mutating returned copy failed: %v", err)
	}
	if again["n"] != "abc" {
		t.Fatalf("mutating returned JWK changed provider state: n=%q, want %q", again["n"], "abc")
	}
}

func TestRemoteProviderRefreshOutcomeUnknownTombstoneExpires(t *testing.T) {
	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "gateway response must not be retained")
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)
	provider.refreshTombstoneDuration = 40 * time.Millisecond

	_, firstErr := provider.refreshTokenWithContext(context.Background(), "original-token")
	if !errors.Is(firstErr, errTokenRefreshOutcomeUnknown) {
		t.Fatalf("first refresh error = %v, want unknown-outcome error", firstErr)
	}

	key := tokenRefreshKey("original-token")
	provider.TokenStoreMut.Lock()
	firstCall := provider.refreshCalls[key]
	provider.TokenStoreMut.Unlock()
	if firstCall == nil || !firstCall.outcomeUnknown {
		t.Fatal("expected an ambiguous refresh tombstone")
	}
	if firstCall.err != nil {
		t.Fatalf("tombstone unexpectedly retained error: %v", firstCall.err)
	}

	_, secondErr := provider.refreshTokenWithContext(context.Background(), "original-token")
	if !errors.Is(secondErr, errTokenRefreshOutcomeUnknown) {
		t.Fatalf("second refresh error = %v, want replay-blocking error", secondErr)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("HTTP attempts inside retention window = %d, want 1", got)
	}

	deadline := time.After(3 * time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()

	for {
		provider.TokenStoreMut.Lock()
		currentCall := provider.refreshCalls[key]
		provider.TokenStoreMut.Unlock()

		if currentCall == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("ambiguous refresh tombstone was not removed after its retention window")
		case <-ticker.C:
		}
	}

	_, thirdErr := provider.refreshTokenWithContext(context.Background(), "original-token")
	if !errors.Is(thirdErr, errTokenRefreshOutcomeUnknown) {
		t.Fatalf("third refresh error = %v, want unknown-outcome error", thirdErr)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("HTTP attempts after tombstone expiry = %d, want 2", got)
	}
}

func TestRemoteProviderRefreshTombstoneDoesNotRetainClientErrorBody(t *testing.T) {
	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "sensitive-provider-error-body")
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)
	provider.refreshTombstoneDuration = 40 * time.Millisecond

	_, firstErr := provider.refreshTokenWithContext(context.Background(), "original-token")
	if firstErr == nil || !strings.Contains(firstErr.Error(), "sensitive-provider-error-body") {
		t.Fatalf("active caller error = %v, want provider response body", firstErr)
	}

	key := tokenRefreshKey("original-token")
	provider.TokenStoreMut.Lock()
	tombstone := provider.refreshCalls[key]
	provider.TokenStoreMut.Unlock()
	if tombstone == nil || !tombstone.outcomeUnknown {
		t.Fatal("expected an ambiguous refresh tombstone")
	}
	if tombstone.err != nil {
		t.Fatalf("tombstone unexpectedly retained error body: %v", tombstone.err)
	}

	_, secondErr := provider.refreshTokenWithContext(context.Background(), "original-token")
	if !errors.Is(secondErr, errTokenRefreshOutcomeUnknown) {
		t.Fatalf("second refresh error = %v, want unknown-outcome error", secondErr)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("HTTP attempts inside retention window = %d, want 1", got)
	}

	deadline := time.After(3 * time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()

	for {
		provider.TokenStoreMut.Lock()
		currentCall := provider.refreshCalls[key]
		provider.TokenStoreMut.Unlock()

		if currentCall == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("refresh tombstone was not removed after its retention window")
		case <-ticker.C:
		}
	}

	_, thirdErr := provider.refreshTokenWithContext(context.Background(), "original-token")
	if thirdErr == nil || !strings.Contains(thirdErr.Error(), "sensitive-provider-error-body") {
		t.Fatalf("third refresh error after expiry = %v, want fresh provider response body", thirdErr)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("HTTP attempts after tombstone expiry = %d, want 2", got)
	}
}

func TestRemoteProviderExtractTokenPreservesRefreshProviderStatus(t *testing.T) {
	tests := []struct {
		name               string
		upstreamRetryAfter string
		wantRetryAfter     string
	}{
		{
			name:               "forwards upstream Retry-After header",
			upstreamRetryAfter: "7",
			wantRetryAfter:     "7",
		},
		{
			name:           "falls back to 1 when Retry-After header is absent",
			wantRetryAfter: "1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			release := make(chan struct{})
			requestStart := make(chan struct{})
			var releaseOnce sync.Once

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(requestStart)
				<-release
				if tt.upstreamRetryAfter != "" {
					w.Header().Set("Retry-After", tt.upstreamRetryAfter)
				}
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte("rate limit exceeded"))
			}))
			t.Cleanup(func() {
				releaseOnce.Do(func() { close(release) })
				server.Close()
			})

			provider := newTestRemoteProvider(t, server.URL)

			ownerResult := make(chan error, 1)
			go func() {
				_, err := provider.refreshTokenWithContext(context.Background(), "original-token")
				ownerResult <- err
			}()

			select {
			case <-requestStart:
			case <-time.After(3 * time.Second):
				t.Fatal("refresh request did not start")
			}

			waiterCtx := &doneObservedContext{
				Context:  context.Background(),
				observed: make(chan struct{}),
			}
			req := httptest.NewRequest(http.MethodGet, "/api/user/token", nil).WithContext(waiterCtx)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "original-token"})
			recorder := httptest.NewRecorder()

			extractDone := make(chan struct{})
			go func() {
				provider.ExtractToken(recorder, req)
				close(extractDone)
			}()

			select {
			case <-waiterCtx.observed:
			case <-time.After(3 * time.Second):
				t.Fatal("ExtractToken did not wait for the in-flight refresh")
			}

			releaseOnce.Do(func() { close(release) })

			select {
			case err := <-ownerResult:
				if err == nil {
					t.Fatal("expected the refresh to fail with HTTP 429")
				}
				if status, ok := httputil.ProviderStatusCode(err); !ok || status != http.StatusTooManyRequests {
					t.Fatalf("refresh error provider status = (%d, %t), want (429, true): %v", status, ok, err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("refresh owner did not complete")
			}

			select {
			case <-extractDone:
			case <-time.After(3 * time.Second):
				t.Fatal("ExtractToken did not complete")
			}

			if recorder.Code != http.StatusTooManyRequests {
				t.Fatalf("ExtractToken HTTP status = %d, want %d; body: %s",
					recorder.Code, http.StatusTooManyRequests, recorder.Body.String())
			}
			if got := recorder.Header().Get("Retry-After"); got != tt.wantRetryAfter {
				t.Fatalf("ExtractToken Retry-After = %q, want %q", got, tt.wantRetryAfter)
			}
		})
	}
}

func TestRemoteProviderRefresh429DoesNotInstallTombstone(t *testing.T) {
	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "rate limit exceeded")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"token":"refreshed-after-429"}`)
	}))
	t.Cleanup(server.Close)

	provider := newTestRemoteProvider(t, server.URL)

	_, firstErr := provider.refreshTokenWithContext(context.Background(), "original-token")
	if firstErr == nil {
		t.Fatal("expected first refresh to fail with HTTP 429")
	}
	if status, ok := httputil.ProviderStatusCode(firstErr); !ok || status != http.StatusTooManyRequests {
		t.Fatalf("first refresh status = (%d, %t), want (429, true): %v", status, ok, firstErr)
	}
	if retryAfter, ok := httputil.ProviderRetryAfterSeconds(firstErr); !ok || retryAfter != "2" {
		t.Fatalf("first refresh Retry-After = (%q, %t), want (\"2\", true)", retryAfter, ok)
	}

	key := tokenRefreshKey("original-token")
	provider.TokenStoreMut.Lock()
	entry := provider.refreshCalls[key]
	provider.TokenStoreMut.Unlock()
	if entry != nil {
		t.Fatalf("expected HTTP 429 not to install a tombstone, got %+v", entry)
	}

	extractReq := httptest.NewRequest(http.MethodGet, "/api/user/token", nil)
	extractReq.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "original-token"})
	extractRec := httptest.NewRecorder()
	provider.ExtractToken(extractRec, extractReq)
	if extractRec.Code != http.StatusOK {
		t.Fatalf("ExtractToken after 429 status = %d, want %d; body: %s",
			extractRec.Code, http.StatusOK, extractRec.Body.String())
	}

	token, secondErr := provider.refreshTokenWithContext(context.Background(), "original-token")
	if secondErr != nil {
		t.Fatalf("retry after 429 returned error: %v", secondErr)
	}
	if token != "refreshed-after-429" {
		t.Fatalf("retry after 429 token = %q, want %q", token, "refreshed-after-429")
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("HTTP attempts = %d, want 2", got)
	}

	cachedReq := httptest.NewRequest(http.MethodGet, "/api/user/token", nil)
	cachedReq.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "original-token"})
	cachedRec := httptest.NewRecorder()
	provider.ExtractToken(cachedRec, cachedReq)
	if cachedRec.Code != http.StatusOK {
		t.Fatalf("ExtractToken after retry status = %d, want %d; body: %s",
			cachedRec.Code, http.StatusOK, cachedRec.Body.String())
	}
	var payload map[string]string
	if err := json.Unmarshal(cachedRec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode ExtractToken response: %v", err)
	}
	if payload[TokenCookieName] != "refreshed-after-429" {
		t.Fatalf("ExtractToken token = %q, want %q", payload[TokenCookieName], "refreshed-after-429")
	}
}
