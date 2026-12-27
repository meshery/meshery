package helpers

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta3/component"
)

// A discovered connection that is already stored is saved again with its
// discovered name and URL; every other metadata key, such as pinned Grafana
// dashboards, must survive. The test drives the real registration flow and the
// real connect action against the local provider on SQLite.
func TestHandleRegistrationKeepsStoredMetadata(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "meshery.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, models.Credential{}, events.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	provider := &models.DefaultLocalProvider{
		ConnectionPersister: &models.ConnectionPersister{DB: &db},
		GenericPersister:    &db,
		EventsPersister:     &models.EventsPersister{DB: &db},
	}

	const (
		objName = "grafana"
		oldURL  = "http://grafana-old:3000"
		newURL  = "http://grafana-new:3000"
	)
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	def := connectionDef("grafana")
	payload, id := getConnectionPayload("grafana", objName, "obj-1", newURL, userID, def, nil)
	pinned := []interface{}{map[string]interface{}{"uid": "board-1"}}
	if _, err := provider.SaveConnection(&connections.ConnectionPayload{
		ID:       id,
		Kind:     "grafana",
		Name:     objName,
		Type:     payload.Type,
		SubType:  payload.SubType,
		Status:   connections.ConnectionStatus(machines.DISCOVERED),
		MetaData: map[string]interface{}{"name": objName, "url": oldURL, "telemetryPinnedBoards": pinned},
	}, "", false); err != nil {
		t.Fatalf("store connection: %v", err)
	}

	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}
	tracker.Add(id, &machines.StateMachine{
		ID:           id,
		Name:         "grafana",
		CurrentState: machines.DISCOVERED,
		Log:          log,
		Provider:     provider,
		States: machines.States{
			machines.DISCOVERED: {Events: machines.Events{machines.Register: machines.REGISTERED}},
			machines.REGISTERED: {Action: &machines.DefaultAction{}, Events: machines.Events{machines.Connect: machines.CONNECTED}},
			machines.CONNECTED:  {Action: &machines.DefaultConnectAction{}},
		},
	})
	arh := NewAutoRegistrationHelper(nil, log, tracker, nil)
	arh.fetchDefs = func(string) []component.ComponentDefinition {
		return []component.ComponentDefinition{*def}
	}

	arh.handleRegistration(nil, models.MeshSyncRegistrationData{
		MeshsyncDataHandler: models.MeshsyncDataHandler{Provider: provider, UserID: userID},
		Obj: meshsyncmodel.KubernetesResource{
			ID:                     "obj-1",
			Kind:                   "Service",
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{Name: objName},
			ComponentMetadata: map[string]interface{}{
				"capabilities": map[string]interface{}{
					"connection": true,
					"urls":       []interface{}{newURL},
				},
			},
		},
	})

	deadline := time.Now().Add(2 * time.Second)
	for {
		stored, _, err := provider.GetConnectionByID("", id)
		if err != nil {
			t.Fatalf("read connection: %v", err)
		}
		if stored.Status == connections.ConnectionStatus(machines.CONNECTED) {
			if stored.Metadata["url"] != newURL {
				t.Fatalf("url = %v, want %s", stored.Metadata["url"], newURL)
			}
			if got := stored.Metadata["telemetryPinnedBoards"]; !reflect.DeepEqual(got, pinned) {
				t.Fatalf("pinned boards = %#v, want %#v", got, pinned)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("connection status = %q, want %q", stored.Status, machines.CONNECTED)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A connection the user deleted must stay deleted when MeshSync rediscovers
// its service, whichever way it was deleted: through the API (soft-deleted)
// or from the Connections table (status "deleted"). Rediscovery derives the
// same connection ID, so without the stored deletion record it registers
// and connects the connection again (issue #27063).
func TestHandleRegistrationLeavesDeletedConnectionDeleted(t *testing.T) {
	for _, tc := range []struct {
		name string
		// delete removes the stored connection the way the named path does.
		delete func(t *testing.T, provider *models.DefaultLocalProvider, id core.Uuid)
	}{
		{
			name: "deleted through the API",
			delete: func(t *testing.T, provider *models.DefaultLocalProvider, id core.Uuid) {
				t.Helper()
				if _, err := provider.DeleteConnection(nil, id); err != nil {
					t.Fatalf("delete connection: %v", err)
				}
			},
		},
		{
			name: "deleted from the Connections table",
			delete: func(t *testing.T, provider *models.DefaultLocalProvider, id core.Uuid) {
				t.Helper()
				if _, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{
					Status: connections.DELETED,
				}, id.String()); err != nil {
					t.Fatalf("mark connection deleted: %v", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log, err := logger.New("test", logger.Options{})
			if err != nil {
				t.Fatalf("logger: %v", err)
			}
			db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "meshery.db")})
			if err != nil {
				t.Fatalf("open database: %v", err)
			}
			t.Cleanup(func() { _ = db.DBClose() })
			if err := db.AutoMigrate(connections.Connection{}, models.Credential{}, events.Event{}); err != nil {
				t.Fatalf("migrate: %v", err)
			}
			provider := &models.DefaultLocalProvider{
				ConnectionPersister: &models.ConnectionPersister{DB: &db},
				GenericPersister:    &db,
				EventsPersister:     &models.EventsPersister{DB: &db},
			}

			const (
				objName = "grafana"
				url     = "http://grafana:3000"
			)
			userID := core.Uuid(uuid.Must(uuid.NewV4()))
			def := connectionDef("grafana")
			payload, id := getConnectionPayload("grafana", objName, "obj-1", url, userID, def, nil)
			pinned := []interface{}{map[string]interface{}{"uid": "board-1"}}
			if _, err := provider.SaveConnection(&connections.ConnectionPayload{
				ID:       id,
				Kind:     "grafana",
				Name:     objName,
				Type:     payload.Type,
				SubType:  payload.SubType,
				Status:   connections.CONNECTED,
				MetaData: map[string]interface{}{"name": objName, "url": url, "telemetryPinnedBoards": pinned},
			}, "", false); err != nil {
				t.Fatalf("store connection: %v", err)
			}
			tc.delete(t, provider, id)

			tracker := &machines.ConnectionToStateMachineInstanceTracker{
				ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
			}
			tracker.Add(id, &machines.StateMachine{
				ID:           id,
				Name:         "grafana",
				CurrentState: machines.DISCOVERED,
				Log:          log,
				Provider:     provider,
				States: machines.States{
					machines.DISCOVERED: {Events: machines.Events{machines.Register: machines.REGISTERED}},
					machines.REGISTERED: {Action: &machines.DefaultAction{}, Events: machines.Events{machines.Connect: machines.CONNECTED}},
					machines.CONNECTED:  {Action: &machines.DefaultConnectAction{}},
				},
			})
			arh := NewAutoRegistrationHelper(nil, log, tracker, nil)
			arh.fetchDefs = func(string) []component.ComponentDefinition {
				return []component.ComponentDefinition{*def}
			}

			arh.handleRegistration(nil, models.MeshSyncRegistrationData{
				MeshsyncDataHandler: models.MeshsyncDataHandler{Provider: provider, UserID: userID},
				Obj: meshsyncmodel.KubernetesResource{
					ID:                     "obj-1",
					Kind:                   "Service",
					KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{Name: objName},
					ComponentMetadata: map[string]interface{}{
						"capabilities": map[string]interface{}{
							"connection": true,
							"urls":       []interface{}{url},
						},
					},
				},
			})

			stored, _, err := provider.GetConnectionByIDIncludingDeleted("", id)
			if err != nil {
				t.Fatalf("read connection: %v", err)
			}
			if stored.Status != connections.DELETED {
				t.Fatalf("status after rediscovery = %q, want %q (deleted connection must stay deleted)", stored.Status, connections.DELETED)
			}
			if got := stored.Metadata["telemetryPinnedBoards"]; !reflect.DeepEqual(got, pinned) {
				t.Fatalf("pinned boards = %#v, want %#v (stored metadata must be untouched)", got, pinned)
			}
		})
	}
}
