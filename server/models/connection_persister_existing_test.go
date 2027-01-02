package models

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"gorm.io/gorm"
)

// Saving a connection under an ID that is already stored updates the stored
// connection. These tests pin that contract of ConnectionPersister.SaveConnection
// against a real SQLite database; every assertion reads the stored row back
// with a fresh query rather than trusting the value SaveConnection returns.

func storeConnection(t *testing.T, cp *ConnectionPersister, c connections.Connection) connections.Connection {
	t.Helper()
	if c.ID == uuid.Nil {
		c.ID = mustUUID(t)
	}
	if _, err := cp.SaveConnection(&c); err != nil {
		t.Fatalf("store connection: %v", err)
	}
	return readConnection(t, cp, c.ID)
}

func readConnection(t *testing.T, cp *ConnectionPersister, id core.Uuid) connections.Connection {
	t.Helper()
	stored := connections.Connection{}
	if err := cp.DB.First(&stored, "id = ?", id).Error; err != nil {
		t.Fatalf("read connection %s: %v", id, err)
	}
	return stored
}

// readRawConnection returns the stored row column by column, so a comparison
// covers every column, including ones the Connection struct does not map.
func readRawConnection(t *testing.T, cp *ConnectionPersister, id core.Uuid) map[string]any {
	t.Helper()
	row := map[string]any{}
	if err := cp.DB.Table("connections").Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatalf("read raw connection %s: %v", id, err)
	}
	return row
}

func grafanaConnection(credentialID *core.Uuid, url string) connections.Connection {
	return connections.Connection{
		Name:           "grafana-a",
		Kind:           "grafana",
		ConnectionType: "telemetry",
		SubType:        "monitoring",
		CredentialID:   credentialID,
		Metadata:       core.Map{"url": url},
		Status:         connections.REGISTERED,
		Owner:          &uuid.Nil,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
}

func kubernetesConnection(metadata core.Map) connections.Connection {
	return connections.Connection{
		Name:           "cluster-a",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		SubType:        "orchestrator",
		CredentialID:   new(core.Uuid),
		Metadata:       metadata,
		Status:         connections.DISCOVERED,
		Owner:          &uuid.Nil,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
}

func TestSaveConnectionExistingIDWithoutACredentialKeepsTheLink(t *testing.T) {
	cp := &ConnectionPersister{DB: newMigratedDB(t)}
	credA := mustUUID(t)
	stored := storeConnection(t, cp, grafanaConnection(uuidPtr(credA), "http://a:3000"))

	for name, credentialID := range map[string]*core.Uuid{"nil": nil, "zero": new(core.Uuid)} {
		t.Run(name, func(t *testing.T) {
			incoming := grafanaConnection(credentialID, "http://a:3000")
			incoming.ID = stored.ID
			if _, err := cp.SaveConnection(&incoming); err != nil {
				t.Fatalf("save existing: %v", err)
			}
			got := readConnection(t, cp, stored.ID)
			if got.CredentialID == nil || *got.CredentialID != credA {
				t.Fatalf("credential_id = %v, want %s kept", got.CredentialID, credA)
			}
		})
	}
}

func TestSaveConnectionExistingIDReplacesDetails(t *testing.T) {
	cp := &ConnectionPersister{DB: newMigratedDB(t)}
	stored := storeConnection(t, cp, grafanaConnection(uuidPtr(mustUUID(t)), "http://a:3000"))

	incoming := connections.Connection{
		ID:             stored.ID,
		Name:           "grafana-b",
		Kind:           "grafana",
		ConnectionType: "observability",
		SubType:        "dashboards",
		Metadata:       core.Map{"url": "http://b:3000"},
	}
	if _, err := cp.SaveConnection(&incoming); err != nil {
		t.Fatalf("save existing: %v", err)
	}

	got := readConnection(t, cp, stored.ID)
	if got.Name != "grafana-b" || got.ConnectionType != "observability" || got.SubType != "dashboards" {
		t.Fatalf("name/type/subType = %q/%q/%q, want grafana-b/observability/dashboards", got.Name, got.ConnectionType, got.SubType)
	}
	if !reflect.DeepEqual(got.Metadata, core.Map{"url": "http://b:3000"}) {
		t.Fatalf("metadata = %v, want url http://b:3000", got.Metadata)
	}
	// ConnectionType is persisted in the `type` column (schemas v1.3.152);
	// read it by column name so a mapping regression cannot pass unnoticed.
	var storedType string
	if err := cp.DB.Raw("SELECT type FROM connections WHERE id = ?", stored.ID).Scan(&storedType).Error; err != nil {
		t.Fatalf("read type column: %v", err)
	}
	if storedType != "observability" {
		t.Fatalf("type column = %q, want observability", storedType)
	}
}

// Saving an existing connection fully replaces its metadata: an omitted or empty
// metadata must not let the previous values (an old URL) resurface.
func TestSaveConnectionExistingIDAlwaysReplacesMetadata(t *testing.T) {
	for name, metadata := range map[string]core.Map{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			cp := &ConnectionPersister{DB: newMigratedDB(t)}
			stored := storeConnection(t, cp, grafanaConnection(uuidPtr(mustUUID(t)), "http://a:3000"))

			incoming := grafanaConnection(nil, "")
			incoming.ID = stored.ID
			incoming.Metadata = metadata
			if _, err := cp.SaveConnection(&incoming); err != nil {
				t.Fatalf("save existing: %v", err)
			}
			if got := readConnection(t, cp, stored.ID); len(got.Metadata) != 0 {
				t.Fatalf("metadata = %v, want empty", got.Metadata)
			}
		})
	}
}

// An empty name, type or subtype in the payload keeps the stored value, so a
// partial payload cannot blank the connection's identity.
func TestSaveConnectionExistingIDKeepsOmittedIdentity(t *testing.T) {
	cp := &ConnectionPersister{DB: newMigratedDB(t)}
	stored := storeConnection(t, cp, grafanaConnection(uuidPtr(mustUUID(t)), "http://a:3000"))

	incoming := connections.Connection{ID: stored.ID, Kind: "grafana", Metadata: core.Map{"url": "http://b:3000"}}
	if _, err := cp.SaveConnection(&incoming); err != nil {
		t.Fatalf("save existing: %v", err)
	}

	got := readConnection(t, cp, stored.ID)
	if got.Name != stored.Name || got.ConnectionType != stored.ConnectionType || got.SubType != stored.SubType {
		t.Fatalf("name/type/subType = %q/%q/%q, want stored %q/%q/%q", got.Name, got.ConnectionType, got.SubType, stored.Name, stored.ConnectionType, stored.SubType)
	}
}

func TestSaveConnectionExistingIDNeverChangesAStatus(t *testing.T) {
	for _, kind := range []string{"grafana", "kubernetes"} {
		t.Run(kind, func(t *testing.T) {
			cp := &ConnectionPersister{DB: newMigratedDB(t)}
			c := grafanaConnection(uuidPtr(mustUUID(t)), "http://a:3000")
			if kind == "kubernetes" {
				c = kubernetesConnection(core.Map{})
			}
			c.Status = connections.CONNECTED
			stored := storeConnection(t, cp, c)

			incoming := c
			incoming.ID = stored.ID
			incoming.Status = connections.REGISTERED
			incoming.Name = "changed"
			if _, err := cp.SaveConnection(&incoming); err != nil {
				t.Fatalf("save existing: %v", err)
			}
			if got := readConnection(t, cp, stored.ID); got.Status != connections.CONNECTED {
				t.Fatalf("status = %q, want connected", got.Status)
			}
		})
	}
}

func TestSaveConnectionExistingIDFillsInAMissingStatus(t *testing.T) {
	for _, kind := range []string{"grafana", "kubernetes"} {
		t.Run(kind, func(t *testing.T) {
			cp := &ConnectionPersister{DB: newMigratedDB(t)}
			c := grafanaConnection(uuidPtr(mustUUID(t)), "http://a:3000")
			if kind == "kubernetes" {
				c = kubernetesConnection(core.Map{})
			}
			stored := storeConnection(t, cp, c)
			if err := cp.DB.Model(&connections.Connection{}).Where("id = ?", stored.ID).UpdateColumn("status", "").Error; err != nil {
				t.Fatalf("clear status: %v", err)
			}

			incoming := c
			incoming.ID = stored.ID
			incoming.Status = connections.REGISTERED
			if _, err := cp.SaveConnection(&incoming); err != nil {
				t.Fatalf("save existing: %v", err)
			}
			if got := readConnection(t, cp, stored.ID); got.Status != connections.REGISTERED {
				t.Fatalf("status = %q, want registered", got.Status)
			}
		})
	}
}

func TestSaveConnectionRejectsAConflictingKind(t *testing.T) {
	cp := &ConnectionPersister{DB: newMigratedDB(t)}
	stored := storeConnection(t, cp, grafanaConnection(uuidPtr(mustUUID(t)), "http://a:3000"))
	before := readRawConnection(t, cp, stored.ID)

	for _, kind := range []string{"prometheus", "kubernetes"} {
		t.Run(kind, func(t *testing.T) {
			incoming := grafanaConnection(uuidPtr(mustUUID(t)), "http://b:9090")
			incoming.ID = stored.ID
			incoming.Kind = kind
			_, err := cp.SaveConnection(&incoming)
			if code := mkerrors.GetCode(err); code != ErrConnectionKindConflictCode {
				t.Fatalf("error code = %q (%v), want %s", code, err, ErrConnectionKindConflictCode)
			}
			if after := readRawConnection(t, cp, stored.ID); !reflect.DeepEqual(before, after) {
				t.Fatalf("row changed on a rejected save:\nbefore %v\nafter  %v", before, after)
			}
		})
	}

	t.Run("same kind in another case", func(t *testing.T) {
		incoming := grafanaConnection(nil, "http://c:3000")
		incoming.ID = stored.ID
		incoming.Kind = "Grafana"
		if _, err := cp.SaveConnection(&incoming); err != nil {
			t.Fatalf("save existing: %v", err)
		}
		if got := readConnection(t, cp, stored.ID); got.Metadata["url"] != "http://c:3000" {
			t.Fatalf("url = %v, want http://c:3000: the save was not applied", got.Metadata["url"])
		}
	})
	t.Run("omitted kind", func(t *testing.T) {
		incoming := grafanaConnection(nil, "http://d:3000")
		incoming.ID = stored.ID
		incoming.Kind = ""
		if _, err := cp.SaveConnection(&incoming); err != nil {
			t.Fatalf("save existing: %v", err)
		}
		got := readConnection(t, cp, stored.ID)
		if got.Kind != "grafana" || got.Metadata["url"] != "http://d:3000" {
			t.Fatalf("kind %q url %v, want grafana / http://d:3000", got.Kind, got.Metadata["url"])
		}
	})
	t.Run("stored without a kind", func(t *testing.T) {
		if err := cp.DB.Model(&connections.Connection{}).Where("id = ?", stored.ID).UpdateColumn("kind", "").Error; err != nil {
			t.Fatalf("clear kind: %v", err)
		}
		credB := mustUUID(t)
		incoming := grafanaConnection(uuidPtr(credB), "http://e:3000")
		incoming.ID = stored.ID
		incoming.Kind = "prometheus"
		incoming.Name = "prometheus-b"
		if _, err := cp.SaveConnection(&incoming); err != nil {
			t.Fatalf("save existing: %v", err)
		}
		got := readConnection(t, cp, stored.ID)
		if got.Kind != "prometheus" || got.Name != "prometheus-b" {
			t.Fatalf("kind/name = %q/%q, want prometheus/prometheus-b", got.Kind, got.Name)
		}
		if !reflect.DeepEqual(got.Metadata, core.Map{"url": "http://e:3000"}) {
			t.Fatalf("metadata = %v, want url http://e:3000", got.Metadata)
		}
		if got.CredentialID == nil || *got.CredentialID != credB {
			t.Fatalf("credential_id = %v, want %s", got.CredentialID, credB)
		}
	})
}

// statementCounter counts the statements a test issues against the
// connections table, and how many rows the updates among them changed.
type statementCounter struct{ queries, updates, updatedRows atomic.Int64 }

func countConnectionStatements(t *testing.T, db *database.Handler) *statementCounter {
	t.Helper()
	counter := &statementCounter{}
	isConnections := func(tx *gorm.DB) bool { return tx.Statement.Table == "connections" }
	if err := db.Callback().Query().After("gorm:query").Register("test:count_queries", func(tx *gorm.DB) {
		if isConnections(tx) {
			counter.queries.Add(1)
		}
	}); err != nil {
		t.Fatalf("register query callback: %v", err)
	}
	if err := db.Callback().Update().After("gorm:update").Register("test:count_updates", func(tx *gorm.DB) {
		if isConnections(tx) {
			counter.updates.Add(1)
			counter.updatedRows.Add(tx.RowsAffected)
		}
	}); err != nil {
		t.Fatalf("register update callback: %v", err)
	}
	return counter
}

// The Kubernetes context refresh re-saves every known cluster. When nothing
// changed it must change no row and read the connection only once.
func TestSaveConnectionUnchangedKubernetesConnectionWritesNothing(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	c := kubernetesConnection(core.Map{"meshsyncDeploymentMode": "embedded"})
	stored := storeConnection(t, cp, c)

	counter := countConnectionStatements(t, db)
	incoming := c
	incoming.ID = stored.ID
	if _, err := cp.SaveConnection(&incoming); err != nil {
		t.Fatalf("save again: %v", err)
	}
	if rows := counter.updatedRows.Load(); rows != 0 {
		t.Fatalf("updated %d rows, want 0", rows)
	}
	if queries := counter.queries.Load(); queries != 1 {
		t.Fatalf("read the connection %d times, want 1", queries)
	}
}

func TestSaveConnectionExistingIDKeepsCreatedAtAndOwner(t *testing.T) {
	cp := &ConnectionPersister{DB: newMigratedDB(t)}
	owner := mustUUID(t)
	c := grafanaConnection(nil, "http://a:3000")
	c.Owner = uuidPtr(owner)
	c.CreatedAt = time.Now().Add(-time.Hour)
	c.UpdatedAt = c.CreatedAt
	stored := storeConnection(t, cp, c)

	// The local provider fills these with placeholders on every save.
	incoming := grafanaConnection(nil, "http://b:3000")
	incoming.ID = stored.ID
	if _, err := cp.SaveConnection(&incoming); err != nil {
		t.Fatalf("save existing: %v", err)
	}

	got := readConnection(t, cp, stored.ID)
	if !got.CreatedAt.Equal(stored.CreatedAt) {
		t.Fatalf("created_at = %v, want %v", got.CreatedAt, stored.CreatedAt)
	}
	if got.Owner == nil || *got.Owner != owner {
		t.Fatalf("owner = %v, want %s", got.Owner, owner)
	}
	if got.OrganizationID != stored.OrganizationID || got.DeletedAt != stored.DeletedAt {
		t.Fatalf("organization_id/deleted_at = %v/%v, want stored %v/%v", got.OrganizationID, got.DeletedAt, stored.OrganizationID, stored.DeletedAt)
	}
	if !got.UpdatedAt.After(stored.UpdatedAt) {
		t.Fatalf("updated_at = %v, want after %v", got.UpdatedAt, stored.UpdatedAt)
	}
}

// Only a missing row may lead to an insert. Any other failure to read the
// stored row must be reported, and nothing written: a save that went ahead
// would overwrite every column of the existing row with the payload.
func TestSaveConnectionReportsAReadFailureWithoutWriting(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	// A Kubernetes row: saving it again reaches the read of the stored row.
	c := kubernetesConnection(core.Map{"meshsyncDeploymentMode": "embedded"})
	stored := storeConnection(t, cp, c)
	before := readRawConnection(t, cp, stored.ID)

	var armed atomic.Bool
	armed.Store(true)
	if err := db.Callback().Query().Before("gorm:query").Register("test:fail_read", func(tx *gorm.DB) {
		if tx.Statement.Table == "connections" && armed.Load() {
			_ = tx.AddError(errors.New("injected read failure"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	incoming := c
	incoming.ID = stored.ID
	incoming.Status = connections.CONNECTED
	incoming.Name = "overwritten"
	_, err := cp.SaveConnection(&incoming)
	armed.Store(false)

	if code := mkerrors.GetCode(err); code != ErrDBReadCode {
		t.Fatalf("error code = %q (%v), want %s", code, err, ErrDBReadCode)
	}
	if after := readRawConnection(t, cp, stored.ID); !reflect.DeepEqual(before, after) {
		t.Fatalf("row changed after a failed read:\nbefore %v\nafter  %v", before, after)
	}
	if n := countPersistedConnections(t, cp); n != 1 {
		t.Fatalf("stored %d connections, want 1", n)
	}
}

// newMigratedWALFileDB opens a file database in WAL mode, as Meshery Server
// runs it, so a second handle can write to it concurrently.
func newMigratedWALFileDB(t *testing.T, busyTimeoutMs int) (*database.Handler, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "meshery.db")
	db := openWALFileDB(t, path, busyTimeoutMs)
	if err := AutoMigrateSystemTables(db); err != nil {
		t.Fatalf("AutoMigrateSystemTables: %v", err)
	}
	return db, path
}

func openWALFileDB(t *testing.T, path string, busyTimeoutMs int) *database.Handler {
	t.Helper()
	db, err := database.New(database.Options{
		Engine:   database.SQLITE,
		Filename: fmt.Sprintf("file:%s?cache=private&mode=rwc&_busy_timeout=%d&_journal_mode=WAL", path, busyTimeoutMs),
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	return &db
}

// The read of the stored row must run under the database's write lock, taken
// by the transaction's first statement. Otherwise another writer committing
// between that read and the write that follows makes SQLite refuse the write
// with SQLITE_BUSY_SNAPSHOT. While the read runs, a second handle trying to
// write must therefore be refused, and the save must succeed.
func TestSaveConnectionReadsTheStoredRowUnderTheWriteLock(t *testing.T) {
	db, path := newMigratedWALFileDB(t, 10000)
	cp := &ConnectionPersister{DB: db}
	c := kubernetesConnection(core.Map{"meshsyncDeploymentMode": "embedded"})
	stored := storeConnection(t, cp, c)
	other := storeConnection(t, cp, grafanaConnection(nil, "http://other:3000"))

	// A second handle that gives up on a held lock after 50ms.
	otherWriter := openWALFileDB(t, path, 50)

	var armed atomic.Bool
	armed.Store(true)
	var concurrentWriteErr error
	if err := db.Callback().Query().Before("gorm:query").Register("test:concurrent_write", func(tx *gorm.DB) {
		if tx.Statement.Table != "connections" || !armed.Swap(false) {
			return
		}
		concurrentWriteErr = otherWriter.Model(&connections.Connection{}).Where("id = ?", other.ID).UpdateColumn("name", "concurrent").Error
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	cred := mustUUID(t)
	incoming := c
	incoming.ID = stored.ID
	incoming.CredentialID = uuidPtr(cred)
	if _, err := cp.SaveConnection(&incoming); err != nil {
		t.Fatalf("save again: %v", err)
	}
	if armed.Load() {
		t.Fatal("the stored row was never read; the test did not exercise the read")
	}
	if concurrentWriteErr == nil || !strings.Contains(strings.ToLower(concurrentWriteErr.Error()), "locked") {
		t.Fatalf("concurrent write during the read: err = %v, want database is locked", concurrentWriteErr)
	}
	if got := readConnection(t, cp, stored.ID); got.CredentialID == nil || *got.CredentialID != cred {
		t.Fatalf("credential_id = %v, want %s", got.CredentialID, cred)
	}
}

// Updating an existing non-Kubernetes connection is its first statement: no read
// precedes it, so another writer committing just before it cannot make it fail.
func TestSaveConnectionExistingIDWritesBeforeReading(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	stored := storeConnection(t, cp, grafanaConnection(nil, "http://a:3000"))

	var order []string
	record := func(kind string) func(*gorm.DB) {
		return func(tx *gorm.DB) {
			if tx.Statement.Table == "connections" {
				order = append(order, kind)
			}
		}
	}
	if err := db.Callback().Query().Before("gorm:query").Register("test:order_query", record("read")); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	if err := db.Callback().Update().Before("gorm:update").Register("test:order_update", record("write")); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	cred := mustUUID(t)
	incoming := grafanaConnection(uuidPtr(cred), "http://b:3000")
	incoming.ID = stored.ID
	if _, err := cp.SaveConnection(&incoming); err != nil {
		t.Fatalf("save existing: %v", err)
	}
	if len(order) == 0 || order[0] != "write" {
		t.Fatalf("statement order = %v, want the write first", order)
	}
	if got := readConnection(t, cp, stored.ID); got.CredentialID == nil || *got.CredentialID != cred {
		t.Fatalf("credential_id = %v, want %s", got.CredentialID, cred)
	}
}

func TestLocalProviderSaveConnectionExistingIDLinksANewCredential(t *testing.T) {
	db := newMigratedDB(t)
	provider := &DefaultLocalProvider{ConnectionPersister: &ConnectionPersister{DB: db}}
	id := mustUUID(t)
	credB := mustUUID(t)
	payload := func(credentialID *core.Uuid) *connections.ConnectionPayload {
		return &connections.ConnectionPayload{
			ID: id, Kind: "grafana", Type: "telemetry", SubType: "monitoring", Name: "grafana-a",
			Status: connections.REGISTERED, MetaData: map[string]any{"url": "http://a:3000"}, CredentialID: credentialID,
		}
	}

	if _, err := provider.SaveConnection(payload(uuidPtr(mustUUID(t))), "", false); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := provider.SaveConnection(payload(uuidPtr(credB)), "", false); err != nil {
		t.Fatalf("save with a new credential: %v", err)
	}
	// The provider maps an omitted credential to the zero UUID: it keeps the link.
	if _, err := provider.SaveConnection(payload(nil), "", false); err != nil {
		t.Fatalf("save without a credential: %v", err)
	}

	got, _, err := provider.GetConnectionByID("", id)
	if err != nil {
		t.Fatalf("get connection: %v", err)
	}
	if got.CredentialID == nil || *got.CredentialID != credB {
		t.Fatalf("credential_id = %v, want %s", got.CredentialID, credB)
	}
}

func TestCompleteStoredConnection(t *testing.T) {
	credA, credB := mustUUID(t), mustUUID(t)
	full := connections.Connection{
		Kind: "kubernetes", Name: "cluster-a", ConnectionType: "platform", SubType: "orchestrator",
		Metadata: core.Map{"meshsyncDeploymentMode": "embedded"}, CredentialID: uuidPtr(credA),
	}
	tests := []struct {
		name        string
		stored      connections.Connection
		incoming    connections.Connection
		wantColumns []string
		check       func(t *testing.T, got connections.Connection)
	}{
		{
			name:     "an unchanged save changes nothing",
			stored:   full,
			incoming: full,
		},
		{
			name:     "set details are kept",
			stored:   full,
			incoming: connections.Connection{Kind: "kubernetes", Name: "renamed", ConnectionType: "x", SubType: "y", Metadata: core.Map{"meshsyncDeploymentMode": "operator"}},
			check: func(t *testing.T, got connections.Connection) {
				if got.Name != "cluster-a" || got.Metadata["meshsyncDeploymentMode"] != "embedded" {
					t.Fatalf("got %q / %v, want the stored details", got.Name, got.Metadata)
				}
			},
		},
		{
			name:        "empty details are filled in",
			stored:      connections.Connection{CredentialID: uuidPtr(credA)},
			incoming:    full,
			wantColumns: []string{"Kind", "Name", "ConnectionType", "SubType", "Metadata"},
		},
		{
			name:        "a new credential is linked",
			stored:      full,
			incoming:    connections.Connection{Kind: "kubernetes", CredentialID: uuidPtr(credB)},
			wantColumns: []string{"CredentialID"},
			check: func(t *testing.T, got connections.Connection) {
				if *got.CredentialID != credB {
					t.Fatalf("credential = %s, want %s", got.CredentialID, credB)
				}
			},
		},
		{
			name:     "a zero credential keeps the link",
			stored:   full,
			incoming: connections.Connection{Kind: "kubernetes", CredentialID: new(core.Uuid)},
		},
		{
			name:        "a credential is linked to a row without one",
			stored:      connections.Connection{Kind: "kubernetes", Name: "c", ConnectionType: "p", SubType: "o", Metadata: core.Map{}},
			incoming:    connections.Connection{CredentialID: uuidPtr(credB)},
			wantColumns: []string{"CredentialID"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, columns := completeStoredConnection(tt.stored, tt.incoming, false)
			if !reflect.DeepEqual(columns, tt.wantColumns) {
				t.Fatalf("columns = %v, want %v", columns, tt.wantColumns)
			}
			if tt.check != nil {
				tt.check(t, got)
			}
		})
	}
}

// A stored non-Kubernetes connection that the update misses must make the save
// fail, not fall through to completing the row and report a success that wrote
// nothing the caller sent.
func TestSaveConnectionExistingIDFailsWhenTheUpdateMissesIt(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	stored := storeConnection(t, cp, grafanaConnection(nil, "http://a:3000"))
	before := readRawConnection(t, cp, stored.ID)

	// Make the update report that it matched no row, as it would if the SQL
	// and Go kind comparisons ever disagreed. The rollback undoes its write.
	if err := db.Callback().Update().After("gorm:update").Register("test:miss_update", func(tx *gorm.DB) {
		if tx.Statement.Table == "connections" {
			tx.RowsAffected = 0
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	incoming := grafanaConnection(uuidPtr(mustUUID(t)), "http://b:3000")
	incoming.ID = stored.ID
	_, err := cp.SaveConnection(&incoming)
	if code := mkerrors.GetCode(err); code != ErrDBPutCode {
		t.Fatalf("error code = %q (%v), want %s", code, err, ErrDBPutCode)
	}
	if after := readRawConnection(t, cp, stored.ID); !reflect.DeepEqual(before, after) {
		t.Fatalf("row changed by a failed save:\nbefore %v\nafter  %v", before, after)
	}
}

// Kinds are compared the way SQLite's lower() compares them, folding ASCII
// letters only. A kind spelled with U+212A KELVIN SIGN is therefore a kind of
// its own, not Kubernetes, on both the SQL and the Go side of a save.
func TestSaveConnectionComparesKindsLikeSQLite(t *testing.T) {
	kelvinKubernetes := "\u212Aubernetes"
	cp := &ConnectionPersister{DB: newMigratedDB(t)}
	c := grafanaConnection(nil, "http://a:3000")
	c.Kind = kelvinKubernetes
	stored := storeConnection(t, cp, c)
	before := readRawConnection(t, cp, stored.ID)

	incoming := grafanaConnection(nil, "http://b:3000")
	incoming.ID = stored.ID
	incoming.Kind = "kubernetes"
	_, err := cp.SaveConnection(&incoming)
	if code := mkerrors.GetCode(err); code != ErrConnectionKindConflictCode {
		t.Fatalf("error code = %q (%v), want %s", code, err, ErrConnectionKindConflictCode)
	}
	if after := readRawConnection(t, cp, stored.ID); !reflect.DeepEqual(before, after) {
		t.Fatalf("row changed on a rejected save:\nbefore %v\nafter  %v", before, after)
	}

	incoming.Kind = ""
	if _, err := cp.SaveConnection(&incoming); err != nil {
		t.Fatalf("save with an omitted kind: %v", err)
	}
	if got := readConnection(t, cp, stored.ID); got.Metadata["url"] != "http://b:3000" {
		t.Fatalf("url = %v, want http://b:3000", got.Metadata["url"])
	}
}

func TestSaveConnectionReportsAnInsertFailure(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	if err := db.Callback().Create().Before("gorm:create").Register("test:fail_insert", func(tx *gorm.DB) {
		if tx.Statement.Table == "connections" {
			_ = tx.AddError(errors.New("injected insert failure"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	c := grafanaConnection(nil, "http://a:3000")
	c.ID = mustUUID(t)
	_, err := cp.SaveConnection(&c)
	if code := mkerrors.GetCode(err); code != ErrDBCreateCode {
		t.Fatalf("error code = %q (%v), want %s", code, err, ErrDBCreateCode)
	}
	if n := countPersistedConnections(t, cp); n != 0 {
		t.Fatalf("stored %d connections, want 0", n)
	}
}
