package models

import (
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/connections"
)

func TestDiscoveryRepairSkipsIneligibleConnections(t *testing.T) {
	provider := &DefaultLocalProvider{ConnectionPersister: &ConnectionPersister{DB: newMigratedDB(t)}}
	for _, c := range []connections.Connection{
		{Kind: "kubernetes", Status: connections.DELETED},
		{Status: connections.DISCONNECTED},
		{Kind: "kubernetes", Status: connections.IGNORED},
		{Kind: "grafana", Status: connections.CONNECTED},
	} {
		t.Run(c.Kind+"/"+string(c.Status), func(t *testing.T) {
			original, err := provider.ConnectionPersister.SaveConnection(&c)
			if err != nil {
				t.Fatal(err)
			}
			serverID := mustUUID(t)
			err = provider.UpdateDiscoveredK8sConnection(original, K8sContext{Name: "cluster", KubernetesServerID: &serverID})
			if err == nil {
				t.Fatal("discovery accepted an ineligible connection")
			}
			stored, err := provider.ConnectionPersister.GetConnection(original.ID, "")
			if err != nil || stored.Kind != original.Kind || stored.Status != original.Status ||
				stored.Name != "" || stored.ConnectionType != "" || stored.SubType != "" || len(stored.Metadata) != 0 {
				t.Fatalf("discovery changed an ineligible connection: %+v, error %v", stored, err)
			}
		})
	}
}

func TestDiscoveryRepairSkipsReplacementWithSameID(t *testing.T) {
	provider := &DefaultLocalProvider{ConnectionPersister: &ConnectionPersister{DB: newMigratedDB(t)}}
	persister := provider.ConnectionPersister
	id := mustUUID(t)
	original, err := persister.SaveConnection(&connections.Connection{
		ID: id, Kind: "kubernetes", Status: connections.NOTFOUND, CreatedAt: time.Now().Add(-time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := persister.DB.Delete(original).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := persister.SaveConnection(&connections.Connection{
		ID: id, Name: "replacement", Kind: "kubernetes", Status: connections.DISCOVERED,
	}); err != nil {
		t.Fatal(err)
	}
	serverID := mustUUID(t)
	if err := provider.UpdateDiscoveredK8sConnection(original, K8sContext{KubernetesServerID: &serverID}); err == nil {
		t.Fatal("discovery accepted a replacement connection")
	}
	stored, err := persister.GetConnection(id, "")
	if err != nil || stored.Name != "replacement" || len(stored.Metadata) != 0 {
		t.Fatalf("discovery changed the replacement: %+v, error %v", stored, err)
	}
}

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
