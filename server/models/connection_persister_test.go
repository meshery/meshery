package models

import (
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	mkerrors "github.com/meshery/meshkit/errors"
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

func countPersistedConnections(t *testing.T, cp *ConnectionPersister) int64 {
	t.Helper()
	var n int64
	if err := cp.DB.Model(&connections.Connection{}).Count(&n).Error; err != nil {
		t.Fatalf("count connections: %v", err)
	}
	return n
}

func TestUpdateConnectionByID_UnknownIDReturnsNotFoundWithoutInsert(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	provider := &DefaultLocalProvider{ConnectionPersister: cp}
	unknownID := mustUUID(t)

	cases := []struct {
		name string
		call func() error
	}{
		{
			name: "ConnectionPersister.UpdateConnectionByID unknown UUID",
			call: func() error {
				_, err := cp.UpdateConnectionByID(&connections.Connection{
					ID:     unknownID,
					Name:   "phantom",
					Kind:   "prometheus",
					Status: connections.CONNECTED,
				})
				return err
			},
		},
		{
			name: "ConnectionPersister.UpdateConnectionByID nil UUID",
			call: func() error {
				_, err := cp.UpdateConnectionByID(&connections.Connection{
					ID:   uuid.Nil,
					Name: "phantom",
				})
				return err
			},
		},
		{
			name: "DefaultLocalProvider.UpdateConnection unknown UUID",
			call: func() error {
				_, err := provider.UpdateConnection(nil, &connections.Connection{
					ID:   unknownID,
					Name: "phantom",
				})
				return err
			},
		},
		{
			name: "DefaultLocalProvider.UpdateConnectionById unknown UUID",
			call: func() error {
				_, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{
					Status: connections.CONNECTED,
				}, unknownID.String())
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if err == nil {
				t.Fatalf("expected ErrResultNotFound, got nil")
			}
			if got := mkerrors.GetCode(err); got != ErrResultNotFoundCode {
				t.Errorf("error code = %q, want %q (err: %v)", got, ErrResultNotFoundCode, err)
			}
			if n := countPersistedConnections(t, cp); n != 0 {
				t.Errorf("connections count = %d, want 0 (update must not insert)", n)
			}
		})
	}
}

func TestMapConnectionOrderAlias(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"type asc maps to connection_type asc", "type asc", "connection_type asc"},
		{"type desc maps to connection_type desc", "type desc", "connection_type desc"},
		{"Type capitalized maps to connection_type", "Type asc", "connection_type asc"},
		{"ConnectionID asc maps to id asc", "ConnectionID asc", "id asc"},
		{"connectionId desc maps to id desc", "connectionId desc", "id desc"},
		{"connection_id asc maps to id asc", "connection_id asc", "id asc"},
		{"kind asc remains unchanged", "kind asc", "kind asc"},
		{"kind desc remains unchanged", "kind desc", "kind desc"},
		{"subType asc remains unchanged for snake_case folding", "subType asc", "subType asc"},
		{"status desc remains unchanged", "status desc", "status desc"},
		{"id asc remains unchanged", "id asc", "id asc"},
		{"name asc remains unchanged", "name asc", "name asc"},
		{"empty input returns empty", "", ""},
		{"single word returns input", "kind", "kind"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mapConnectionOrderAlias(tt.input)
			if got != tt.expected {
				t.Errorf("mapConnectionOrderAlias(%q) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

func TestUpdateConnectionByID_DeletedConnectionNotResurrected(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	provider := &DefaultLocalProvider{ConnectionPersister: cp}

	saved, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "prom",
		Kind:           "prometheus",
		ConnectionType: "observability",
		Status:         connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	if _, err := cp.DeleteConnectionById(saved.ID); err != nil {
		t.Fatalf("delete connection: %v", err)
	}

	if _, err := cp.UpdateConnectionByID(&connections.Connection{
		ID:     saved.ID,
		Name:   "resurrected",
		Kind:   "prometheus",
		Status: connections.CONNECTED,
	}); mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("UpdateConnectionByID after delete: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrResultNotFoundCode, err)
	}

	if _, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{
		Status: connections.MAINTENANCE,
	}, saved.ID.String()); mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("UpdateConnectionById after delete: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrResultNotFoundCode, err)
	}

	if n := countPersistedConnections(t, cp); n != 0 {
		t.Fatalf("connections count = %d, want 0 (deleted connection must not be resurrected)", n)
	}
}

func TestUpdateConnectionByID_DeletedDuringUpdateReturnsNotFound(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	saved, err := cp.SaveConnection(&connections.Connection{
		ID:     mustUUID(t),
		Name:   "prom",
		Kind:   "prometheus",
		Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	if err := db.Exec("CREATE TRIGGER delete_connection_after_update AFTER UPDATE ON connections BEGIN DELETE FROM connections WHERE id = NEW.id; END").Error; err != nil {
		t.Fatalf("create delete trigger: %v", err)
	}

	_, err = cp.UpdateConnectionByID(&connections.Connection{
		ID:     saved.ID,
		Name:   "updated",
		Kind:   "prometheus",
		Status: connections.CONNECTED,
	})
	if got := mkerrors.GetCode(err); got != ErrResultNotFoundCode {
		t.Fatalf("UpdateConnectionByID after concurrent delete: code = %q, want %q (err: %v)", got, ErrResultNotFoundCode, err)
	}
}

func TestUpdateConnectionByID_DBReadErrorSurfacesAsErrDBRead(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	provider := &DefaultLocalProvider{ConnectionPersister: cp}
	if err := db.DBClose(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	id := mustUUID(t)
	if _, err := cp.UpdateConnectionByID(&connections.Connection{ID: id, Name: "prom"}); mkerrors.GetCode(err) != ErrDBReadCode {
		t.Errorf("UpdateConnectionByID on closed DB: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrDBReadCode, err)
	}
	if _, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{Status: connections.CONNECTED}, id.String()); mkerrors.GetCode(err) != ErrDBReadCode {
		t.Errorf("UpdateConnectionById on closed DB: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrDBReadCode, err)
	}
}

func TestUpdateConnectionByID_ExistingPreservesCreatedAtAndOwner(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	provider := &DefaultLocalProvider{ConnectionPersister: cp}
	ownerID := mustUUID(t)
	created := time.Date(2026, 11, 1, 9, 30, 0, 0, time.UTC)

	saved, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "prom",
		Kind:           "prometheus",
		ConnectionType: "observability",
		SubType:        "metrics",
		Status:         connections.CONNECTED,
		Owner:          &ownerID,
		CreatedAt:      created,
		UpdatedAt:      created,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	// No-op update with zero CreatedAt must not overwrite created_at.
	noChange := *saved
	noChange.CreatedAt = time.Time{}
	got, err := cp.UpdateConnectionByID(&noChange)
	if err != nil {
		t.Fatalf("UpdateConnectionByID no-change: %v", err)
	}
	if !got.CreatedAt.Equal(created) {
		t.Errorf("CreatedAt = %v, want %v", got.CreatedAt, created)
	}
	if got.Owner == nil || *got.Owner != ownerID {
		t.Errorf("Owner = %v, want %v", got.Owner, ownerID)
	}

	updated, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{
		Name: "prom-renamed",
	}, saved.ID.String())
	if err != nil {
		t.Fatalf("UpdateConnectionById rename: %v", err)
	}
	if updated.Name != "prom-renamed" {
		t.Errorf("Name = %q, want %q", updated.Name, "prom-renamed")
	}
	if !updated.CreatedAt.Equal(created) {
		t.Errorf("CreatedAt after rename = %v, want %v", updated.CreatedAt, created)
	}
	if n := countPersistedConnections(t, cp); n != 1 {
		t.Errorf("connections count = %d, want 1", n)
	}
}

func TestUpdateConnectionByID_DirectCallWithNilOwnerPreservesStoredOwner(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	ownerID := mustUUID(t)
	created := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)

	saved, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "prom",
		Kind:           "prometheus",
		ConnectionType: "observability",
		SubType:        "metrics",
		Status:         connections.CONNECTED,
		Owner:          &ownerID,
		CreatedAt:      created,
		UpdatedAt:      created,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	// Direct UpdateConnectionByID with Owner nil must preserve the stored owner
	// and created_at without inserting a second row.
	got, err := cp.UpdateConnectionByID(&connections.Connection{
		ID:             saved.ID,
		Name:           "prom-direct-nil-owner",
		Kind:           saved.Kind,
		ConnectionType: saved.ConnectionType,
		SubType:        saved.SubType,
		Status:         connections.MAINTENANCE,
		Owner:          nil,
	})
	if err != nil {
		t.Fatalf("UpdateConnectionByID with nil Owner: %v", err)
	}
	if got.Name != "prom-direct-nil-owner" {
		t.Errorf("Name = %q, want %q", got.Name, "prom-direct-nil-owner")
	}
	if got.Owner == nil || *got.Owner != ownerID {
		t.Errorf("returned Owner = %v, want %v", got.Owner, ownerID)
	}
	if !got.CreatedAt.Equal(created) {
		t.Errorf("returned CreatedAt = %v, want %v", got.CreatedAt, created)
	}

	stored, err := cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("GetConnection after direct nil-Owner update: %v", err)
	}
	if stored.Owner == nil || *stored.Owner != ownerID {
		t.Errorf("stored Owner = %v, want %v", stored.Owner, ownerID)
	}
	if !stored.CreatedAt.Equal(created) {
		t.Errorf("stored CreatedAt = %v, want %v", stored.CreatedAt, created)
	}
	if n := countPersistedConnections(t, cp); n != 1 {
		t.Errorf("connections count = %d, want 1", n)
	}
}

func TestUpdateConnectionByID_SoftDeletedConnectionNotResurrected(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	provider := &DefaultLocalProvider{ConnectionPersister: cp}

	saved, err := cp.SaveConnection(&connections.Connection{
		ID:     mustUUID(t),
		Name:   "prom",
		Kind:   "prometheus",
		Status: connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	deletedAt := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if err := db.Table("connections").Where("id = ?", saved.ID).Update("deleted_at", deletedAt).Error; err != nil {
		t.Fatalf("soft-delete connection: %v", err)
	}

	if _, err := cp.UpdateConnectionByID(&connections.Connection{
		ID:     saved.ID,
		Name:   "resurrected",
		Kind:   saved.Kind,
		Status: connections.CONNECTED,
	}); mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("UpdateConnectionByID on soft-deleted row: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrResultNotFoundCode, err)
	}

	if _, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{
		Name:   "resurrected-provider",
		Status: connections.DISCONNECTED,
	}, saved.ID.String()); mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("UpdateConnectionById on soft-deleted row: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrResultNotFoundCode, err)
	}

	var activeCount int64
	if err := db.Table("connections").Where("id = ? AND deleted_at IS NULL", saved.ID).Count(&activeCount).Error; err != nil {
		t.Fatalf("count active connections: %v", err)
	}
	if activeCount != 0 {
		t.Fatalf("active connections count = %d, want 0 (soft-deleted connection must not be resurrected)", activeCount)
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

	// 3. Sort by wire alias "type asc": discovery (c3), platform (c1), telemetry (c2).
	// The full sequence differs from the updated_at desc fallback (c3, c2, c1),
	// so the assertion fails if the alias stops mapping to connection_type.
	page, err = cp.GetConnections("", "type asc", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections type asc: %v", err)
	}
	if page.Connections[0].ConnectionType != "discovery" || page.Connections[1].ConnectionType != "platform" || page.Connections[2].ConnectionType != "telemetry" {
		t.Errorf("unexpected order for type asc: %v, %v, %v",
			page.Connections[0].ConnectionType, page.Connections[1].ConnectionType, page.Connections[2].ConnectionType)
	}

	// 4. Sort by wire alias "type desc": telemetry (c2), platform (c1), discovery (c3).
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

	// 7. Sort by ConnectionID / id: the returned ids must be ascending
	page, err = cp.GetConnections("", "ConnectionID asc", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections ConnectionID asc: %v", err)
	}
	if len(page.Connections) != 3 {
		t.Fatalf("expected 3 connections, got %d", len(page.Connections))
	}
	for i := 1; i < len(page.Connections); i++ {
		if page.Connections[i-1].ID.String() >= page.Connections[i].ID.String() {
			t.Errorf("unexpected order for ConnectionID asc at position %d: %v came before %v", i, page.Connections[i-1].ID, page.Connections[i].ID)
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
