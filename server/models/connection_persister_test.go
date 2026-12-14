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
	if len(page.Connections) != 1 {
		t.Fatalf("got %d connections, want 1", len(page.Connections))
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

	// Simulate an environment soft-deleted while its mapping row remains, plus
	// an orphaned mapping pointing to a non-existent environment row.
	if err := db.Delete(deletedEnv).Error; err != nil {
		t.Fatalf("soft-delete environment: %v", err)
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
	if len(page.Connections) != 1 {
		t.Fatalf("got %d connections, want 1", len(page.Connections))
	}

	gotEnvs := page.Connections[0].Environments
	if len(gotEnvs) != 1 {
		t.Fatalf("got %d environments, want only active environment %s", len(gotEnvs), activeEnv.ID)
	}
	if gotEnvs[0].ID != activeEnv.ID {
		t.Fatalf("got environment ID %s, want %s", gotEnvs[0].ID, activeEnv.ID)
	}
}
