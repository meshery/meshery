package models

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// newCorrelationTestPersister returns an EventsPersister over a database built
// by AutoMigrateSystemTables, so the open-condition index under test is the
// one Meshery Server boots with.
func newCorrelationTestPersister(t *testing.T) *EventsPersister {
	t.Helper()
	db := newMigratedDB(t)
	// Every pooled connection to ":memory:" opens its own empty database, so
	// the test pins the pool to one connection.
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	return &EventsPersister{DB: db}
}

func newPostgresCorrelationTestPersister(t *testing.T) (*EventsPersister, string) {
	t.Helper()
	dsn := os.Getenv("MESHERY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MESHERY_TEST_POSTGRES_DSN to run PostgreSQL integration tests")
	}

	id, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("generate PostgreSQL test identifier: %v", err)
	}
	idSuffix := strings.ReplaceAll(id.String(), "-", "")
	applicationName := "meshery_event_lock_test_" + idSuffix
	schemaName := "meshery_event_test_" + idSuffix

	controlDB, err := gorm.Open(postgres.Open(withPostgresDSNParams(dsn, map[string]string{
		"application_name": "meshery_event_schema_control_" + idSuffix,
	})), &gorm.Config{})
	if err != nil {
		t.Fatalf("open PostgreSQL control connection: %v", err)
	}
	controlSQLDB, err := controlDB.DB()
	if err != nil {
		t.Fatalf("get PostgreSQL control sql.DB: %v", err)
	}
	if err := controlDB.Exec("CREATE SCHEMA \"" + schemaName + "\"").Error; err != nil {
		_ = controlSQLDB.Close()
		t.Fatalf("create disposable PostgreSQL schema %q: %v", schemaName, err)
	}

	testDSN := withPostgresDSNParams(dsn, map[string]string{
		"application_name": applicationName,
		"search_path":      schemaName,
	})
	db, err := gorm.Open(postgres.Open(testDSN), &gorm.Config{})
	if err != nil {
		_ = controlDB.Exec("DROP SCHEMA \"" + schemaName + "\" CASCADE").Error
		_ = controlSQLDB.Close()
		t.Fatalf("open PostgreSQL test database in disposable schema %q: %v", schemaName, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		_ = controlDB.Exec("DROP SCHEMA \"" + schemaName + "\" CASCADE").Error
		_ = controlSQLDB.Close()
		t.Fatalf("get PostgreSQL test sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(5)
	var currentSchema string
	if err := db.Raw("SELECT current_schema()").Scan(&currentSchema).Error; err != nil {
		_ = sqlDB.Close()
		_ = controlDB.Exec("DROP SCHEMA \"" + schemaName + "\" CASCADE").Error
		_ = controlSQLDB.Close()
		t.Fatalf("verify PostgreSQL search_path for disposable schema %q: %v", schemaName, err)
	}
	if currentSchema != schemaName {
		_ = sqlDB.Close()
		_ = controlDB.Exec("DROP SCHEMA \"" + schemaName + "\" CASCADE").Error
		_ = controlSQLDB.Close()
		t.Fatalf("PostgreSQL test search_path resolved schema %q, want %q", currentSchema, schemaName)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Errorf("close PostgreSQL test database: %v", err)
		}
		if err := controlDB.Exec("DROP SCHEMA \"" + schemaName + "\" CASCADE").Error; err != nil {
			t.Errorf("drop disposable PostgreSQL schema %q: %v", schemaName, err)
		}
		if err := controlSQLDB.Close(); err != nil {
			t.Errorf("close PostgreSQL control connection: %v", err)
		}
	})

	handler := &database.Handler{DB: db}
	if err := db.AutoMigrate(&events.Event{}, &EventIdempotencyBinding{}); err != nil {
		t.Fatalf("migrate PostgreSQL event tables in disposable schema %q: %v", schemaName, err)
	}
	if err := migrateEventCorrelationIndex(handler); err != nil {
		t.Fatalf("migrate PostgreSQL event correlation index in disposable schema %q: %v", schemaName, err)
	}
	if err := migrateEventQueryIndexes(handler); err != nil {
		t.Fatalf("migrate PostgreSQL event query indexes in disposable schema %q: %v", schemaName, err)
	}
	return &EventsPersister{DB: handler}, applicationName
}

func withPostgresDSNParams(dsn string, params map[string]string) string {
	if parsed, parseErr := url.Parse(dsn); parseErr == nil && parsed.Scheme != "" {
		query := parsed.Query()
		for key, value := range params {
			query.Set(key, value)
		}
		parsed.RawQuery = query.Encode()
		return parsed.String()
	}
	for key, value := range params {
		dsn += " " + key + "=" + value
	}
	return dsn
}

func conditionEvent(owner core.Uuid, key, description string) *events.EventBuilder {
	return events.NewEvent().
		FromOwner(owner).
		WithCategory("connection").
		WithAction("update").
		WithSeverity(events.Error).
		WithDescription(description).
		WithCorrelationKey(key)
}

func storedEvents(t *testing.T, p *EventsPersister, owner core.Uuid) []events.Event {
	t.Helper()
	var rows []events.Event
	if err := p.DB.Where("owner = ?", owner).Order("created_at asc").Find(&rows).Error; err != nil {
		t.Fatalf("read events: %v", err)
	}
	return rows
}

func cleanupPostgresEvents(t *testing.T, p *EventsPersister, owner core.Uuid) {
	t.Helper()
	t.Cleanup(func() {
		if err := p.DB.Where("owner = ?", owner).Delete(&events.Event{}).Error; err != nil {
			t.Errorf("clean up PostgreSQL events: %v", err)
		}
	})
}

// count and timeOf read optional fields without dereferencing nil, so a failing
// assertion reports instead of panicking and hiding the tests after it.
func count(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

func timeOf(at *time.Time) time.Time {
	if at == nil {
		return time.Time{}
	}
	return *at
}

func mustPersist(t *testing.T, p *EventsPersister, event *events.Event) PersistedEvent {
	t.Helper()
	persisted, err := p.PersistEvent(*event, "")
	if err != nil {
		t.Fatalf("PersistEvent: %v", err)
	}
	return persisted
}

func TestResolveConnectionConditionRollsBackOnUpdateFailure(t *testing.T) {
	persister := newCorrelationTestPersister(t)
	provider := &DefaultLocalProvider{EventsPersister: persister}
	connection := saveRecoveryTestConnection(t, persister)
	connectionID := connection.ID
	key := KubernetesUnreachableConditionKey(connectionID)
	owners := []uuid.UUID{mustUUID(t), mustUUID(t)}
	for _, owner := range owners {
		mustPersist(t, persister, conditionEvent(owner, key, "unreachable").Build())
	}

	updates := 0
	if err := persister.DB.Callback().Update().Before("gorm:update").Register("test:fail_second_update", func(tx *gorm.DB) {
		updates++
		if updates == 2 {
			_ = tx.AddError(errors.New("second update failed"))
		}
	}); err != nil {
		t.Fatalf("register update callback: %v", err)
	}
	recovery := events.NewEvent().ActedUpon(connectionID).WithSeverity(events.Success).Resolves(key, time.Now().UTC()).Build()
	resolved, err := provider.ResolveConnectionCondition(*recovery, connections.CONNECTED, connection.CreatedAt, nil)
	if err == nil || len(resolved) != 0 || updates != 2 {
		t.Fatalf("got %d resolved rows, %d updates and error %v, want failure on second update", len(resolved), updates, err)
	}
	for _, owner := range owners {
		rows := storedEvents(t, persister, owner)
		if len(rows) != 1 || rows[0].ResolvedAt != nil {
			t.Errorf("owner %s should still have one open condition after rollback, got %+v", owner, rows)
		}
	}
}

func saveRecoveryTestConnection(t *testing.T, persister *EventsPersister) connections.Connection {
	t.Helper()
	conn := connections.Connection{
		ID: mustUUID(t), Kind: "kubernetes", Name: "shared", ConnectionType: "platform", Status: connections.CONNECTED,
		CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	if err := persister.DB.Create(&conn).Error; err != nil {
		t.Fatalf("create connection: %v", err)
	}
	return conn
}

func TestResolveConnectionConditionRequiresCurrentStatus(t *testing.T) {
	persister := newCorrelationTestPersister(t)
	provider := &DefaultLocalProvider{EventsPersister: persister}
	conn := connections.Connection{
		ID: mustUUID(t), Kind: "kubernetes", Name: "shared", ConnectionType: "platform", Status: connections.CONNECTED,
	}
	if err := persister.DB.Create(&conn).Error; err != nil {
		t.Fatalf("create connection: %v", err)
	}
	owner := mustUUID(t)
	key := ConditionKey("k8s-connection", conn.ID.String(), "unreachable")
	opened := mustPersist(t, persister, conditionEvent(owner, key, "unreachable").Build())
	recovery := events.NewEvent().ActedUpon(conn.ID).WithSeverity(events.Success).Resolves(key, time.Now().UTC()).Build()
	if resolved, err := provider.ResolveConnectionCondition(*recovery, "", conn.CreatedAt, nil); err != nil || len(resolved) != 0 {
		t.Fatalf("recovery without an expected status resolved %d conditions, error %v", len(resolved), err)
	}
	connectionPersister := &ConnectionPersister{DB: persister.DB}
	if _, err := connectionPersister.UpdateConnectionStatusByID(conn.ID, connections.DISCONNECTED); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	resolved, err := provider.ResolveConnectionCondition(*recovery, connections.CONNECTED, conn.CreatedAt, nil)
	if err != nil || len(resolved) != 0 {
		t.Fatalf("stale discovery resolved %d conditions, error %v", len(resolved), err)
	}
	rows := storedEvents(t, persister, owner)
	if len(rows) != 1 || rows[0].ResolvedAt != nil {
		t.Fatalf("disconnected owner should still have one open condition, got %+v", rows)
	}
	if _, err := connectionPersister.UpdateConnectionStatusByID(conn.ID, connections.CONNECTED); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	recovery = events.NewEvent().ActedUpon(conn.ID).WithSeverity(events.Success).Resolves(key, time.Now().UTC()).Build()
	resolved, err = provider.ResolveConnectionCondition(*recovery, connections.CONNECTED, conn.CreatedAt, nil)
	if err != nil || len(resolved) != 1 || resolved[0].ID != opened.Event.ID || resolved[0].ResolvedAt == nil {
		t.Fatalf("current discovery resolved %+v, error %v", resolved, err)
	}
}

// A recovery closes conditions observed at or before its observation time and
// leaves a condition observed later open. lastSeenAt is that observation when
// the resolution carries one; otherwise it is resolvedAt.
func TestResolveConnectionConditionSkipsLaterObservations(t *testing.T) {
	observed := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	earlier := observed.Add(-time.Hour)
	later := observed.Add(time.Hour)

	for _, c := range []struct {
		name       string
		resolvedAt time.Time
		lastSeen   *time.Time
	}{
		{name: "resolvedAt", resolvedAt: observed},
		// resolvedAt is after the newer failure. lastSeenAt is the observation
		// that decides which rows close.
		{name: "lastSeenAt", resolvedAt: later, lastSeen: &observed},
	} {
		t.Run(c.name, func(t *testing.T) {
			persister := newCorrelationTestPersister(t)
			provider := &DefaultLocalProvider{EventsPersister: persister}
			connection := saveRecoveryTestConnection(t, persister)
			connectionID := connection.ID
			key := KubernetesUnreachableConditionKey(connectionID)
			earlyOwner, sameOwner, laterOwner := mustUUID(t), mustUUID(t), mustUUID(t)

			early := mustPersist(t, persister, conditionEvent(earlyOwner, key, "earlier failure").WithLastSeenAt(earlier).Build())
			same := mustPersist(t, persister, conditionEvent(sameOwner, key, "observed with the recovery").WithLastSeenAt(observed).Build())
			kept := mustPersist(t, persister, conditionEvent(laterOwner, key, "later failure").WithLastSeenAt(later).Build())

			recovery := events.NewEvent().ActedUpon(connectionID).WithSeverity(events.Success).WithDescription("connection reachable").
				Resolves(key, c.resolvedAt)
			if c.lastSeen != nil {
				recovery = recovery.WithLastSeenAt(*c.lastSeen)
			}
			resolved, err := provider.ResolveConnectionCondition(*recovery.Build(), connections.CONNECTED, connection.CreatedAt, nil)
			if err != nil {
				t.Fatalf("ResolveConnectionCondition: %v", err)
			}

			got := map[uuid.UUID]events.Event{}
			for _, event := range resolved {
				if event.Owner == nil {
					t.Fatal("resolved event has no owner")
				}
				got[*event.Owner] = event
			}
			if _, ok := got[laterOwner]; ok || len(resolved) != 2 {
				t.Fatalf("resolved %d rows, want the earlier and same-time rows only", len(resolved))
			}
			for _, want := range []struct {
				owner uuid.UUID
				id    uuid.UUID
			}{
				{earlyOwner, early.Event.ID},
				{sameOwner, same.Event.ID},
			} {
				event, ok := got[want.owner]
				if !ok || event.ID != want.id || event.ResolvedAt == nil || !event.ResolvedAt.UTC().Equal(c.resolvedAt) {
					t.Errorf("owner %s resolved event = %+v, want %s resolved at %s", want.owner, event, want.id, c.resolvedAt)
				}
			}

			open := storedEvents(t, persister, laterOwner)
			if len(open) != 1 || open[0].ID != kept.Event.ID || open[0].ResolvedAt != nil {
				t.Fatalf("later condition = %+v, want open row %s", open, kept.Event.ID)
			}
		})
	}
}

type postgresPersistResult struct {
	persisted PersistedEvent
	err       error
}

func TestPersistCorrelatedEventPostgresConcurrentCreates(t *testing.T) {
	p, _ := newPostgresCorrelationTestPersister(t)
	owner := mustUUID(t)
	cleanupPostgresEvents(t, p, owner)
	key := "meshery-server/postgres/concurrent-open"
	const writers = 8
	start := make(chan struct{})
	results := make(chan postgresPersistResult, writers)

	for i := 0; i < writers; i++ {
		go func() {
			<-start
			event := conditionEvent(owner, key, "concurrent occurrence").Build()
			persisted, err := p.PersistEvent(*event, "")
			results <- postgresPersistResult{persisted: persisted, err: err}
		}()
	}
	close(start)

	for i := 0; i < writers; i++ {
		got := <-results
		if got.err != nil {
			t.Fatalf("persist concurrent event: %v", got.err)
		}
	}

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want exactly one open event", len(rows))
	}
	if count(rows[0].OccurrenceCount) != writers {
		t.Fatalf("occurrence count = %d, want %d", count(rows[0].OccurrenceCount), writers)
	}
	if rows[0].ResolvedAt != nil {
		t.Fatalf("concurrent open event unexpectedly resolved at %v", rows[0].ResolvedAt)
	}
}

func TestPersistCorrelatedEventPostgresLocksAreScopedToOwnerAndKey(t *testing.T) {
	p, _ := newPostgresCorrelationTestPersister(t)
	owner := mustUUID(t)
	otherOwner := mustUUID(t)
	key := "meshery-server/postgres/locked-key"

	tx := p.DB.Begin()
	if tx.Error != nil {
		t.Fatalf("begin advisory-lock transaction: %v", tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Exec(
		"SELECT pg_advisory_xact_lock(hashtext(?), hashtext(?))",
		owner.String(),
		key,
	).Error; err != nil {
		t.Fatalf("lock owner/key pair: %v", err)
	}

	for _, test := range []struct {
		name  string
		owner core.Uuid
		key   string
	}{
		{name: "different key", owner: owner, key: key + "/other"},
		{name: "different owner", owner: otherOwner, key: key},
	} {
		t.Run(test.name, func(t *testing.T) {
			done := make(chan postgresPersistResult, 1)
			go func() {
				event := conditionEvent(test.owner, test.key, "independent condition").Build()
				persisted, err := p.PersistEvent(*event, "")
				done <- postgresPersistResult{persisted: persisted, err: err}
			}()

			select {
			case got := <-done:
				if got.err != nil {
					t.Fatalf("persist independent event: %v", got.err)
				}
				if got.persisted.Disposition != EventCreated {
					t.Fatalf("disposition = %s, want created", got.persisted.Disposition)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("event for a different owner/key pair blocked on the held advisory lock")
			}
		})
	}
}

func TestPersistCorrelatedEventPostgresSameIDIsReplayedConcurrently(t *testing.T) {
	p, _ := newPostgresCorrelationTestPersister(t)
	owner := mustUUID(t)
	cleanupPostgresEvents(t, p, owner)
	event := conditionEvent(owner, "meshery-server/postgres/concurrent-replay", "same event").Build()
	const retries = 8
	start := make(chan struct{})
	results := make(chan postgresPersistResult, retries)
	for i := 0; i < retries; i++ {
		go func() {
			<-start
			persisted, err := p.PersistEvent(*event, "")
			results <- postgresPersistResult{persisted: persisted, err: err}
		}()
	}
	close(start)

	created, replayed := 0, 0
	for i := 0; i < retries; i++ {
		got := <-results
		if got.err != nil {
			t.Fatalf("persist concurrent retry: %v", got.err)
		}
		switch got.persisted.Disposition {
		case EventCreated:
			created++
		case EventReplayed:
			replayed++
		default:
			t.Fatalf("got disposition %s, want created or replayed", got.persisted.Disposition)
		}
	}
	if created != 1 || replayed != retries-1 {
		t.Fatalf("got %d created and %d replayed, want 1 created and %d replayed", created, replayed, retries-1)
	}

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || count(rows[0].OccurrenceCount) != 1 {
		t.Fatalf("got %+v, want one uncounted stored event", rows)
	}
}

func TestPersistCorrelatedEventPostgresDoesNotOverwriteResolvedRow(t *testing.T) {
	p, applicationName := newPostgresCorrelationTestPersister(t)
	owner := mustUUID(t)
	cleanupPostgresEvents(t, p, owner)
	key := "meshery-server/postgres/concurrent-resolution"
	base := time.Now().UTC().Truncate(time.Microsecond)
	opened := mustPersist(t, p, conditionEvent(owner, key, "open").
		WithLastSeenAt(base).Build())

	tx := p.DB.Begin()
	if tx.Error != nil {
		t.Fatalf("begin row-lock transaction: %v", tx.Error)
	}
	var backendPID int
	if err := tx.Raw("SELECT pg_backend_pid()").Scan(&backendPID).Error; err != nil {
		_ = tx.Rollback().Error
		t.Fatalf("get locking backend PID: %v", err)
	}
	var locked events.Event
	if err := openCorrelatedEventQuery(tx, owner, key).Take(&locked).Error; err != nil {
		_ = tx.Rollback().Error
		t.Fatalf("lock open event: %v", err)
	}

	resolvedAt := base.Add(time.Hour)
	if err := tx.Model(&locked).Updates(map[string]interface{}{
		"resolved_at":  resolvedAt,
		"last_seen_at": resolvedAt,
		"updated_at":   resolvedAt,
	}).Error; err != nil {
		_ = tx.Rollback().Error
		t.Fatalf("stage event resolution: %v", err)
	}

	done := make(chan postgresPersistResult, 1)
	olderOccurrence := conditionEvent(owner, key, "late occurrence").
		WithLastSeenAt(base.Add(-time.Hour)).Build()
	go func() {
		persisted, err := p.PersistEvent(*olderOccurrence, "")
		done <- postgresPersistResult{persisted: persisted, err: err}
	}()

	if err := waitForPostgresBlockedWriter(p, applicationName, backendPID, 5*time.Second); err != nil {
		_ = tx.Rollback().Error
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Errorf("event writer did not finish after rolling back the blocking transaction")
		}
		t.Fatal(err)
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatalf("commit resolution: %v", err)
	}

	var persisted postgresPersistResult
	select {
	case persisted = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("event writer did not finish after the resolution lock was released")
	}
	if persisted.err != nil {
		t.Fatalf("persist concurrent occurrence: %v", persisted.err)
	}
	if persisted.persisted.Disposition != EventCreated || persisted.persisted.Event.ID == opened.Event.ID {
		t.Fatalf("late occurrence disposition = %s for %s; want a new event after the resolved row",
			persisted.persisted.Disposition, persisted.persisted.Event.ID)
	}

	var stored events.Event
	if err := p.DB.Where("id = ?", opened.Event.ID).Take(&stored).Error; err != nil {
		t.Fatalf("read resolved event: %v", err)
	}
	if stored.ResolvedAt == nil || !stored.ResolvedAt.Equal(resolvedAt) {
		t.Fatalf("resolved_at = %v, want %v", stored.ResolvedAt, resolvedAt)
	}
	if stored.LastSeenAt == nil || !stored.LastSeenAt.Equal(resolvedAt) {
		t.Fatalf("last_seen_at = %v, want %v", stored.LastSeenAt, resolvedAt)
	}
	if count(stored.OccurrenceCount) != 1 {
		t.Fatalf("resolved event occurrence count = %d, want 1", count(stored.OccurrenceCount))
	}
}

func TestResolveConnectionConditionPostgresPreservesConcurrentFailure(t *testing.T) {
	p, applicationName := newPostgresCorrelationTestPersister(t)
	provider := &DefaultLocalProvider{EventsPersister: p}
	owner := mustUUID(t)
	cleanupPostgresEvents(t, p, owner)
	if err := p.DB.AutoMigrate(&connections.Connection{}); err != nil {
		t.Fatalf("migrate connections: %v", err)
	}
	connection := saveRecoveryTestConnection(t, p)
	connectionID := connection.ID
	key := KubernetesUnreachableConditionKey(connectionID)
	base := time.Now().UTC().Truncate(time.Microsecond)
	opened := mustPersist(t, p, conditionEvent(owner, key, "unreachable").WithLastSeenAt(base).Build())

	// Hold an uncommitted, newer observation while shared recovery reads.
	tx := p.DB.Begin()
	if tx.Error != nil {
		t.Fatalf("begin failure transaction: %v", tx.Error)
	}
	defer tx.Rollback()
	var backendPID int
	if err := tx.Raw("SELECT pg_backend_pid()").Scan(&backendPID).Error; err != nil {
		t.Fatalf("get failure transaction backend PID: %v", err)
	}
	newer := base.Add(2 * time.Minute)
	if err := tx.Model(opened.Event).Update("last_seen_at", newer).Error; err != nil {
		t.Fatalf("stage newer failure: %v", err)
	}

	type result struct {
		resolved []events.Event
		err      error
	}
	done := make(chan result, 1)
	recovery := events.NewEvent().ActedUpon(connectionID).WithSeverity(events.Success).Resolves(key, base.Add(time.Minute)).Build()
	go func() {
		resolved, err := provider.ResolveConnectionCondition(*recovery, connections.CONNECTED, connection.CreatedAt, nil)
		done <- result{resolved: resolved, err: err}
	}()

	if err := waitForPostgresBlockedWriter(p, applicationName, backendPID, 5*time.Second); err != nil {
		_ = tx.Rollback().Error
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("shared recovery did not finish after rollback")
		}
		t.Fatal(err)
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatalf("commit newer failure: %v", err)
	}

	select {
	case got := <-done:
		if got.err != nil || len(got.resolved) != 0 {
			t.Fatalf("shared recovery returned %d resolved rows and error %v, want no resolutions", len(got.resolved), got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shared recovery did not finish after the failure committed")
	}

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || rows[0].ResolvedAt != nil || rows[0].LastSeenAt == nil || !rows[0].LastSeenAt.Equal(newer) {
		t.Fatalf("stored conditions = %+v, want the newer failure still open", rows)
	}
}

func TestPersistKubernetesConnectionFailurePostgresWaitsForRecovery(t *testing.T) {
	p, applicationName := newPostgresCorrelationTestPersister(t)
	if err := p.DB.AutoMigrate(&connections.Connection{}); err != nil {
		t.Fatal(err)
	}
	conn := saveRecoveryTestConnection(t, p)
	if err := p.DB.Model(&conn).UpdateColumn("status", connections.NOTFOUND).Error; err != nil {
		t.Fatal(err)
	}
	tx := p.DB.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	var backendPID int
	if err := tx.Raw("SELECT pg_backend_pid()").Scan(&backendPID).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Model(&conn).UpdateColumn("status", connections.CONNECTED).Error; err != nil {
		t.Fatal(err)
	}
	owner := mustUUID(t)
	failure := conditionEvent(owner, KubernetesUnreachableConditionKey(conn.ID), "unreachable").ActedUpon(conn.ID).Build()
	done := make(chan postgresPersistResult, 1)
	go func() {
		persisted, err := p.PersistKubernetesConnectionFailure(*failure, conn.CreatedAt)
		done <- postgresPersistResult{persisted: persisted, err: err}
	}()
	waitErr := waitForPostgresBlockedWriter(p, applicationName, backendPID, 5*time.Second)
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-done:
		if result.err != nil || result.persisted.Event != nil {
			t.Fatalf("late failure returned %+v, error %v, want no stored event", result.persisted, result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("late failure did not finish after recovery committed")
	}
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	if rows := storedEvents(t, p, owner); len(rows) != 0 {
		t.Fatalf("late first occurrence stored %+v", rows)
	}
}

func TestResolveConnectionConditionPostgresWaitsForDisconnect(t *testing.T) {
	p, applicationName := newPostgresCorrelationTestPersister(t)
	if err := p.DB.AutoMigrate(&connections.Connection{}); err != nil {
		t.Fatalf("migrate connections: %v", err)
	}
	connection := saveRecoveryTestConnection(t, p)
	owner := mustUUID(t)
	key := KubernetesUnreachableConditionKey(connection.ID)
	mustPersist(t, p, conditionEvent(owner, key, "unreachable").Build())

	tx := p.DB.Begin()
	if tx.Error != nil {
		t.Fatalf("begin disconnect: %v", tx.Error)
	}
	defer tx.Rollback()
	var backendPID int
	if err := tx.Raw("SELECT pg_backend_pid()").Scan(&backendPID).Error; err != nil {
		t.Fatalf("get disconnect backend PID: %v", err)
	}
	if err := tx.Model(&connection).UpdateColumn("status", connections.DISCONNECTED).Error; err != nil {
		t.Fatalf("stage disconnect: %v", err)
	}

	done := make(chan error, 1)
	recovery := events.NewEvent().ActedUpon(connection.ID).WithSeverity(events.Success).Resolves(key, time.Now().UTC()).Build()
	go func() {
		provider := &DefaultLocalProvider{EventsPersister: p}
		resolved, err := provider.ResolveConnectionCondition(*recovery, connections.CONNECTED, connection.CreatedAt, nil)
		if err == nil && len(resolved) != 0 {
			err = fmt.Errorf("resolved %d conditions after disconnect", len(resolved))
		}
		done <- err
	}()
	waitErr := waitForPostgresBlockedWriter(p, applicationName, backendPID, 5*time.Second)
	if err := tx.Commit().Error; err != nil {
		t.Fatalf("commit disconnect: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recovery did not finish after disconnect committed")
	}
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || rows[0].ResolvedAt != nil {
		t.Fatalf("stored conditions = %+v, want the original condition still open", rows)
	}
}

func waitForPostgresBlockedWriter(p *EventsPersister, applicationName string, blockingPID int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var blocked bool
		err := p.DB.Raw(`
			SELECT EXISTS (
				SELECT 1
				FROM pg_stat_activity
				WHERE application_name = ?
				  AND pid <> ?
				  AND wait_event_type = 'Lock'
				  AND ? = ANY(pg_blocking_pids(pid))
			)`, applicationName, blockingPID, blockingPID).Scan(&blocked).Error
		if err != nil {
			return fmt.Errorf("check PostgreSQL lock wait: %w", err)
		}
		if blocked {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("writer did not block on PostgreSQL backend %d within %s", blockingPID, timeout)
}

// An event that sets none of the new fields is recorded as a new row every
// time, exactly as before correlation existed; the only field it gains is the
// server's source.
func TestPersistEventWithoutCorrelationKeyRecordsEveryEvent(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)

	for i := 0; i < 2; i++ {
		mustPersist(t, p, events.NewEvent().FromOwner(owner).WithCategory("connection").WithAction("update").
			WithSeverity(events.Error).WithDescription("same failure").Build())
	}

	rows := storedEvents(t, p, owner)
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2: uncorrelated events must never be rolled up", len(rows))
	}
	for _, row := range rows {
		if row.CorrelationKey != nil || row.OccurrenceCount != nil || row.FirstSeenAt != nil ||
			row.LastSeenAt != nil || row.ResolvedAt != nil || row.TraceID != nil || row.ParentID != nil {
			t.Errorf("uncorrelated event gained correlation fields: %+v", row)
		}
		if row.Source == nil || *row.Source != EventSourceServer {
			t.Errorf("source = %v, want %q", row.Source, EventSourceServer)
		}
	}
}

// A producer's own source is kept.
func TestPersistEventKeepsProducerSource(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)

	mustPersist(t, p, events.NewEvent().FromOwner(owner).WithCategory("design").WithAction("save").
		WithSeverity(events.Informational).WithSource("meshery-adapter-istio").Build())

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || rows[0].Source == nil || *rows[0].Source != "meshery-adapter-istio" {
		t.Fatalf("got %+v, want one row with the producer's source", rows)
	}
}

// A client's event is recorded with its source as sent, none when it sent none.
func TestPersistClientEventKeepsTheClientsSource(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)

	for _, source := range []string{"", "meshery-ui"} {
		builder := events.NewEvent().FromOwner(owner).WithCategory("design").WithAction("save").
			WithSeverity(events.Informational).WithDescription("client " + source)
		if source != "" {
			builder = builder.WithSource(source)
		}
		if _, err := p.PersistClientEvent(*builder.Build(), ""); err != nil {
			t.Fatalf("PersistClientEvent: %v", err)
		}
	}

	for _, row := range storedEvents(t, p, owner) {
		switch row.Description {
		case "client ":
			if row.Source != nil {
				t.Errorf("source = %q, want none for a client that sent none", *row.Source)
			}
		case "client meshery-ui":
			if row.Source == nil || *row.Source != "meshery-ui" {
				t.Errorf("source = %v, want the client's", row.Source)
			}
		}
	}
}

func TestPersistEventCountsOccurrencesOfOpenCondition(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	key := ConditionKey("k8s-connection", mustUUID(t).String(), "unreachable")

	before := time.Now().UTC().Add(-time.Second)
	mustPersist(t, p, conditionEvent(owner, key, "first occurrence").Build())

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 {
		t.Fatalf("got %d rows after opening the condition, want 1", len(rows))
	}
	opened := rows[0]
	if opened.OccurrenceCount == nil || *opened.OccurrenceCount != 1 {
		t.Fatalf("occurrenceCount = %v, want 1 on opening", opened.OccurrenceCount)
	}
	if opened.FirstSeenAt == nil || opened.LastSeenAt == nil || opened.FirstSeenAt.Before(before) || !opened.FirstSeenAt.Equal(*opened.LastSeenAt) {
		t.Fatalf("firstSeenAt/lastSeenAt = %v/%v, want both the time of receipt", opened.FirstSeenAt, opened.LastSeenAt)
	}

	later := time.Now().UTC().Add(time.Hour)
	mustPersist(t, p, conditionEvent(owner, key, "second occurrence").WithOccurrenceCount(3).WithLastSeenAt(later).Build())

	rows = storedEvents(t, p, owner)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1: an occurrence of an open condition records nothing new", len(rows))
	}
	counted := rows[0]
	if counted.ID != opened.ID {
		t.Fatalf("occurrence counted on %s, want the open event %s", counted.ID, opened.ID)
	}
	if counted.OccurrenceCount == nil || *counted.OccurrenceCount != 4 {
		t.Fatalf("occurrenceCount = %v, want 1 + 3", counted.OccurrenceCount)
	}
	if counted.LastSeenAt == nil || !counted.LastSeenAt.Equal(later) {
		t.Fatalf("lastSeenAt = %v, want the occurrence's %v", counted.LastSeenAt, later)
	}
	if !timeOf(counted.FirstSeenAt).Equal(timeOf(opened.FirstSeenAt)) || counted.Description != "first occurrence" {
		t.Fatalf("an occurrence changed fields it must keep: firstSeenAt %v, description %q", counted.FirstSeenAt, counted.Description)
	}
	if !counted.UpdatedAt.After(opened.UpdatedAt) && !counted.UpdatedAt.Equal(opened.UpdatedAt) {
		t.Fatalf("updatedAt moved backwards: %v -> %v", opened.UpdatedAt, counted.UpdatedAt)
	}

	// An occurrence reported as seen earlier than the condition's latest one
	// leaves lastSeenAt at the later time.
	mustPersist(t, p, conditionEvent(owner, key, "late report").WithLastSeenAt(later.Add(-30*time.Minute)).Build())
	rows = storedEvents(t, p, owner)
	if len(rows) != 1 || count(rows[0].OccurrenceCount) != 5 || !timeOf(rows[0].LastSeenAt).Equal(later) {
		t.Fatalf("got %+v, want one row counting 5 with lastSeenAt %v", rows, later)
	}
}

// PersistEvent returns the event as stored and what it did: the new row when
// one is created, and the condition's open row, as updated, when an occurrence
// is counted on it or it is resolved. That is the event a caller broadcasts.
func TestPersistEventReturnsTheStoredEvent(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	key := "meshery-server/k8s-connection/r/unreachable"

	opened := mustPersist(t, p, conditionEvent(owner, key, "unreachable").Build())
	if rows := storedEvents(t, p, owner); opened.Disposition != EventCreated || len(rows) != 1 || opened.Event.ID != rows[0].ID {
		t.Fatalf("opening: %s %s, want created and the stored row %+v", opened.Disposition, opened.Event.ID, rows)
	}

	sent := conditionEvent(owner, key, "still unreachable").Build()
	counted := mustPersist(t, p, sent)
	if counted.Disposition != EventIncremented || counted.Event.ID != opened.Event.ID || count(counted.Event.OccurrenceCount) != 2 {
		t.Fatalf("occurrence: %s %s count %d, want incremented %s count 2 (sent %s)",
			counted.Disposition, counted.Event.ID, count(counted.Event.OccurrenceCount), opened.Event.ID, sent.ID)
	}

	resolvedAt := time.Now().UTC().Add(time.Minute).Truncate(time.Second)
	sent = events.NewEvent().FromOwner(owner).WithCategory("connection").WithAction("update").
		WithSeverity(events.Success).WithDescription("reachable again").Resolves(key, resolvedAt).Build()
	resolved := mustPersist(t, p, sent)
	if resolved.Disposition != EventResolved || resolved.Event.ID != opened.Event.ID ||
		!timeOf(resolved.Event.ResolvedAt).Equal(resolvedAt) || resolved.Event.Description != "reachable again" ||
		count(resolved.Event.OccurrenceCount) != 2 {
		t.Fatalf("resolution: %s %+v, want resolved %s with the resolution applied", resolved.Disposition, resolved.Event, opened.Event.ID)
	}

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || rows[0].ID != resolved.Event.ID || !timeOf(rows[0].ResolvedAt).Equal(resolvedAt) {
		t.Fatalf("got %+v, want the one stored row the persister returned", rows)
	}
}

func TestPersistEventOpeningTakesTheProducersTimes(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)

	lastSeen := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	mustPersist(t, p, conditionEvent(owner, "meshery-server/k8s-connection/a/unreachable", "seen once").WithLastSeenAt(lastSeen).Build())

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || !timeOf(rows[0].FirstSeenAt).Equal(lastSeen) || !timeOf(rows[0].LastSeenAt).Equal(lastSeen) {
		t.Fatalf("got %+v, want firstSeenAt defaulted to the payload's lastSeenAt %v", rows, lastSeen)
	}
}

func TestPersistEventResolutionClosesTheOpenCondition(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	key := "meshery-server/k8s-connection/b/unreachable"

	mustPersist(t, p, conditionEvent(owner, key, "unreachable").Build())
	resolvedAt := time.Now().UTC().Add(time.Minute).Truncate(time.Second)
	mustPersist(t, p, events.NewEvent().FromOwner(owner).WithCategory("connection").WithAction("update").
		WithSeverity(events.Success).WithDescription("reachable again").WithOccurrenceCount(5).Resolves(key, resolvedAt).Build())

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1: a resolution of an open condition records nothing new", len(rows))
	}
	if rows[0].ResolvedAt == nil || !rows[0].ResolvedAt.Equal(resolvedAt) {
		t.Fatalf("resolvedAt = %v, want %v", rows[0].ResolvedAt, resolvedAt)
	}
	// The closed event says what cleared and when it was last seen.
	if rows[0].Severity != events.Success || rows[0].Description != "reachable again" {
		t.Fatalf("closed event severity %q description %q, want the resolution's", rows[0].Severity, rows[0].Description)
	}
	if !timeOf(rows[0].LastSeenAt).Equal(resolvedAt) {
		t.Fatalf("lastSeenAt = %v, want the resolution time %v", rows[0].LastSeenAt, resolvedAt)
	}
	if rows[0].Category != "connection" || count(rows[0].OccurrenceCount) != 1 {
		t.Fatalf("a resolution changed fields it must keep (it is a close, not an occurrence): %+v", rows[0])
	}

	// Once closed, the next occurrence opens a new condition.
	mustPersist(t, p, conditionEvent(owner, key, "unreachable again").Build())
	rows = storedEvents(t, p, owner)
	if len(rows) != 2 || rows[1].ResolvedAt != nil || count(rows[1].OccurrenceCount) != 1 || rows[1].Description != "unreachable again" {
		t.Fatalf("got %+v, want a second, open event with one occurrence", rows)
	}
}

// A resolution reported as seen before the condition's latest occurrence
// leaves lastSeenAt at the later time.
func TestPersistEventResolutionKeepsTheLaterLastSeenAt(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	key := "meshery-server/k8s-connection/h/unreachable"

	latest := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	mustPersist(t, p, conditionEvent(owner, key, "unreachable").WithLastSeenAt(latest).Build())
	mustPersist(t, p, events.NewEvent().FromOwner(owner).WithCategory("connection").WithAction("update").
		WithSeverity(events.Success).WithDescription("restored").Resolves(key, latest.Add(-time.Minute)).Build())

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || !timeOf(rows[0].LastSeenAt).Equal(latest) {
		t.Fatalf("got %+v, want lastSeenAt kept at %v", rows, latest)
	}
}

func TestPersistEventResolutionWithNoOpenConditionIsRecorded(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)

	mustPersist(t, p, events.NewEvent().FromOwner(owner).WithCategory("connection").WithAction("update").
		WithSeverity(events.Success).WithDescription("reachable").Resolves("meshery-server/k8s-connection/c/unreachable", time.Now()).Build())

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || rows[0].ResolvedAt == nil {
		t.Fatalf("got %+v, want one already resolved event", rows)
	}
	resolvedAt := timeOf(rows[0].ResolvedAt)
	if count(rows[0].OccurrenceCount) != 1 || !timeOf(rows[0].FirstSeenAt).Equal(resolvedAt) || !timeOf(rows[0].LastSeenAt).Equal(resolvedAt) {
		t.Fatalf("got count %d firstSeenAt %v lastSeenAt %v, want 1 and both at resolvedAt %v",
			count(rows[0].OccurrenceCount), rows[0].FirstSeenAt, rows[0].LastSeenAt, resolvedAt)
	}
}

// A resolution recorded with no open condition keeps the occurrence fields the
// producer sent.
func TestPersistEventResolutionWithNoOpenConditionKeepsTheProducersTimes(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)

	firstSeen := time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC)
	lastSeen := firstSeen.Add(10 * time.Minute)
	resolvedAt := lastSeen.Add(time.Minute)
	mustPersist(t, p, events.NewEvent().FromOwner(owner).WithCategory("connection").WithAction("update").
		WithSeverity(events.Success).WithDescription("restored").WithOccurrenceCount(4).
		WithFirstSeenAt(firstSeen).WithLastSeenAt(lastSeen).
		Resolves("meshery-server/k8s-connection/i/unreachable", resolvedAt).Build())

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || count(rows[0].OccurrenceCount) != 4 ||
		!timeOf(rows[0].FirstSeenAt).Equal(firstSeen) || !timeOf(rows[0].LastSeenAt).Equal(lastSeen) {
		t.Fatalf("got %+v, want the producer's count 4, firstSeenAt %v and lastSeenAt %v", rows, firstSeen, lastSeen)
	}
}

func TestPersistEventScopesConditionsToTheOwner(t *testing.T) {
	p := newCorrelationTestPersister(t)
	alice, bob := mustUUID(t), mustUUID(t)
	key := "meshery-server/k8s-connection/d/unreachable"

	mustPersist(t, p, conditionEvent(alice, key, "alice").Build())
	mustPersist(t, p, conditionEvent(bob, key, "bob").Build())

	if a, b := storedEvents(t, p, alice), storedEvents(t, p, bob); len(a) != 1 || len(b) != 1 {
		t.Fatalf("got %d and %d rows, want one open condition per owner", len(a), len(b))
	}
}

// An event that identifies no user is recorded without being correlated, as
// createEvent does for a call that identifies no user.
func TestPersistEventWithoutOwnerIsNotCorrelated(t *testing.T) {
	p := newCorrelationTestPersister(t)
	system := mustUUID(t)
	key := "meshery-server/registry/seed/failed"

	for i := 0; i < 2; i++ {
		mustPersist(t, p, events.NewEvent().FromSystem(system).WithCategory("registry").WithAction("seed").
			WithSeverity(events.Error).WithCorrelationKey(key).Build())
	}

	var count int64
	if err := p.DB.Model(&events.Event{}).Where("correlation_key = ?", key).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("got %d rows, want 2 uncorrelated system events", count)
	}
}

// An event owned by the zero UUID (what ResolveUserAndSystemID yields when no
// user is on the request) identifies no user, so every open occurrence of its
// condition is recorded uncorrelated rather than rejected by the open-condition
// index.
func TestPersistEventWithZeroOwnerIsNotCorrelated(t *testing.T) {
	p := newCorrelationTestPersister(t)
	key := "meshery-server/k8s-connection/z/unreachable"

	for i := 0; i < 2; i++ {
		mustPersist(t, p, conditionEvent(core.Uuid{}, key, "zero owner").Build())
	}

	var count int64
	if err := p.DB.Model(&events.Event{}).Where("correlation_key = ?", key).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("got %d rows, want 2 uncorrelated zero-owner events", count)
	}
}

// A row an older server recorded open without a count counts as one
// occurrence.
func TestPersistEventCountsAnOpenRowWithoutACount(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	key := "meshery-server/k8s-connection/e/unreachable"

	legacy := conditionEvent(owner, key, "recorded without a count").Build()
	if err := p.DB.Create(legacy).Error; err != nil {
		t.Fatalf("seed open row: %v", err)
	}
	mustPersist(t, p, conditionEvent(owner, key, "occurrence").Build())

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || count(rows[0].OccurrenceCount) != 2 {
		t.Fatalf("got %+v, want the open row counted to 2", rows)
	}
}

func TestOpenEventCorrelationIndexAllowsOneOpenEventPerOwnerAndKey(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	key := "meshery-server/k8s-connection/f/unreachable"

	if err := p.DB.Create(conditionEvent(owner, key, "open").Build()).Error; err != nil {
		t.Fatalf("first open row: %v", err)
	}
	err := p.DB.Create(conditionEvent(owner, key, "second open").Build()).Error
	if err == nil {
		t.Fatal("a second open event with the same owner and key was accepted")
	}
	if !isUniqueViolation(err) {
		t.Fatalf("isUniqueViolation(%v) = false, want true so PersistEvent retries", err)
	}

	// Resolved rows and rows without a key stay outside the index.
	resolved := conditionEvent(owner, key, "resolved").WithResolvedAt(time.Now()).Build()
	if err := p.DB.Create(resolved).Error; err != nil {
		t.Fatalf("resolved row with the same key: %v", err)
	}
	for i := 0; i < 2; i++ {
		plain := events.NewEvent().FromOwner(owner).WithCategory("connection").WithAction("update").WithSeverity(events.Error).Build()
		if err := p.DB.Create(plain).Error; err != nil {
			t.Fatalf("row without a key: %v", err)
		}
	}
}

// Concurrent occurrences of one condition (the K8s middleware discovers each
// connection in its own goroutine, on every request) open it once and count
// every occurrence.
func TestPersistEventCountsConcurrentOccurrencesOnce(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	key := "meshery-server/k8s-connection/g/unreachable"

	const n = 16
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := p.PersistEvent(*conditionEvent(owner, key, "occurrence").Build(), "")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("PersistEvent: %v", err)
		}
	}

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || count(rows[0].OccurrenceCount) != n {
		t.Fatalf("got %+v, want one row counting %d occurrences", rows, n)
	}
}

func TestConditionKeyQualifiesBySourceAndComponent(t *testing.T) {
	cases := []struct {
		component, subject, condition, want string
	}{
		{"k8s-connection", "5b0b1c2d", "unreachable", "meshery-server/k8s-connection/5b0b1c2d/unreachable"},
		{" k8s-connection ", "a/b", "", "meshery-server/k8s-connection/a-b/unknown"},
	}
	for _, c := range cases {
		if got := ConditionKey(c.component, c.subject, c.condition); got != c.want {
			t.Errorf("ConditionKey(%q, %q, %q) = %q, want %q", c.component, c.subject, c.condition, got, c.want)
		}
	}
}

// receiveSystemEvent returns the next event published on ch.
func receiveSystemEvent(t *testing.T, ch chan interface{}) *events.Event {
	t.Helper()
	select {
	case data := <-ch:
		event, ok := data.(*events.Event)
		if !ok {
			t.Fatalf("published %T, want *events.Event", data)
		}
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("no event was published")
		return nil
	}
}

// A system event constructed without the builder carries no ID; it is
// broadcast as stored, with the stored row's ID and the server's source.
func TestPersistAndPublishSystemEventBroadcastsTheStoredRow(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	broadcaster := NewBroadcaster("test")
	ch, unsubscribe := broadcaster.Subscribe(owner)
	defer unsubscribe()

	sent := events.NewEvent().FromOwner(owner).WithCategory("registration").WithAction("get_summary").
		WithSeverity(events.Informational).WithDescription("system event").Build()
	// events.NewEvent mints an ID; an event constructed without the
	// builder carries none, which is the case under test.
	sent.ID = uuid.Nil
	if err := PersistAndPublishSystemEvent(p, broadcaster, owner, sent); err != nil {
		t.Fatalf("PersistAndPublishSystemEvent: %v", err)
	}

	got := receiveSystemEvent(t, ch)
	rows := storedEvents(t, p, owner)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	if got.ID.IsNil() || got.ID != rows[0].ID {
		t.Fatalf("broadcast ID %s, stored ID %s; want the stored, non-zero ID", got.ID, rows[0].ID)
	}
	if got.Source == nil || *got.Source != EventSourceServer {
		t.Fatalf("broadcast source %v, want %q", got.Source, EventSourceServer)
	}
}

// A system event that counts an occurrence on, or resolves, an open condition
// is broadcast as the condition's stored event, never as the event sent.
func TestPersistAndPublishSystemEventBroadcastsTheCondition(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	key := "meshery-server/k8s-connection/c/unreachable"
	broadcaster := NewBroadcaster("test")
	ch, unsubscribe := broadcaster.Subscribe(owner)
	defer unsubscribe()

	if err := PersistAndPublishSystemEvent(p, broadcaster, owner, conditionEvent(owner, key, "unreachable").Build()); err != nil {
		t.Fatalf("open: %v", err)
	}
	opened := receiveSystemEvent(t, ch)

	occurrence := conditionEvent(owner, key, "still unreachable").Build()
	if err := PersistAndPublishSystemEvent(p, broadcaster, owner, occurrence); err != nil {
		t.Fatalf("occurrence: %v", err)
	}
	if got := receiveSystemEvent(t, ch); got.ID != opened.ID || count(got.OccurrenceCount) != 2 {
		t.Fatalf("occurrence broadcast ID %s count %d, want the condition %s with 2", got.ID, count(got.OccurrenceCount), opened.ID)
	}

	resolution := events.NewEvent().FromOwner(owner).WithCategory("connection").WithAction("update").
		WithSeverity(events.Success).WithDescription("reachable again").Resolves(key, time.Now().UTC()).Build()
	if err := PersistAndPublishSystemEvent(p, broadcaster, owner, resolution); err != nil {
		t.Fatalf("resolution: %v", err)
	}
	if got := receiveSystemEvent(t, ch); got.ID != opened.ID || got.ResolvedAt == nil {
		t.Fatalf("resolution broadcast ID %s resolvedAt %v, want the condition %s, resolved", got.ID, got.ResolvedAt, opened.ID)
	}
	if rows := storedEvents(t, p, owner); len(rows) != 1 {
		t.Fatalf("got %d rows, want the one condition", len(rows))
	}
}

type errSystemEventPersister struct {
	err       error
	persisted *PersistedEvent
}

func (m *errSystemEventPersister) PersistSystemEvent(event events.Event) (PersistedEvent, error) {
	if m.err != nil {
		return PersistedEvent{}, m.err
	}
	if m.persisted != nil {
		return *m.persisted, nil
	}
	return PersistedEvent{Event: &event, Disposition: EventCreated}, nil
}

// PersistAndPublishSystemEvent suppresses broadcast when persistence fails to
// prevent ghost notifications, and broadcasts nothing when the stored event is unknown.
func TestPersistAndPublishSystemEvent_SuppressesBroadcastOnError(t *testing.T) {
	owner := mustUUID(t)
	broadcaster := NewBroadcaster("test")
	ch, unsubscribe := broadcaster.Subscribe(owner)
	defer unsubscribe()

	sent := events.NewEvent().FromOwner(owner).WithCategory("connection").WithAction("update").
		WithSeverity(events.Error).WithDescription("system failure").Build()

	// 1. Persistence returns an error -> must not broadcast, must return error
	expectedErr := errors.New("database locked")
	errPersister := &errSystemEventPersister{err: expectedErr}
	err := PersistAndPublishSystemEvent(errPersister, broadcaster, owner, sent)
	if !errors.Is(err, expectedErr) {
		t.Fatalf("got err %v, want %v", err, expectedErr)
	}
	select {
	case got := <-ch:
		t.Fatalf("unexpected broadcast %v when system event persistence failed", got)
	case <-time.After(100 * time.Millisecond):
	}

	// 2. Stored event is unknown (persisted.Event == nil) -> must not broadcast, returns nil
	nilPersister := &errSystemEventPersister{persisted: &PersistedEvent{Disposition: EventIncremented}}
	err = PersistAndPublishSystemEvent(nilPersister, broadcaster, owner, sent)
	if err != nil {
		t.Fatalf("got err %v, want nil", err)
	}
	select {
	case got := <-ch:
		t.Fatalf("unexpected broadcast %v when stored event is nil", got)
	case <-time.After(100 * time.Millisecond):
	}

	// 3. Persister is nil -> broadcasts as sent, returns nil
	err = PersistAndPublishSystemEvent(nil, broadcaster, owner, sent)
	if err != nil {
		t.Fatalf("got err %v, want nil", err)
	}
	got := receiveSystemEvent(t, ch)
	if got.ID != sent.ID {
		t.Fatalf("broadcast ID %s, want sent ID %s", got.ID, sent.ID)
	}
}

// A new event is inserted once, with the ID its builder minted, and a retry of
// the same event value records nothing new: it is answered as a replay with
// the stored event.
func TestPersistEventInsertsANewEventOnceWithItsBuilderID(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	sent := events.NewEvent().FromOwner(owner).WithCategory("design").WithAction("save").
		WithSeverity(events.Informational).WithDescription("saved").Build()

	first := mustPersist(t, p, sent)
	if first.Disposition != EventCreated || first.Event.ID != sent.ID {
		t.Fatalf("first persist = %s with ID %s, want created with the builder's ID %s", first.Disposition, first.Event.ID, sent.ID)
	}
	retry := mustPersist(t, p, sent)
	if retry.Disposition != EventReplayed || retry.Event.ID != sent.ID {
		t.Fatalf("retry = %s with ID %s, want replayed with ID %s", retry.Disposition, retry.Event.ID, sent.ID)
	}
	if rows := storedEvents(t, p, owner); len(rows) != 1 || rows[0].ID != sent.ID {
		t.Fatalf("got %+v, want one row with the builder's ID", rows)
	}
}

// A retry of the event that opened a condition is a replay, not a second
// occurrence; a retry of a resolution recorded with no open condition is a
// replay, not a second resolved row.
func TestPersistEventRetryOfACorrelatedEventIsAReplay(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)

	opening := conditionEvent(owner, "k", "down").Build()
	mustPersist(t, p, opening)
	retry := mustPersist(t, p, opening)
	if retry.Disposition != EventReplayed || retry.Event.ID != opening.ID {
		t.Fatalf("retry of the opening event = %s with ID %s, want replayed with ID %s", retry.Disposition, retry.Event.ID, opening.ID)
	}
	if rows := storedEvents(t, p, owner); len(rows) != 1 || count(rows[0].OccurrenceCount) != 1 {
		t.Fatalf("got %+v, want the one open row still at count 1", rows)
	}

	other := mustUUID(t)
	resolvedAt := time.Now().UTC()
	resolution := conditionEvent(other, "k", "cleared").WithResolvedAt(resolvedAt).Build()
	mustPersist(t, p, resolution)
	again := mustPersist(t, p, resolution)
	if again.Disposition != EventReplayed || again.Event.ID != resolution.ID {
		t.Fatalf("retry of the resolution = %s with ID %s, want replayed with ID %s", again.Disposition, again.Event.ID, resolution.ID)
	}
	if rows := storedEvents(t, p, other); len(rows) != 1 {
		t.Fatalf("got %d rows, want the one resolved row", len(rows))
	}
}

// An occurrenceCount below 1 counts as one occurrence, both for the event that
// opens a condition and for one counted on it: a server producer's zero or
// negative count never leaves the count unchanged or decrements it.
func TestPersistEventClampsTheOccurrenceCountToOne(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)

	for _, n := range []int{0, -3} {
		n := n
		event := conditionEvent(owner, "k", "down").Build()
		event.OccurrenceCount = &n
		mustPersist(t, p, event)
	}
	rows := storedEvents(t, p, owner)
	if len(rows) != 1 || count(rows[0].OccurrenceCount) != 2 {
		t.Fatalf("got %+v, want one open row at count 2", rows)
	}
}

func withKey(event *events.Event, key string) *events.Event {
	event.IdempotencyKey = &key
	return event
}

// A create carrying an idempotencyKey its caller already used records and
// changes nothing, whatever the rest of the payload says, and is answered with
// the event the key is bound to: the recorded event, or the condition's event
// for a key that counted an occurrence or resolved it.
func TestPersistEventReplaysAnIdempotencyKey(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)

	created := mustPersist(t, p, withKey(events.NewEvent().FromOwner(owner).WithCategory("perf").WithAction("run").
		WithSeverity(events.Informational).WithDescription("first").Build(), "run-1"))
	retry := mustPersist(t, p, withKey(events.NewEvent().FromOwner(owner).WithCategory("perf").WithAction("run").
		WithSeverity(events.Error).WithDescription("different payload").Build(), "run-1"))
	if retry.Disposition != EventReplayed || retry.Event.ID != created.Event.ID || retry.Event.Description != "first" {
		t.Fatalf("retry = %s %s %q, want replayed %s %q", retry.Disposition, retry.Event.ID, retry.Event.Description, created.Event.ID, "first")
	}

	opened := mustPersist(t, p, conditionEvent(owner, "k", "down").Build())
	counted := mustPersist(t, p, withKey(conditionEvent(owner, "k", "down").Build(), "occ-1"))
	if counted.Disposition != EventIncremented {
		t.Fatalf("keyed occurrence = %s, want incremented", counted.Disposition)
	}
	again := mustPersist(t, p, withKey(conditionEvent(owner, "k", "down").Build(), "occ-1"))
	if again.Disposition != EventReplayed || again.Event.ID != opened.Event.ID || count(again.Event.OccurrenceCount) != 2 {
		t.Fatalf("retried occurrence = %s %s count %d, want replayed %s count 2",
			again.Disposition, again.Event.ID, count(again.Event.OccurrenceCount), opened.Event.ID)
	}

	resolution := withKey(conditionEvent(owner, "k", "up").WithResolvedAt(time.Now().UTC()).Build(), "res-1")
	if got := mustPersist(t, p, resolution); got.Disposition != EventResolved {
		t.Fatalf("keyed resolution = %s, want resolved", got.Disposition)
	}
	retried := withKey(conditionEvent(owner, "k", "up").WithResolvedAt(time.Now().UTC()).Build(), "res-1")
	if got := mustPersist(t, p, retried); got.Disposition != EventReplayed || got.Event.ID != opened.Event.ID {
		t.Fatalf("retried resolution = %s %s, want replayed %s", got.Disposition, got.Event.ID, opened.Event.ID)
	}
	if rows := storedEvents(t, p, owner); len(rows) != 2 {
		t.Fatalf("got %d rows, want the created event and the condition", len(rows))
	}

	// Keys are scoped to the caller: another owner's key is its own.
	other := mustUUID(t)
	if got := mustPersist(t, p, withKey(events.NewEvent().FromOwner(other).WithCategory("perf").WithAction("run").
		WithSeverity(events.Informational).Build(), "run-1")); got.Disposition != EventCreated {
		t.Fatalf("another caller's key = %s, want created", got.Disposition)
	}
}

// Of concurrent creates carrying one key, exactly one is recorded.
func TestPersistEventConcurrentIdempotencyKeyRecordsOnce(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.PersistEvent(*withKey(events.NewEvent().FromOwner(owner).WithCategory("perf").WithAction("run").
				WithSeverity(events.Informational).Build(), "run-1"), ""); err != nil {
				t.Errorf("PersistEvent: %v", err)
			}
		}()
	}
	wg.Wait()
	if rows := storedEvents(t, p, owner); len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
}

func TestPersistEventConcurrentCorrelatedCreatesSQLite(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	const writers = 8
	start := make(chan struct{})
	results := make(chan error, writers)
	for i := 0; i < writers; i++ {
		go func() {
			<-start
			_, err := p.PersistEvent(*conditionEvent(owner, "meshery-server/sqlite/concurrent-open", "concurrent occurrence").Build(), "")
			results <- err
		}()
	}
	close(start)

	for i := 0; i < writers; i++ {
		if err := <-results; err != nil {
			t.Fatalf("persist concurrent SQLite event: %v", err)
		}
	}

	rows := storedEvents(t, p, owner)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want exactly one open event", len(rows))
	}
	if count(rows[0].OccurrenceCount) != writers {
		t.Fatalf("occurrence count = %d, want %d", count(rows[0].OccurrenceCount), writers)
	}
	if rows[0].ResolvedAt != nil {
		t.Fatalf("concurrent open event unexpectedly resolved at %v", rows[0].ResolvedAt)
	}
}

// A retry of an event resolved since, sent while a newer event has opened the
// same condition, is a replay of the resolved event: the newer condition is
// neither counted on nor resolved by it.
func TestPersistEventRetryOfAResolvedEventLeavesTheNewerConditionAlone(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	key := "meshery-server/k8s-connection/c/unreachable"

	// A opens the condition and is resolved; B then opens it again.
	opening := conditionEvent(owner, key, "down").Build()
	mustPersist(t, p, opening)
	mustPersist(t, p, conditionEvent(owner, key, "up").WithResolvedAt(time.Now().UTC()).Build())
	newer := mustPersist(t, p, conditionEvent(owner, key, "down again").Build())
	if newer.Disposition != EventCreated || newer.Event.ID == opening.ID {
		t.Fatalf("newer condition = %s %s, want a new event", newer.Disposition, newer.Event.ID)
	}

	retry := mustPersist(t, p, opening)
	if retry.Disposition != EventReplayed || retry.Event.ID != opening.ID || retry.Event.ResolvedAt == nil {
		t.Fatalf("retry of the resolved event = %s %s resolvedAt %v, want replayed %s, resolved",
			retry.Disposition, retry.Event.ID, retry.Event.ResolvedAt, opening.ID)
	}
	assertOpenConditionUntouched(t, p, owner, newer.Event.ID)

	// A resolution recorded with no condition open, retried once a newer
	// condition is open, is a replay of the resolution, never resolving it.
	other := mustUUID(t)
	resolution := conditionEvent(other, key, "cleared").WithResolvedAt(time.Now().UTC()).Build()
	if got := mustPersist(t, p, resolution); got.Disposition != EventCreated {
		t.Fatalf("resolution with none open = %s, want created", got.Disposition)
	}
	opened := mustPersist(t, p, conditionEvent(other, key, "down").Build())
	again := mustPersist(t, p, resolution)
	if again.Disposition != EventReplayed || again.Event.ID != resolution.ID {
		t.Fatalf("retry of the resolution = %s %s, want replayed %s", again.Disposition, again.Event.ID, resolution.ID)
	}
	assertOpenConditionUntouched(t, p, other, opened.Event.ID)
}

// assertOpenConditionUntouched fails unless the owner's event id is still
// open with the one occurrence that opened it.
func assertOpenConditionUntouched(t *testing.T, p *EventsPersister, owner core.Uuid, id uuid.UUID) {
	t.Helper()
	for _, row := range storedEvents(t, p, owner) {
		if row.ID != id {
			continue
		}
		if row.ResolvedAt != nil || count(row.OccurrenceCount) != 1 {
			t.Fatalf("newer condition %s resolvedAt %v count %d, want open at count 1", id, row.ResolvedAt, count(row.OccurrenceCount))
		}
		return
	}
	t.Fatalf("newer condition %s not stored", id)
}

// staleBinding records an event bound to key and deletes the event, leaving
// the key's binding stale, and returns the deleted event.
func staleBinding(t *testing.T, p *EventsPersister, owner core.Uuid, key string) *events.Event {
	t.Helper()
	sent := withKey(events.NewEvent().FromOwner(owner).WithCategory("perf").WithAction("run").
		WithSeverity(events.Informational).Build(), key)
	stale := mustPersist(t, p, sent)
	if err := p.DB.Where("id = ?", stale.Event.ID).Delete(&events.Event{}).Error; err != nil {
		t.Fatalf("delete the bound event: %v", err)
	}
	return sent
}

// holdStaleBindingRace forces the interleaving of two creates over a stale
// binding in which removing it carelessly records two events for one key:
// both creates read the stale binding, then the first removes it and binds
// the key again, and only then does the second remove the binding it read as
// stale. The returned channel closes when the first create reaches the
// removal, so the caller can start the second create only then and know which
// create is first.
func holdStaleBindingRace(t *testing.T, p *EventsPersister, owner core.Uuid, key string) <-chan struct{} {
	t.Helper()
	const wait = 5 * time.Second
	var mu sync.Mutex
	arrivals := 0
	firstArrived := make(chan struct{})
	bothRead := make(chan struct{})
	// rebound reports whether the key is bound to an event that exists.
	rebound := func() bool {
		var n int64
		err := p.DB.Session(&gorm.Session{NewDB: true}).Model(&EventIdempotencyBinding{}).
			Where("owner = ? AND idempotency_key = ? AND event_id IN (?)", owner, key,
				p.DB.Session(&gorm.Session{NewDB: true}).Model(&events.Event{}).Select("id")).
			Count(&n).Error
		return err == nil && n > 0
	}
	// Registered before the delete's own transaction begins, so a held
	// create holds no connection of the one-connection pool.
	if err := p.DB.Callback().Delete().Before("gorm:begin_transaction").Register("test:stale-binding-race", func(tx *gorm.DB) {
		if tx.Statement.Table != (EventIdempotencyBinding{}).TableName() {
			return
		}
		mu.Lock()
		arrivals++
		arrival := arrivals
		mu.Unlock()
		switch arrival {
		case 1:
			close(firstArrived)
			// Both creates read the stale binding before either removes it.
			select {
			case <-bothRead:
			case <-time.After(wait):
				t.Errorf("the second create never read the stale binding")
			}
		case 2:
			close(bothRead)
			deadline := time.Now().Add(wait)
			for !rebound() {
				if time.Now().After(deadline) {
					t.Errorf("the first create never rebound the key")
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	return firstArrived
}

// raceOverStaleBinding persists first and then, once first has read the
// stale binding, second, under holdStaleBindingRace, and returns their
// results in that order.
func raceOverStaleBinding(t *testing.T, p *EventsPersister, owner core.Uuid, key string, first, second *events.Event) [2]PersistedEvent {
	t.Helper()
	firstArrived := holdStaleBindingRace(t, p, owner, key)
	var results [2]PersistedEvent
	var wg sync.WaitGroup
	persist := func(i int, event *events.Event) {
		defer wg.Done()
		persisted, err := p.PersistEvent(*event, "")
		if err != nil {
			t.Errorf("PersistEvent: %v", err)
			return
		}
		results[i] = persisted
	}
	wg.Add(2)
	go persist(0, first)
	go func() {
		select {
		case <-firstArrived:
		case <-time.After(5 * time.Second):
			t.Errorf("the first create never reached the stale binding")
		}
		persist(1, second)
	}()
	wg.Wait()
	return results
}

func keyedRun(owner core.Uuid, key string) *events.Event {
	return withKey(events.NewEvent().FromOwner(owner).WithCategory("perf").WithAction("run").
		WithSeverity(events.Informational).Build(), key)
}

// Two creates carrying one key whose binding is stale (its event was deleted)
// record one event between them: the second is a replay of the first, whose
// binding the second's removal of the stale binding leaves in place.
func TestPersistEventConcurrentCreatesOverAStaleBindingRecordOnce(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	const key = "run-1"
	staleBinding(t, p, owner, key)

	results := raceOverStaleBinding(t, p, owner, key, keyedRun(owner, key), keyedRun(owner, key))
	assertOneRecordedOneReplayed(t, p, owner, results)
}

// The same holds when the first create is a retry of the deleted event itself,
// recorded again under its original ID: the stale binding the second create
// read names that ID again, but its event exists, so the binding is no longer
// stale and is left in place.
func TestPersistEventConcurrentCreatesOverAStaleBindingRecordOnceWhenTheIDIsReused(t *testing.T) {
	p := newCorrelationTestPersister(t)
	owner := mustUUID(t)
	const key = "run-1"
	deleted := staleBinding(t, p, owner, key)

	results := raceOverStaleBinding(t, p, owner, key, deleted, keyedRun(owner, key))
	assertOneRecordedOneReplayed(t, p, owner, results)
	if results[0].Event == nil || results[0].Event.ID != deleted.ID {
		t.Fatalf("first create = %+v, want the deleted event recorded again with ID %s", results[0], deleted.ID)
	}
}

// assertOneRecordedOneReplayed fails unless the first of two creates recorded
// an event, the second was answered as a replay of it, and it is the owner's
// only stored event.
func assertOneRecordedOneReplayed(t *testing.T, p *EventsPersister, owner core.Uuid, results [2]PersistedEvent) {
	t.Helper()
	first, second := results[0], results[1]
	if first.Event == nil || second.Event == nil {
		t.Fatalf("results %+v, want both creates answered with an event", results)
	}
	if first.Disposition != EventCreated || second.Disposition != EventReplayed || second.Event.ID != first.Event.ID {
		t.Fatalf("first %s %s, second %s %s; want the first created and the second a replay of it",
			first.Disposition, first.Event.ID, second.Disposition, second.Event.ID)
	}
	if rows := storedEvents(t, p, owner); len(rows) != 1 || rows[0].ID != first.Event.ID {
		t.Fatalf("got %d rows, want the one created event", len(rows))
	}
}

// A retry by event ID that carries an idempotencyKey not yet used binds that
// key to the stored event, so a later create carrying only that key is a
// replay of the event rather than a new one. It holds for a correlated event,
// whose retry is caught before its condition is touched, and for an
// uncorrelated one, whose retry is caught by the insert's primary key.
func TestPersistEventRetryByIDBindsItsIdempotencyKey(t *testing.T) {
	cases := map[string]func(owner core.Uuid) *events.Event{
		"correlated": func(owner core.Uuid) *events.Event {
			return conditionEvent(owner, "meshery-server/k8s-connection/c/unreachable", "down").Build()
		},
		"uncorrelated": func(owner core.Uuid) *events.Event {
			return events.NewEvent().FromOwner(owner).WithCategory("perf").WithAction("run").
				WithSeverity(events.Informational).WithDescription("run").Build()
		},
	}
	for name, build := range cases {
		build := build
		t.Run(name, func(t *testing.T) {
			p := newCorrelationTestPersister(t)
			owner := mustUUID(t)
			const key = "retry-1"

			original := build(owner)
			mustPersist(t, p, original)
			retry := *original
			if got := mustPersist(t, p, withKey(&retry, key)); got.Disposition != EventReplayed || got.Event.ID != original.ID {
				t.Fatalf("retry with a fresh key = %s %s, want replayed %s", got.Disposition, got.Event.ID, original.ID)
			}

			// A new event value (its own ID) carrying only the key.
			again := withKey(build(owner), key)
			if got := mustPersist(t, p, again); got.Disposition != EventReplayed || got.Event.ID != original.ID {
				t.Fatalf("create carrying only the key = %s %s, want replayed %s", got.Disposition, got.Event.ID, original.ID)
			}
			rows := storedEvents(t, p, owner)
			if len(rows) != 1 || count(rows[0].OccurrenceCount) > 1 {
				t.Fatalf("got %+v, want the one original event, uncounted", rows)
			}
		})
	}
}
