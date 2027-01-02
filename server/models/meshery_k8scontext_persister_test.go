package models

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// newK8sContextPersister returns a persister backed by an in-memory SQLite database,
// with the k8s_contexts table migrated only when migrate is true.
func newK8sContextPersister(t *testing.T, migrate bool) *MesheryK8sContextPersister {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to create in-memory database: %v", err)
	}
	// Each pooled connection to ":memory:" gets its own empty database.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to access underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if migrate {
		if err := db.AutoMigrate(&K8sContext{}); err != nil {
			t.Fatalf("failed to migrate k8s contexts: %v", err)
		}
	}
	return &MesheryK8sContextPersister{DB: &database.Handler{DB: db}}
}

// TestGetMesheryK8sContexts_ReturnsPage verifies case-insensitive search, ordering,
// pagination and the total count on a successful read.
func TestGetMesheryK8sContexts_ReturnsPage(t *testing.T) {
	persister := newK8sContextPersister(t, true)
	for _, c := range []K8sContext{{ID: "1", Name: "alpha"}, {ID: "2", Name: "beta"}, {ID: "3", Name: "alphabet"}} {
		if err := persister.DB.Create(&c).Error; err != nil {
			t.Fatalf("failed to seed context %s: %v", c.Name, err)
		}
	}

	resp, err := persister.GetMesheryK8sContexts("ALPHA", "name asc", 0, 1)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	var page MesheryK8sContextPage
	if err := json.Unmarshal(resp, &page); err != nil {
		t.Fatalf("failed to decode page: %v", err)
	}
	if page.TotalCount != 2 {
		t.Fatalf("expected total count 2, got %d", page.TotalCount)
	}
	if len(page.Contexts) != 1 || page.Contexts[0].Name != "alpha" {
		t.Fatalf("expected only context alpha on the page, got %+v", page.Contexts)
	}
}

// TestGetMesheryK8sContexts_PropagatesCountError verifies that a failed Count, here a
// missing table, is returned as ErrDBRead with no response body.
func TestGetMesheryK8sContexts_PropagatesCountError(t *testing.T) {
	persister := newK8sContextPersister(t, false)

	resp, err := persister.GetMesheryK8sContexts("", "", 0, 10)
	if err == nil {
		t.Fatalf("expected an error, got response %s", resp)
	}
	if resp != nil {
		t.Fatalf("expected no response body, got %s", resp)
	}
	if code := meshkiterrors.GetCode(err); code != ErrDBReadCode {
		t.Fatalf("expected error code %s, got %s", ErrDBReadCode, code)
	}
}

// TestGetMesheryK8sContexts_PropagatesFindError verifies that a failed Find, here a row
// whose auth column cannot be decoded, is returned as ErrDBRead with no response body.
func TestGetMesheryK8sContexts_PropagatesFindError(t *testing.T) {
	persister := newK8sContextPersister(t, true)
	// COUNT never decodes a row, so an undecodable column fails only in Find.
	if err := persister.DB.Exec(`INSERT INTO k8s_contexts (id, name, auth) VALUES ('1', 'corrupt', 'not-json')`).Error; err != nil {
		t.Fatalf("failed to seed corrupt context: %v", err)
	}

	resp, err := persister.GetMesheryK8sContexts("", "", 0, 10)
	if err == nil {
		t.Fatalf("expected an error, got response %s", resp)
	}
	if resp != nil {
		t.Fatalf("expected no response body, got %s", resp)
	}
	if code := meshkiterrors.GetCode(err); code != ErrDBReadCode {
		t.Fatalf("expected error code %s, got %s", ErrDBReadCode, code)
	}
	if !strings.Contains(err.Error(), "Unable to read data") {
		t.Fatalf("expected a read error, got %v", err)
	}
}

// TestGetMesheryK8sContextsWithStatus_FiltersByConnectionStatus verifies that
// GetMesheryK8sContextsWithStatus filters contexts by their associated connection status.
func TestGetMesheryK8sContextsWithStatus_FiltersByConnectionStatus(t *testing.T) {
	persister := newK8sContextPersister(t, true)
	if err := persister.DB.AutoMigrate(&connections.Connection{}); err != nil {
		t.Fatalf("failed to migrate connections: %v", err)
	}

	conn1ID := "11111111-1111-1111-1111-111111111111"
	conn2ID := "22222222-2222-2222-2222-222222222222"

	c1 := connections.Connection{ID: uuid.FromStringOrNil(conn1ID), Status: connections.CONNECTED}
	c2 := connections.Connection{ID: uuid.FromStringOrNil(conn2ID), Status: connections.DISCONNECTED}

	if err := persister.DB.Create(&c1).Error; err != nil {
		t.Fatalf("failed to seed connection 1: %v", err)
	}
	if err := persister.DB.Create(&c2).Error; err != nil {
		t.Fatalf("failed to seed connection 2: %v", err)
	}

	ctx1 := K8sContext{ID: "ctx-1", Name: "cluster-connected", ConnectionID: conn1ID}
	ctx2 := K8sContext{ID: "ctx-2", Name: "cluster-disconnected", ConnectionID: conn2ID}

	if err := persister.DB.Create(&ctx1).Error; err != nil {
		t.Fatalf("failed to seed context 1: %v", err)
	}
	if err := persister.DB.Create(&ctx2).Error; err != nil {
		t.Fatalf("failed to seed context 2: %v", err)
	}

	// Status = CONNECTED
	resp, err := persister.GetMesheryK8sContextsWithStatus("", "", 0, 10, string(connections.CONNECTED))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	var page MesheryK8sContextPage
	if err := json.Unmarshal(resp, &page); err != nil {
		t.Fatalf("failed to decode page: %v", err)
	}
	if page.TotalCount != 1 || len(page.Contexts) != 1 {
		t.Fatalf("expected 1 connected context, got total %d, contexts %d", page.TotalCount, len(page.Contexts))
	}
	if page.Contexts[0].ID != "ctx-1" {
		t.Errorf("expected ctx-1, got %s", page.Contexts[0].ID)
	}

	// Status = "" (all)
	respAll, err := persister.GetMesheryK8sContexts("", "", 0, 10)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	var pageAll MesheryK8sContextPage
	if err := json.Unmarshal(respAll, &pageAll); err != nil {
		t.Fatalf("failed to decode page: %v", err)
	}
	if pageAll.TotalCount != 2 {
		t.Fatalf("expected 2 total contexts without status filter, got %d", pageAll.TotalCount)
	}

	// Status = CONNECTED + Search = "connected" + Order = "name asc"
	respSearch, err := persister.GetMesheryK8sContextsWithStatus("connected", "name asc", 0, 10, string(connections.CONNECTED))
	if err != nil {
		t.Fatalf("expected no error for search with status and order, got %v", err)
	}
	var pageSearch MesheryK8sContextPage
	if err := json.Unmarshal(respSearch, &pageSearch); err != nil {
		t.Fatalf("failed to decode page: %v", err)
	}
	if pageSearch.TotalCount != 1 || len(pageSearch.Contexts) != 1 {
		t.Fatalf("expected 1 context matching search and status, got total %d, contexts %d", pageSearch.TotalCount, len(pageSearch.Contexts))
	}
	if pageSearch.Contexts[0].ID != "ctx-1" {
		t.Errorf("expected ctx-1, got %s", pageSearch.Contexts[0].ID)
	}
}

// TestMesheryK8sContextPersister_GuardsNilDB verifies that nil persisters or
// persisters with a nil database handler return ErrDBConnection instead of panicking.
func TestMesheryK8sContextPersister_GuardsNilDB(t *testing.T) {
	cases := []struct {
		name      string
		persister *MesheryK8sContextPersister
	}{
		{name: "nil receiver", persister: nil},
		{name: "nil handler", persister: &MesheryK8sContextPersister{}},
		{name: "nil gorm DB", persister: &MesheryK8sContextPersister{DB: &database.Handler{}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.persister.GetMesheryK8sContexts("", "", 0, 10); meshkiterrors.GetCode(err) != ErrDBConnectionCode {
				t.Fatalf("GetMesheryK8sContexts: expected %s, got %v", ErrDBConnectionCode, err)
			}
			if _, err := tc.persister.GetMesheryK8sContextsWithStatus("", "", 0, 10, ""); meshkiterrors.GetCode(err) != ErrDBConnectionCode {
				t.Fatalf("GetMesheryK8sContextsWithStatus: expected %s, got %v", ErrDBConnectionCode, err)
			}
			if _, err := tc.persister.SaveMesheryK8sContext(K8sContext{ID: "ctx-1"}); meshkiterrors.GetCode(err) != ErrDBConnectionCode {
				t.Fatalf("SaveMesheryK8sContext: expected %s, got %v", ErrDBConnectionCode, err)
			}
			if _, err := tc.persister.GetMesheryK8sContext("ctx-1"); meshkiterrors.GetCode(err) != ErrDBConnectionCode {
				t.Fatalf("GetMesheryK8sContext: expected %s, got %v", ErrDBConnectionCode, err)
			}
		})
	}
}

// TestGetMesheryK8sContexts_SingleTokenOrder verifies that a bare column name
// such as "name" sorts ascending and two-token order values with extra whitespace
// are normalized, rather than falling back to updated_at desc.
func TestGetMesheryK8sContexts_SingleTokenOrder(t *testing.T) {
	persister := newK8sContextPersister(t, true)
	older := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	middle := older.Add(time.Hour)
	newer := older.Add(2 * time.Hour)
	// Give Name, CreatedAt, and UpdatedAt distinct orderings so each sort
	// column (and direction) produces a unique sequence:
	//   name asc:       [alpha, middle, zebra]
	//   name desc:      [zebra, middle, alpha]
	//   createdAt asc:  [zebra, alpha, middle]
	//   updated_at desc:[alpha, zebra, middle]
	for _, c := range []K8sContext{
		{ID: "1", Name: "alpha", CreatedAt: &middle, UpdatedAt: &newer},
		{ID: "2", Name: "middle", CreatedAt: &newer, UpdatedAt: &older},
		{ID: "3", Name: "zebra", CreatedAt: &older, UpdatedAt: &middle},
	} {
		if err := persister.DB.Create(&c).Error; err != nil {
			t.Fatalf("failed to seed context %s: %v", c.Name, err)
		}
	}

	cases := []struct {
		name  string
		order string
		want  []string
	}{
		{name: "bare column name", order: "name", want: []string{"alpha", "middle", "zebra"}},
		{name: "bare camelCase column", order: "createdAt", want: []string{"zebra", "alpha", "middle"}},
		{name: "disallowed bare column falls back", order: "unknown", want: []string{"alpha", "zebra", "middle"}},
		{name: "malformed comma-separated token falls back", order: "name,updated_at", want: []string{"alpha", "zebra", "middle"}},
		{name: "bare direction keyword falls back", order: "asc", want: []string{"alpha", "zebra", "middle"}},
		{name: "extra whitespace between two tokens", order: "name  desc", want: []string{"zebra", "middle", "alpha"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := persister.GetMesheryK8sContexts("", tc.order, 0, 10)
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			var page MesheryK8sContextPage
			if err := json.Unmarshal(resp, &page); err != nil {
				t.Fatalf("failed to decode page: %v", err)
			}
			if len(page.Contexts) != len(tc.want) {
				t.Fatalf("expected %d contexts, got %+v", len(tc.want), page.Contexts)
			}
			for i, wantName := range tc.want {
				if page.Contexts[i].Name != wantName {
					got := make([]string, len(page.Contexts))
					for j, c := range page.Contexts {
						got[j] = c.Name
					}
					t.Fatalf("order %q: expected %v, got %v", tc.order, tc.want, got)
				}
			}
		})
	}
}

// TestSaveMesheryK8sContext_PropagatesLookupError verifies that a non-ErrRecordNotFound
// lookup error (here an unmigrated table) is returned as ErrDBRead.
func TestSaveMesheryK8sContext_PropagatesLookupError(t *testing.T) {
	persister := newK8sContextPersister(t, false)

	_, err := persister.SaveMesheryK8sContext(K8sContext{ID: "ctx-1", Name: "test"})
	if err == nil {
		t.Fatal("expected an error for missing table")
	}
	if code := meshkiterrors.GetCode(err); code != ErrDBReadCode {
		t.Fatalf("expected error code %s, got %s (%v)", ErrDBReadCode, code, err)
	}
}

// TestGetMesheryK8sContext_FallbackAndErrorPropagation verifies connection_id fallback
// on missing ID and immediate error return on DB failures.
func TestGetMesheryK8sContext_FallbackAndErrorPropagation(t *testing.T) {
	migrated := newK8sContextPersister(t, true)
	connID := "11111111-1111-1111-1111-111111111111"
	if err := migrated.DB.Create(&K8sContext{ID: "ctx-1", Name: "primary", ConnectionID: connID}).Error; err != nil {
		t.Fatalf("failed to seed context: %v", err)
	}

	got, err := migrated.GetMesheryK8sContext(connID)
	if err != nil {
		t.Fatalf("expected fallback lookup by connection_id to succeed, got %v", err)
	}
	if got.ID != "ctx-1" {
		t.Fatalf("expected ctx-1, got %s", got.ID)
	}

	unmigrated := newK8sContextPersister(t, false)
	var queryCount int
	if err := unmigrated.DB.Callback().Query().Before("gorm:query").Register("count_queries", func(*gorm.DB) {
		queryCount++
	}); err != nil {
		t.Fatalf("failed to register query callback: %v", err)
	}
	if _, err := unmigrated.GetMesheryK8sContext("ctx-1"); err == nil {
		t.Fatal("expected an error on unmigrated database")
	} else {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("expected non-ErrRecordNotFound error, got %v", err)
		}
		if code := meshkiterrors.GetCode(err); code != ErrDBReadCode {
			t.Fatalf("expected error code %s, got %s (%v)", ErrDBReadCode, code, err)
		}
	}
	if queryCount != 1 {
		t.Fatalf("expected 1 query (no connection_id fallback on DB error), got %d", queryCount)
	}

	if _, err := migrated.GetMesheryK8sContext("missing-id"); meshkiterrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("expected error code %s on missing context, got %v", ErrResultNotFoundCode, err)
	}
}
