package models

import (
	"context"
	stderrors "errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"github.com/spf13/viper"
	"golang.org/x/oauth2"
)

func TestRemoteProviderMarkAllEventsReadForwardsRequest(t *testing.T) {
	const testJWT = "test-user-jwt"
	var gotMethod, gotPath, gotAuthorization, gotAPIKey string
	var gotBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuthorization = r.Header.Get("Authorization")
		gotAPIKey = r.Header.Get("X-API-Key")
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"message":"All user-owned events marked as read"}`))
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
	if err := provider.MarkAllEventsRead(context.Background(), testJWT, uuid.Nil); err != nil {
		t.Fatalf("MarkAllEventsRead returned error: %v", err)
	}

	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/api/events/mark-all-read" {
		t.Errorf("path = %q, want /api/events/mark-all-read", gotPath)
	}
	if len(gotBody) != 0 {
		t.Errorf("body = %q, want empty body", gotBody)
	}
	if gotAuthorization != "bearer "+testJWT {
		t.Errorf("Authorization = %q, want bearer token", gotAuthorization)
	}
	if gotAPIKey != "" {
		t.Errorf("X-API-Key = %q, want empty for an authenticated user", gotAPIKey)
	}
}

func TestRemoteProviderMarkAllEventsReadPreservesFailureStatus(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if status == http.StatusTooManyRequests {
					w.Header().Set("Retry-After", "23")
				}
				w.WriteHeader(status)
			}))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
			err := provider.MarkAllEventsRead(context.Background(), "test-user-jwt", uuid.Nil)
			if err == nil {
				t.Fatalf("MarkAllEventsRead returned nil, want HTTP %d error", status)
			}
			if got := httputil.StatusForProviderError(err, 0); got != status {
				t.Errorf("provider status = %d, want %d", got, status)
			}
			wantRetryAfter := ""
			if status == http.StatusTooManyRequests {
				wantRetryAfter = "23"
			}
			if got, _ := httputil.ProviderRetryAfterSeconds(err); got != wantRetryAfter {
				t.Errorf("provider Retry-After = %q, want %q", got, wantRetryAfter)
			}
		})
	}
}

// Forwarding the provider's 429 without its delay makes the response helper
// substitute one second, telling clients to retry before the upstream window
// closes. Invalid and missing headers must still fall back to that default.
func TestRemoteProviderBulkUpdateEventStatusPreservesRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		name           string
		status         int
		retryAfter     string
		wantRetryAfter string
	}{
		{"too many requests preserves delay", http.StatusTooManyRequests, "120", "120"},
		{"too many requests without header", http.StatusTooManyRequests, "", ""},
		{"too many requests with invalid header", http.StatusTooManyRequests, "Wed, 21 Oct 2015 07:28:00 GMT", ""},
		{"too many requests with zero header", http.StatusTooManyRequests, "0", ""},
		{"other status drops delay", http.StatusInternalServerError, "120", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(tc.status)
			}))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
			id := uuid.Must(uuid.NewV4())
			err := provider.BulkUpdateEventStatus("test-user-jwt", []*core.Uuid{&id}, string(events.Read))
			if err == nil {
				t.Fatalf("BulkUpdateEventStatus returned nil, want HTTP %d error", tc.status)
			}
			if got := httputil.StatusForProviderError(err, 0); got != tc.status {
				t.Errorf("provider status = %d, want %d", got, tc.status)
			}
			if got, _ := httputil.ProviderRetryAfterSeconds(err); got != tc.wantRetryAfter {
				t.Errorf("provider Retry-After = %q, want %q", got, tc.wantRetryAfter)
			}
		})
	}
}

// DoRequest preserves the refresh endpoint's status and delay on a failed token
// refresh, but ErrUnreachableRemoteProvider rebuilds the error from its message
// alone, so the metadata has to be reattached or the handler reports 500.
func TestRemoteProviderBulkUpdateEventStatusPreservesTokenRefreshMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/events/status":
			w.WriteHeader(http.StatusUnauthorized)
		case "/refresh":
			// The token refresh itself is throttled.
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
	token := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})
	id := uuid.Must(uuid.NewV4())
	err := provider.BulkUpdateEventStatus(token, []*core.Uuid{&id}, string(events.Read))
	if err == nil {
		t.Fatal("BulkUpdateEventStatus returned nil, want a token refresh error")
	}
	if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != http.StatusTooManyRequests {
		t.Errorf("provider status = %d, want %d", got, http.StatusTooManyRequests)
	}
	if got, ok := httputil.ProviderRetryAfterSeconds(err); !ok || got != "120" {
		t.Errorf("provider Retry-After = %q, %v; want %q, true", got, ok, "120")
	}
}

func TestRemoteProviderMarkAllEventsReadHonorsCancellation(t *testing.T) {
	requestStarted := make(chan struct{})
	cleanup := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(requestStarted)
		select {
		case <-r.Context().Done():
		case <-cleanup:
		}
	}))
	t.Cleanup(func() {
		close(cleanup)
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- provider.MarkAllEventsRead(ctx, "test-user-jwt", uuid.Nil)
	}()

	select {
	case <-requestStarted:
		cancel()
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for remote request")
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("MarkAllEventsRead returned nil after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("MarkAllEventsRead did not return after context cancellation")
	}
}

func TestRemoteProviderMarkAllEventsReadCancelsTokenRefresh(t *testing.T) {
	refreshStarted := make(chan struct{})
	cleanup := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/events/mark-all-read":
			w.WriteHeader(http.StatusUnauthorized)
		case "/refresh":
			close(refreshStarted)
			select {
			case <-r.Context().Done():
			case <-cleanup:
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() {
		close(cleanup)
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
	token := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- provider.MarkAllEventsRead(ctx, token, uuid.Nil)
	}()

	select {
	case <-refreshStarted:
		cancel()
	case <-time.After(time.Second):
		cancel()
		t.Fatal("timed out waiting for token refresh")
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("MarkAllEventsRead returned nil after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("MarkAllEventsRead did not return after cancelling token refresh")
	}
}

func TestRemoteProviderMarkAllEventsReadCancelsWhileRefreshInFlight(t *testing.T) {
	refreshStarted := make(chan struct{})
	cleanup := make(chan struct{})
	var refreshCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/events/mark-all-read":
			w.WriteHeader(http.StatusUnauthorized)
		case "/refresh":
			if refreshCalls.Add(1) == 1 {
				close(refreshStarted)
			}
			select {
			case <-r.Context().Done():
			case <-cleanup:
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() {
		close(cleanup)
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
	token := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})

	firstCtx, cancelFirst := context.WithCancel(context.Background())
	defer cancelFirst()
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- provider.MarkAllEventsRead(firstCtx, token, uuid.Nil)
	}()

	select {
	case <-refreshStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first token refresh")
	}
	_ = activeTokenRefreshCall(t, provider, token)

	secondBaseCtx, cancelSecond := context.WithCancel(context.Background())
	defer cancelSecond()
	secondCtx := &doneObservedContext{
		Context:  secondBaseCtx,
		observed: make(chan struct{}),
	}
	secondDone := make(chan error, 1)
	go func() {
		secondDone <- provider.MarkAllEventsRead(secondCtx, token, uuid.Nil)
	}()
	select {
	case <-secondCtx.observed:
		cancelSecond()
	case <-time.After(time.Second):
		cancelSecond()
		t.Fatal("timed out waiting for second caller to join the in-flight refresh")
	}

	select {
	case err := <-secondDone:
		if err == nil {
			t.Fatal("second MarkAllEventsRead returned nil after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("second MarkAllEventsRead remained blocked behind the in-flight refresh")
	}

	cancelFirst()
	select {
	case err := <-firstDone:
		if err == nil {
			t.Fatal("first MarkAllEventsRead returned nil after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("first MarkAllEventsRead did not return after cancellation")
	}
	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("refresh calls = %d, want 1", got)
	}
}

func TestRemoteProviderMarkAllEventsReadWaiterSucceedsAfterLeaderCancellation(t *testing.T) {
	firstRefreshStarted := make(chan struct{})
	releaseRefresh := make(chan struct{})
	cleanup := make(chan struct{})
	var refreshCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/events/mark-all-read":
			if r.Header.Get("Authorization") == "bearer fresh-token" {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "/refresh":
			if refreshCalls.Add(1) == 1 {
				close(firstRefreshStarted)
				select {
				case <-releaseRefresh:
				case <-r.Context().Done():
					return
				case <-cleanup:
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"fresh-token"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() {
		close(cleanup)
		server.Close()
	})

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
	token := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})

	leaderBaseCtx, cancelLeader := context.WithCancel(context.Background())
	defer cancelLeader()
	leaderCtx := &doneObservedContext{
		Context:  leaderBaseCtx,
		observed: make(chan struct{}),
	}
	leaderDone := make(chan error, 1)
	go func() {
		leaderDone <- provider.MarkAllEventsRead(leaderCtx, token, uuid.Nil)
	}()

	select {
	case <-firstRefreshStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for leader token refresh")
	}
	select {
	case <-leaderCtx.observed:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for leader to start waiting on refresh")
	}
	_ = activeTokenRefreshCall(t, provider, token)

	waiterCtx := &doneObservedContext{
		Context:  context.Background(),
		observed: make(chan struct{}),
	}
	waiterDone := make(chan error, 1)
	go func() {
		waiterDone <- provider.MarkAllEventsRead(waiterCtx, token, uuid.Nil)
	}()
	select {
	case <-waiterCtx.observed:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for second caller to join the in-flight refresh")
	}

	cancelLeader()
	select {
	case err := <-leaderDone:
		if err == nil {
			t.Fatal("leader MarkAllEventsRead returned nil after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("leader MarkAllEventsRead did not return after cancellation")
	}

	close(releaseRefresh)
	select {
	case err := <-waiterDone:
		if err != nil {
			t.Fatalf("waiter MarkAllEventsRead returned error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter MarkAllEventsRead did not complete after shared refresh finished")
	}
	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("refresh calls = %d, want 1", got)
	}
}

func activeTokenRefreshCall(t *testing.T, provider *RemoteProvider, token string) *tokenRefreshCall {
	t.Helper()

	refreshKey := tokenRefreshKey(token)
	provider.TokenStoreMut.Lock()
	defer provider.TokenStoreMut.Unlock()
	call := provider.refreshCalls[refreshKey]
	if call == nil {
		t.Fatal("expected an in-flight token refresh")
	}
	return call
}

func TestRefreshTokenWaiterPreservesProviderRejectionAfterLeaderCancellation(t *testing.T) {
	const token = "expired-token"
	var refreshCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/refresh" {
			refreshCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	leaderErr := httputil.WithProviderStatus(context.Canceled, http.StatusTooManyRequests)
	leaderErr = httputil.WithProviderRetryAfter(leaderErr, "17")
	call := &tokenRefreshCall{
		done: make(chan struct{}),
	}

	refreshKey := tokenRefreshKey(token)
	provider := newTestRemoteProvider(t, server.URL)
	provider.refreshCalls = map[[32]byte]*tokenRefreshCall{
		refreshKey: call,
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	waiterCtx := &doneObservedContext{
		Context:  ctx,
		observed: make(chan struct{}),
	}

	type refreshResult struct {
		token string
		err   error
	}
	result := make(chan refreshResult, 1)
	go func() {
		refreshedToken, err := provider.refreshToken(waiterCtx, token)
		result <- refreshResult{token: refreshedToken, err: err}
	}()

	select {
	case <-waiterCtx.observed:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for caller to join the in-flight refresh")
	}

	provider.TokenStoreMut.Lock()
	call.err = leaderErr
	delete(provider.refreshCalls, refreshKey)
	close(call.done)
	provider.TokenStoreMut.Unlock()

	var refreshed refreshResult
	select {
	case refreshed = <-result:
	case <-time.After(time.Second):
		t.Fatal("refreshToken remained blocked after the shared refresh completed")
	}
	if got := refreshCalls.Load(); got != 0 {
		t.Fatalf("refresh calls = %d, want 0", got)
	}
	if refreshed.token != "" {
		t.Fatalf("refreshToken returned token %q, want empty", refreshed.token)
	}
	err := refreshed.err
	if err == nil {
		t.Fatal("refreshToken returned nil, want provider rejection")
	}
	if got, ok := httputil.ProviderStatusCode(err); !ok || got != http.StatusTooManyRequests {
		t.Fatalf("ProviderStatusCode = %d, %v; want %d, true", got, ok, http.StatusTooManyRequests)
	}
	if got, ok := httputil.ProviderRetryAfterSeconds(err); !ok || got != "17" {
		t.Fatalf("ProviderRetryAfterSeconds = %q, %v; want %q, true", got, ok, "17")
	}
}

func TestRemoteProviderMarkAllEventsReadPreservesRefreshFailureStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/events/mark-all-read", "/refresh":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
	token := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})
	err := provider.MarkAllEventsRead(context.Background(), token, uuid.Nil)
	if err == nil {
		t.Fatal("MarkAllEventsRead returned nil, want refresh failure")
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusUnauthorized {
		t.Fatalf("provider status = %d, want %d", got, http.StatusUnauthorized)
	}
}

func TestRemoteProviderMarkAllEventsReadPreservesRefreshRetryAfter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/events/mark-all-read":
			w.WriteHeader(http.StatusUnauthorized)
		case "/refresh":
			w.Header().Set("Retry-After", "29")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
	token := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})
	err := provider.MarkAllEventsRead(context.Background(), token, uuid.Nil)
	if err == nil {
		t.Fatal("MarkAllEventsRead returned nil, want refresh failure")
	}
	if got := httputil.StatusForProviderError(err, 0); got != http.StatusTooManyRequests {
		t.Fatalf("provider status = %d, want %d", got, http.StatusTooManyRequests)
	}
	if got, ok := httputil.ProviderRetryAfterSeconds(err); !ok || got != "29" {
		t.Fatalf("provider Retry-After = %q, %v; want %q, true", got, ok, "29")
	}
}

// TestRemoteProvider_OutboundOrgIdIsCanonical asserts that RemoteProvider
// emits the canonical camelCase `orgId` query parameter (not the legacy
// PascalCase `orgID`) on every outbound URL construction site identified
// in the identifier-naming migration plan (Agent 2.B).
//
// Sites covered:
//   - GetEnvironments
//   - GetEnvironmentByID
//   - GetWorkspaces
//   - GetWorkspaceByID
//   - GetCatalogMesheryPatterns (q.Add pluralized form)
func TestRemoteProvider_OutboundOrgIdIsCanonical(t *testing.T) {
	const (
		orgID       = "org-123"
		workspaceID = "ws-456"
		envID       = "env-789"
	)

	type call struct {
		path      string
		rawQuery  string
		orgIdVals []string
	}

	cases := []struct {
		name      string
		feature   Feature
		endpoint  string
		invoke    func(t *testing.T, l *RemoteProvider)
		wantOrgID string
		wantPath  string
	}{
		{
			name:     "GetEnvironments uses orgId",
			feature:  PersistEnvironments,
			endpoint: "/environments",
			invoke: func(t *testing.T, l *RemoteProvider) {
				if _, err := l.GetEnvironments("test-token", "0", "10", "", "", "", orgID); err != nil {
					t.Fatalf("GetEnvironments: %v", err)
				}
			},
			wantOrgID: orgID,
			wantPath:  "/environments",
		},
		{
			name:     "GetEnvironmentByID uses orgId",
			feature:  PersistEnvironments,
			endpoint: "/environments",
			invoke: func(t *testing.T, l *RemoteProvider) {
				req, _ := http.NewRequest(http.MethodGet, "/ignored", nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
				if _, err := l.GetEnvironmentByID(req, envID, orgID); err != nil {
					t.Fatalf("GetEnvironmentByID: %v", err)
				}
			},
			wantOrgID: orgID,
			wantPath:  "/environments/" + envID,
		},
		{
			name:     "GetWorkspaces uses orgId",
			feature:  PersistWorkspaces,
			endpoint: "/workspaces",
			invoke: func(t *testing.T, l *RemoteProvider) {
				if _, err := l.GetWorkspaces("test-token", "0", "10", "", "", "", orgID); err != nil {
					t.Fatalf("GetWorkspaces: %v", err)
				}
			},
			wantOrgID: orgID,
			wantPath:  "/workspaces",
		},
		{
			name:     "GetWorkspaceByID uses orgId",
			feature:  PersistWorkspaces,
			endpoint: "/workspaces",
			invoke: func(t *testing.T, l *RemoteProvider) {
				req, _ := http.NewRequest(http.MethodGet, "/ignored", nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
				if _, err := l.GetWorkspaceByID(req, workspaceID, orgID); err != nil {
					t.Fatalf("GetWorkspaceByID: %v", err)
				}
			},
			wantOrgID: orgID,
			wantPath:  "/workspaces/" + workspaceID,
		},
		{
			name:     "GetCatalogMesheryPatterns uses orgId (q.Add plural form)",
			feature:  MesheryPatternsCatalog,
			endpoint: "/patterns/catalog",
			invoke: func(t *testing.T, l *RemoteProvider) {
				if _, err := l.GetCatalogMesheryPatterns(
					"test-token",
					"0", "10", "", "", "",
					nil, nil, nil, nil,
					[]string{orgID}, nil, nil,
				); err != nil {
					t.Fatalf("GetCatalogMesheryPatterns: %v", err)
				}
			},
			wantOrgID: orgID,
			wantPath:  "/patterns/catalog",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var observed atomic.Value // of call
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				observed.Store(call{
					path:      r.URL.Path,
					rawQuery:  r.URL.RawQuery,
					orgIdVals: r.URL.Query()["orgId"],
				})
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{}`))
			}))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{
				{Feature: tc.feature, Endpoint: tc.endpoint},
			}

			tc.invoke(t, provider)

			got, ok := observed.Load().(call)
			if !ok {
				t.Fatal("no request was observed by the test server")
			}

			// Canonical form must be present.
			if len(got.orgIdVals) == 0 || got.orgIdVals[0] != tc.wantOrgID {
				t.Errorf("expected orgId=%q in query, got %q (raw=%q)", tc.wantOrgID, got.orgIdVals, got.rawQuery)
			}

			// Legacy form must NOT be present.
			if strings.Contains(got.rawQuery, "orgID=") {
				t.Errorf("found legacy orgID=... in outbound query, expected canonical orgId=. raw=%q", got.rawQuery)
			}

			if tc.wantPath != "" && got.path != tc.wantPath {
				t.Errorf("expected path %q, got %q", tc.wantPath, got.path)
			}
		})
	}
}

// TestRemoteProvider_GetUserByID_SystemInstanceReturnsSentinel pins the
// contract with GetUserByIDHandler: when the caller asks for this Meshery
// instance's own UUID (because a design's user_id is the instance UUID and
// not a real user), the remote provider must signal with
// ErrUserIsSystemInstance so the handler can respond 204 No Content instead
// of conflating it with "user missing" (404) or emitting a plain-text body
// that later crashes the client's JSON parser. This is the signal the Open
// Recents 404/SyntaxError loop traced back to.
func TestRemoteProvider_GetUserByID_SystemInstanceReturnsSentinel(t *testing.T) {
	const instanceID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	viper.Set("INSTANCE_ID", instanceID)
	t.Cleanup(func() { viper.Set("INSTANCE_ID", "") })

	rp := &RemoteProvider{}
	body, err := rp.GetUserByID(nil, instanceID)

	if body != nil {
		t.Errorf("expected nil body for system instance ID, got %q", string(body))
	}
	if err == nil {
		t.Fatal("expected ErrUserIsSystemInstance, got nil — silent (nil, nil) is the old bug")
	}
	if !stderrors.Is(err, ErrUserIsSystemInstance) {
		t.Errorf("expected err to match ErrUserIsSystemInstance via errors.Is, got %v", err)
	}
}

type failingShareBodyReader struct{}

func (failingShareBodyReader) Read([]byte) (int, error) {
	return 0, stderrors.New("simulated request body read failure")
}

func TestRemoteProviderShareMethodsReturnBadRequestOnBodyReadError(t *testing.T) {
	tests := []struct {
		name    string
		feature Feature
		share   func(*RemoteProvider, *http.Request) (int, error)
	}{
		{
			name:    "ShareDesign",
			feature: ShareDesigns,
			share:   (*RemoteProvider).ShareDesign,
		},
		{
			name:    "ShareFilter",
			feature: ShareFilters,
			share:   (*RemoteProvider).ShareFilter,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var forwardedRequests atomic.Int32

			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					forwardedRequests.Add(1)
					w.WriteHeader(http.StatusOK)
				},
			))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{
				{
					Feature:  tc.feature,
					Endpoint: "/share",
				},
			}

			req := httptest.NewRequest(http.MethodPost, "/share", nil)
			req.AddCookie(&http.Cookie{
				Name:  TokenCookieName,
				Value: "test-token",
			})

			req.Body = io.NopCloser(failingShareBodyReader{})

			status, err := tc.share(provider, req)

			if err == nil {
				t.Fatal("expected an error when request body reading fails")
			}

			if status != http.StatusBadRequest {
				t.Errorf("status = %d, want %d",
					status, http.StatusBadRequest)
			}

			if forwardedRequests.Load() != 0 {
				t.Error("request was forwarded despite body read failure")
			}
		})
	}
}

func TestRemoteProviderShareMethodsRejectURLWithoutHostname(t *testing.T) {
	tests := []struct {
		name    string
		feature Feature
		share   func(*RemoteProvider, *http.Request) (int, error)
	}{
		{
			name:    "ShareDesign",
			feature: ShareDesigns,
			share:   (*RemoteProvider).ShareDesign,
		},
		{
			name:    "ShareFilter",
			feature: ShareFilters,
			share:   (*RemoteProvider).ShareFilter,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := newTestRemoteProvider(t, "http://:8080")
			provider.Capabilities = Capabilities{{Feature: tc.feature, Endpoint: "/share"}}

			status, err := tc.share(provider, httptest.NewRequest(http.MethodPost, "/share", nil))
			if status != http.StatusInternalServerError {
				t.Errorf("status = %d, want %d", status, http.StatusInternalServerError)
			}
			if err == nil {
				t.Fatal("expected an error for a URL without a hostname")
			}
			if code := meshkiterrors.GetCode(err); code != ErrUrlParseCode {
				t.Errorf("error code = %q, want %q: %v", code, ErrUrlParseCode, err)
			}
		})
	}
}

func TestRemoteProviderShareMethodsBoundRequestBodies(t *testing.T) {
	const testMaxShareRequestBodySize = 4 << 20

	tests := []struct {
		name     string
		feature  Feature
		share    func(*RemoteProvider, *http.Request) (int, error)
		wantCode string
	}{
		{
			name:     "ShareDesign",
			feature:  ShareDesigns,
			share:    (*RemoteProvider).ShareDesign,
			wantCode: ErrShareDesignCode,
		},
		{
			name:     "ShareFilter",
			feature:  ShareFilters,
			share:    (*RemoteProvider).ShareFilter,
			wantCode: ErrShareFilterCode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name+"/rejects over limit", func(t *testing.T) {
			var forwardedRequests atomic.Int32

			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					forwardedRequests.Add(1)
					w.WriteHeader(http.StatusOK)
				},
			))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: tc.feature, Endpoint: "/share"}}

			req := httptest.NewRequest(
				http.MethodPost,
				"/share",
				strings.NewReader(strings.Repeat("x", testMaxShareRequestBodySize+1)),
			)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

			status, err := tc.share(provider, req)
			if status != http.StatusRequestEntityTooLarge {
				t.Errorf("status = %d, want %d", status, http.StatusRequestEntityTooLarge)
			}
			if err == nil {
				t.Fatal("expected an error for an over-limit request body")
			}
			if code := meshkiterrors.GetCode(err); code != tc.wantCode {
				t.Errorf("error code = %q, want %q: %v", code, tc.wantCode, err)
			}
			if forwardedRequests.Load() != 0 {
				t.Error("over-limit request was forwarded")
			}
		})

		t.Run(tc.name+"/accepts exact limit", func(t *testing.T) {
			var receivedBodyBytes atomic.Int64

			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Errorf("reading forwarded body: %v", err)
					}
					receivedBodyBytes.Store(int64(len(body)))
					w.WriteHeader(http.StatusOK)
				},
			))
			defer server.Close()

			provider := newTestRemoteProvider(t, server.URL)
			provider.Capabilities = Capabilities{{Feature: tc.feature, Endpoint: "/share"}}

			req := httptest.NewRequest(
				http.MethodPost,
				"/share",
				strings.NewReader(strings.Repeat("x", testMaxShareRequestBodySize)),
			)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

			status, err := tc.share(provider, req)
			if err != nil {
				t.Fatalf("exact-limit share returned error: %v", err)
			}
			if status != http.StatusOK {
				t.Errorf("status = %d, want %d", status, http.StatusOK)
			}
			if receivedBodyBytes.Load() != testMaxShareRequestBodySize {
				t.Errorf("forwarded body bytes = %d, want %d",
					receivedBodyBytes.Load(), testMaxShareRequestBodySize)
			}
		})
	}
}
