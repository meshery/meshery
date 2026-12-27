package models

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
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
		`INSERT INTO connections (id, name, kind, connection_type, sub_type, status, metadata, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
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
