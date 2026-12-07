package models

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/events"
	"gorm.io/gorm"
)

func TestPostgresLegacyContextBindingKeepsWinningConnection(t *testing.T) {
	events, applicationName := newPostgresCorrelationTestPersister(t)
	db := events.DB
	if err := db.AutoMigrate(&connections.Connection{}, &K8sContext{}); err != nil {
		t.Fatal(err)
	}
	persister := &ConnectionPersister{DB: db}
	provider := &DefaultLocalProvider{ConnectionPersister: persister}
	loser, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.DISCOVERED})
	if err != nil {
		t.Fatal(err)
	}
	winner, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.DISCOVERED})
	if err != nil {
		t.Fatal(err)
	}
	legacy := K8sContext{ID: "legacy"}
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Take(&legacy, "id = ?", legacy.ID).Error; err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	var pid int
	if err := tx.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Model(&K8sContext{}).Where("id = ?", legacy.ID).Update("connection_id", winner.ID.String()).Error; err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := provider.KubernetesConnectionForContext(loser.ID, legacy, loser, true)
		done <- err
	}()
	waitErr := waitForPostgresBlockedWriter(events, applicationName, pid, 5*time.Second)
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	select {
	case err := <-done:
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("losing binder returned %v, want missing relationship", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("losing binder did not finish")
	}
	if _, err := provider.KubernetesConnectionForContext(winner.ID, legacy, winner, false); err != nil {
		t.Fatalf("winning connection lost its context: %v", err)
	}
}

func TestAcceptedConnectionWorkCancelsAtSupersedingWrite(t *testing.T) {
	persister := &ConnectionPersister{DB: newMigratedDB(t)}
	provider := &DefaultLocalProvider{ConnectionPersister: persister}
	conn, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.DISCONNECTED})
	if err != nil {
		t.Fatal(err)
	}
	unlock := LockConnectionTransition(conn.ID)
	work := persister.ConnectionTransitionContext(conn)
	unlock()
	edited, _, _, err := provider.UpdateConnectionRequest(conn, &connections.ConnectionPayload{Name: "new name"}, uuid.Nil)
	if err != nil || work.Err() != nil {
		t.Fatalf("metadata edit interrupted accepted work: update=%v, work=%v", err, work.Err())
	}
	retried, prior, changed, err := provider.UpdateConnectionRequest(edited, &connections.ConnectionPayload{
		Status: connections.DISCONNECTED, Name: "renamed on retry",
	}, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	if changed || prior != connections.DISCONNECTED || retried.Name != "renamed on retry" || work.Err() != nil ||
		!SameConnectionTransition(retried, conn) {
		t.Fatalf("disconnect retry interrupted accepted work or lost the name edit: connection=%+v, prior=%s, changed=%v, work=%v", retried, prior, changed, work.Err())
	}
	retirement := events.NewEvent().ActedUpon(conn.ID).FromOwner(mustUUID(t)).Build()
	if err := persister.DB.AutoMigrate(&K8sContext{}); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	defer finish()
	effectDone := make(chan bool, 1)
	go func() {
		effectDone <- RunConnectionTransitionEffect(work, func() {
			close(started)
			<-release
		})
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("accepted work did not start")
	}
	writerStarted, retired := make(chan struct{}), make(chan error, 1)
	go func() {
		close(writerStarted)
		_, _, _, _, err := provider.RetireConnection(*retirement, edited.CreatedAt, &connections.ConnectionPayload{}, nil)
		retired <- err
	}()
	<-writerStarted
	select {
	case err := <-retired:
		t.Fatalf("retirement crossed registration effects: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	finish()
	if !<-effectDone {
		t.Fatal("current work was refused")
	}
	if err := <-retired; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(work.Err(), context.Canceled) {
		t.Fatalf("work after committed retirement has error %v, want canceled", work.Err())
	}
	if RunConnectionTransitionEffect(work, func() { t.Fatal("retired work performed a write") }) {
		t.Fatal("retired work was accepted")
	}
}

func TestConnectionTransitionDoesNotBlockUnrelatedWrites(t *testing.T) {
	persister := &ConnectionPersister{DB: newMigratedDB(t)}
	first := mustUUID(t)
	second := first
	second[15] ^= 1
	connection, err := persister.SaveConnection(&connections.Connection{ID: second, Status: connections.CONNECTED})
	if err != nil {
		t.Fatal(err)
	}
	unlock := LockConnectionTransition(first)
	defer unlock()
	done := make(chan error, 1)
	go func() {
		_, err := persister.UpdateConnectionStatusByID(connection.ID, connections.DISCONNECTED)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the unrelated status write waited for the first connection")
	}
}

func TestDiscoveryRepairRejectsSupersededTransition(t *testing.T) {
	persister := &ConnectionPersister{DB: newMigratedDB(t)}
	provider := &DefaultLocalProvider{ConnectionPersister: persister}
	observed, err := persister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.CONNECTED})
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []connections.ConnectionStatus{connections.DISCOVERED, connections.CONNECTED} {
		_, err := persister.UpdateConnectionStatusByID(observed.ID, status)
		if err != nil {
			t.Fatal(err)
		}
		serverID := mustUUID(t)
		if applied, _, err := provider.CommitDiscoveredK8sConnection(observed, connections.CONNECTED, K8sContext{Name: "stale name", KubernetesServerID: &serverID}); err != nil || applied {
			t.Fatalf("stale repair after %q returned %v", status, err)
		}
		applied, _, err := persister.UpdateConnectionInstanceStatusIf(observed, connections.NOTFOUND, false)
		if err != nil || applied {
			t.Fatalf("stale status write after %q applied=%t, error %v", status, applied, err)
		}
		stored, err := persister.GetConnection(observed.ID, "")
		if err != nil || stored.Status != status || stored.Name != "" || stored.Metadata["kubernetesServerId"] != nil {
			t.Fatalf("newer transition was changed: %+v, error %v", stored, err)
		}
	}
}

func TestLocalKubernetesRetirementCapturesOnlyLinkedContext(t *testing.T) {
	db := newMigratedDB(t)
	if err := db.AutoMigrate(&K8sContext{}); err != nil {
		t.Fatal(err)
	}
	persister := &ConnectionPersister{DB: db}
	provider := &DefaultLocalProvider{ConnectionPersister: persister}
	conn, err := persister.SaveConnection(&connections.Connection{Status: connections.CONNECTED})
	if err != nil {
		t.Fatal(err)
	}
	unrelated := K8sContext{ID: conn.ID.String(), ConnectionID: mustUUID(t).String()}
	if err := db.Create(&unrelated).Error; err != nil {
		t.Fatal(err)
	}
	implicit := K8sContext{ID: strings.ReplaceAll(conn.ID.String(), "-", "")}
	if err := db.Create(&implicit).Error; err != nil {
		t.Fatal(err)
	}
	deletion := events.NewEvent().ActedUpon(conn.ID).FromOwner(mustUUID(t)).Build()
	_, ctx, _, _, err := provider.RetireConnection(*deletion, conn.CreatedAt, nil, nil)
	if err != nil || ctx == nil || ctx.ID != implicit.ID || ctx.ConnectionID != conn.ID.String() {
		t.Fatalf("retirement captured context %+v, error %v", ctx, err)
	}
	if err := db.Take(&K8sContext{}, "id = ?", implicit.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("implicitly linked context survived deletion: %v", err)
	}
	if err := db.Take(&K8sContext{}, "id = ?", unrelated.ID).Error; err != nil {
		t.Fatalf("retirement removed another connection's context: %v", err)
	}
}

func TestLocalKubeconfigImportRollsBackConnectionOnContextFailure(t *testing.T) {
	db := newMigratedDB(t)
	provider := &DefaultLocalProvider{ConnectionPersister: &ConnectionPersister{DB: db}}
	if err := db.AutoMigrate(&K8sContext{}); err != nil {
		t.Fatal(err)
	}
	writeFailure := errors.New("context write failed")
	if err := db.Callback().Create().Before("gorm:create").Register("test:fail_context_insert", func(tx *gorm.DB) {
		if tx.Statement.Table == "k8s_contexts" {
			_ = tx.AddError(writeFailure)
		}
	}); err != nil {
		t.Fatal(err)
	}
	ctx := K8sContext{Name: "local"}
	if _, err := provider.SaveLocalK8sContext(&ctx, nil); err == nil {
		t.Fatal("import succeeded despite the context write failure")
	}
	var count int64
	if err := db.Model(&connections.Connection{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("failed import stored %d connections, error %v", count, err)
	}
}

func TestKubernetesContextRejectsReplacementConnection(t *testing.T) {
	db := newMigratedDB(t)
	now := time.Now()
	db.DB = db.DB.Session(&gorm.Session{NowFunc: func() time.Time { return now }})
	provider := &DefaultLocalProvider{ConnectionPersister: &ConnectionPersister{DB: db}}
	if err := db.AutoMigrate(&K8sContext{}); err != nil {
		t.Fatal(err)
	}
	original := K8sContext{Name: "local"}
	conn, err := provider.SaveLocalK8sContext(&original, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.ConnectionPersister.DeleteConnectionById(conn.ID); err != nil {
		t.Fatal(err)
	}
	reimported := K8sContext{Name: original.Name}
	replacement, err := provider.SaveLocalK8sContext(&reimported, nil)
	if err != nil || replacement.ID != conn.ID {
		t.Fatalf("repeat import returned %+v, error %v", replacement, err)
	}
	if replacement.CreatedAt.Equal(conn.CreatedAt) ||
		original.CreatedAt == nil || reimported.CreatedAt == nil || reimported.CreatedAt.Equal(*original.CreatedAt) {
		t.Fatal("re-import reused the identity of the retired connection or context")
	}
	if _, err := provider.KubernetesConnectionForContext(conn.ID, original, nil, false); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("stale context bound to the replacement, error %v", err)
	}
	if _, err := provider.KubernetesConnectionForContext(conn.ID, reimported, &replacement, false); err != nil {
		t.Fatalf("current context could not bind to the replacement: %v", err)
	}
}

func TestLocalKubeconfigImportRenewsOrphanedBinding(t *testing.T) {
	for _, link := range []string{"implicit", "explicit"} {
		t.Run(link, func(t *testing.T) {
			db := newMigratedDB(t)
			if err := db.AutoMigrate(&K8sContext{}); err != nil {
				t.Fatal(err)
			}
			provider := &DefaultLocalProvider{ConnectionPersister: &ConnectionPersister{DB: db}}
			orphan := K8sContext{Name: "orphan"}
			id, err := K8sContextGenerateID(orphan)
			if err != nil {
				t.Fatal(err)
			}
			orphan.ID = id
			if link == "explicit" {
				orphan.ConnectionID = id
			}
			future := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
			orphan.CreatedAt = &future
			if err := db.Create(&orphan).Error; err != nil {
				t.Fatal(err)
			}
			imported := K8sContext{Name: orphan.Name}
			current, err := provider.SaveLocalK8sContext(&imported, nil)
			if err != nil {
				t.Fatal(err)
			}
			if imported.CreatedAt == nil || !imported.CreatedAt.After(*orphan.CreatedAt) {
				t.Fatalf("import kept orphan identity %v, imported %v", orphan.CreatedAt, imported.CreatedAt)
			}
			if _, err := provider.KubernetesConnectionForContext(current.ID, orphan, nil, false); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("stale orphan bound to new connection, error %v", err)
			}
			reimported := K8sContext{Name: orphan.Name}
			repeated, err := provider.SaveLocalK8sContext(&reimported, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !repeated.CreatedAt.Equal(current.CreatedAt) || reimported.CreatedAt == nil || !reimported.CreatedAt.Equal(*imported.CreatedAt) {
				t.Fatal("routine re-import changed the live connection or context identity")
			}
			if _, err := provider.KubernetesConnectionForContext(current.ID, imported, &repeated, false); err != nil {
				t.Fatalf("current context failed to bind after re-import: %v", err)
			}
		})
	}
}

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
			context := K8sContext{ID: mustUUID(t).String(), ConnectionID: original.ID.String(), Name: "cluster"}
			if err := provider.ConnectionPersister.DB.Create(&context).Error; err != nil {
				t.Fatal(err)
			}
			context.KubernetesServerID = &serverID
			applied, _, err := provider.CommitDiscoveredK8sConnection(original, connections.CONNECTED, context)
			if !errors.Is(err, gorm.ErrRecordNotFound) || applied {
				t.Fatalf("discovery applied=%t, error=%v for ineligible connection", applied, err)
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
	context := K8sContext{ID: mustUUID(t).String(), ConnectionID: id.String(), Name: "cluster"}
	if err := persister.DB.Create(&context).Error; err != nil {
		t.Fatal(err)
	}
	if err := persister.DB.Delete(original).Error; err != nil {
		t.Fatal(err)
	}
	replacement := *original
	replacement.CreatedAt = original.CreatedAt.Add(time.Second)
	if err := persister.DB.Create(&replacement).Error; err != nil {
		t.Fatal(err)
	}
	serverID := mustUUID(t)
	context.KubernetesServerID = &serverID
	if applied, _, err := provider.CommitDiscoveredK8sConnection(original, connections.CONNECTED, context); err != nil || applied {
		t.Fatal("discovery accepted a replacement connection")
	}
	stored, err := persister.GetConnection(id, "")
	if err != nil || stored.Status != replacement.Status || !stored.UpdatedAt.Equal(replacement.UpdatedAt) ||
		!stored.CreatedAt.Equal(replacement.CreatedAt) || len(stored.Metadata) != 0 {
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
