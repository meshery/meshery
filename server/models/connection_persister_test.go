package models

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/environment"
)

// TestGetConnectionsFiltersByConnectionType checks that the `type` query
// filter matches connections saved through SaveConnection, which store the type
// in the `type` column that schemas v1.3.152 maps ConnectionType onto.
func TestUpdateConnectionMetadataFieldIfConnected(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	provider := &DefaultLocalProvider{ConnectionPersister: cp}
	assertPinnedBoards := func(t *testing.T, metadata core.Map, want []string) {
		t.Helper()
		raw, err := json.Marshal(metadata["pinnedBoards"])
		if err != nil {
			t.Fatalf("marshal pinnedBoards: %v", err)
		}
		var got []string
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("unmarshal pinnedBoards: %v", err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("stored pinnedBoards = %v, want %v", got, want)
		}
	}

	saved, err := cp.SaveConnection(&connections.Connection{
		ID:       mustUUID(t),
		Name:     "grafana",
		Kind:     "grafana",
		Status:   connections.CONNECTED,
		Metadata: core.Map{"url": "https://grafana.example"},
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	connection, err := cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("read saved connection: %v", err)
	}
	applied, updated, err := cp.UpdateConnectionMetadataFieldIfConnected(saved.ID, connection.UpdatedAt, "pinnedBoards", []string{"board-a"})
	if err != nil || !applied || updated == nil {
		t.Fatalf("connected metadata field update = (applied=%v, updated=%v, err=%v), want applied", applied, updated, err)
	}
	if updated.Status != connections.CONNECTED {
		t.Fatalf("updated status = %q, want %q", updated.Status, connections.CONNECTED)
	}
	stored, err := cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("read updated connection: %v", err)
	}
	if stored.Metadata["url"] != "https://grafana.example" {
		t.Fatalf("stored metadata url = %v, want preserved url", stored.Metadata["url"])
	}
	assertPinnedBoards(t, stored.Metadata, []string{"board-a"})

	// A concurrent endpoint and credential change must survive the field save:
	// the save updates only its own field on the latest stored metadata.
	newCredential := mustUUID(t)
	latest, err := cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("read connection for endpoint update: %v", err)
	}
	latest.Metadata = core.Map{"url": "https://grafana-new.example"}
	latest.CredentialID = &newCredential
	if _, err := cp.UpdateConnectionByID(latest); err != nil {
		t.Fatalf("update endpoint and credential: %v", err)
	}
	repointed, err := cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("read repointed connection: %v", err)
	}
	applied, updated, err = cp.UpdateConnectionMetadataFieldIfConnected(saved.ID, repointed.UpdatedAt, "pinnedBoards", []string{"board-b"})
	if err != nil || !applied || updated == nil {
		t.Fatalf("field update after endpoint change = (applied=%v, updated=%v, err=%v), want applied", applied, updated, err)
	}
	stored, err = cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("read connection after endpoint change: %v", err)
	}
	if stored.Metadata["url"] != "https://grafana-new.example" {
		t.Fatalf("stored metadata url = %v, want latest endpoint preserved", stored.Metadata["url"])
	}
	if stored.CredentialID == nil || *stored.CredentialID != newCredential {
		t.Fatalf("stored credential = %v, want latest credential %s", stored.CredentialID, newCredential)
	}
	assertPinnedBoards(t, stored.Metadata, []string{"board-b"})

	// A save bound to an older configuration snapshot must not apply its
	// endpoint-specific settings to a connection repointed after that snapshot.
	snapshot, err := cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("read configuration snapshot: %v", err)
	}
	newerCredential := mustUUID(t)
	replacement, err := cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("read connection for second endpoint update: %v", err)
	}
	replacement.Metadata = core.Map{"url": "https://grafana-replacement.example", "pinnedBoards": replacement.Metadata["pinnedBoards"]}
	replacement.CredentialID = &newerCredential
	if _, err := cp.UpdateConnectionByID(replacement); err != nil {
		t.Fatalf("repoint connection: %v", err)
	}
	applied, updated, err = cp.UpdateConnectionMetadataFieldIfConnected(saved.ID, snapshot.UpdatedAt, "pinnedBoards", []string{"board-stale"})
	if err != nil || applied {
		t.Fatalf("stale configuration update = (applied=%v, updated=%v, err=%v), want not applied without error", applied, updated, err)
	}
	if updated == nil || updated.Status != connections.CONNECTED {
		t.Fatalf("stale configuration update current connection = %+v, want connected status", updated)
	}
	stored, err = cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("read connection after stale update: %v", err)
	}
	if stored.Metadata["url"] != "https://grafana-replacement.example" {
		t.Fatalf("stale configuration update changed stored url: %v", stored.Metadata["url"])
	}
	if stored.CredentialID == nil || *stored.CredentialID != newerCredential {
		t.Fatalf("stale configuration update changed stored credential: %v", stored.CredentialID)
	}
	assertPinnedBoards(t, stored.Metadata, []string{"board-b"})

	if _, err := cp.UpdateConnectionStatusByID(saved.ID, connections.DISCONNECTED); err != nil {
		t.Fatalf("disconnect connection: %v", err)
	}
	disconnected, err := cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("read disconnected connection: %v", err)
	}
	applied, updated, err = provider.UpdateConnectionMetadataFieldIfConnected("", saved.ID, disconnected.UpdatedAt, "pinnedBoards", []string{"board-c"})
	if err != nil || applied {
		t.Fatalf("stale metadata update = (applied=%v, updated=%v, err=%v), want not applied without error", applied, updated, err)
	}
	if updated == nil || updated.Status != connections.DISCONNECTED {
		t.Fatalf("stale metadata update current connection = %+v, want disconnected status", updated)
	}
	stored, err = cp.GetConnection(saved.ID, "")
	if err != nil {
		t.Fatalf("read disconnected connection: %v", err)
	}
	if stored.Status != connections.DISCONNECTED {
		t.Fatalf("stored status = %q, want %q", stored.Status, connections.DISCONNECTED)
	}
	if stored.Metadata["url"] != "https://grafana-replacement.example" {
		t.Fatalf("stale metadata update changed stored url: %v", stored.Metadata["url"])
	}
	assertPinnedBoards(t, stored.Metadata, []string{"board-b"})

	if _, _, err := cp.UpdateConnectionMetadataFieldIfConnected(mustUUID(t), time.Now(), "pinnedBoards", []string{"board-a"}); mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("unknown connection metadata update error code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrResultNotFoundCode, err)
	}
}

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

	// The deletion record is kept (soft delete) so rediscovery does not
	// recreate the connection, but it is not an active connection.
	stored, err := cp.GetConnectionIncludingDeleted(saved.ID, "")
	if err != nil {
		t.Fatalf("read deletion record: %v", err)
	}
	if stored.Status != connections.DELETED || !stored.DeletedAt.Valid {
		t.Fatalf("stored status/deleted_at = %q/%v, want %q/set", stored.Status, stored.DeletedAt, connections.DELETED)
	}
	var activeCount int64
	if err := db.Table("connections").Where("id = ? AND deleted_at IS NULL", saved.ID).Count(&activeCount).Error; err != nil {
		t.Fatalf("count active connections: %v", err)
	}
	if activeCount != 0 {
		t.Fatalf("active connections count = %d, want 0 (deleted connection must not be resurrected)", activeCount)
	}
}

// TestDeleteConnectionByIdSoftDeletesAndHidesFromList verifies that deleting
// a connection through the API keeps a deletion record (so auto-registration
// does not recreate it on rediscovery, issue #27063), hides it from
// connection listings, and that deleting it again is not-found.
func TestDeleteConnectionByIdSoftDeletesAndHidesFromList(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}

	saved, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "grafana",
		Kind:           "grafana",
		ConnectionType: "observability",
		Status:         connections.CONNECTED,
		Metadata:       map[string]interface{}{"url": "http://grafana:3000"},
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	deleted, err := cp.DeleteConnectionById(saved.ID)
	if err != nil {
		t.Fatalf("delete connection: %v", err)
	}
	if !deleted.DeletedAt.Valid {
		t.Fatalf("deleted deleted_at = %v, want set", deleted.DeletedAt)
	}
	stored, err := cp.GetConnectionIncludingDeleted(saved.ID, "")
	if err != nil {
		t.Fatalf("read deletion record: %v", err)
	}
	if stored.Status != connections.DELETED || !stored.DeletedAt.Valid {
		t.Fatalf("stored status/deleted_at = %q/%v, want %q/set", stored.Status, stored.DeletedAt, connections.DELETED)
	}

	page, err := cp.GetConnections("", "", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("list connections: %v", err)
	}
	if page.TotalCount != 0 || len(page.Connections) != 0 {
		t.Fatalf("listed %d connections (total %d), want 0 (soft-deleted connection must not be listed)", len(page.Connections), page.TotalCount)
	}
	if page.StatusSummary != nil {
		for status, count := range *page.StatusSummary {
			if count != 0 {
				t.Fatalf("status summary[%q] = %d, want no soft-deleted connections counted", status, count)
			}
		}
	}

	if _, err := cp.DeleteConnectionById(saved.ID); mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("second delete: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrResultNotFoundCode, err)
	}

	// Explicitly saving the connection again (re-import, re-adding it)
	// resurrects it; only background rediscovery leaves it deleted.
	resaved, err := cp.SaveConnection(&connections.Connection{
		ID:             saved.ID,
		Name:           "grafana",
		Kind:           "grafana",
		ConnectionType: "observability",
		Status:         connections.DISCOVERED,
		Metadata:       map[string]interface{}{"url": "http://grafana:3000"},
	})
	if err != nil {
		t.Fatalf("re-save connection: %v", err)
	}
	if resaved.Status != connections.DISCOVERED || resaved.DeletedAt.Valid {
		t.Fatalf("resaved status/deleted_at = %q/%v, want %q/unset", resaved.Status, resaved.DeletedAt, connections.DISCOVERED)
	}
	page, err = cp.GetConnections("", "", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("list connections after re-save: %v", err)
	}
	if page.TotalCount != 1 || len(page.Connections) != 1 {
		t.Fatalf("listed %d connections (total %d) after re-save, want 1", len(page.Connections), page.TotalCount)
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

	stored, err := cp.GetConnectionIncludingDeleted(saved.ID, "")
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

// TestDeletedConnectionHiddenFromOperationalLookupAndBackgroundSave pins the
// two review findings on the soft delete: a deleted connection must not be
// returned by the operational by-ID lookup (detail/telemetry paths), and a
// background save landing after the delete must not clear the tombstone.
// Only an explicit re-save recreates it, and an omitted status then clears
// the retained "deleted" status instead of leaving an active deleted row.
func TestDeletedConnectionHiddenFromOperationalLookupAndBackgroundSave(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	provider := &DefaultLocalProvider{ConnectionPersister: cp}
	credID := mustUUID(t)
	saved, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "grafana",
		Kind:           "grafana",
		ConnectionType: "observability",
		Status:         connections.CONNECTED,
		CredentialID:   &credID,
		Metadata:       map[string]interface{}{"url": "http://grafana:3000", "telemetryPinnedBoards": []interface{}{"board-1"}},
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	if _, err := cp.DeleteConnectionById(saved.ID); err != nil {
		t.Fatalf("delete connection: %v", err)
	}

	if _, err := cp.GetConnection(saved.ID, ""); err == nil {
		t.Fatal("GetConnection after delete: want not-found, got the deletion record")
	}
	if _, status, err := provider.GetConnectionByID("", saved.ID); err == nil || status != 404 {
		t.Fatalf("GetConnectionByID after delete: status=%d err=%v, want 404 not-found", status, err)
	}

	// Background Connect save after the delete: refused, tombstone intact.
	if _, err := cp.SaveConnectionUnlessDeleted(&connections.Connection{
		ID:             saved.ID,
		Name:           "grafana",
		Kind:           "grafana",
		ConnectionType: "observability",
		Status:         connections.CONNECTED,
		Metadata:       map[string]interface{}{"url": "http://grafana:3000"},
	}); mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("background save after delete: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrResultNotFoundCode, err)
	}
	stored, err := cp.GetConnectionIncludingDeleted(saved.ID, "")
	if err != nil {
		t.Fatalf("read deletion record: %v", err)
	}
	if stored.Status != connections.DELETED || !stored.DeletedAt.Valid {
		t.Fatalf("stored status/deleted_at = %q/%v, want %q/set (background save must not revive)", stored.Status, stored.DeletedAt, connections.DELETED)
	}
	if stored.CredentialID == nil || *stored.CredentialID != credID {
		t.Fatalf("credential link = %v, want %v untouched", stored.CredentialID, credID)
	}
	if _, ok := stored.Metadata["telemetryPinnedBoards"]; !ok {
		t.Fatalf("metadata = %v, want pinned boards untouched", stored.Metadata)
	}

	// Explicit re-save with omitted status recreates without "deleted".
	resaved, err := cp.SaveConnection(&connections.Connection{
		ID:             saved.ID,
		Name:           "grafana",
		Kind:           "grafana",
		ConnectionType: "observability",
		Metadata:       map[string]interface{}{"url": "http://grafana:3000"},
	})
	if err != nil {
		t.Fatalf("explicit re-save: %v", err)
	}
	if resaved.DeletedAt.Valid || resaved.Status == connections.DELETED {
		t.Fatalf("resaved status/deleted_at = %q/%v, want not deleted/unset", resaved.Status, resaved.DeletedAt)
	}
	if _, err := cp.GetConnection(saved.ID, ""); err != nil {
		t.Fatalf("GetConnection after explicit re-save: %v", err)
	}
}

// Connections-table deletion sets only status "deleted" (deleted_at stays
// unset). Background writes must respect that record too, and a status
// update the deletion guard rejects must error, not report success.
func TestStatusOnlyDeletedConnectionBlocksBackgroundWrites(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	credID := mustUUID(t)
	saved, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "prometheus",
		Kind:           "prometheus",
		ConnectionType: "observability",
		Status:         connections.CONNECTED,
		CredentialID:   &credID,
		Metadata:       map[string]interface{}{"url": "http://prometheus:9090", "pinned": []interface{}{"board-1"}},
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	if _, err := cp.UpdateConnectionStatusByID(saved.ID, connections.DELETED); err != nil {
		t.Fatalf("status-only delete: %v", err)
	}

	if _, err := cp.SaveConnectionUnlessDeleted(&connections.Connection{
		ID:             saved.ID,
		Name:           "prometheus",
		Kind:           "prometheus",
		ConnectionType: "observability",
		Status:         connections.CONNECTED,
		Metadata:       map[string]interface{}{"url": "http://prometheus:9090"},
	}); mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("background save after status-only delete: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrResultNotFoundCode, err)
	}
	if _, err := cp.UpdateConnectionStatusByID(saved.ID, connections.CONNECTED); mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("status update after status-only delete: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrResultNotFoundCode, err)
	}

	stored, err := cp.GetConnectionIncludingDeleted(saved.ID, "")
	if err != nil {
		t.Fatalf("read deletion record: %v", err)
	}
	if stored.Status != connections.DELETED || stored.DeletedAt.Valid {
		t.Fatalf("stored status/deleted_at = %q/%v, want %q/unset", stored.Status, stored.DeletedAt, connections.DELETED)
	}
	if stored.CredentialID == nil || *stored.CredentialID != credID {
		t.Fatalf("credential link = %v, want %v untouched", stored.CredentialID, credID)
	}
	if _, ok := stored.Metadata["pinned"]; !ok {
		t.Fatalf("metadata = %v, want pinned untouched", stored.Metadata)
	}

	// Explicit re-creation restores a status-only deletion too, and an
	// omitted status becomes empty instead of retaining "deleted".
	resaved, err := cp.SaveConnection(&connections.Connection{
		ID:             saved.ID,
		Name:           "prometheus",
		Kind:           "prometheus",
		ConnectionType: "observability",
		Metadata:       map[string]interface{}{"url": "http://prometheus:9090"},
	})
	if err != nil {
		t.Fatalf("explicit re-save after status-only delete: %v", err)
	}
	if resaved.Status == connections.DELETED || resaved.DeletedAt.Valid {
		t.Fatalf("resaved status/deleted_at = %q/%v, want not deleted/unset", resaved.Status, resaved.DeletedAt)
	}
	if _, err := cp.GetConnection(saved.ID, ""); err != nil {
		t.Fatalf("GetConnection after explicit restore: %v", err)
	}

	// API-delete record: rejected status update errors too.
	if _, err := cp.DeleteConnectionById(saved.ID); err != nil {
		t.Fatalf("api delete: %v", err)
	}
	if _, err := cp.UpdateConnectionStatusByID(saved.ID, connections.CONNECTED); mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("status update after api delete: code = %q, want %q (err: %v)", mkerrors.GetCode(err), ErrResultNotFoundCode, err)
	}
}

// Resurrection establishes a connection anew, as the old hard delete did:
// re-adding a deleted Grafana connection at the same ID with a new URL and
// no credential must not retain the deleted row's credential link, and
// re-importing a deleted Kubernetes context must persist the supplied
// MeshSync mode instead of the retired override. Automatic discovery of the
// deleted context, by contrast, leaves it deleted.
func TestResurrectionTakesSuppliedPolicyAndNoCredential(t *testing.T) {
	db := newMigratedDB(t)
	cp := &ConnectionPersister{DB: db}
	credID := mustUUID(t)
	saved, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "grafana",
		Kind:           "grafana",
		ConnectionType: "observability",
		Status:         connections.CONNECTED,
		CredentialID:   &credID,
		Metadata:       map[string]interface{}{"url": "http://grafana-old:3000"},
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}
	if _, err := cp.DeleteConnectionById(saved.ID); err != nil {
		t.Fatalf("delete connection: %v", err)
	}
	resaved, err := cp.SaveConnection(&connections.Connection{
		ID:             saved.ID,
		Name:           "grafana",
		Kind:           "grafana",
		ConnectionType: "observability",
		Status:         connections.DISCOVERED,
		Metadata:       map[string]interface{}{"url": "http://grafana-new:3000"},
	})
	if err != nil {
		t.Fatalf("explicit re-add: %v", err)
	}
	if resaved.CredentialID != nil && *resaved.CredentialID != uuid.Nil {
		t.Fatalf("credential link = %v, want none (omitted credential on re-creation)", resaved.CredentialID)
	}
	if got := resaved.Metadata["url"]; got != "http://grafana-new:3000" {
		t.Fatalf("metadata url = %v, want the supplied new URL", got)
	}

	provider := &DefaultLocalProvider{ConnectionPersister: cp}
	k8sCtx := K8sContext{
		ID:      "ctx-resurrect",
		Name:    "cluster-a",
		Server:  "https://127.0.0.1:6443",
		Cluster: map[string]interface{}{"server": "https://127.0.0.1:6443"},
		Auth:    map[string]interface{}{"token": "tok"},
	}
	operatorMode := map[string]any{
		connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeOperator),
	}
	conn, err := provider.SaveK8sContext("", k8sCtx, operatorMode)
	if err != nil {
		t.Fatalf("import k8s context: %v", err)
	}
	if _, err := cp.DeleteConnectionById(conn.ID); err != nil {
		t.Fatalf("delete k8s connection: %v", err)
	}

	// Automatic discovery leaves the deleted context deleted.
	if _, skipped, err := SaveK8sContextUnlessDeleted(provider, "", k8sCtx, nil); !skipped {
		t.Fatalf("discovery save after delete: skipped=%v err=%v, want skipped", skipped, err)
	}
	stored, err := cp.GetConnectionIncludingDeleted(conn.ID, "")
	if err != nil {
		t.Fatalf("read deletion record: %v", err)
	}
	if stored.Status != connections.DELETED || !stored.DeletedAt.Valid {
		t.Fatalf("stored status/deleted_at = %q/%v, want %q/set (discovery must not revive)", stored.Status, stored.DeletedAt, connections.DELETED)
	}

	// Explicit re-import with a different mode resurrects with that mode.
	embeddedMode := map[string]any{
		connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
	}
	reimported, err := provider.SaveK8sContext("", k8sCtx, embeddedMode)
	if err != nil {
		t.Fatalf("re-import k8s context: %v", err)
	}
	if reimported.DeletedAt.Valid || reimported.Status == connections.DELETED {
		t.Fatalf("reimported status/deleted_at = %q/%v, want not deleted/unset", reimported.Status, reimported.DeletedAt)
	}
	if mode := connections.MeshsyncDeploymentModeFromMetadata(reimported.Metadata); mode != connections.MeshsyncDeploymentModeEmbedded {
		t.Fatalf("meshsync mode after re-import = %q, want %q (supplied policy)", mode, connections.MeshsyncDeploymentModeEmbedded)
	}
}
