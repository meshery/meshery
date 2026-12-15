package models

import (
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/schemas/models/core"
	"gorm.io/gorm"
)

// TestGetConnectionsFiltersByConnectionType checks that the `type` query
// filter matches connections saved through SaveConnection. Those rows only
// carry the type in `connection_type`; the legacy `type` column that meshkit's
// registry migration adds stays empty for them.
func TestGetConnectionsFiltersByConnectionType(t *testing.T) {
	db := newMigratedDB(t)
	// On a real server meshkit's registry manager also migrates the v1beta1
	// Connection, which adds a legacy `type` column next to `connection_type`.
	if err := db.Exec("ALTER TABLE connections ADD COLUMN type text").Error; err != nil {
		t.Fatalf("add legacy type column: %v", err)
	}
	cp := &ConnectionPersister{DB: db}

	for _, c := range []struct{ name, kind, connType, subType string }{
		{"cluster", "kubernetes", "platform", "orchestration"},
		{"prom", "prometheus", "telemetry", "metrics"},
		{"grafana", "grafana", "telemetry", "monitoring"},
	} {
		if _, err := cp.SaveConnection(&connections.Connection{
			ID:             mustUUID(t),
			Name:           c.name,
			Kind:           c.kind,
			ConnectionType: c.connType,
			SubType:        c.subType,
			Status:         connections.CONNECTED,
			CreatedAt:      time.Now(),
			UpdatedAt:      time.Now(),
		}); err != nil {
			t.Fatalf("save %s: %v", c.name, err)
		}
	}

	page, err := cp.GetConnections("", "", 0, 10, "", nil, nil, []string{"telemetry"}, "")
	if err != nil {
		t.Fatalf("GetConnections: %v", err)
	}
	if page.TotalCount != 2 || len(page.Connections) != 2 {
		t.Fatalf("type=telemetry returned totalCount=%d, %d rows; want 2", page.TotalCount, len(page.Connections))
	}
	for _, c := range page.Connections {
		if c.ConnectionType != "telemetry" {
			t.Errorf("connection %q has type %q, want telemetry", c.Name, c.ConnectionType)
		}
	}
}

// TestSaveConnectionReRegistersAnExistingConnection pins SaveConnection on an
// id that already exists to Meshery Cloud's register contract: a supplied
// credential replaces the linked one and an omitted one keeps it; for every
// kind but Kubernetes the supplied name, type, subtype and metadata replace
// the stored ones; status is never written. The connection state machine
// re-registers a connection this way, e.g. when the wizard retries with the
// same id after a failed connect.
func TestSaveConnectionReRegistersAnExistingConnection(t *testing.T) {
	cp := &ConnectionPersister{DB: newMigratedDB(t)}
	firstCred, secondCred := mustUUID(t), mustUUID(t)

	save := func(c *connections.Connection) *connections.Connection {
		t.Helper()
		saved, err := cp.SaveConnection(c)
		if err != nil {
			t.Fatalf("SaveConnection: %v", err)
		}
		return saved
	}
	stored := func(id core.Uuid) *connections.Connection {
		t.Helper()
		got, err := cp.GetConnection(id, "")
		if err != nil {
			t.Fatalf("GetConnection: %v", err)
		}
		return got
	}

	t.Run("grafana", func(t *testing.T) {
		id := mustUUID(t)
		save(&connections.Connection{
			ID: id, Name: "grafana", Kind: "grafana", ConnectionType: "telemetry", SubType: "monitoring",
			Status: connections.CONNECTED, CredentialID: &firstCred,
			Metadata: core.Map{"url": "http://old:3000"},
		})

		returned := save(&connections.Connection{
			ID: id, Name: "grafana-renamed", Kind: "grafana", ConnectionType: "telemetry", SubType: "monitoring",
			Status: connections.REGISTERED, CredentialID: &secondCred,
			Metadata: core.Map{"url": "http://new:3000"},
		})

		got := stored(id)
		if got.CredentialID == nil || *got.CredentialID != secondCred {
			t.Errorf("credentialId = %v, want the supplied %s", got.CredentialID, secondCred)
		}
		if got.Name != "grafana-renamed" || got.Metadata["url"] != "http://new:3000" {
			t.Errorf("name/metadata = %q/%v, want the supplied ones", got.Name, got.Metadata)
		}
		if got.Status != connections.CONNECTED {
			t.Errorf("status = %q, want the stored %q kept", got.Status, connections.CONNECTED)
		}
		if returned.Status != connections.CONNECTED || returned.CredentialID == nil || *returned.CredentialID != secondCred {
			t.Errorf("returned connection = %+v, want the stored row", returned)
		}

		// An omitted credential keeps the linked one.
		save(&connections.Connection{ID: id, Name: "grafana-renamed", Kind: "grafana"})
		if got := stored(id); got.CredentialID == nil || *got.CredentialID != secondCred {
			t.Errorf("credentialId after a save without one = %v, want %s kept", got.CredentialID, secondCred)
		}
		// A zero credential id, which the local provider sends when none is
		// given, keeps it too.
		zero := core.Uuid{}
		save(&connections.Connection{ID: id, Name: "grafana-renamed", Kind: "grafana", CredentialID: &zero})
		if got := stored(id); got.CredentialID == nil || *got.CredentialID != secondCred {
			t.Errorf("credentialId after a save with a zero id = %v, want %s kept", got.CredentialID, secondCred)
		}
	})

	t.Run("kubernetes keeps its metadata and status", func(t *testing.T) {
		id := mustUUID(t)
		save(&connections.Connection{
			ID: id, Name: "cluster", Kind: "kubernetes", Status: connections.CONNECTED,
			Metadata: core.Map{"meshsyncDeploymentMode": "embedded"},
		})

		save(&connections.Connection{
			ID: id, Name: "cluster-reimported", Kind: "kubernetes", Status: connections.DISCOVERED,
			Metadata: core.Map{"meshsyncDeploymentMode": "operator"},
		})

		got := stored(id)
		if got.Metadata["meshsyncDeploymentMode"] != "embedded" || got.Name != "cluster" {
			t.Errorf("name/metadata = %q/%v, want the stored ones kept on re-import", got.Name, got.Metadata)
		}
		if got.Status != connections.CONNECTED {
			t.Errorf("status = %q, want %q kept", got.Status, connections.CONNECTED)
		}
	})
}

// TestSaveConnectionReRegistrationKeepsAConcurrentStatus pins that
// re-registering writes only the columns it changes: a status another request
// sets after SaveConnection reads the row, and before it writes, survives.
// Writing the whole stale row back would restore the status that was read.
func TestSaveConnectionReRegistrationKeepsAConcurrentStatus(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	id, firstCred, secondCred := mustUUID(t), mustUUID(t), mustUUID(t)
	if _, err := cp.SaveConnection(&connections.Connection{
		ID: id, Name: "grafana", Kind: "grafana", Status: connections.CONNECTED,
		CredentialID: &firstCred, Metadata: core.Map{"url": "http://old:3000"},
	}); err != nil {
		t.Fatalf("SaveConnection: %v", err)
	}

	// A user disconnect landing between the read and the write: the hook
	// runs inside SaveConnection's transaction, before its first update.
	injected := false
	if err := db.Callback().Update().Before("gorm:update").Register("test:concurrent_disconnect", func(tx *gorm.DB) {
		if injected {
			return
		}
		injected = true
		if err := tx.Session(&gorm.Session{NewDB: true}).Exec(
			"UPDATE connections SET status = ? WHERE id = ?", connections.DISCONNECTED, id).Error; err != nil {
			t.Errorf("concurrent disconnect: %v", err)
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	returned, err := cp.SaveConnection(&connections.Connection{
		ID: id, Name: "grafana", Kind: "grafana", Status: connections.REGISTERED,
		CredentialID: &secondCred, Metadata: core.Map{"url": "http://new:3000"},
	})
	if err != nil {
		t.Fatalf("SaveConnection: %v", err)
	}
	if !injected {
		t.Fatal("the concurrent status change was never injected")
	}

	got, err := cp.GetConnection(id, "")
	if err != nil {
		t.Fatalf("GetConnection: %v", err)
	}
	if got.Status != connections.DISCONNECTED {
		t.Errorf("status = %q, want the concurrently set %q", got.Status, connections.DISCONNECTED)
	}
	if got.CredentialID == nil || *got.CredentialID != secondCred || got.Metadata["url"] != "http://new:3000" {
		t.Errorf("credential/metadata = %v/%v, want the re-registered ones", got.CredentialID, got.Metadata)
	}
	if returned.Status != connections.DISCONNECTED {
		t.Errorf("returned status = %q, want the stored %q", returned.Status, connections.DISCONNECTED)
	}
}

// TestSaveConnectionHealsAMissingStatus keeps the one status write
// SaveConnection makes: a row stored with no status takes the supplied one.
func TestSaveConnectionHealsAMissingStatus(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	id := mustUUID(t)
	if err := db.Create(&connections.Connection{ID: id, Name: "grafana", Kind: "grafana"}).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := cp.SaveConnection(&connections.Connection{ID: id, Name: "grafana", Kind: "grafana", Status: connections.REGISTERED}); err != nil {
		t.Fatalf("SaveConnection: %v", err)
	}
	got, err := cp.GetConnection(id, "")
	if err != nil {
		t.Fatalf("GetConnection: %v", err)
	}
	if got.Status != connections.REGISTERED {
		t.Errorf("status = %q, want %q", got.Status, connections.REGISTERED)
	}
}

// An id names one connection of one kind: re-registering it as another kind
// is rejected and leaves the stored row untouched, while a kind that differs
// only in case, or is omitted, still re-registers it.
func TestSaveConnectionRejectsAConflictingKind(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	id, cred, otherCred := mustUUID(t), mustUUID(t), mustUUID(t)
	if _, err := cp.SaveConnection(&connections.Connection{
		ID: id, Name: "grafana", Kind: "grafana", Status: connections.REGISTERED,
		CredentialID: &cred, Metadata: core.Map{"url": "http://grafana:3000"},
	}); err != nil {
		t.Fatalf("SaveConnection: %v", err)
	}

	if _, err := cp.SaveConnection(&connections.Connection{
		ID: id, Name: "prometheus", Kind: "prometheus", Status: connections.REGISTERED,
		CredentialID: &otherCred, Metadata: core.Map{"url": "http://prometheus:9090"},
	}); err == nil {
		t.Fatal("re-registering as another kind succeeded, want an error")
	}
	got, err := cp.GetConnection(id, "")
	if err != nil {
		t.Fatalf("GetConnection: %v", err)
	}
	if got.Kind != "grafana" || got.Name != "grafana" || got.Metadata["url"] != "http://grafana:3000" ||
		got.CredentialID == nil || *got.CredentialID != cred {
		t.Fatalf("stored row changed by a rejected re-registration: kind=%q name=%q metadata=%v credential=%v",
			got.Kind, got.Name, got.Metadata, got.CredentialID)
	}

	for _, kind := range []string{"Grafana", ""} {
		if _, err := cp.SaveConnection(&connections.Connection{
			ID: id, Kind: kind, Metadata: core.Map{"url": "http://grafana-" + kind + ":3000"},
		}); err != nil {
			t.Fatalf("re-registering with kind %q: %v, want success", kind, err)
		}
	}
}

// Re-importing an unchanged connection writes nothing. A write would take
// SQLite's write lock and fail if another writer committed since the read,
// so an unchanged re-import must stay read-only even when it passes a status.
func TestSaveConnectionUnchangedReImportWritesNothing(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	id := mustUUID(t)
	conn := func() *connections.Connection {
		return &connections.Connection{
			ID: id, Name: "cluster", Kind: "kubernetes", Status: connections.DISCOVERED,
			Metadata: core.Map{"meshsyncDeploymentMode": "embedded"},
		}
	}
	if _, err := cp.SaveConnection(conn()); err != nil {
		t.Fatalf("SaveConnection: %v", err)
	}
	if err := db.Model(&connections.Connection{}).Where("id = ?", id).Update("status", connections.CONNECTED).Error; err != nil {
		t.Fatalf("set status: %v", err)
	}

	writes := 0
	if err := db.Callback().Update().Before("gorm:update").Register("test:count_writes", func(*gorm.DB) { writes++ }); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	if _, err := cp.SaveConnection(conn()); err != nil {
		t.Fatalf("SaveConnection: %v", err)
	}
	if writes != 0 {
		t.Fatalf("an unchanged re-import issued %d updates, want none", writes)
	}
}
