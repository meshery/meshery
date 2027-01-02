package models

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	teamv1beta2 "github.com/meshery/schemas/models/v1beta2/team"
	viewv1beta2 "github.com/meshery/schemas/models/v1beta2/view"
)

// These tests cover the list functions of the environment, workspace and
// connection persisters (meshery/meshery#24604). Each one must return
// ErrDBRead when its Count or Find fails, instead of a page built from
// whatever the failed query left behind.
//
// Find failures are produced with a row whose JSON column holds "not json":
// COUNT never decodes a row, so only the Find that loads the page fails on it.
// The same row with "{}" in that column must load normally, which shows the
// failure comes from the one corrupted value and not from the seeding.

const (
	validJSONColumn   = "{}"
	invalidJSONColumn = "not json"
)

func requireListDBReadError(t *testing.T, resp []byte, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected an error, got response %s", resp)
	}
	if resp != nil {
		t.Errorf("expected no response body with the error, got %s", resp)
	}
	if code := meshkiterrors.GetCode(err); code != ErrDBReadCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBReadCode, err)
	}
}

// listPage decodes a list response far enough to check the total count and the
// number of items returned under itemsKey.
func listPage(t *testing.T, resp []byte, itemsKey string) (totalCount, items int) {
	t.Helper()
	var page map[string]json.RawMessage
	if err := json.Unmarshal(resp, &page); err != nil {
		t.Fatalf("decode page %s: %v", resp, err)
	}
	if raw, ok := page["totalCount"]; ok {
		if err := json.Unmarshal(raw, &totalCount); err != nil {
			t.Fatalf("decode totalCount: %v", err)
		}
	}
	if raw, ok := page[itemsKey]; ok && string(raw) != "null" {
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatalf("decode %s: %v", itemsKey, err)
		}
		items = len(list)
	}
	return totalCount, items
}

func seedListRow(t *testing.T, db *database.Handler, query string, args ...interface{}) {
	t.Helper()
	if err := db.Exec(query, args...).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}
}

func seedEnvironmentRow(t *testing.T, db *database.Handler, metadata string) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV4())
	now := time.Now().UTC()
	seedListRow(t, db,
		`INSERT INTO environments (id, name, organization_id, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id.String(), "env", uuid.Must(uuid.NewV4()).String(), metadata, now, now)
	return id
}

func seedWorkspaceRow(t *testing.T, db *database.Handler, metadata string) {
	t.Helper()
	now := time.Now().UTC()
	seedListRow(t, db,
		`INSERT INTO workspaces (id, name, organization_id, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		uuid.Must(uuid.NewV4()).String(), "workspace", uuid.Must(uuid.NewV4()).String(), metadata, now, now)
}

func seedWorkspaceEnvironmentRow(t *testing.T, db *database.Handler, workspaceID uuid.UUID, metadata string) {
	t.Helper()
	envID := seedEnvironmentRow(t, db, metadata)
	now := time.Now().UTC()
	seedListRow(t, db,
		`INSERT INTO workspaces_environments_mappings (id, workspace_id, environment_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		uuid.Must(uuid.NewV4()).String(), workspaceID.String(), envID.String(), now, now)
}

func seedWorkspaceDesignRow(t *testing.T, db *database.Handler, workspaceID uuid.UUID, location string) {
	t.Helper()
	designID := uuid.Must(uuid.NewV4())
	now := time.Now().UTC()
	seedListRow(t, db,
		`INSERT INTO meshery_patterns (id, name, location, visibility, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		designID.String(), "design", location, Private, now, now)
	seedListRow(t, db,
		`INSERT INTO workspaces_designs_mappings (id, workspace_id, design_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		uuid.Must(uuid.NewV4()).String(), workspaceID.String(), designID.String(), now, now)
}

func seedConnectionRow(t *testing.T, db *database.Handler, metadata string) {
	t.Helper()
	now := time.Now().UTC()
	seedListRow(t, db,
		`INSERT INTO connections (id, name, kind, type, sub_type, status, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		uuid.Must(uuid.NewV4()).String(), "conn", "kubernetes", "platform", "orchestration", "connected", metadata, now, now)
}

// listCase calls one list function against db. pageSize is "10" or "all";
// a function without an "all" branch ignores it.
type listCase struct {
	name     string
	itemsKey string
	hasAll   bool
	// skipValidRow, when set, is why a page holding a valid row can't be
	// checked for this function yet.
	skipValidRow string
	seed         func(t *testing.T, db *database.Handler, workspaceID uuid.UUID, column string)
	list         func(db *database.Handler, workspaceID uuid.UUID, pageSize string) ([]byte, error)
}

func listCases() []listCase {
	return []listCase{
		{
			name:     "GetEnvironments",
			itemsKey: "environments",
			hasAll:   true,
			seed: func(t *testing.T, db *database.Handler, _ uuid.UUID, column string) {
				seedEnvironmentRow(t, db, column)
			},
			list: func(db *database.Handler, _ uuid.UUID, pageSize string) ([]byte, error) {
				return (&EnvironmentPersister{DB: db}).GetEnvironments("", "", "", "0", pageSize, "")
			},
		},
		{
			name:     "GetWorkspaces",
			itemsKey: "workspaces",
			hasAll:   true,
			seed: func(t *testing.T, db *database.Handler, _ uuid.UUID, column string) {
				seedWorkspaceRow(t, db, column)
			},
			list: func(db *database.Handler, _ uuid.UUID, pageSize string) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).GetWorkspaces("", "", "", "0", pageSize, "")
			},
		},
		{
			name:     "GetWorkspaceEnvironments",
			itemsKey: "environments",
			hasAll:   true,
			seed:     seedWorkspaceEnvironmentRow,
			list: func(db *database.Handler, workspaceID uuid.UUID, pageSize string) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).GetWorkspaceEnvironments(core.Uuid(workspaceID), "", "", "0", pageSize, "")
			},
		},
		{
			name:     "GetWorkspaceDesigns",
			itemsKey: "designs",
			hasAll:   true,
			skipValidRow: "a non-empty workspace design page fails converting patternFile on master " +
				"(meshery/meshery#21948, fixed by #21970)",
			seed: seedWorkspaceDesignRow,
			list: func(db *database.Handler, workspaceID uuid.UUID, pageSize string) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).GetWorkspaceDesigns(core.Uuid(workspaceID), "", "", "0", pageSize, "", nil)
			},
		},
		{
			name:     "GetConnections",
			itemsKey: "connections",
			seed: func(t *testing.T, db *database.Handler, _ uuid.UUID, column string) {
				seedConnectionRow(t, db, column)
			},
			list: func(db *database.Handler, _ uuid.UUID, _ string) ([]byte, error) {
				page, err := (&ConnectionPersister{DB: db}).GetConnections("", "", 0, 10, "", nil, nil, nil, "")
				if err != nil {
					return nil, err
				}
				return json.Marshal(page)
			},
		},
	}
}

func pageSizesFor(c listCase) []string {
	if c.hasAll {
		return []string{"10", "all"}
	}
	return []string{"10"}
}

// A migrated database with no rows is what a fresh local install has. Every
// list must still answer with an empty page and no error.
func TestListPersisters_EmptyDatabase(t *testing.T) {
	for _, c := range listCases() {
		for _, pageSize := range pageSizesFor(c) {
			t.Run(c.name+"/pagesize="+pageSize, func(t *testing.T) {
				db := newMigratedDB(t)
				resp, err := c.list(db, uuid.Must(uuid.NewV4()), pageSize)
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
				if total, items := listPage(t, resp, c.itemsKey); total != 0 || items != 0 {
					t.Errorf("totalCount = %d, %d items; want an empty page", total, items)
				}
			})
		}
	}
}

func TestListPersisters_ReturnsRowWithValidJSON(t *testing.T) {
	for _, c := range listCases() {
		for _, pageSize := range pageSizesFor(c) {
			t.Run(c.name+"/pagesize="+pageSize, func(t *testing.T) {
				if c.skipValidRow != "" {
					t.Skip(c.skipValidRow)
				}
				db := newMigratedDB(t)
				workspaceID := uuid.Must(uuid.NewV4())
				c.seed(t, db, workspaceID, validJSONColumn)

				resp, err := c.list(db, workspaceID, pageSize)
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
				if total, items := listPage(t, resp, c.itemsKey); total != 1 || items != 1 {
					t.Errorf("totalCount = %d, %d items; want 1 and 1", total, items)
				}
			})
		}
	}
}

// With no tables, Count is the first query to fail.
func TestListPersisters_PropagatesCountError(t *testing.T) {
	for _, c := range listCases() {
		t.Run(c.name, func(t *testing.T) {
			resp, err := c.list(newWorkspaceTestDB(t), uuid.Must(uuid.NewV4()), "10")
			requireListDBReadError(t, resp, err)
		})
	}
}

// Count succeeds and the Find that loads the page fails, once per Find branch.
func TestListPersisters_PropagatesFindError(t *testing.T) {
	for _, c := range listCases() {
		for _, pageSize := range pageSizesFor(c) {
			t.Run(c.name+"/pagesize="+pageSize, func(t *testing.T) {
				db := newMigratedDB(t)
				workspaceID := uuid.Must(uuid.NewV4())
				c.seed(t, db, workspaceID, invalidJSONColumn)

				resp, err := c.list(db, workspaceID, pageSize)
				requireListDBReadError(t, resp, err)
			})
		}
	}
}

// optionalTableCase is a workspace list whose resource table
// AutoMigrateSystemTables does not create. On a local install the table is
// normally missing, which means there is nothing to list; any other failure
// must still be reported (meshery/meshery#24604).
type optionalTableCase struct {
	name         string
	itemsKey     string
	model        interface{}
	mappingTable string
	// seed stores one resource assigned to workspaceID. resourceID is written
	// as is: COUNT never decodes it, so a malformed one makes only the Find fail.
	seed func(t *testing.T, db *database.Handler, workspaceID uuid.UUID, resourceID string)
	list func(db *database.Handler, workspaceID uuid.UUID, page, pageSize string) ([]byte, error)
}

func optionalTableCases() []optionalTableCase {
	return []optionalTableCase{
		{
			name:         "GetWorkspaceViews",
			itemsKey:     "views",
			model:        &viewv1beta2.MesheryView{},
			mappingTable: "workspaces_views_mappings",
			seed: func(t *testing.T, db *database.Handler, workspaceID uuid.UUID, resourceID string) {
				t.Helper()
				now := time.Now().UTC()
				seedListRow(t, db,
					`INSERT INTO meshery_views (id, name, visibility, filters, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
					resourceID, "view", Private, validJSONColumn, validJSONColumn, now, now)
				seedListRow(t, db,
					`INSERT INTO workspaces_views_mappings (id, workspace_id, view_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
					uuid.Must(uuid.NewV4()).String(), workspaceID.String(), resourceID, now, now)
			},
			list: func(db *database.Handler, workspaceID uuid.UUID, page, pageSize string) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).GetWorkspaceViews(core.Uuid(workspaceID), "", "", page, pageSize, "")
			},
		},
		{
			name:         "GetWorkspaceTeams",
			itemsKey:     "teams",
			model:        &teamv1beta2.Team{},
			mappingTable: "workspaces_teams_mappings",
			seed: func(t *testing.T, db *database.Handler, workspaceID uuid.UUID, resourceID string) {
				t.Helper()
				now := time.Now().UTC()
				seedListRow(t, db,
					`INSERT INTO teams (id, name, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
					resourceID, "team", validJSONColumn, now, now)
				seedListRow(t, db,
					`INSERT INTO workspaces_teams_mappings (id, workspace_id, team_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
					uuid.Must(uuid.NewV4()).String(), workspaceID.String(), resourceID, now, now)
			},
			list: func(db *database.Handler, workspaceID uuid.UUID, page, pageSize string) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).GetWorkspaceTeams(core.Uuid(workspaceID), "", "", page, pageSize, "")
			},
		},
	}
}

// newOptionalTableDB is a migrated database that also has c's resource table.
func newOptionalTableDB(t *testing.T, c optionalTableCase) *database.Handler {
	t.Helper()
	db := newMigratedDB(t)
	if err := db.AutoMigrate(c.model); err != nil {
		t.Fatalf("create resource table: %v", err)
	}
	return db
}

// A local install has the mapping tables but not the resource tables. Both
// endpoints must keep answering with an empty page there.
func TestWorkspaceOptionalLists_MissingResourceTableIsEmptyPage(t *testing.T) {
	for _, c := range optionalTableCases() {
		for _, pageSize := range []string{"10", "all"} {
			t.Run(c.name+"/pagesize="+pageSize, func(t *testing.T) {
				resp, err := c.list(newMigratedDB(t), uuid.Must(uuid.NewV4()), "2", pageSize)
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
				if total, items := listPage(t, resp, c.itemsKey); total != 0 || items != 0 {
					t.Errorf("totalCount = %d, %d items; want an empty page", total, items)
				}
			})
		}
	}
}

func TestWorkspaceOptionalLists_ReturnsAssignedRow(t *testing.T) {
	for _, c := range optionalTableCases() {
		for _, pageSize := range []string{"10", "all"} {
			t.Run(c.name+"/pagesize="+pageSize, func(t *testing.T) {
				db := newOptionalTableDB(t, c)
				workspaceID := uuid.Must(uuid.NewV4())
				c.seed(t, db, workspaceID, uuid.Must(uuid.NewV4()).String())

				resp, err := c.list(db, workspaceID, "0", pageSize)
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
				if total, items := listPage(t, resp, c.itemsKey); total != 1 || items != 1 {
					t.Errorf("totalCount = %d, %d items; want 1 and 1", total, items)
				}
			})
		}
	}
}

func TestWorkspaceOptionalLists_PropagatesCountError(t *testing.T) {
	for _, c := range optionalTableCases() {
		t.Run(c.name+"/unmigrated database", func(t *testing.T) {
			resp, err := c.list(newWorkspaceTestDB(t), uuid.Must(uuid.NewV4()), "0", "10")
			requireListDBReadError(t, resp, err)
		})
		t.Run(c.name+"/mapping table missing", func(t *testing.T) {
			db := newOptionalTableDB(t, c)
			if err := db.Migrator().DropTable(c.mappingTable); err != nil {
				t.Fatalf("drop mapping table: %v", err)
			}
			resp, err := c.list(db, uuid.Must(uuid.NewV4()), "0", "10")
			requireListDBReadError(t, resp, err)
		})
		// HasTable reports false when its own query fails, so a lost
		// connection must not be mistaken for a missing table.
		t.Run(c.name+"/closed database", func(t *testing.T) {
			db := newMigratedDB(t)
			sqlDB, err := db.DB.DB()
			if err != nil {
				t.Fatal(err)
			}
			if err := sqlDB.Close(); err != nil {
				t.Fatal(err)
			}
			resp, err := c.list(db, uuid.Must(uuid.NewV4()), "0", "10")
			requireListDBReadError(t, resp, err)
		})
	}
}

func TestWorkspaceOptionalLists_PropagatesFindError(t *testing.T) {
	for _, c := range optionalTableCases() {
		for _, pageSize := range []string{"10", "all"} {
			t.Run(c.name+"/pagesize="+pageSize, func(t *testing.T) {
				db := newOptionalTableDB(t, c)
				workspaceID := uuid.Must(uuid.NewV4())
				c.seed(t, db, workspaceID, "not-a-uuid")

				resp, err := c.list(db, workspaceID, "0", pageSize)
				requireListDBReadError(t, resp, err)
			})
		}
	}
}
