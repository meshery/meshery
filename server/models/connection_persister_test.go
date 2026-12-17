package models

import (
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/connections"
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

func TestGetConnectionsSorting(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}

	// Fixture values are chosen so every asserted order below differs from
	// the updated_at desc fallback (gamma, beta, alpha): the subTypes are
	// spread so subType asc runs alpha, beta, gamma, and the three
	// connection types are distinct so type asc/desc each have a single
	// deterministic order.
	c1 := &connections.Connection{
		ID:             mustUUID(t),
		Name:           "alpha-conn",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		SubType:        "metrics",
		Status:         connections.CONNECTED,
		CreatedAt:      time.Now().Add(-3 * time.Hour),
		UpdatedAt:      time.Now().Add(-3 * time.Hour),
	}
	c2 := &connections.Connection{
		ID:             mustUUID(t),
		Name:           "beta-conn",
		Kind:           "grafana",
		ConnectionType: "telemetry",
		SubType:        "monitoring",
		Status:         connections.DISCOVERED,
		CreatedAt:      time.Now().Add(-2 * time.Hour),
		UpdatedAt:      time.Now().Add(-2 * time.Hour),
	}
	c3 := &connections.Connection{
		ID:             mustUUID(t),
		Name:           "gamma-conn",
		Kind:           "prometheus",
		ConnectionType: "discovery",
		SubType:        "orchestration",
		Status:         connections.REGISTERED,
		CreatedAt:      time.Now().Add(-1 * time.Hour),
		UpdatedAt:      time.Now().Add(-1 * time.Hour),
	}

	for _, c := range []*connections.Connection{c1, c2, c3} {
		if _, err := cp.SaveConnection(c); err != nil {
			t.Fatalf("save connection %s: %v", c.Name, err)
		}
	}

	// Explicitly space updated_at timestamps so updated_at desc ordering is deterministic
	now := time.Now()
	db.Model(&connections.Connection{}).Where("name = ?", "alpha-conn").UpdateColumn("updated_at", now.Add(-30*time.Minute))
	db.Model(&connections.Connection{}).Where("name = ?", "beta-conn").UpdateColumn("updated_at", now.Add(-20*time.Minute))
	db.Model(&connections.Connection{}).Where("name = ?", "gamma-conn").UpdateColumn("updated_at", now.Add(-10*time.Minute))

	// 1. Sort by kind asc: grafana (c2), kubernetes (c1), prometheus (c3)
	page, err := cp.GetConnections("", "kind asc", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections kind asc: %v", err)
	}
	if len(page.Connections) != 3 {
		t.Fatalf("expected 3 connections, got %d", len(page.Connections))
	}
	if page.Connections[0].Kind != "grafana" || page.Connections[1].Kind != "kubernetes" || page.Connections[2].Kind != "prometheus" {
		t.Errorf("unexpected order for kind asc: %v, %v, %v",
			page.Connections[0].Kind, page.Connections[1].Kind, page.Connections[2].Kind)
	}

	// 2. Sort by kind desc: prometheus (c3), kubernetes (c1), grafana (c2)
	page, err = cp.GetConnections("", "kind desc", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections kind desc: %v", err)
	}
	if page.Connections[0].Kind != "prometheus" || page.Connections[1].Kind != "kubernetes" || page.Connections[2].Kind != "grafana" {
		t.Errorf("unexpected order for kind desc: %v, %v, %v",
			page.Connections[0].Kind, page.Connections[1].Kind, page.Connections[2].Kind)
	}

	// 3. Sort by "type asc": discovery (c3), platform (c1), telemetry (c2).
	// The full sequence differs from the updated_at desc fallback (c3, c2, c1),
	// so the assertion fails unless the persisted `type` column is sorted.
	page, err = cp.GetConnections("", "type asc", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections type asc: %v", err)
	}
	if page.Connections[0].ConnectionType != "discovery" || page.Connections[1].ConnectionType != "platform" || page.Connections[2].ConnectionType != "telemetry" {
		t.Errorf("unexpected order for type asc: %v, %v, %v",
			page.Connections[0].ConnectionType, page.Connections[1].ConnectionType, page.Connections[2].ConnectionType)
	}

	// 4. Sort by "type desc": telemetry (c2), platform (c1), discovery (c3).
	// Asserting the full sequence: checking only the last element could not
	// distinguish this order from the updated_at desc fallback.
	page, err = cp.GetConnections("", "type desc", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections type desc: %v", err)
	}
	if page.Connections[0].ConnectionType != "telemetry" || page.Connections[1].ConnectionType != "platform" || page.Connections[2].ConnectionType != "discovery" {
		t.Errorf("unexpected order for type desc: %v, %v, %v",
			page.Connections[0].ConnectionType, page.Connections[1].ConnectionType, page.Connections[2].ConnectionType)
	}

	// 5. Sort by camelCase "subType asc": metrics (c1), monitoring (c2), orchestration (c3).
	// The fixture subTypes are spread so this order differs from the
	// updated_at desc fallback (c3, c2, c1); previously it coincided with it.
	page, err = cp.GetConnections("", "subType asc", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections subType asc: %v", err)
	}
	if page.Connections[0].SubType != "metrics" || page.Connections[1].SubType != "monitoring" || page.Connections[2].SubType != "orchestration" {
		t.Errorf("unexpected order for subType asc: %v, %v, %v",
			page.Connections[0].SubType, page.Connections[1].SubType, page.Connections[2].SubType)
	}

	// 6. Sort by name asc: alpha-conn (c1), beta-conn (c2), gamma-conn (c3)
	page, err = cp.GetConnections("", "name asc", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections name asc: %v", err)
	}
	if page.Connections[0].Name != "alpha-conn" || page.Connections[2].Name != "gamma-conn" {
		t.Errorf("unexpected order for name asc: first=%s, last=%s", page.Connections[0].Name, page.Connections[2].Name)
	}

	// 7. Sort by id: the returned ids must be ascending
	page, err = cp.GetConnections("", "id asc", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections id asc: %v", err)
	}
	if len(page.Connections) != 3 {
		t.Fatalf("expected 3 connections, got %d", len(page.Connections))
	}
	for i := 1; i < len(page.Connections); i++ {
		if page.Connections[i-1].ID.String() >= page.Connections[i].ID.String() {
			t.Errorf("unexpected order for id asc at position %d: %v came before %v", i, page.Connections[i-1].ID, page.Connections[i].ID)
		}
	}

	// 8. Invalid column falls back safely to defaultOrderUpdatedAtDesc (gamma, beta, alpha)
	page, err = cp.GetConnections("", "invalidColumn asc", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections invalidColumn asc: %v", err)
	}
	if page.Connections[0].Name != "gamma-conn" || page.Connections[2].Name != "alpha-conn" {
		t.Errorf("expected fallback to updated_at desc, got first=%s, last=%s", page.Connections[0].Name, page.Connections[2].Name)
	}
}
