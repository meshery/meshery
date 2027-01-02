package models

import (
	"testing"

	"github.com/meshery/meshkit/database"
)

// TestMigrateConnectionTypeColumnBackfillsType reproduces a database written
// before schemas v1.3.152, when the server stored a connection's type in
// `connection_type` and left meshkit's `type` column empty for it. After the
// boot migration the type must read back through the `type` column the schema
// now uses, without overwriting a type that is already set.
func TestMigrateConnectionTypeColumnBackfillsType(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	for _, stmt := range []string{
		"CREATE TABLE connections (id text PRIMARY KEY, name text, kind text, type text, connection_type text, sub_type text)",
		"INSERT INTO connections (id, name, kind, connection_type) VALUES ('server-saved', 'prom', 'prometheus', 'telemetry')",
		"INSERT INTO connections (id, name, kind, type, connection_type) VALUES ('registrant', 'hub', 'artifacthub', 'registry', 'source')",
		"INSERT INTO connections (id, name, kind, type) VALUES ('no-old-value', 'git', 'github', '')",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	// Twice: the migration runs on every boot.
	for i := 0; i < 2; i++ {
		if err := migrateConnectionTypeColumn(&db); err != nil {
			t.Fatalf("migrateConnectionTypeColumn run %d: %v", i+1, err)
		}
	}

	for id, want := range map[string]string{
		"server-saved": "telemetry",
		"registrant":   "registry",
		"no-old-value": "",
	} {
		var got string
		if err := db.Raw("SELECT COALESCE(type, '') FROM connections WHERE id = ?", id).Scan(&got).Error; err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		if got != want {
			t.Errorf("connection %s: type = %q, want %q", id, got, want)
		}
	}
}

func TestMigrateConnectionTypeColumnIgnoresDatabasesWithoutTheOldColumn(t *testing.T) {
	db := newMigratedDB(t)
	if err := migrateConnectionTypeColumn(db); err != nil {
		t.Fatalf("a fresh database has no connection_type column and needs no migration: %v", err)
	}
}
