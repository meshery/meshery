package helpers

import (
	"net/http"
	"net/http/httptest"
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

// A reachable Grafana that MeshSync discovers is registered and connected.
// When it is discovered again, after a restart, every metadata key the user
// added since, such as pinned dashboards, must survive. The test drives the
// real registration flow and state machine against the local provider on
// SQLite; no connection is stored by hand.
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

	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"database":"ok","version":"10.4.2"}`))
	}))
	t.Cleanup(grafana.Close)

	const objName = "grafana"
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	def := connectionDef("grafana")
	_, id := getConnectionPayload("grafana", objName, "obj-1", grafana.URL, userID, def, nil)
	data := models.MeshSyncRegistrationData{
		MeshsyncDataHandler: models.MeshsyncDataHandler{Provider: provider, UserID: userID},
		Obj: meshsyncmodel.KubernetesResource{
			ID:                     "obj-1",
			Kind:                   "Service",
			KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{Name: objName},
			ComponentMetadata: map[string]interface{}{
				"capabilities": map[string]interface{}{
					"connection": true,
					"urls":       []interface{}{grafana.URL},
				},
			},
		},
	}
	// discover runs the registration with a new machine tracker, as after a
	// server start, and waits for the connection to be connected.
	discover := func() *connections.Connection {
		t.Helper()
		arh := NewAutoRegistrationHelper(nil, log, &machines.ConnectionToStateMachineInstanceTracker{
			ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
		}, nil)
		arh.fetchDefs = func(string) []component.ComponentDefinition {
			return []component.ComponentDefinition{*def}
		}
		arh.handleRegistration(nil, data)

		deadline := time.Now().Add(2 * time.Second)
		for {
			stored, _, err := provider.GetConnectionByID("", id)
			if err == nil && stored.Status == connections.CONNECTED {
				return stored
			}
			if time.Now().After(deadline) {
				t.Fatalf("connection = %+v (err %v), want it connected", stored, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	stored := discover()

	// Pin a dashboard the way the pinned boards handler does.
	pinned := []interface{}{map[string]interface{}{"uid": "board-1"}}
	stored.Metadata["telemetryPinnedBoards"] = pinned
	if _, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{
		ID:       stored.ID,
		Kind:     stored.Kind,
		SubType:  stored.SubType,
		Type:     stored.ConnectionType,
		Name:     stored.Name,
		Status:   stored.Status,
		MetaData: stored.Metadata,
	}, stored.ID.String()); err != nil {
		t.Fatalf("pin dashboard: %v", err)
	}

	stored = discover()
	if stored.Metadata["url"] != grafana.URL {
		t.Fatalf("url = %v, want %s", stored.Metadata["url"], grafana.URL)
	}
	if got := stored.Metadata["telemetryPinnedBoards"]; !reflect.DeepEqual(got, pinned) {
		t.Fatalf("pinned boards = %#v, want %#v", got, pinned)
	}
}
