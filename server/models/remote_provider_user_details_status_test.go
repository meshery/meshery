package models

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"golang.org/x/oauth2"

	"github.com/meshery/meshery/server/models/httputil"
)

// A remote provider that refuses the profile request answers with an error
// body, which decodes into a user with no ID. GetUserDetails has to report the
// refusal, not hand that empty user to SessionInjectorMiddleware as a valid
// session, and it must not write default preferences for the zero user ID.
func TestGetUserDetailsReportsNon200Status(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		wantCode    string
		wantStatus  int
		wantHasStat bool
	}{
		{"token refused", http.StatusUnauthorized, ErrFetchCode, http.StatusUnauthorized, true},
		{"forbidden", http.StatusForbidden, ErrFetchCode, http.StatusForbidden, true},
		{"profile not found", http.StatusNotFound, ErrFetchCode, http.StatusNotFound, true},
		{"provider down", http.StatusServiceUnavailable, ErrUnreachableRemoteProviderCode, 0, false},
		{"provider failing", http.StatusInternalServerError, ErrUnreachableRemoteProviderCode, 0, false},
		{"rate limited", http.StatusTooManyRequests, ErrUnreachableRemoteProviderCode, 0, false},
		{"request timeout", http.StatusRequestTimeout, ErrUnreachableRemoteProviderCode, 0, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":"nope"}`))
			}))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: UsersProfile, Endpoint: "/user"}}
			persister := newTestSessionPreferencePersister(t)
			provider.SessionPreferencePersister = persister

			req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

			user, err := provider.GetUserDetails(req)
			if err == nil {
				t.Fatalf("expected an error for status %d, got user %+v", tc.status, user)
			}
			if user != nil {
				t.Fatalf("expected no user for status %d, got %+v", tc.status, user)
			}
			if got := meshkiterrors.GetCode(err); got != tc.wantCode {
				t.Fatalf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
			status, ok := httputil.ProviderStatusCode(err)
			if ok != tc.wantHasStat || status != tc.wantStatus {
				t.Fatalf("provider status = %d (present %v), want %d (present %v)", status, ok, tc.wantStatus, tc.wantHasStat)
			}

			// ReadFromPersister answers defaults for an unknown user, so look for a stored row.
			var stored int64
			if err := persister.DB.Model(&UserPreference{}).Where("id = ?", uuid.Nil.String()).Count(&stored).Error; err != nil {
				t.Fatalf("failed to count stored preferences: %v", err)
			}
			if stored != 0 {
				t.Fatalf("preferences were stored for the zero user ID (%d rows)", stored)
			}
		})
	}
}

// When the profile request is refused and the token refresh is refused too, the
// session is over: GetUserDetails must report the refusal with its status (so
// the middleware logs the user out), not an unreachable provider (which keeps a
// dead session and answers 503). A "try again later" refresh status stays an
// unreachable provider.
func TestGetUserDetailsReportsRefusedTokenRefresh(t *testing.T) {
	tests := []struct {
		name          string
		refreshStatus int
		wantCode      string
		wantStatus    int
		wantHasStat   bool
	}{
		{"refresh refused", http.StatusUnauthorized, ErrFetchCode, http.StatusUnauthorized, true},
		{"refresh token revoked", http.StatusBadRequest, ErrFetchCode, http.StatusBadRequest, true},
		{"refresh rate limited", http.StatusTooManyRequests, ErrUnreachableRemoteProviderCode, 0, false},
		{"refresh provider down", http.StatusServiceUnavailable, ErrUnreachableRemoteProviderCode, 0, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/user":
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"error":"token expired"}`))
				case "/refresh":
					w.WriteHeader(tc.refreshStatus)
					_, _ = w.Write([]byte(`{"error":"refused"}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: UsersProfile, Endpoint: "/user"}}
			provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)

			token := encodeTestToken(t, oauth2.Token{
				AccessToken:  "expired-access-token",
				RefreshToken: "refresh-token",
				TokenType:    "Bearer",
			})
			req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: token})

			user, err := provider.GetUserDetails(req)
			if err == nil {
				t.Fatalf("expected an error when the refresh answers %d, got user %+v", tc.refreshStatus, user)
			}
			if got := meshkiterrors.GetCode(err); got != tc.wantCode {
				t.Fatalf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
			status, ok := httputil.ProviderStatusCode(err)
			if ok != tc.wantHasStat || status != tc.wantStatus {
				t.Fatalf("provider status = %d (present %v), want %d (present %v)", status, ok, tc.wantStatus, tc.wantHasStat)
			}
		})
	}
}
