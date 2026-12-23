package models

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// newAnonymousFlowProvider returns a RemoteProvider whose anonymous-user mint
// is served by handler, with the PersistAnonymousUser capability wired to it.
func newAnonymousFlowProvider(t *testing.T, handler http.HandlerFunc) (*RemoteProvider, func()) {
	t.Helper()

	server := httptest.NewServer(handler)

	provider := newTestRemoteProvider(t, server.URL)
	provider.ProviderURL = server.URL
	provider.ProviderProperties = ProviderProperties{
		ProviderType: RemoteProviderType,
		ProviderURL:  server.URL,
		ProviderName: "test-remote",
		Capabilities: Capabilities{{Feature: PersistAnonymousUser, Endpoint: "/anonymous"}},
	}
	// A working capabilities store, so removing the nil-id refusal lets the
	// flow run to completion and fail on the assertions below rather than on a
	// nil persister - the guard is what has to be under test, not the fixture.
	provider.UserCapabilitiesPersister = &UserCapabilitiesPersister{DB: newMigratedDB(t)}

	return provider, server.Close
}

// anonymousFlowReply is what meshery-cloud's anonymous handler encodes. The
// userId key is the schemas v1beta2 contract pinned by
// TestAnonymousFlowResponseDecodesSchemasContract; without it the mint is
// refused before any destination is resolved, so a fixture that omits it never
// reaches the exit it is standing in for.
const anonymousFlowReply = `{"accessToken":"eyJhbGciOiJIUzI1NiJ9.e30.sig","userId":"0195b0ab-1f4d-7a3c-9c1e-3a5f8d2b6c40"}`

// newAnonymousSessionProvider returns a provider whose anonymous mint succeeds,
// so the flow runs through to the redirect that resolves the post-login
// destination.
func newAnonymousSessionProvider(t *testing.T) *RemoteProvider {
	t.Helper()

	provider, closeServer := newAnonymousFlowProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(anonymousFlowReply))
	})
	t.Cleanup(closeServer)

	return provider
}

func newAnonymousFlowRequest() *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/user/login", nil)
	return req.WithContext(context.WithValue(req.Context(), MesheryServerURL, "http://localhost:9081"))
}

func jwtCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == TokenCookieName {
			return c
		}
	}
	return nil
}

// TestInterceptAnonymousSession_RejectsInvalidMesheryServerURL verifies that
// missing, empty, wrong-type, malformed, relative, and non-HTTP(S) server URLs
// are rejected safely.
func TestInterceptAnonymousSession_RejectsInvalidMesheryServerURL(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		set   bool
	}{
		{name: "missing"},
		{name: "empty", value: "", set: true},
		{name: "wrong type", value: 42, set: true},
		{name: "malformed", value: "://", set: true},
		{name: "relative path", value: "/relative", set: true},
		{name: "unsupported scheme", value: "ftp://example.com", set: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			provider, closeServer := newAnonymousFlowProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(anonymousFlowReply))
			})
			defer closeServer()

			req := httptest.NewRequest(http.MethodGet, "/user/login", nil)
			if tc.set {
				req = req.WithContext(context.WithValue(req.Context(), MesheryServerURL, tc.value))
			}
			rec := httptest.NewRecorder()
			provider.InterceptLoginAndInitiateAnonymousUserSession(req, rec)

			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/error" {
				t.Errorf("status/location = %d/%q, want 302 /error", rec.Code, rec.Header().Get("Location"))
			}
			if calls.Load() != 0 {
				t.Errorf("anonymous provider called %d times, want 0", calls.Load())
			}
			if ck := jwtCookie(rec); ck != nil {
				t.Errorf("invalid request set JWT cookie %q", ck.Value)
			}
		})
	}
}

// TestInterceptAnonymousSession_RefusesReplyWithoutUserID pins the refusal for malformed replies.
// The reply is the schemas v1beta2 user.AnonymousFlowResponse construct, keyed
// on `userId`. When a local copy of the struct read `owner` instead, every
// anonymous sign-in decoded a nil id and the session's capabilities were written
// under the zero UUID. A reply without a valid user ID must fail before setting
// the JWT cookie, leaving no half-authenticated browser behind.
func TestInterceptAnonymousSession_RefusesReplyWithoutUserID(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply string
	}{
		{"no userId at all", `{"accessToken":"eyJhbGciOiJIUzI1NiJ9.e30.sig"}`},
		{"explicit nil uuid", `{"accessToken":"eyJhbGciOiJIUzI1NiJ9.e30.sig","userId":"00000000-0000-0000-0000-000000000000"}`},
		{"legacy owner key", `{"accessToken":"eyJhbGciOiJIUzI1NiJ9.e30.sig","owner":"0195b0ab-1f4d-7a3c-9c1e-3a5f8d2b6c40"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, closeServer := newAnonymousFlowProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tc.reply))
			})
			defer closeServer()

			rec := httptest.NewRecorder()
			provider.InterceptLoginAndInitiateAnonymousUserSession(newAnonymousFlowRequest(), rec)

			if rec.Code != http.StatusFound {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
			}
			if got := rec.Header().Get("Location"); got != "/error" {
				t.Errorf("redirected to %q, want %q", got, "/error")
			}
			// Presence, not value: a refused session must emit no Set-Cookie for
			// the token at all. Allowing an empty-valued cookie through would let
			// the handler start writing one again without failing this test.
			if ck := jwtCookie(rec); ck != nil {
				t.Errorf("a JWT cookie was set for a refused session: %q", ck.Value)
			}
		})
	}
}

// The anonymous exit resolves its own post-login destination, so it has to pass
// the same gate as TokenHandler and the local provider. Prefix-matching
// "/extension" on the raw ref admits a string http.Redirect then normalizes:
// "/extension/../../api/user/token" cleans onto the token endpoint, and the
// browser's GET of it carries no token, so TokenHandler rejects it with 400
// and sets no cookie — the session minted here survives the refused redirect.
func TestInterceptAnonymousSession_RefusesRefsThatNormalizeOntoAnAuthPath(t *testing.T) {
	tests := []struct {
		name     string
		ref      string
		expected string
	}{
		{
			name:     "traversal onto the token endpoint falls back",
			ref:      "/extension/../../api/user/token",
			expected: "/error",
		},
		{
			name:     "traversal onto the login page falls back",
			ref:      "/extension/../../user/login",
			expected: "/error",
		},
		{
			name:     "fragment traversal onto an auth path falls back",
			ref:      "/extension/meshmap#/../../user/login",
			expected: "/error",
		},
		{
			name:     "in-app extension ref is honored",
			ref:      "/extension/meshmap?mode=design",
			expected: "/extension/meshmap?mode=design",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			provider := newAnonymousSessionProvider(t)

			req := httptest.NewRequest(http.MethodGet, "/user/login?ref="+base64.RawURLEncoding.EncodeToString([]byte(tc.ref)), nil)
			req = req.WithContext(context.WithValue(req.Context(), MesheryServerURL, "http://localhost:9081"))

			rec := httptest.NewRecorder()
			provider.InterceptLoginAndInitiateAnonymousUserSession(req, rec)

			if rec.Code != http.StatusFound {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
			}
			if got := rec.Header().Get("Location"); got != tc.expected {
				t.Fatalf("ref %q redirected to %q, want %q", tc.ref, got, tc.expected)
			}
		})
	}
}
