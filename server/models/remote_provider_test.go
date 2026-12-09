package models

import (
	"context"
	stderrors "errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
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
	refreshCall := activeTokenRefreshCall(t, provider, token)

	secondCtx, cancelSecond := context.WithCancel(context.Background())
	defer cancelSecond()
	secondDone := make(chan error, 1)
	go func() {
		secondDone <- provider.MarkAllEventsRead(secondCtx, token, uuid.Nil)
	}()
	select {
	case <-refreshCall.waiterJoined:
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

func TestRemoteProviderMarkAllEventsReadRetriesAfterRefreshLeaderCancellation(t *testing.T) {
	firstRefreshStarted := make(chan struct{})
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
				case <-r.Context().Done():
				case <-cleanup:
				}
				return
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

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	defer cancelLeader()
	leaderDone := make(chan error, 1)
	go func() {
		leaderDone <- provider.MarkAllEventsRead(leaderCtx, token, uuid.Nil)
	}()

	select {
	case <-firstRefreshStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for leader token refresh")
	}
	refreshCall := activeTokenRefreshCall(t, provider, token)

	waiterDone := make(chan error, 1)
	go func() {
		waiterDone <- provider.MarkAllEventsRead(context.Background(), token, uuid.Nil)
	}()
	select {
	case <-refreshCall.waiterJoined:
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

	select {
	case err := <-waiterDone:
		if err != nil {
			t.Fatalf("waiter MarkAllEventsRead returned error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter MarkAllEventsRead did not retry after leader cancellation")
	}
	if got := refreshCalls.Load(); got != 2 {
		t.Fatalf("refresh calls = %d, want 2", got)
	}
}

func activeTokenRefreshCall(t *testing.T, provider *RemoteProvider, token string) *tokenRefreshCall {
	t.Helper()

	provider.TokenStoreMut.Lock()
	defer provider.TokenStoreMut.Unlock()
	call := provider.tokenRefreshes[token]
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
		done:         make(chan struct{}),
		waiterJoined: make(chan struct{}, 1),
	}

	provider := newTestRemoteProvider(t, server.URL)
	provider.tokenRefreshes = map[string]*tokenRefreshCall{
		token: call,
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	type refreshResult struct {
		token string
		err   error
	}
	result := make(chan refreshResult, 1)
	go func() {
		refreshedToken, err := provider.refreshToken(ctx, token)
		result <- refreshResult{token: refreshedToken, err: err}
	}()

	select {
	case <-call.waiterJoined:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for caller to join the in-flight refresh")
	}

	provider.TokenStoreMut.Lock()
	call.err = leaderErr
	delete(provider.tokenRefreshes, token)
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

// TestRemoteProvider_GetUserDetails_CachingAndDeduplication verifies that
// GetUserDetails implements in-memory TTL caching and singleflight request
// deduplication (#22796):
//  1. 10 concurrent requests for the same token trigger exactly 1 outbound call.
//  2. Subsequent calls within TTL are served from memory (0 outbound calls).
//  3. After TTL expires, the next request refreshes from remote provider.
//  4. Logging out evicts the cached entry so the next request refreshes.
func TestRemoteProvider_GetUserDetails_CachingAndDeduplication(t *testing.T) {
	var outboundCalls int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/logout" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"message": "logged out"}`))
			return
		}

		if r.URL.Path == "/api/user/profile" {
			atomic.AddInt32(&outboundCalls, 1)
			time.Sleep(30 * time.Millisecond) // Simulate WAN latency

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"id": "11111111-2222-3333-4444-555555555555",
				"firstName": "Test",
				"lastName": "User",
				"email": "test@meshery.io"
			}`))
			return
		}

		http.NotFound(w, r)
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{
		{Feature: UsersProfile, Endpoint: "/api/user/profile"},
	}
	provider.UserCacheTTL = 60 * time.Millisecond

	const testToken = "test-auth-jwt-token"
	req, _ := http.NewRequest(http.MethodGet, "/api/dashboard", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: testToken})

	// Phase 1: 10 concurrent requests with the same token
	const concurrentCount = 10
	var wg sync.WaitGroup
	wg.Add(concurrentCount)

	for i := 0; i < concurrentCount; i++ {
		go func() {
			defer wg.Done()
			user, err := provider.GetUserDetails(req)
			if err != nil {
				t.Errorf("GetUserDetails failed: %v", err)
				return
			}
			if user == nil || user.FirstName != "Test" {
				t.Errorf("expected user with FirstName 'Test', got %+v", user)
			}
		}()
	}
	wg.Wait()

	// Assert: Singleflight deduplicated all concurrent requests to exactly 1 outbound call
	if calls := atomic.LoadInt32(&outboundCalls); calls != 1 {
		t.Fatalf("expected exactly 1 outbound HTTP call for 10 concurrent requests, got %d", calls)
	}

	// Phase 2: Sequential cached call (served from memory)
	user, err := provider.GetUserDetails(req)
	if err != nil || user == nil {
		t.Fatalf("cached GetUserDetails failed: %v", err)
	}
	if calls := atomic.LoadInt32(&outboundCalls); calls != 1 {
		t.Fatalf("expected outbound calls to remain 1 on cache hit, got %d", calls)
	}

	// Phase 3: TTL expiry
	time.Sleep(80 * time.Millisecond) // Wait for UserCacheTTL (60ms) to elapse

	userExpired, err := provider.GetUserDetails(req)
	if err != nil || userExpired == nil {
		t.Fatalf("GetUserDetails after TTL failed: %v", err)
	}
	if calls := atomic.LoadInt32(&outboundCalls); calls != 2 {
		t.Fatalf("expected outbound calls to be 2 after TTL expiry, got %d", calls)
	}

	// Phase 4: Logout invalidation
	rec := httptest.NewRecorder()
	logoutReq, _ := http.NewRequest(http.MethodPost, "/logout", nil)
	logoutReq.AddCookie(&http.Cookie{Name: TokenCookieName, Value: testToken})
	logoutReq.AddCookie(&http.Cookie{Name: "session_cookie", Value: "test-session"})

	if err := provider.Logout(rec, logoutReq); err != nil {
		t.Fatalf("Logout failed: %v", err)
	}

	// Next call must refresh from remote provider because cache entry was evicted
	userAfterLogout, err := provider.GetUserDetails(req)
	if err != nil || userAfterLogout == nil {
		t.Fatalf("GetUserDetails after logout failed: %v", err)
	}
	if calls := atomic.LoadInt32(&outboundCalls); calls != 3 {
		t.Fatalf("expected outbound calls to be 3 after logout eviction, got %d", calls)
	}
}
