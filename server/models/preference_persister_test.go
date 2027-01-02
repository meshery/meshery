package models

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newTestSessionPreferencePersister(t *testing.T) *SessionPreferencePersister {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to create in-memory database: %v", err)
	}

	if err := db.AutoMigrate(&UserPreference{}); err != nil {
		t.Fatalf("failed to migrate user preference schema: %v", err)
	}

	return &SessionPreferencePersister{
		DB: &database.Handler{DB: db},
	}
}

func TestSessionPreferencePersisterReadFromPersisterReturnsDefaultsWhenMissing(t *testing.T) {
	persister := newTestSessionPreferencePersister(t)

	pref, err := persister.ReadFromPersister("user-1")
	if err != nil {
		t.Fatalf("expected missing preference to return defaults, got error: %v", err)
	}

	if pref == nil {
		t.Fatal("expected default preference, got nil")
	}

	if !pref.AnonymousUsageStats {
		t.Error("expected AnonymousUsageStats to default to true")
	}

	if !pref.AnonymousPerfResults {
		t.Error("expected AnonymousPerfResults to default to true")
	}
}

func TestSessionPreferencePersisterReadFromPersisterReturnsPersistedPreference(t *testing.T) {
	persister := newTestSessionPreferencePersister(t)

	want := &Preference{
		AnonymousUsageStats:    false,
		AnonymousPerfResults:   false,
		SelectedOrganizationID: "org-1",
		DashboardPreferences: map[string]interface{}{
			"theme": "dark",
		},
	}

	if err := persister.WriteToPersister("user-1", want); err != nil {
		t.Fatalf("failed to persist preference: %v", err)
	}

	got, err := persister.ReadFromPersister("user-1")
	if err != nil {
		t.Fatalf("failed to read persisted preference: %v", err)
	}

	if got == nil {
		t.Fatal("expected persisted preference, got nil")
	}

	if got.AnonymousUsageStats != want.AnonymousUsageStats {
		t.Errorf("got AnonymousUsageStats=%v, want %v", got.AnonymousUsageStats, want.AnonymousUsageStats)
	}

	if got.AnonymousPerfResults != want.AnonymousPerfResults {
		t.Errorf("got AnonymousPerfResults=%v, want %v", got.AnonymousPerfResults, want.AnonymousPerfResults)
	}

	if got.SelectedOrganizationID != want.SelectedOrganizationID {
		t.Errorf("got SelectedOrganizationID=%q, want %q", got.SelectedOrganizationID, want.SelectedOrganizationID)
	}

	if got.DashboardPreferences["theme"] != want.DashboardPreferences["theme"] {
		t.Errorf("got DashboardPreferences[theme]=%v, want %v", got.DashboardPreferences["theme"], want.DashboardPreferences["theme"])
	}
}

func TestSessionPreferencePersisterReadFromPersisterReturnsDefaultsForStoredNull(t *testing.T) {
	persister := newTestSessionPreferencePersister(t)

	if err := persister.DB.Model(&UserPreference{}).Create(&UserPreference{
		ID:              "user-1",
		PreferenceBytes: []byte("null"),
	}).Error; err != nil {
		t.Fatalf("failed to seed null preference: %v", err)
	}

	pref, err := persister.ReadFromPersister("user-1")
	if err != nil {
		t.Fatalf("expected stored null preference to return defaults, got error: %v", err)
	}

	if pref == nil {
		t.Fatal("expected default preference for stored null, got nil")
	}

	if !pref.AnonymousUsageStats {
		t.Error("expected AnonymousUsageStats to default to true for stored null preference")
	}

	if !pref.AnonymousPerfResults {
		t.Error("expected AnonymousPerfResults to default to true for stored null preference")
	}
}

func TestSessionPreferencePersisterNilDBAndEmptyUserGuards(t *testing.T) {
	nilPersister := &SessionPreferencePersister{DB: nil}

	// Nil DB tests
	if _, err := nilPersister.ReadFromPersister("user-1"); !errors.Is(err, ErrDBConnection) {
		t.Errorf("ReadFromPersister on nil DB: want ErrDBConnection, got %v", err)
	}

	if err := nilPersister.WriteToPersister("user-1", NewDefaultPreference()); !errors.Is(err, ErrDBConnection) {
		t.Errorf("WriteToPersister on nil DB: want ErrDBConnection, got %v", err)
	}

	if err := nilPersister.DeleteFromPersister("user-1"); !errors.Is(err, ErrDBConnection) {
		t.Errorf("DeleteFromPersister on nil DB: want ErrDBConnection, got %v", err)
	}

	// Valid DB but empty user ID tests
	persister := newTestSessionPreferencePersister(t)

	if _, err := persister.ReadFromPersister(""); !errors.Is(err, ErrUserID) {
		t.Errorf("ReadFromPersister with empty userID: want ErrUserID, got %v", err)
	}

	if err := persister.WriteToPersister("", NewDefaultPreference()); !errors.Is(err, ErrUserID) {
		t.Errorf("WriteToPersister with empty userID: want ErrUserID, got %v", err)
	}

	if err := persister.DeleteFromPersister(""); !errors.Is(err, ErrUserID) {
		t.Errorf("DeleteFromPersister with empty userID: want ErrUserID, got %v", err)
	}

	// Nil preference data test
	if err := persister.WriteToPersister("user-1", nil); !errors.Is(err, ErrNilConfigData) {
		t.Errorf("WriteToPersister with nil data: want ErrNilConfigData, got %v", err)
	}
}

func TestSessionPreferencePersisterDeleteFromPersister(t *testing.T) {
	persister := newTestSessionPreferencePersister(t)

	// Deleting nonexistent user preference should return ErrResultNotFound
	err := persister.DeleteFromPersister("nonexistent-user")
	if err == nil {
		t.Fatal("expected error deleting nonexistent user preference, got nil")
	}
	if code := mkerrors.GetCode(err); code != ErrResultNotFoundCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrResultNotFoundCode, err)
	}

	// Write and then delete successfully
	pref := NewDefaultPreference()
	pref.SelectedOrganizationID = "org-test"
	if err := persister.WriteToPersister("user-to-delete", pref); err != nil {
		t.Fatalf("failed to write preference: %v", err)
	}

	if err := persister.DeleteFromPersister("user-to-delete"); err != nil {
		t.Fatalf("failed to delete existing preference: %v", err)
	}

	// Verifying it was deleted
	got, err := persister.ReadFromPersister("user-to-delete")
	if err != nil {
		t.Fatalf("unexpected error after delete: %v", err)
	}
	if got.SelectedOrganizationID == "org-test" {
		t.Errorf("expected default preference after deletion, got org-test")
	}
}

func newTestWALSessionPreferencePersister(t *testing.T) *SessionPreferencePersister {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "prefs.db")
	db, err := gorm.Open(sqlite.Open(dbPath+"?_journal_mode=WAL&_busy_timeout=10000"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open WAL sqlite database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get underlying sql.DB: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&UserPreference{}); err != nil {
		t.Fatalf("failed to migrate user preference schema: %v", err)
	}

	return &SessionPreferencePersister{
		DB: &database.Handler{DB: db},
	}
}

func TestSessionPreferencePersisterConcurrentFirstWrite(t *testing.T) {
	persister := newTestWALSessionPreferencePersister(t)
	const (
		workers = 16
		userID  = "concurrent-user"
	)

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			<-start
			pref := NewDefaultPreference()
			pref.SelectedOrganizationID = fmt.Sprintf("org-%d", n)
			if err := persister.WriteToPersister(userID, pref); err != nil {
				errs <- err
			}
		}(i)
	}

	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Errorf("concurrent first-time WriteToPersister failed: %v", err)
	}

	var count int64
	if err := persister.DB.Model(&UserPreference{}).Where("id = ?", userID).Count(&count).Error; err != nil {
		t.Fatalf("failed to count persisted rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("persisted rows = %d, want 1", count)
	}
}

func TestSessionPreferencePersisterUpdatedAtSemantics(t *testing.T) {
	persister := newTestWALSessionPreferencePersister(t)
	const userID = "timestamp-user"

	initial := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	pref := NewDefaultPreference()
	pref.UpdatedAt = initial

	// Initial insert must preserve UpdatedAt as given.
	if err := persister.WriteToPersister(userID, pref); err != nil {
		t.Fatalf("initial WriteToPersister failed: %v", err)
	}
	got, err := persister.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read after initial insert failed: %v", err)
	}
	if !got.UpdatedAt.Equal(initial) {
		t.Fatalf("initial insert UpdatedAt = %v, want %v", got.UpdatedAt, initial)
	}

	// Subsequent WriteToPersister (update) must stamp UpdatedAt.
	beforeUpdate := time.Now().Add(-time.Second)
	prefUpdate := NewDefaultPreference()
	prefUpdate.UpdatedAt = initial
	if err := persister.WriteToPersister(userID, prefUpdate); err != nil {
		t.Fatalf("update WriteToPersister failed: %v", err)
	}
	got, err = persister.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read after update failed: %v", err)
	}
	if !got.UpdatedAt.After(beforeUpdate) {
		t.Fatalf("update WriteToPersister UpdatedAt = %v, expected after %v", got.UpdatedAt, beforeUpdate)
	}
	if !prefUpdate.UpdatedAt.Equal(initial) {
		t.Fatalf("WriteToPersister mutated caller UpdatedAt = %v, want %v", prefUpdate.UpdatedAt, initial)
	}

	// writePreservingUpdatedAt (update) must preserve UpdatedAt as given.
	remoteTS := time.Date(2024, 6, 7, 8, 9, 10, 0, time.UTC)
	prefRemote := NewDefaultPreference()
	prefRemote.UpdatedAt = remoteTS
	if err := persister.writePreservingUpdatedAt(userID, prefRemote); err != nil {
		t.Fatalf("writePreservingUpdatedAt failed: %v", err)
	}
	got, err = persister.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read after writePreservingUpdatedAt failed: %v", err)
	}
	if !got.UpdatedAt.Equal(remoteTS) {
		t.Fatalf("writePreservingUpdatedAt UpdatedAt = %v, want %v", got.UpdatedAt, remoteTS)
	}
}

func TestSessionPreferencePersisterRetriesOnConcurrentDelete(t *testing.T) {
	persister := newTestWALSessionPreferencePersister(t)
	const userID = "retry-user"

	seed := NewDefaultPreference()
	seed.SelectedOrganizationID = "org-old"
	if err := persister.WriteToPersister(userID, seed); err != nil {
		t.Fatalf("seed WriteToPersister failed: %v", err)
	}

	const cbName = "test:delete_before_update_once"
	deletedOnce := false
	if err := persister.DB.Callback().Update().Before("gorm:update").Register(cbName, func(tx *gorm.DB) {
		if deletedOnce || tx.Statement.Table != "user_preferences" {
			return
		}
		deletedOnce = true
		if err := tx.Session(&gorm.Session{NewDB: true}).Exec("DELETE FROM user_preferences WHERE id = ?", userID).Error; err != nil {
			t.Errorf("simulate concurrent delete: %v", err)
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() {
		_ = persister.DB.Callback().Update().Remove(cbName)
	})

	initialTS := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	want := NewDefaultPreference()
	want.SelectedOrganizationID = "org-retried"
	want.UpdatedAt = initialTS

	if err := persister.WriteToPersister(userID, want); err != nil {
		t.Fatalf("WriteToPersister should recover from concurrent delete, got: %v", err)
	}
	if !deletedOnce {
		t.Fatal("expected concurrent delete callback to fire")
	}

	got, err := persister.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read after retry failed: %v", err)
	}
	if got.SelectedOrganizationID != "org-retried" {
		t.Fatalf("SelectedOrganizationID = %q, want %q", got.SelectedOrganizationID, "org-retried")
	}
	// Retry takes the insert path, which preserves the original UpdatedAt,
	// and the caller's Preference must remain unmutated.
	if !got.UpdatedAt.Equal(initialTS) {
		t.Fatalf("retried insert UpdatedAt = %v, want %v", got.UpdatedAt, initialTS)
	}
	if !want.UpdatedAt.Equal(initialTS) {
		t.Fatalf("WriteToPersister mutated caller UpdatedAt = %v, want %v", want.UpdatedAt, initialTS)
	}
}

func TestSessionPreferencePersisterReturnsErrorOnRepeatedConcurrentDelete(t *testing.T) {
	persister := newTestWALSessionPreferencePersister(t)
	const userID = "exhaust-user"

	seed := NewDefaultPreference()
	seed.SelectedOrganizationID = "org-seed"
	if err := persister.WriteToPersister(userID, seed); err != nil {
		t.Fatalf("seed WriteToPersister failed: %v", err)
	}

	const (
		createCB = "test:reseed_before_retry_create"
		updateCB = "test:delete_before_every_update"
	)
	updateCount := 0
	if err := persister.DB.Callback().Create().Before("gorm:create").Register(createCB, func(tx *gorm.DB) {
		if updateCount == 0 || tx.Statement.Table != "user_preferences" {
			return
		}
		if err := tx.Session(&gorm.Session{NewDB: true}).Exec(
			"INSERT INTO user_preferences (id, preference_bytes) VALUES (?, ?)",
			userID, []byte(`{"selectedOrganizationId":"org-reseeded"}`),
		).Error; err != nil {
			t.Errorf("simulate competing insert before retry: %v", err)
		}
	}); err != nil {
		t.Fatalf("register create callback: %v", err)
	}
	if err := persister.DB.Callback().Update().Before("gorm:update").Register(updateCB, func(tx *gorm.DB) {
		if tx.Statement.Table != "user_preferences" {
			return
		}
		updateCount++
		if err := tx.Session(&gorm.Session{NewDB: true}).Exec("DELETE FROM user_preferences WHERE id = ?", userID).Error; err != nil {
			t.Errorf("simulate concurrent delete: %v", err)
		}
	}); err != nil {
		t.Fatalf("register update callback: %v", err)
	}
	t.Cleanup(func() {
		_ = persister.DB.Callback().Create().Remove(createCB)
		_ = persister.DB.Callback().Update().Remove(updateCB)
	})

	err := persister.WriteToPersister(userID, NewDefaultPreference())
	if err == nil {
		t.Fatal("expected ErrDBPut after repeated concurrent deletes, got nil")
	}
	if code := mkerrors.GetCode(err); code != ErrDBPutCode {
		t.Fatalf("error code = %q, want %q (err: %v)", code, ErrDBPutCode, err)
	}
	if updateCount != 2 {
		t.Fatalf("update attempts = %d, want 2", updateCount)
	}
}

func TestSessionPreferencePersisterWritePreservingIdenticalBytes(t *testing.T) {
	persister := newTestWALSessionPreferencePersister(t)
	const userID = "identical-bytes-user"

	fixedTS := time.Date(2025, 5, 6, 7, 8, 9, 0, time.UTC)
	pref := NewDefaultPreference()
	pref.SelectedOrganizationID = "org-same"
	pref.UpdatedAt = fixedTS

	if err := persister.writePreservingUpdatedAt(userID, pref); err != nil {
		t.Fatalf("first writePreservingUpdatedAt failed: %v", err)
	}

	const cbName = "test:zero_rows_for_identical_preference_update"
	zeroedRows := false
	if err := persister.DB.Callback().Update().After("gorm:update").Register(cbName, func(tx *gorm.DB) {
		if tx.Statement.Table != "user_preferences" {
			return
		}
		tx.RowsAffected = 0
		zeroedRows = true
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() {
		_ = persister.DB.Callback().Update().Remove(cbName)
	})

	if err := persister.writePreservingUpdatedAt(userID, pref); err != nil {
		t.Fatalf("second identical writePreservingUpdatedAt failed: %v", err)
	}
	if !zeroedRows {
		t.Fatal("expected identical update to report zero rows affected")
	}
	if !pref.UpdatedAt.Equal(fixedTS) {
		t.Fatalf("writePreservingUpdatedAt mutated caller UpdatedAt = %v, want %v", pref.UpdatedAt, fixedTS)
	}

	got, err := persister.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read after identical preserving writes failed: %v", err)
	}
	if got.SelectedOrganizationID != "org-same" {
		t.Fatalf("SelectedOrganizationID = %q, want %q", got.SelectedOrganizationID, "org-same")
	}
	if !got.UpdatedAt.Equal(fixedTS) {
		t.Fatalf("UpdatedAt = %v, want %v", got.UpdatedAt, fixedTS)
	}
}
