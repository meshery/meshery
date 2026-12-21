package handlers

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshsync/pkg/model"
	"github.com/sirupsen/logrus"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// newTestHandler returns a minimal Handler wired with the given providers and provider override.
func newTestHandler(t *testing.T, providers map[string]models.Provider, providerOverride string) *Handler {
	t.Helper()
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}
	return &Handler{
		config: &models.HandlerConfig{
			Providers:          providers,
			ProviderCookieName: "meshery-provider",
		},
		Provider: providerOverride,
		log:      log,
	}
}

func TestProviderHandler_LocalRedirectsThroughLogin(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	providers := map[string]models.Provider{local.Name(): local}
	h := newTestHandler(t, providers, "")

	req := httptest.NewRequest(http.MethodGet, "/api/provider?provider=Local", nil)
	rec := httptest.NewRecorder()

	h.ProviderHandler(rec, req)

	resp := rec.Result()
	t.Cleanup(func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("failed to close response body: %v", err)
		}
	})

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 Found, got %d", resp.StatusCode)
	}

	loc := resp.Header.Get("Location")
	if loc != "/user/login?provider=Local" {
		t.Errorf("expected redirect to /user/login?provider=Local, got %s", loc)
	}

	// Verify provider cookie is set
	var found bool
	for _, c := range resp.Cookies() {
		if c.Name == "meshery-provider" && c.Value == "Local" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected meshery-provider cookie to be set to Local")
	}
}

// TestProviderHandler_NoneAliasResolvesToLocal is the backward-compatibility
// guard: clients (browsers with stale cookies, older mesheryctl, hand-written
// scripts) that still send "None" must be accepted and mapped to "Local".
func TestProviderHandler_NoneAliasResolvesToLocal(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	providers := map[string]models.Provider{local.Name(): local}
	h := newTestHandler(t, providers, "")

	req := httptest.NewRequest(http.MethodGet, "/api/provider?provider=None", nil)
	rec := httptest.NewRecorder()

	h.ProviderHandler(rec, req)

	resp := rec.Result()
	t.Cleanup(func() { _ = resp.Body.Close() })

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 Found, got %d", resp.StatusCode)
	}

	for _, c := range resp.Cookies() {
		if c.Name == "meshery-provider" {
			if c.Value != "Local" {
				t.Errorf("None alias should resolve to Local; got cookie value %q", c.Value)
			}
			return
		}
	}
	t.Error("expected meshery-provider cookie to be set when sending legacy None alias")
}

func TestProviderUIHandler_LocalEnvVarRedirectsThroughLogin(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	providers := map[string]models.Provider{local.Name(): local}
	// Pass the legacy alias as PROVIDER env to confirm the auto-select path
	// still works after the rename — backward-compat guard for stale
	// Helm/Compose deployments.
	h := newTestHandler(t, providers, "None")

	req := httptest.NewRequest(http.MethodGet, "/provider", nil)
	rec := httptest.NewRecorder()

	h.ProviderUIHandler(rec, req)

	resp := rec.Result()
	t.Cleanup(func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("failed to close response body: %v", err)
		}
	})

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 Found, got %d", resp.StatusCode)
	}

	loc := resp.Header.Get("Location")
	if loc != "/user/login" {
		t.Errorf("expected redirect to /user/login, got %s", loc)
	}

	// Regression: previous version of this test did not assert on the cookie
	// value, which let the empty-cookie loop trigger ship. The
	// auto-select branch must always set a non-empty cookie naming a
	// registered provider.
	assertProviderCookieIsRegistered(t, resp, "meshery-provider", providers)
}

func TestProviderUIHandler_RemoteCanonicalNameRedirectsThroughLogin(t *testing.T) {
	remote := &models.RemoteProvider{RemoteProviderURL: "https://cloud.meshery.io"}
	remote.Initialize()
	remote.SetProviderProperties(models.ProviderProperties{
		ProviderName: "Meshery",
		ProviderType: models.RemoteProviderType,
		ProviderURL:  remote.RemoteProviderURL,
	})

	providers := map[string]models.Provider{"cloud.meshery.io": remote}
	h := newTestHandler(t, providers, "Meshery")

	req := httptest.NewRequest(http.MethodGet, "/provider", nil)
	rec := httptest.NewRecorder()

	h.ProviderUIHandler(rec, req)

	resp := rec.Result()
	t.Cleanup(func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("failed to close response body: %v", err)
		}
	})

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 Found, got %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/user/login" {
		t.Fatalf("expected redirect to /user/login, got %q", loc)
	}

	assertProviderCookieIsRegistered(t, resp, "meshery-provider", providers)

	var got string
	for _, c := range resp.Cookies() {
		if c.Name == "meshery-provider" {
			got = c.Value
			break
		}
	}
	if got != "cloud.meshery.io" {
		t.Fatalf("expected meshery-provider cookie to carry internal remote key %q, got %q", "cloud.meshery.io", got)
	}
}

// assertProviderCookieIsRegistered fails the test if any meshery-provider
// cookie in the response has an empty value or names a provider that is
// not in the registered providers map. Empty / unregistered cookies are
// the trigger for the /user/login ⇄ /provider redirect loop documented in
// ProviderUIHandler.
func assertProviderCookieIsRegistered(t *testing.T, resp *http.Response, cookieName string, providers map[string]models.Provider) {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name != cookieName {
			continue
		}
		// LogoutHandler-style cookie deletions (MaxAge<0) are intentional
		// empties — those are not the bug we are guarding against.
		if c.MaxAge < 0 {
			continue
		}
		if c.Value == "" {
			t.Fatalf("ProviderUIHandler emitted empty %s cookie — this is a redirect-loop trigger", cookieName)
		}
		if _, ok := providers[c.Value]; !ok {
			t.Fatalf("ProviderUIHandler emitted %s=%q which is not a registered provider — this would loop via ProviderMiddleware nil-provider path", cookieName, c.Value)
		}
	}
}

// assertNoProviderCookieSet fails the test if any non-deletion meshery-provider
// cookie was written. Used for the degraded-fallthrough paths where we MUST
// reach ServeUI without setting the cookie.
func assertNoProviderCookieSet(t *testing.T, resp *http.Response, cookieName string) {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name == cookieName && c.MaxAge >= 0 {
			t.Fatalf("ProviderUIHandler set %s=%q on a fallthrough path — must serve provider chooser instead of writing a cookie that would close the redirect loop", cookieName, c.Value)
		}
	}
}

// TestProviderUIHandler_LoopGuards covers the (PlaygroundBuild, h.Provider,
// providerRegistered) combinations that decide whether ProviderUIHandler may
// auto-select and redirect, or must degrade to the provider-selection UI.
//
// Meshery extension image outages are exactly the (PlaygroundBuild=true, h.Provider="",
// any registry) row: the handler wrote an empty meshery-provider cookie,
// which ProviderMiddleware rightly ignored, which made AuthMiddleware bounce
// the request back to /provider — infinite loop. Guarding that row, plus the
// adjacent "h.Provider names something not in the registry" row, is the
// whole point of this matrix.
func TestProviderUIHandler_LoopGuards(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()
	registered := map[string]models.Provider{local.Name(): local} // local.Name() == "Local"
	var typedNilRemote *models.RemoteProvider

	tests := []struct {
		name             string
		playgroundBuild  bool
		providerOverride string
		providers        map[string]models.Provider
		wantRedirect     bool   // true means 302 to /user/login + cookie set
		wantCookieValue  string // empty means assert no cookie set
	}{
		{
			name:             "production playground regression: PLAYGROUND=true, PROVIDER unset → must NOT loop",
			playgroundBuild:  true,
			providerOverride: "",
			providers:        registered,
			wantRedirect:     false,
			wantCookieValue:  "",
		},
		{
			name:             "PLAYGROUND=false, PROVIDER unset → standard multi-provider chooser, no cookie",
			playgroundBuild:  false,
			providerOverride: "",
			providers:        registered,
			wantRedirect:     false,
			wantCookieValue:  "",
		},
		{
			name:             "PLAYGROUND=true, PROVIDER set + registered → auto-select happy path",
			playgroundBuild:  true,
			providerOverride: local.Name(),
			providers:        registered,
			wantRedirect:     true,
			wantCookieValue:  local.Name(),
		},
		{
			name:             "PLAYGROUND=false, PROVIDER set + registered → enforced-provider auto-select",
			playgroundBuild:  false,
			providerOverride: local.Name(),
			providers:        registered,
			wantRedirect:     true,
			wantCookieValue:  local.Name(),
		},
		{
			name:             "PROVIDER names an unregistered provider → must NOT set bogus cookie that would loop",
			playgroundBuild:  false,
			providerOverride: "Meshery",
			providers:        registered, // does not contain "Meshery"
			wantRedirect:     false,
			wantCookieValue:  "",
		},
		{
			name:             "PLAYGROUND=true + PROVIDER unregistered → must degrade, not loop",
			playgroundBuild:  true,
			providerOverride: "Meshery",
			providers:        registered, // does not contain "Meshery"
			wantRedirect:     false,
			wantCookieValue:  "",
		},
		{
			name:             "typed-nil enforced provider → serve chooser without panic or redirect",
			playgroundBuild:  false,
			providerOverride: "Meshery",
			providers:        map[string]models.Provider{"Meshery": typedNilRemote},
			wantRedirect:     false,
			wantCookieValue:  "",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newTestHandler(t, tc.providers, tc.providerOverride)
			h.config.PlaygroundBuild = tc.playgroundBuild

			req := httptest.NewRequest(http.MethodGet, "/provider", nil)
			rec := httptest.NewRecorder()

			h.ProviderUIHandler(rec, req)

			resp := rec.Result()
			t.Cleanup(func() {
				if err := resp.Body.Close(); err != nil {
					t.Errorf("failed to close response body: %v", err)
				}
			})

			if tc.wantRedirect {
				if resp.StatusCode != http.StatusFound {
					t.Fatalf("want 302 Found, got %d", resp.StatusCode)
				}
				if loc := resp.Header.Get("Location"); loc != "/user/login" {
					t.Errorf("want redirect to /user/login, got %q", loc)
				}
				assertProviderCookieIsRegistered(t, resp, "meshery-provider", tc.providers)

				var got string
				for _, c := range resp.Cookies() {
					if c.Name == "meshery-provider" {
						got = c.Value
					}
				}
				if got != tc.wantCookieValue {
					t.Errorf("want cookie value %q, got %q", tc.wantCookieValue, got)
				}
				return
			}

			// Fallthrough paths: must NOT 302, must NOT set the cookie. The
			// status code itself depends on whether ServeUI finds the static
			// file under ../../provider-ui/out/ — in unit tests we don't
			// require a built provider-ui, so we accept any non-302 response.
			if resp.StatusCode == http.StatusFound {
				t.Fatalf("ProviderUIHandler must not redirect on fallthrough (got 302 to %q) — this is the loop trigger", resp.Header.Get("Location"))
			}
			assertNoProviderCookieSet(t, resp, "meshery-provider")
		})
	}
}

// TestUnregisteredEnforcedProviderLogNamesRealVariables pins the operator fix
// logged when PROVIDER names a provider that is not registered. Operators act on
// this line, so it must name PROVIDER_BASE_URLS, the only source of remote
// registrations, and never PROVIDERS, a variable Meshery does not read.
func TestUnregisteredEnforcedProviderLogNamesRealVariables(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()
	// A remote pinned by PROVIDER whose URL is missing from PROVIDER_BASE_URLS
	// leaves only Local registered.
	registered := map[string]models.Provider{local.Name(): local}

	// TestProviderUIHandler_LoopGuards owns the UI handler's no-redirect,
	// no-cookie fallthrough for this case; the middleware's pass-through with
	// no provider in the context has no other owner, so it is asserted here.
	entryPoints := []struct {
		name  string
		serve func(t *testing.T, h *Handler, w http.ResponseWriter)
	}{
		{
			name: "ProviderUIHandler",
			serve: func(_ *testing.T, h *Handler, w http.ResponseWriter) {
				h.ProviderUIHandler(w, httptest.NewRequest(http.MethodGet, "/provider", nil))
			},
		},
		{
			name: "ProviderMiddleware",
			serve: func(t *testing.T, h *Handler, w http.ResponseWriter) {
				reached := false
				var ctxProvider any
				next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					reached = true
					ctxProvider = r.Context().Value(models.ProviderCtxKey)
				})
				h.ProviderMiddleware(next).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/user", nil))
				if !reached {
					t.Fatal("ProviderMiddleware did not pass the request to the next handler")
				}
				if ctxProvider != nil {
					t.Errorf("ProviderMiddleware put provider %v in the request context; want none for an unregistered PROVIDER", ctxProvider)
				}
			},
		},
	}

	for _, ep := range entryPoints {
		t.Run(ep.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			log, err := logger.New("test", logger.Options{Output: &out, ErrorOutput: &out, LogLevel: int(logrus.ErrorLevel)})
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}
			h := &Handler{
				config: &models.HandlerConfig{
					Providers:          registered,
					ProviderCookieName: "meshery-provider",
				},
				Provider: "Meshery",
				log:      log,
			}

			ep.serve(t, h, httptest.NewRecorder())

			logged := out.String()
			if !strings.Contains(logged, "is not registered") {
				t.Fatalf("%s logged no unregistered-enforced-provider line; got %q", ep.name, logged)
			}
			if !strings.Contains(logged, "PROVIDER_BASE_URLS") {
				t.Errorf("%s must tell the operator to add the remote's URL to PROVIDER_BASE_URLS; got %q", ep.name, logged)
			}
			if regexp.MustCompile(`\bPROVIDERS\b`).MatchString(logged) {
				t.Errorf("%s names PROVIDERS, which Meshery never reads; got %q", ep.name, logged)
			}
		})
	}
}

// TestProviderUIHandler_PreservesQueryStringOnAutoSelect makes sure deep-link
// query params (e.g. ?ref=<base64>) survive the auto-select redirect, which
// is the only path that takes the user to /user/login through this handler.
func TestProviderUIHandler_PreservesQueryStringOnAutoSelect(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()
	providers := map[string]models.Provider{local.Name(): local}
	h := newTestHandler(t, providers, local.Name())

	req := httptest.NewRequest(http.MethodGet, "/provider?ref=L2V4dGVuc2lvbi9tZXNobWFw", nil)
	rec := httptest.NewRecorder()
	h.ProviderUIHandler(rec, req)

	resp := rec.Result()
	t.Cleanup(func() { _ = resp.Body.Close() })

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("want 302 Found, got %d", resp.StatusCode)
	}
	wantLoc := "/user/login?ref=L2V4dGVuc2lvbi9tZXNobWFw"
	if loc := resp.Header.Get("Location"); loc != wantLoc {
		t.Errorf("want %q, got %q", wantLoc, loc)
	}
}

func TestLoginHandler_NoneProviderRedirectsHome(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	providers := map[string]models.Provider{local.Name(): local}
	h := newTestHandler(t, providers, "")

	req := httptest.NewRequest(http.MethodGet, "/user/login?provider=None", nil)
	rec := httptest.NewRecorder()

	h.LoginHandler(rec, req, local, false)

	resp := rec.Result()
	t.Cleanup(func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("failed to close response body: %v", err)
		}
	})

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 Found, got %d", resp.StatusCode)
	}

	loc := resp.Header.Get("Location")
	if loc != "/" {
		t.Errorf("expected redirect to /, got %s", loc)
	}
}

func TestLoginHandler_NoneProviderDeepLink(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	providers := map[string]models.Provider{local.Name(): local}
	h := newTestHandler(t, providers, "")

	// ref is base64-raw-url-encoded "/extension/meshmap"
	req := httptest.NewRequest(http.MethodGet, "/user/login?provider=None&ref=L2V4dGVuc2lvbi9tZXNobWFw", nil)
	rec := httptest.NewRecorder()

	h.LoginHandler(rec, req, local, false)

	resp := rec.Result()
	t.Cleanup(func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("failed to close response body: %v", err)
		}
	})

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 Found, got %d", resp.StatusCode)
	}

	loc := resp.Header.Get("Location")
	if loc != "/extension/meshmap" {
		t.Errorf("expected redirect to /extension/meshmap, got %s", loc)
	}
}

func TestLoginHandler_NoneProviderRejectsOpenRedirect(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	providers := map[string]models.Provider{local.Name(): local}
	h := newTestHandler(t, providers, "")

	cases := []struct {
		name string
		ref  string
	}{
		{"absolute URL", base64.RawURLEncoding.EncodeToString([]byte("https://evil.example/phish"))},
		{"protocol-relative", base64.RawURLEncoding.EncodeToString([]byte("//evil.example/phish"))},
		{"javascript scheme", base64.RawURLEncoding.EncodeToString([]byte("javascript:alert(1)"))},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/user/login?provider=None&ref="+tc.ref, nil)
			rec := httptest.NewRecorder()

			h.LoginHandler(rec, req, local, false)

			resp := rec.Result()
			t.Cleanup(func() {
				if err := resp.Body.Close(); err != nil {
					t.Errorf("failed to close response body: %v", err)
				}
			})

			loc := resp.Header.Get("Location")
			if loc != "/" {
				t.Errorf("expected redirect to / for unsafe ref, got %s", loc)
			}
		})
	}
}

func TestLoginHandler_NoneProviderFromMiddleware(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	providers := map[string]models.Provider{local.Name(): local}
	h := newTestHandler(t, providers, "")

	req := httptest.NewRequest(http.MethodGet, "/api/some/endpoint", nil)
	rec := httptest.NewRecorder()

	// fromMiddleWare=true: simulates AuthMiddleware intercepting an API request
	h.LoginHandler(rec, req, local, true)

	resp := rec.Result()
	t.Cleanup(func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("failed to close response body: %v", err)
		}
	})

	// Should be a no-op pass-through (200 with no body), not a redirect
	if resp.StatusCode == http.StatusFound {
		t.Fatalf("expected no redirect from middleware path, got 302 to %s", resp.Header.Get("Location"))
	}
}

// TestDeleteMeshSyncResource verifies DeleteMeshSyncResource handling across migrated, unmigrated, missing, and invalid-ID scenarios.
func TestDeleteMeshSyncResource(t *testing.T) {
	handler := newTestHandler(t, map[string]models.Provider{}, "")
	validUUID := "11111111-1111-1111-1111-111111111111"

	tests := []struct {
		name                 string
		resourceID           string
		seedResource         bool
		migrateResourceTable bool
		expectedStatus       int
		expectedContentType  string
		expectedBody         string
	}{
		{
			name:                 "given resource table migrated and resource exists when DeleteMeshSyncResource then return status 200 and deleted true",
			resourceID:           validUUID,
			seedResource:         true,
			migrateResourceTable: true,
			expectedStatus:       http.StatusOK,
			expectedContentType:  "application/json",
			expectedBody:         `"deleted":true`,
		},
		{
			name:                 "given resource table migrated but resource does not exist when DeleteMeshSyncResource then return status 404",
			resourceID:           validUUID,
			seedResource:         false,
			migrateResourceTable: true,
			expectedStatus:       http.StatusNotFound,
			expectedContentType:  "application/json",
			expectedBody:         "meshery-server-",
		},
		{
			name:                 "given invalid uuid when DeleteMeshSyncResource then return status 400",
			resourceID:           "not-a-uuid",
			seedResource:         false,
			migrateResourceTable: true,
			expectedStatus:       http.StatusBadRequest,
			expectedContentType:  "application/json",
			expectedBody:         "meshery-server-",
		},
		{
			name:                 "given resource table not migrated when DeleteMeshSyncResource then return status 500 and failed to delete",
			resourceID:           validUUID,
			seedResource:         false,
			migrateResourceTable: false,
			expectedStatus:       http.StatusInternalServerError,
			expectedContentType:  "application/json",
			// Error response now carries the MeshKit envelope; match on the
			// error code emitted by ErrFailToDelete so the assertion is
			// stable across short-description wording changes.
			expectedBody: "meshery-server-",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				if strings.Contains(err.Error(), "go-sqlite3 requires cgo") {
					t.Skip("skipping SQLite test: go-sqlite3 requires cgo (disabled on this platform)")
				}
				t.Fatalf("failed to create in-memory database: %v", err)
			}

			if tt.migrateResourceTable {
				// Migrate the MeshSync tables together, as the server does
				// (models.SystemDatabaseModels): a delete also removes the
				// resource's spec, status, object meta and key-value rows.
				if err := db.AutoMigrate(
					&model.KubernetesResource{},
					&model.KubernetesResourceObjectMeta{},
					&model.KubernetesResourceSpec{},
					&model.KubernetesResourceStatus{},
					&model.KubernetesKeyValue{},
				); err != nil {
					t.Fatalf("failed to migrate meshsync tables: %v", err)
				}
				if tt.seedResource {
					if err := db.Table("kubernetes_resources").Create(&model.KubernetesResource{ID: tt.resourceID}).Error; err != nil {
						t.Fatalf("failed to seed resource: %v", err)
					}
				}
			}

			provider := &models.DefaultLocalProvider{}
			provider.Initialize()
			provider.GenericPersister = &database.Handler{DB: db}

			req := httptest.NewRequest(http.MethodDelete, "/api/system/meshsync/resources/"+tt.resourceID, nil)
			req = mux.SetURLVars(req, map[string]string{"id": tt.resourceID})
			rw := httptest.NewRecorder()

			handler.DeleteMeshSyncResource(rw, req, nil, nil, provider)

			if rw.Code != tt.expectedStatus {
				t.Fatalf("expected status %d, got %d", tt.expectedStatus, rw.Code)
			}

			if contentType := rw.Header().Get("Content-Type"); !strings.HasPrefix(contentType, tt.expectedContentType) {
				t.Fatalf("expected content type prefix %q, got %q", tt.expectedContentType, contentType)
			}

			// Success path decodes the deleted envelope; error path asserts
			// the MeshKit JSON error envelope contains the expected substring.
			if tt.expectedStatus == http.StatusOK {
				var response struct {
					Deleted bool `json:"deleted"`
				}

				if err := json.NewDecoder(rw.Body).Decode(&response); err != nil {
					t.Fatalf("failed to decode json response: %v", err)
				}

				if !response.Deleted {
					t.Fatal("expected 'deleted' field to be true")
				}
			} else {
				if body := rw.Body.String(); !strings.Contains(body, tt.expectedBody) {
					t.Fatalf("expected body to contain %q, got %q", tt.expectedBody, body)
				}
			}
		})
	}
}

func TestProviderHandler_EnforcedRemoteIgnoresLocalSwitch(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()
	remote := &models.RemoteProvider{RemoteProviderURL: "https://cloud.meshery.io"}
	remote.Initialize()
	remote.SetProviderProperties(models.ProviderProperties{
		ProviderName: "Meshery",
		ProviderType: models.RemoteProviderType,
		ProviderURL:  remote.RemoteProviderURL,
	})

	providers := map[string]models.Provider{
		local.Name(): local,
		"Meshery":    remote,
	}
	h := newTestHandler(t, providers, "Meshery")

	req := httptest.NewRequest(http.MethodGet, "/api/provider?provider=Local", nil)
	rec := httptest.NewRecorder()
	h.ProviderHandler(rec, req)

	resp := rec.Result()
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302, got %d", resp.StatusCode)
	}
	var cookieVal string
	for _, c := range resp.Cookies() {
		if c.Name == "meshery-provider" {
			cookieVal = c.Value
		}
	}
	if cookieVal != "Meshery" {
		t.Fatalf("cookie = %q, want Meshery (Local switch must be ignored)", cookieVal)
	}
}

func TestProvidersHandler_EnforcedRemoteOmitsLocal(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()
	remote := &models.RemoteProvider{RemoteProviderURL: "https://cloud.meshery.io"}
	remote.Initialize()
	remote.SetProviderProperties(models.ProviderProperties{
		ProviderName: "Meshery",
		ProviderType: models.RemoteProviderType,
		ProviderURL:  remote.RemoteProviderURL,
	})

	providers := map[string]models.Provider{
		local.Name(): local,
		"Meshery":    remote,
	}
	h := newTestHandler(t, providers, "Meshery")

	req := httptest.NewRequest(http.MethodGet, "/api/providers", nil)
	rec := httptest.NewRecorder()
	h.ProvidersHandler(rec, req)

	var got map[string]models.ProviderProperties
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := got[models.LocalProviderName]; ok {
		t.Fatal("Local must not appear in /api/providers when a remote is enforced")
	}
	if _, ok := got["Meshery"]; !ok {
		t.Fatalf("expected Meshery in /api/providers, got keys %v", keysOfProps(got))
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
}

func TestProviderHandler_RekeyedURLProviderSelection(t *testing.T) {
	teamA := &models.RemoteProvider{RemoteProviderURL: "https://cloud.example.com/team-a"}
	teamA.Initialize()
	teamB := &models.RemoteProvider{RemoteProviderURL: "https://cloud.example.com/team-b"}
	teamB.Initialize()

	providers := map[string]models.Provider{
		"https://cloud.example.com/team-a": teamA,
		"cloud.example.com":                teamB,
	}
	h := newTestHandler(t, providers, "")

	req := httptest.NewRequest(http.MethodGet, "/api/provider?provider=https%3A%2F%2Fcloud.example.com%2Fteam-a", nil)
	rec := httptest.NewRecorder()
	h.ProviderHandler(rec, req)

	resp := rec.Result()
	t.Cleanup(func() { _ = resp.Body.Close() })

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 Found, got %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/user/login?provider=https%3A%2F%2Fcloud.example.com%2Fteam-a" {
		t.Fatalf("expected redirect to /user/login with encoded provider query, got %q", loc)
	}

	var cookieVal string
	for _, c := range resp.Cookies() {
		if c.Name == "meshery-provider" {
			cookieVal = c.Value
			break
		}
	}
	if cookieVal != "https%3A%2F%2Fcloud.example.com%2Fteam-a" {
		t.Fatalf("meshery-provider cookie = %q, want %q", cookieVal, "https%3A%2F%2Fcloud.example.com%2Fteam-a")
	}
}

func keysOfProps(m map[string]models.ProviderProperties) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestProvidersHandler_SkipsTypedNilProvider(t *testing.T) {
	local := &models.DefaultLocalProvider{}
	local.Initialize()
	var typedNilRemote *models.RemoteProvider

	providers := map[string]models.Provider{
		local.Name(): local,
		"Meshery":    typedNilRemote,
	}
	h := newTestHandler(t, providers, "")

	req := httptest.NewRequest(http.MethodGet, "/api/providers", nil)
	rec := httptest.NewRecorder()
	h.ProvidersHandler(rec, req)

	var got map[string]models.ProviderProperties
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := got[models.LocalProviderName]; !ok {
		t.Fatalf("expected Local in /api/providers, got keys %v", keysOfProps(got))
	}
	if _, ok := got["Meshery"]; ok {
		t.Fatal("typed-nil provider must not appear in /api/providers")
	}
}
