package models

import (
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/schemas/models/v1beta3/environment"
)

// TestGetConnectionsFiltersByConnectionType checks that the `type` query
// filter matches connections saved through SaveConnection, which store the type
// in the `type` column that schemas v1.3.152 maps ConnectionType onto.
func TestGetConnectionsFiltersByConnectionType(t *testing.T) {
	db := newMigratedDB(t)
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

func TestGetConnectionsExcludesSoftDeletedEnvironmentMappings(t *testing.T) {
	db := newWorkspaceMappingDB(t)
	cp := &ConnectionPersister{DB: db}
	ep := &EnvironmentPersister{DB: db}

	conn, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "cluster-env-mapping",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		SubType:        "orchestration",
		Status:         connections.CONNECTED,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	keptEnv := &environment.Environment{ID: mustUUID(t), Name: "kept-env"}
	removedEnv := &environment.Environment{ID: mustUUID(t), Name: "removed-env"}
	for _, env := range []*environment.Environment{keptEnv, removedEnv} {
		if _, err := ep.SaveEnvironment(env); err != nil {
			t.Fatalf("save environment %s: %v", env.Name, err)
		}
		if _, err := ep.AddConnectionToEnvironment(env.ID, conn.ID); err != nil {
			t.Fatalf("assign connection to %s: %v", env.Name, err)
		}
	}

	// Cover both soft-deleted mappings (when deleted_at is populated directly)
	// and DeleteConnectionFromEnvironment unassignments.
	softDeletedEnv := &environment.Environment{ID: mustUUID(t), Name: "soft-deleted-mapping-env"}
	if _, err := ep.SaveEnvironment(softDeletedEnv); err != nil {
		t.Fatalf("save environment %s: %v", softDeletedEnv.Name, err)
	}
	if _, err := ep.AddConnectionToEnvironment(softDeletedEnv.ID, conn.ID); err != nil {
		t.Fatalf("assign connection to %s: %v", softDeletedEnv.Name, err)
	}
	if err := db.Table("environment_connection_mappings").
		Where("environment_id = ? AND connection_id = ?", softDeletedEnv.ID, conn.ID).
		Update("deleted_at", time.Now()).Error; err != nil {
		t.Fatalf("soft-delete mapping: %v", err)
	}

	if _, err := ep.DeleteConnectionFromEnvironment(removedEnv.ID, conn.ID); err != nil {
		t.Fatalf("remove connection from %s: %v", removedEnv.Name, err)
	}

	page, err := cp.GetConnections("", "", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections: %v", err)
	}
	if page.TotalCount != 1 || len(page.Connections) != 1 {
		t.Fatalf("got totalCount=%d, %d connections, want 1", page.TotalCount, len(page.Connections))
	}

	gotEnvs := page.Connections[0].Environments
	if len(gotEnvs) != 1 {
		t.Fatalf("got %d environments after unassigning %s, want 1 (%s)", len(gotEnvs), removedEnv.Name, keptEnv.Name)
	}
	if gotEnvs[0].ID != keptEnv.ID {
		t.Fatalf("got environment ID %s, want %s", gotEnvs[0].ID, keptEnv.ID)
	}
}

func TestGetConnectionsExcludesSoftDeletedAndMissingEnvironments(t *testing.T) {
	db := newWorkspaceMappingDB(t)
	cp := &ConnectionPersister{DB: db}
	ep := &EnvironmentPersister{DB: db}

	conn, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "cluster-env-deleted",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		SubType:        "orchestration",
		Status:         connections.CONNECTED,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	activeEnv := &environment.Environment{ID: mustUUID(t), Name: "active-env"}
	deletedEnv := &environment.Environment{ID: mustUUID(t), Name: "deleted-env"}
	for _, env := range []*environment.Environment{activeEnv, deletedEnv} {
		if _, err := ep.SaveEnvironment(env); err != nil {
			t.Fatalf("save environment %s: %v", env.Name, err)
		}
		if _, err := ep.AddConnectionToEnvironment(env.ID, conn.ID); err != nil {
			t.Fatalf("assign connection to %s: %v", env.Name, err)
		}
	}

	// Simulate an environment soft-deleted while its mapping row remains (Environment.DeletedAt
	// uses core.NullTime, so GORM Delete removes the row instead of setting deleted_at), plus
	// an orphaned mapping pointing to a non-existent environment row.
	if err := db.Table("environments").Where("id = ?", deletedEnv.ID).Update("deleted_at", time.Now()).Error; err != nil {
		t.Fatalf("soft-delete environment: %v", err)
	}
	var deletedEnvRowCount int64
	if err := db.Table("environments").Where("id = ?", deletedEnv.ID).Count(&deletedEnvRowCount).Error; err != nil {
		t.Fatalf("count soft-deleted environment row: %v", err)
	}
	if deletedEnvRowCount != 1 {
		t.Fatalf("expected soft-deleted environment row to remain stored, got count %d", deletedEnvRowCount)
	}
	orphanEnvID := mustUUID(t)
	if err := db.Exec(
		"INSERT INTO environment_connection_mappings (id, environment_id, connection_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
		mustUUID(t), orphanEnvID, conn.ID, time.Now(), time.Now(),
	).Error; err != nil {
		t.Fatalf("insert orphan mapping: %v", err)
	}

	page, err := cp.GetConnections("", "", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections: %v", err)
	}
	if page.TotalCount != 1 || len(page.Connections) != 1 {
		t.Fatalf("got totalCount=%d, %d connections, want 1", page.TotalCount, len(page.Connections))
	}

	gotEnvs := page.Connections[0].Environments
	if len(gotEnvs) != 1 {
		t.Fatalf("got %d environments, want only active environment %s", len(gotEnvs), activeEnv.ID)
	}
	if gotEnvs[0].ID != activeEnv.ID {
		t.Fatalf("got environment ID %s, want %s", gotEnvs[0].ID, activeEnv.ID)
	}
}

// TestGetConnectionsExcludesSoftDeletedConnections verifies that connections
// with deleted_at set are excluded from results, TotalCount, and StatusSummary
// while the underlying row remains stored (Connection.DeletedAt uses core.NullTime).
func TestGetConnectionsExcludesSoftDeletedConnections(t *testing.T) {
	db := newWorkspaceMappingDB(t)
	cp := &ConnectionPersister{DB: db}

	now := time.Now()
	activeConn, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "active-conn",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		SubType:        "orchestration",
		Status:         connections.CONNECTED,
		CreatedAt:      now,
		UpdatedAt:      now,
	})
	if err != nil {
		t.Fatalf("save active connection: %v", err)
	}

	deletedConn, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "soft-deleted-conn",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		SubType:        "orchestration",
		Status:         connections.DISCONNECTED,
		CreatedAt:      now,
		UpdatedAt:      now,
	})
	if err != nil {
		t.Fatalf("save soft-deleted connection: %v", err)
	}

	if err := db.Table("connections").Where("id = ?", deletedConn.ID).Update("deleted_at", now).Error; err != nil {
		t.Fatalf("soft-delete connection: %v", err)
	}
	var deletedRowCount int64
	if err := db.Table("connections").Where("id = ? AND deleted_at IS NOT NULL", deletedConn.ID).Count(&deletedRowCount).Error; err != nil {
		t.Fatalf("count soft-deleted connection row: %v", err)
	}
	if deletedRowCount != 1 {
		t.Fatalf("expected soft-deleted connection row to remain stored, got count %d", deletedRowCount)
	}

	page, err := cp.GetConnections("", "", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections: %v", err)
	}
	if page.TotalCount != 1 || len(page.Connections) != 1 {
		t.Fatalf("got totalCount=%d, %d connections, want 1", page.TotalCount, len(page.Connections))
	}
	if page.Connections[0].ID != activeConn.ID {
		t.Fatalf("got connection ID %s, want %s", page.Connections[0].ID, activeConn.ID)
	}
	if page.StatusSummary == nil {
		t.Fatal("expected non-nil StatusSummary")
	}
	totalSummary := 0
	for status, n := range *page.StatusSummary {
		totalSummary += n
		if string(status) == string(connections.DISCONNECTED) && n != 0 {
			t.Fatalf("expected soft-deleted status %q to have count 0, got %d", status, n)
		}
	}
	if totalSummary != 1 {
		t.Fatalf("got StatusSummary total %d (%v), want 1", totalSummary, *page.StatusSummary)
	}
}
