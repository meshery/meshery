package models

import (
	"testing"

	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// newUnmigratedTestDB returns an in-memory database with no tables, so every
// query a persister runs against it fails.
func newUnmigratedTestDB(t *testing.T) *database.Handler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	// Every pooled connection to ":memory:" is a separate database.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return &database.Handler{DB: db}
}

// assertDBReadError fails the test unless err is an ErrDBRead and no body was
// returned with it.
func assertDBReadError(t *testing.T, resp []byte, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected an error, got response %s", resp)
	}
	if resp != nil {
		t.Errorf("expected no response body, got %s", resp)
	}
	if code := mkerrors.GetCode(err); code != ErrDBReadCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBReadCode, err)
	}
}
