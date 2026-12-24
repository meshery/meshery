package models

import (
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/schemas/models/v1beta1/environment"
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

// newConnectionPersisterFixture returns a persister over an in-memory database
// carrying every table GetConnections reads.
func newConnectionPersisterFixture(t *testing.T) (*ConnectionPersister, *database.Handler) {
	t.Helper()

	db, _ := seedTestRegistry(t)
	if err := db.AutoMigrate(environment.Environment{}, environment.EnvironmentConnectionMapping{}); err != nil {
		t.Fatalf("migrate environment tables: %v", err)
	}
	return &ConnectionPersister{DB: db}, db
}

// TestGetConnectionsExcludesUnseededRegistrants covers meshery/meshery#21074:
// registering Kubernetes components writes a `kubernetes` registrant row into the
// `connections` table, and that row must not be listed beside the user's real
// cluster connection - in the page, the total count or the status summary.
func TestGetConnectionsExcludesUnseededRegistrants(t *testing.T) {
	cp, db := newConnectionPersisterFixture(t)

	cluster, err := cp.SaveConnection(&connections.Connection{
		Name:           "minikube",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		SubType:        "orchestration",
		Status:         connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save cluster connection: %v", err)
	}

	registerRegistrant(t, db, "kubernetes", entity.Model)

	// A registrant that seeding has promoted carries a canonical connection type
	// and is a system-owned connection the page must keep showing.
	seededID := registerRegistrant(t, db, "artifacthub", entity.Model)
	if err := db.Model(&connections.Connection{}).Where("id = ?", seededID).Updates(map[string]interface{}{
		"name":     "Artifact Hub",
		"type":     "source",
		"sub_type": "registry",
		"status":   string(connections.CONNECTED),
	}).Error; err != nil {
		t.Fatalf("promote artifacthub registrant: %v", err)
	}

	page, err := cp.GetConnections("", "", 0, 25, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections: %v", err)
	}

	got := map[string]bool{}
	for _, conn := range page.Connections {
		got[conn.Name] = true
	}
	if !got[cluster.Name] || !got["Artifact Hub"] || len(page.Connections) != 2 {
		t.Errorf("listed connections = %v, want exactly the cluster connection and the seeded Artifact Hub", got)
	}
	if page.TotalCount != 2 {
		t.Errorf("TotalCount = %d, want 2", page.TotalCount)
	}

	total := 0
	for _, n := range *page.StatusSummary {
		total += n
	}
	if total != 2 {
		t.Errorf("status summary counts %d connection(s), want 2: %v", total, *page.StatusSummary)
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
