package handlers

import (
	"slices"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/schemas/models/core"
)

// sortConnections must order an aggregated page the way ConnectionPersister
// orders one, for every column the Connections table can sort on.
func TestSortConnectionsByTableColumns(t *testing.T) {
	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	rows := []struct {
		name, kind, connType, subType string
		status                        connections.ConnectionStatus
	}{
		{"cluster", "kubernetes", "platform", "orchestration", connections.CONNECTED},
		{"prom", "prometheus", "telemetry", "metrics", connections.DISCOVERED},
		{"grafana", "grafana", "repository", "monitoring", connections.IGNORED},
	}
	ids := []string{
		"00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000001",
		"00000000-0000-0000-0000-000000000002",
	}
	build := func() []*connections.Connection {
		var conns []*connections.Connection
		for i, r := range rows {
			stamp := base.Add(time.Duration(i) * time.Minute)
			conns = append(conns, &connections.Connection{
				ID:             core.Uuid(uuid.Must(uuid.FromString(ids[i]))),
				Name:           r.name,
				Kind:           r.kind,
				ConnectionType: r.connType,
				SubType:        r.subType,
				Status:         r.status,
				CreatedAt:      stamp,
				UpdatedAt:      stamp,
			})
		}
		return conns
	}
	for _, tc := range []struct {
		order string
		want  []string
	}{
		{"kind asc", []string{"grafana", "cluster", "prom"}},
		{"kind desc", []string{"prom", "cluster", "grafana"}},
		{"type asc", []string{"cluster", "grafana", "prom"}},
		{"subType asc", []string{"prom", "grafana", "cluster"}},
		{"status asc", []string{"cluster", "prom", "grafana"}},
		{"id asc", []string{"prom", "grafana", "cluster"}},
		{"", []string{"grafana", "prom", "cluster"}},
		// Outside the allow-list or malformed: updated_at desc.
		{"user_id asc", []string{"grafana", "prom", "cluster"}},
		{"kind", []string{"grafana", "prom", "cluster"}},
	} {
		t.Run(tc.order, func(t *testing.T) {
			conns := build()
			sortConnections(conns, tc.order)
			var names []string
			for _, c := range conns {
				names = append(names, c.Name)
			}
			if !slices.Equal(names, tc.want) {
				t.Errorf("sortConnections(%q) = %v, want %v", tc.order, names, tc.want)
			}
		})
	}
}
