package models

import (
	"database/sql"
	"testing"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/errors"
)

func TestConnectionTypeColumnIsMigrated(t *testing.T) {
	db := newMigratedDB(t)
	if !db.Migrator().HasColumn("connections", connectionTypeColumn()) {
		t.Fatalf("connections has no %q column after AutoMigrateSystemTables", connectionTypeColumn())
	}
}

func newConnectionsTable(t *testing.T, columns string, rows ...string) *database.Handler {
	t.Helper()
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.Exec("CREATE TABLE connections (id text PRIMARY KEY, " + columns + ")").Error; err != nil {
		t.Fatalf("create connections: %v", err)
	}
	for _, row := range rows {
		if err := db.Exec("INSERT INTO connections VALUES " + row).Error; err != nil {
			t.Fatalf("insert %s: %v", row, err)
		}
	}
	return &db
}

func typesByID(t *testing.T, db *database.Handler, column string) map[string]string {
	t.Helper()
	rows, err := db.Raw("SELECT id, " + column + " FROM connections").Rows()
	if err != nil {
		t.Fatalf("read %s: %v", column, err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]string{}
	for rows.Next() {
		var id string
		var value sql.NullString
		if err := rows.Scan(&id, &value); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got[id] = value.String
	}
	return got
}

func TestCopyLegacyConnectionTypeFillsEmptyTypes(t *testing.T) {
	db := newConnectionsTable(t, "type text, connection_type text",
		"('saved', NULL, 'platform')",
		"('empty', '', 'telemetry')",
		"('registrant', 'registry', NULL)",
		"('seeded', 'source', 'source')",
		"('differs', 'source', 'platform')",
	)

	for run := 1; run <= 2; run++ {
		if err := copyLegacyConnectionType(db, "type"); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		want := map[string]string{
			"saved":      "platform",
			"empty":      "telemetry",
			"registrant": "registry",
			"seeded":     "source",
			"differs":    "source",
		}
		got := typesByID(t, db, "type")
		for id, w := range want {
			if got[id] != w {
				t.Errorf("run %d: %s type = %q, want %q", run, id, got[id], w)
			}
		}
	}

	if got := typesByID(t, db, "connection_type")["registrant"]; got != "" {
		t.Errorf("connection_type was changed: registrant = %q", got)
	}
}

func TestCopyLegacyConnectionTypeIsNoOpOnTheLegacyColumn(t *testing.T) {
	db := newConnectionsTable(t, "type text, connection_type text", "('saved', NULL, 'platform')")
	if err := copyLegacyConnectionType(db, "connection_type"); err != nil {
		t.Fatal(err)
	}
	if got := typesByID(t, db, "type")["saved"]; got != "" {
		t.Fatalf("type = %q, want it left empty while connection_type is still the column in use", got)
	}
}

func TestCopyLegacyConnectionTypeWithoutLegacyColumn(t *testing.T) {
	db := newConnectionsTable(t, "type text", "('fresh', 'platform')")
	if err := copyLegacyConnectionType(db, "type"); err != nil {
		t.Fatal(err)
	}
	if got := typesByID(t, db, "type")["fresh"]; got != "platform" {
		t.Fatalf("type = %q, want platform", got)
	}
}

func TestErrMigrateConnectionTypeColumnAcceptsNil(t *testing.T) {
	err := ErrMigrateConnectionTypeColumn(nil)
	if code := errors.GetCode(err); code != ErrMigrateConnectionTypeColumnCode {
		t.Fatalf("code = %q, want %q", code, ErrMigrateConnectionTypeColumnCode)
	}
}
