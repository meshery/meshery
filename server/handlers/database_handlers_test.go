package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	system "github.com/meshery/schemas/models/v1beta1/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newSystemDatabaseTestDB(t *testing.T) *database.Handler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		if strings.Contains(err.Error(), "requires cgo") {
			t.Skip("skipping database test: sqlite requires cgo")
		}
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	if err := db.Exec("CREATE TABLE test_zebra (id int)").Error; err != nil {
		t.Fatalf("failed to create test_zebra table: %v", err)
	}
	if err := db.Exec("CREATE TABLE test_apple (id int)").Error; err != nil {
		t.Fatalf("failed to create test_apple table: %v", err)
	}
	if err := db.Exec("CREATE TABLE test_mango (id int)").Error; err != nil {
		t.Fatalf("failed to create test_mango table: %v", err)
	}

	return &database.Handler{DB: db, Mutex: &sync.Mutex{}}
}

func TestGetSystemDatabase_Ordering(t *testing.T) {
	dbHandler := newSystemDatabaseTestDB(t)
	h := &Handler{
		config:    &models.HandlerConfig{},
		log:       newTestLogger(t),
		dbHandler: dbHandler,
	}

	tests := []struct {
		name          string
		query         string
		expectedOrder []string
		assertOrder   bool
	}{
		{
			name:          "Separate REST ascending format",
			query:         "?order=name&sort=asc&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   true,
		},
		{
			name:          "Separate REST descending format",
			query:         "?order=name&sort=desc&search=test_",
			expectedOrder: []string{"test_zebra", "test_mango", "test_apple"},
			assertOrder:   true,
		},
		{
			name:          "Separate REST uppercase descending format",
			query:         "?order=name&sort=DESC&search=test_",
			expectedOrder: []string{"test_zebra", "test_mango", "test_apple"},
			assertOrder:   true,
		},
		{
			name:          "Separate REST mixed-case descending format",
			query:         "?order=name&sort=Desc&search=test_",
			expectedOrder: []string{"test_zebra", "test_mango", "test_apple"},
			assertOrder:   true,
		},
		{
			name:          "Separate REST descending format trims whitespace",
			query:         "?order=name&sort=%20DESC%20&search=test_",
			expectedOrder: []string{"test_zebra", "test_mango", "test_apple"},
			assertOrder:   true,
		},
		{
			name:          "Separate REST descending format trims column whitespace",
			query:         "?order=%20name%20&sort=desc&search=test_",
			expectedOrder: []string{"test_zebra", "test_mango", "test_apple"},
			assertOrder:   true,
		},
		{
			name:          "Bare column with omitted sort defaults to ascending",
			query:         "?order=name&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   true,
		},
		{
			name:          "UI compound ascending format",
			query:         "?order=name%20asc&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   true,
		},
		{
			name:          "UI compound descending format",
			query:         "?order=name%20desc&search=test_",
			expectedOrder: []string{"test_zebra", "test_mango", "test_apple"},
			assertOrder:   true,
		},
		{
			name:          "UI compound format trims surrounding whitespace",
			query:         "?order=%20name%20desc%20&search=test_",
			expectedOrder: []string{"test_zebra", "test_mango", "test_apple"},
			assertOrder:   true,
		},
		{
			name:          "Compound descending with separate sort=desc supplied",
			query:         "?order=name%20desc&sort=desc&search=test_",
			expectedOrder: []string{"test_zebra", "test_mango", "test_apple"},
			assertOrder:   true,
		},
		{
			name:          "Compound descending with conflicting separate sort=asc (compound precedence)",
			query:         "?order=name%20desc&sort=asc&search=test_",
			expectedOrder: []string{"test_zebra", "test_mango", "test_apple"},
			assertOrder:   true,
		},
		{
			name:          "Invalid direction defaults to ascending",
			query:         "?order=name&sort=invalid_dir&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   true,
		},
		{
			name:          "Invalid column falls back safely without error",
			query:         "?order=invalid_col&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   false,
		},
		{
			name:          "Non-existent created_at column falls back safely without error",
			query:         "?order=created_at&sort=desc&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   false,
		},
		{
			name:          "Non-existent updated_at column falls back safely without error",
			query:         "?order=updated_at&sort=desc&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   false,
		},
		{
			name:          "Uppercase direction handling in compound format",
			query:         "?order=name%20DESC&search=test_",
			expectedOrder: []string{"test_zebra", "test_mango", "test_apple"},
			assertOrder:   true,
		},
		{
			name:          "Empty order parameter falls back safely without error",
			query:         "?order=&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   false,
		},
		{
			name:          "Empty direction parameter defaults to ascending",
			query:         "?order=name&sort=&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   true,
		},
		{
			name:          "Multiple spaces in compound input falls back safely without error",
			query:         "?order=name%20%20desc&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   false,
		},
		{
			name:          "SQL-injection-style column input is rejected safely",
			query:         "?order=name;DROP%20TABLE%20test_apple;--&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   false,
		},
		{
			name:          "SQL-injection-style direction input is rejected or sanitized safely",
			query:         "?order=name%20desc;DROP%20TABLE%20test_apple;--&search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   false,
		},
		{
			name:          "Omitted order parameter returns tables safely",
			query:         "?search=test_",
			expectedOrder: []string{"test_apple", "test_mango", "test_zebra"},
			assertOrder:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/system/database"+tc.query, nil)
			rw := httptest.NewRecorder()

			h.GetSystemDatabase(rw, req, nil, nil, nil)

			require.Equal(t, http.StatusOK, rw.Code, rw.Body.String())

			var summary system.SystemDatabaseSummary
			err := json.Unmarshal(rw.Body.Bytes(), &summary)
			require.NoError(t, err, "response body must be valid JSON")

			var tableNames []string
			for _, tbl := range summary.Tables {
				tableNames = append(tableNames, tbl.Name)
			}

			if tc.assertOrder {
				assert.Equal(t, tc.expectedOrder, tableNames, "table names order mismatch for query %s", tc.query)
			} else {
				assert.ElementsMatch(t, tc.expectedOrder, tableNames, "tables must be present for query %s", tc.query)
			}
		})
	}
}

// TestGetSystemDatabase_PageSizeReportsReturnedTables is the regression
// test for pageSize misreporting the size of the returned page: with
// pageSize=all the handler reported 0 (the no-limit sentinel), and on a
// partial last page or with an oversized pageSize it reported the
// requested limit instead of the number of tables actually returned.
// pageSize must always equal len(tables) in the response.
func TestGetSystemDatabase_PageSizeReportsReturnedTables(t *testing.T) {
	h := &Handler{
		config:    &models.HandlerConfig{},
		log:       newTestLogger(t),
		dbHandler: newSystemDatabaseTestDB(t),
	}

	tests := []struct {
		name             string
		query            string
		expectedTables   int
		expectedPageSize int
	}{
		{
			name:             "pageSize=all reports every returned table, not 0",
			query:            "?search=test_&pageSize=all",
			expectedTables:   3,
			expectedPageSize: 3,
		},
		{
			name:             "oversized pageSize reports tables returned, not the requested limit",
			query:            "?search=test_&pageSize=25",
			expectedTables:   3,
			expectedPageSize: 3,
		},
		{
			name:             "partial last page reports remaining tables",
			query:            "?search=test_&page=1&pageSize=2",
			expectedTables:   1,
			expectedPageSize: 1,
		},
		{
			name:             "full page still reports the requested page size",
			query:            "?search=test_&page=0&pageSize=2",
			expectedTables:   2,
			expectedPageSize: 2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/system/database"+tc.query, nil)
			rw := httptest.NewRecorder()

			h.GetSystemDatabase(rw, req, nil, nil, nil)

			require.Equal(t, http.StatusOK, rw.Code, rw.Body.String())

			var summary system.SystemDatabaseSummary
			require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &summary))

			assert.Len(t, summary.Tables, tc.expectedTables)
			assert.Equal(t, tc.expectedPageSize, summary.PageSize,
				"pageSize must equal the number of tables returned for query %s", tc.query)
			assert.Equal(t, len(summary.Tables), summary.PageSize)
			assert.Equal(t, 3, summary.TotalTables)
		})
	}
}

// resetAuthProvider is a remote provider for the reset authorization tests.
// It records whether the handler reached the database persister, so a denied
// reset can be shown never to have touched the database.
type resetAuthProvider struct {
	*models.DefaultLocalProvider
	persisterCalled bool
}

func (p *resetAuthProvider) GetProviderType() models.ProviderType {
	return models.RemoteProviderType
}

func (p *resetAuthProvider) GetGenericPersister() *database.Handler {
	p.persisterCalled = true
	return nil
}

// resetTestUser builds a user the way the remote provider returns one, from
// its wire shape, so the organization/role nesting under test is the one
// SessionInjectorMiddleware actually hands the handler.
func resetTestUser(t *testing.T, wire string) *models.User {
	t.Helper()
	var user models.User
	require.NoError(t, json.Unmarshal([]byte(wire), &user))
	return &user
}

// TestResetSystemDatabase_NonAdminIsForbidden is the regression test for any
// authenticated member being able to reset the system database: the route
// only required authentication, and the handler never looked at the caller,
// so a plain member could drop every system table. A non-admin must now get
// 403 before the database is reached at all.
func TestResetSystemDatabase_NonAdminIsForbidden(t *testing.T) {
	tests := []struct {
		name string
		user *models.User
	}{
		{
			name: "plain member",
			user: resetTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["user"]}]}}`),
		},
		{
			name: "team admin is not an org or provider admin",
			user: resetTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["team admin"]}]}}`),
		},
		{
			name: "workspace admin is not an org or provider admin",
			user: resetTestUser(t, `{"roleNames":["workspace admin"],"organizations":{"organizationsWithRoles":[{"roleNames":["workspace admin"]}]}}`),
		},
		{
			name: "no roles measured",
			user: resetTestUser(t, `{}`),
		},
		{
			name: "nil user",
			user: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t)}
			provider := &resetAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			req := httptest.NewRequest(http.MethodDelete, "/api/system/database/reset", nil)
			rec := httptest.NewRecorder()

			h.ResetSystemDatabase(rec, req, nil, tc.user, provider)

			require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
			assert.Equal(t, ErrResetForbiddenCode, decodeErrorBody(t, rec.Body.Bytes()).Code)
			assert.False(t, provider.persisterCalled, "a denied reset must not reach the database")
		})
	}
}

// TestResetSystemDatabase_NilProviderIsForbidden pins the fail-closed nil
// case: without a provider there is no local-provider exemption to claim and
// no role to trust, so the reset is refused rather than attempted.
func TestResetSystemDatabase_NilProviderIsForbidden(t *testing.T) {
	h := &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t)}
	user := resetTestUser(t, `{"roleNames":["admin"]}`)
	req := httptest.NewRequest(http.MethodDelete, "/api/system/database/reset", nil)
	rec := httptest.NewRecorder()

	h.ResetSystemDatabase(rec, req, nil, user, nil)

	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	assert.Equal(t, ErrResetForbiddenCode, decodeErrorBody(t, rec.Body.Bytes()).Code)
}

// TestCanResetSystemDatabase covers who may reset: Provider Admin and Org
// Admin, globally or in any one organization, plus the single-user local
// provider. The allowed cases are asserted on the authorization decision
// itself rather than by driving the handler, so the test never performs a
// reset.
func TestCanResetSystemDatabase(t *testing.T) {
	remote := &resetAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	tests := []struct {
		name     string
		user     *models.User
		provider models.Provider
		want     bool
	}{
		{
			name:     "global admin role is provider admin",
			user:     resetTestUser(t, `{"roleNames":["admin"]}`),
			provider: remote,
			want:     true,
		},
		{
			name:     "provider admin role",
			user:     resetTestUser(t, `{"roleNames":["Provider Admin"]}`),
			provider: remote,
			want:     true,
		},
		{
			name:     "org admin in one organization",
			user:     resetTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["user"]},{"roleNames":["org admin"]}]}}`),
			provider: remote,
			want:     true,
		},
		{
			name:     "organization admin role name is normalized",
			user:     resetTestUser(t, `{"organizations":{"organizationsWithRoles":[{"roleNames":[" Organization-Admin "]}]}}`),
			provider: remote,
			want:     true,
		},
		{
			name:     "plain member",
			user:     resetTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["user"]}]}}`),
			provider: remote,
			want:     false,
		},
		{
			name:     "organization memberships not measured",
			user:     resetTestUser(t, `{"roleNames":["user"],"organizations":{}}`),
			provider: remote,
			want:     false,
		},
		{
			name:     "no organization memberships",
			user:     resetTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[]}}`),
			provider: remote,
			want:     false,
		},
		{
			name:     "nil user on a remote provider",
			user:     nil,
			provider: remote,
			want:     false,
		},
		{
			name:     "nil provider",
			user:     resetTestUser(t, `{"roleNames":["admin"]}`),
			provider: nil,
			want:     false,
		},
		{
			name:     "local provider is exempt",
			user:     resetTestUser(t, `{}`),
			provider: local,
			want:     true,
		},
		{
			name:     "local provider is exempt without a user",
			user:     nil,
			provider: local,
			want:     true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, CanResetSystemDatabase(tc.user, tc.provider))
		})
	}
}

// TestCanFlushMeshSyncData covers who may flush a cluster's MeshSync data:
// Workspace Admin, Org Admin, and Provider Admin - the Flush Meshsync data
// permission key's role set - plus the single-user local provider. The
// workspace-admin case is the one that distinguishes flush from reset:
// a workspace admin may flush but must not reset the system database.
func TestCanFlushMeshSyncData(t *testing.T) {
	remote := &resetAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	local := &models.DefaultLocalProvider{}
	local.Initialize()

	tests := []struct {
		name     string
		user     *models.User
		provider models.Provider
		want     bool
	}{
		{
			name:     "workspace admin in one organization",
			user:     resetTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["workspace admin"]}]}}`),
			provider: remote,
			want:     true,
		},
		{
			name:     "workspace admin role name is normalized",
			user:     resetTestUser(t, `{"roleNames":[" Workspace-Admin "]}`),
			provider: remote,
			want:     true,
		},
		{
			name:     "org admin",
			user:     resetTestUser(t, `{"organizations":{"organizationsWithRoles":[{"roleNames":["organization admin"]}]}}`),
			provider: remote,
			want:     true,
		},
		{
			name:     "global admin role is provider admin",
			user:     resetTestUser(t, `{"roleNames":["admin"]}`),
			provider: remote,
			want:     true,
		},
		{
			name:     "team admin is not a workspace, org, or provider admin",
			user:     resetTestUser(t, `{"roleNames":["team admin"],"organizations":{"organizationsWithRoles":[{"roleNames":["team admin"]}]}}`),
			provider: remote,
			want:     false,
		},
		{
			name:     "academy admin is not a workspace, org, or provider admin",
			user:     resetTestUser(t, `{"roleNames":["academy admin"]}`),
			provider: remote,
			want:     false,
		},
		{
			name:     "plain member",
			user:     resetTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["user"]}]}}`),
			provider: remote,
			want:     false,
		},
		{
			name:     "organization memberships not measured",
			user:     resetTestUser(t, `{"roleNames":["user"],"organizations":{}}`),
			provider: remote,
			want:     false,
		},
		{
			name:     "nil user on a remote provider",
			user:     nil,
			provider: remote,
			want:     false,
		},
		{
			name:     "nil provider",
			user:     resetTestUser(t, `{"roleNames":["workspace admin"]}`),
			provider: nil,
			want:     false,
		},
		{
			name:     "local provider is exempt",
			user:     resetTestUser(t, `{}`),
			provider: local,
			want:     true,
		},
		{
			name:     "local provider is exempt without a user",
			user:     nil,
			provider: local,
			want:     true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, CanFlushMeshSyncData(tc.user, tc.provider))
		})
	}

	workspaceAdmin := resetTestUser(t, `{"roleNames":["workspace admin"]}`)
	assert.True(t, CanFlushMeshSyncData(workspaceAdmin, remote), "workspace admin may flush")
	assert.False(t, CanResetSystemDatabase(workspaceAdmin, remote), "workspace admin must not reset the system database")
}

// embeddedNilProvider embeds a nil models.Provider interface, so any method
// call on it panics - the shape resolver test stubs take. Authorization
// must fail closed on it rather than crash.
type embeddedNilProvider struct {
	models.Provider
}

func TestAdminActionPredicates_PanickingProviderFailsClosed(t *testing.T) {
	admin := resetTestUser(t, `{"roleNames":["admin"]}`)
	provider := &embeddedNilProvider{}

	assert.NotPanics(t, func() {
		assert.False(t, CanResetSystemDatabase(admin, provider))
		assert.False(t, CanFlushMeshSyncData(admin, provider))
	})

	var typedNilLocal *models.DefaultLocalProvider
	assert.False(t, CanResetSystemDatabase(admin, typedNilLocal), "typed-nil local provider is not exempt")
	assert.False(t, CanFlushMeshSyncData(admin, typedNilLocal), "typed-nil local provider is not exempt")
}

func TestGetSystemDatabase_NilGuards(t *testing.T) {
	t.Run("nil handler receiver returns 500 without panicking", func(t *testing.T) {
		var h *Handler
		req := httptest.NewRequest(http.MethodGet, "/api/system/database", nil)
		w := httptest.NewRecorder()

		h.GetSystemDatabase(w, req, nil, nil, nil)

		if w.Code != http.StatusInternalServerError {
			t.Fatalf("Expected status %d, got %d", http.StatusInternalServerError, w.Code)
		}
	})

	t.Run("nil dbHandler returns 500 without panicking", func(t *testing.T) {
		h := &Handler{}
		req := httptest.NewRequest(http.MethodGet, "/api/system/database", nil)
		w := httptest.NewRecorder()

		h.GetSystemDatabase(w, req, nil, nil, nil)

		if w.Code != http.StatusInternalServerError {
			t.Fatalf("Expected status %d, got %d", http.StatusInternalServerError, w.Code)
		}
	})

	t.Run("nil dbHandler.DB returns 500 without panicking", func(t *testing.T) {
		h := &Handler{dbHandler: &database.Handler{}}
		req := httptest.NewRequest(http.MethodGet, "/api/system/database", nil)
		w := httptest.NewRecorder()

		h.GetSystemDatabase(w, req, nil, nil, nil)

		if w.Code != http.StatusInternalServerError {
			t.Fatalf("Expected status %d, got %d", http.StatusInternalServerError, w.Code)
		}
	})

	t.Run("nil request returns 400 without panicking", func(t *testing.T) {
		h := &Handler{dbHandler: newSystemDatabaseTestDB(t)}
		w := httptest.NewRecorder()

		h.GetSystemDatabase(w, nil, nil, nil, nil)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})

	t.Run("request with nil URL returns 400 without panicking", func(t *testing.T) {
		h := &Handler{dbHandler: newSystemDatabaseTestDB(t)}
		w := httptest.NewRecorder()

		h.GetSystemDatabase(w, &http.Request{}, nil, nil, nil)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})

	t.Run("nil logger with failing ResponseWriter does not panic", func(t *testing.T) {
		h := &Handler{dbHandler: newSystemDatabaseTestDB(t)}
		req := httptest.NewRequest(http.MethodGet, "/api/system/database", nil)
		w := &failingDBResponseWriter{header: make(http.Header)}

		h.GetSystemDatabase(w, req, nil, nil, nil)

		if w.writes < 1 {
			t.Fatalf("Expected handler to attempt writing the response body at least once, got %d writes", w.writes)
		}
	})
}

type failingDBResponseWriter struct {
	header http.Header
	writes int
}

func (f *failingDBResponseWriter) Header() http.Header {
	return f.header
}

func (f *failingDBResponseWriter) WriteHeader(int) {}

func (f *failingDBResponseWriter) Write(_ []byte) (int, error) {
	f.writes++
	return 0, http.ErrHandlerTimeout
}
