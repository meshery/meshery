package models

import (
	"slices"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/schemas/models/core"
)

// connectionSortRows are saved oldest first, so the updated_at desc fallback
// lists them as grafana, prom, cluster: every case below expects another order.
var connectionSortRows = []struct {
	name, kind, connType, subType string
	status                        connections.ConnectionStatus
}{
	{"cluster", "kubernetes", "platform", "orchestration", connections.CONNECTED},
	{"prom", "prometheus", "telemetry", "metrics", connections.DISCOVERED},
	{"grafana", "grafana", "repository", "monitoring", connections.IGNORED},
}

var connectionSortCases = []struct {
	order string
	want  []string
}{
	{"kind asc", []string{"grafana", "cluster", "prom"}},
	{"kind desc", []string{"prom", "cluster", "grafana"}},
	{"type asc", []string{"cluster", "grafana", "prom"}},
	{"subType asc", []string{"prom", "grafana", "cluster"}},
	{"sub_type desc", []string{"cluster", "grafana", "prom"}},
	{"status asc", []string{"cluster", "prom", "grafana"}},
}

// connectionSortIDs are fixed so that id asc (prom, grafana, cluster) differs
// from the updated_at desc fallback (grafana, prom, cluster).
var connectionSortIDs = []string{
	"00000000-0000-0000-0000-000000000003",
	"00000000-0000-0000-0000-000000000001",
	"00000000-0000-0000-0000-000000000002",
}

func TestGetConnectionsSortsByTableColumns(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	for i, c := range connectionSortRows {
		stamp := base.Add(time.Duration(i) * time.Minute)
		if _, err := cp.SaveConnection(&connections.Connection{
			ID:             core.Uuid(uuid.Must(uuid.FromString(connectionSortIDs[i]))),
			Name:           c.name,
			Kind:           c.kind,
			ConnectionType: c.connType,
			SubType:        c.subType,
			Status:         c.status,
			CreatedAt:      stamp,
			UpdatedAt:      stamp,
		}); err != nil {
			t.Fatalf("save %s: %v", c.name, err)
		}
	}

	fallback := []string{"grafana", "prom", "cluster"}
	cases := append(slices.Clone(connectionSortCases),
		struct {
			order string
			want  []string
		}{"id asc", []string{"prom", "grafana", "cluster"}},
		// Orders outside ConnectionSortColumns, or malformed ones, must not
		// reach the query: they fall back to updated_at desc.
		struct {
			order string
			want  []string
		}{"user_id asc", fallback},
		struct {
			order string
			want  []string
		}{"kind", fallback},
		struct {
			order string
			want  []string
		}{"name; drop table connections", fallback},
	)
	for _, tc := range cases {
		t.Run(tc.order, func(t *testing.T) {
			page, err := cp.GetConnections("", tc.order, 0, 10, "", nil, nil, nil, "")
			if err != nil {
				t.Fatalf("GetConnections: %v", err)
			}
			var names []string
			for _, c := range page.Connections {
				names = append(names, c.Name)
			}
			if !slices.Equal(names, tc.want) {
				t.Errorf("connections = %v, want %v", names, tc.want)
			}
		})
	}
}
