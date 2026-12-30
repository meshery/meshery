package models

import (
	"path/filepath"
	"testing"
)

// restoreDBHandler puts the package's database handler back after a test, so a test
// that opens or fails to open a database does not leak into the others.
func restoreDBHandler(t *testing.T) {
	t.Helper()

	saved := dbHandler
	t.Cleanup(func() {
		mx.Lock()
		defer mx.Unlock()
		dbHandler = saved
	})
}

func TestGetNewDBInstance_OpensTheDatabase(t *testing.T) {
	restoreDBHandler(t)
	setViperKeyForRemoteAuthTest(t, "USER_DATA_FOLDER", t.TempDir())

	h, err := GetNewDBInstance()
	if err != nil {
		t.Fatalf("unexpected error opening the database: %v", err)
	}
	if h == nil || h.DB == nil {
		t.Fatal("expected a usable handler")
	}
	t.Cleanup(func() { _ = h.DBClose() })

	if err := h.Exec("SELECT 1").Error; err != nil {
		t.Fatalf("the handler could not run a query: %v", err)
	}
}

// When the database cannot be opened the caller has to be told. Returning a handler
// whose *gorm.DB is nil lets the server go on and crash later on a nil pointer.
func TestGetNewDBInstance_UnopenableDatabaseReturnsError(t *testing.T) {
	restoreDBHandler(t)
	setViperKeyForRemoteAuthTest(t, "USER_DATA_FOLDER", filepath.Join(t.TempDir(), "missing", "dir"))

	h, err := GetNewDBInstance()
	if err == nil {
		t.Fatal("expected an error for a data folder that does not exist")
	}
	if h != nil {
		t.Fatalf("expected no handler when the database cannot be opened, got %+v", h)
	}
}

// A failed attempt to open a new database must not replace a handler that already works.
func TestGetNewDBInstance_FailedOpenKeepsTheWorkingHandler(t *testing.T) {
	restoreDBHandler(t)

	setViperKeyForRemoteAuthTest(t, "USER_DATA_FOLDER", t.TempDir())
	working, err := GetNewDBInstance()
	if err != nil {
		t.Fatalf("unexpected error opening the database: %v", err)
	}
	t.Cleanup(func() { _ = working.DBClose() })
	before := GetDBInstance().DB

	setViperKeyForRemoteAuthTest(t, "USER_DATA_FOLDER", filepath.Join(t.TempDir(), "missing", "dir"))
	if _, err := GetNewDBInstance(); err == nil {
		t.Fatal("expected an error for a data folder that does not exist")
	}

	if after := GetDBInstance().DB; after == nil || after != before {
		t.Fatal("a failed open replaced the handler that was already working")
	}
}
