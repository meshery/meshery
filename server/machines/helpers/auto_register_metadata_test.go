package helpers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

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

// discoveryFlow replays MeshSync's discovery of one Grafana service against the
// local provider on SQLite, through the real registration flow and state
// machine. No connection is stored by hand.
type discoveryFlow struct {
	t        *testing.T
	log      logger.Handler
	db       *database.Handler
	provider *models.DefaultLocalProvider
	def      *component.ComponentDefinition
	grafana  *httptest.Server
	id       core.Uuid
	data     models.MeshSyncRegistrationData
}

func newDiscoveryFlow(t *testing.T) *discoveryFlow {
	t.Helper()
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
	return &discoveryFlow{
		t:        t,
		log:      log,
		db:       &db,
		provider: provider,
		def:      def,
		grafana:  grafana,
		id:       id,
		data: models.MeshSyncRegistrationData{
			MeshsyncDataHandler: models.MeshsyncDataHandler{Provider: provider, UserID: userID},
			Obj: meshsyncmodel.KubernetesResource{
				ID:                     "obj-1",
				Kind:                   "Service",
				KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{Name: objName},
				ComponentMetadata: map[string]interface{}{
					models.ConnectionCapabilitiesKey: map[string]interface{}{
						"connection": true,
						"urls":       []interface{}{grafana.URL},
					},
				},
			},
		},
	}
}

// discover runs the registration with a new machine tracker, as after a server
// start.
func (f *discoveryFlow) discover() {
	f.t.Helper()
	arh := NewAutoRegistrationHelper(nil, f.log, &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: make(map[core.Uuid]*machines.StateMachine),
	}, nil)
	arh.fetchDefs = func(string) []component.ComponentDefinition {
		return []component.ComponentDefinition{*f.def}
	}
	arh.handleRegistration(nil, f.data)
}

func (f *discoveryFlow) stored() *connections.Connection {
	f.t.Helper()
	// GetConnectionByID treats a deleted connection as not found.
	stored, _, err := f.provider.GetConnectionByIDIncludingDeleted("", f.id)
	if err != nil {
		f.t.Fatalf("read connection: %v", err)
	}
	return stored
}

func (f *discoveryFlow) connected() *connections.Connection {
	f.t.Helper()
	stored := f.stored()
	if stored.Status != connections.CONNECTED {
		f.t.Fatalf("status = %q, want %q", stored.Status, connections.CONNECTED)
	}
	return stored
}

func (f *discoveryFlow) count(model interface{}) int64 {
	f.t.Helper()
	var n int64
	if err := f.db.Model(model).Count(&n).Error; err != nil {
		f.t.Fatalf("count %T: %v", model, err)
	}
	return n
}

// A reachable Grafana that MeshSync discovers is registered and connected.
// When it is discovered again, after a restart, every metadata key the user
// added since, such as pinned dashboards, must survive.
func TestHandleRegistrationKeepsStoredMetadata(t *testing.T) {
	f := newDiscoveryFlow(t)
	f.discover()
	stored := f.connected()

	// Pin a dashboard the way the pinned boards handler does.
	pinned := []interface{}{map[string]interface{}{"uid": "board-1"}}
	stored.Metadata["telemetryPinnedBoards"] = pinned
	if _, err := f.provider.UpdateConnectionById("", &connections.ConnectionPayload{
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

	f.discover()
	stored = f.connected()
	if stored.Metadata["url"] != f.grafana.URL {
		t.Fatalf("url = %v, want %s", stored.Metadata["url"], f.grafana.URL)
	}
	if got := stored.Metadata["telemetryPinnedBoards"]; !reflect.DeepEqual(got, pinned) {
		t.Fatalf("pinned boards = %#v, want %#v", got, pinned)
	}
}

// Every sync discovers an unreachable service again, so anything stored for it
// would pile up.
func TestHandleRegistrationStoresNothingForAnUnreachableService(t *testing.T) {
	f := newDiscoveryFlow(t)
	f.grafana.Close()

	f.discover()
	f.discover()

	if got := f.count(&connections.Connection{}); got != 0 {
		t.Fatalf("stored %d connections, want 0", got)
	}
	if got := f.count(&events.Event{}); got != 0 {
		t.Fatalf("stored %d events, want 0", got)
	}
}

func TestHandleRegistrationLeavesAConnectionThatBecameUnreachable(t *testing.T) {
	f := newDiscoveryFlow(t)
	f.discover()
	before, eventsBefore := f.connected(), f.count(&events.Event{})

	f.grafana.Close()
	f.discover()

	if after := f.stored(); !reflect.DeepEqual(after, before) {
		t.Fatalf("connection = %+v, want it unchanged: %+v", after, before)
	}
	if got := f.count(&events.Event{}); got != eventsBefore {
		t.Fatalf("stored %d events, want %d", got, eventsBefore)
	}
}

// Changing the status in the UI, delete included, saves only the status. A
// reachable service discovered again must not undo it.
func TestHandleRegistrationKeepsAStatusTheUserSet(t *testing.T) {
	for _, status := range []connections.ConnectionStatus{
		connections.IGNORED, connections.DELETED, connections.DISCONNECTED, connections.MAINTENANCE,
	} {
		t.Run(string(status), func(t *testing.T) {
			f := newDiscoveryFlow(t)
			f.discover()
			f.connected()
			if _, err := f.provider.UpdateConnectionById("", &connections.ConnectionPayload{Status: status}, f.id.String()); err != nil {
				t.Fatalf("set status: %v", err)
			}
			before, eventsBefore := f.stored(), f.count(&events.Event{})

			f.discover()

			after := f.stored()
			if after.Status != status {
				t.Fatalf("status = %q, want %q", after.Status, status)
			}
			if !reflect.DeepEqual(after, before) {
				t.Fatalf("connection = %+v, want it unchanged: %+v", after, before)
			}
			if got := f.count(&events.Event{}); got != eventsBefore {
				t.Fatalf("stored %d events, want %d", got, eventsBefore)
			}
		})
	}
}

// The discovered URL is part of the connection's ID, so a stored URL differs
// from it only when the user changed it. Discovery again must keep the user's
// URL and check that URL, never the discovered one. The user's URL can carry
// credentials, and the event names only its scheme and host.
func TestHandleRegistrationKeepsAURLTheUserChanged(t *testing.T) {
	f := newDiscoveryFlow(t)
	f.discover()
	stored := f.connected()

	var movedChecks, discoveredChecks atomic.Int32
	f.grafana.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		discoveredChecks.Add(1)
		_, _ = w.Write([]byte(`{"database":"ok","version":"10.4.2"}`))
	})
	moved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		movedChecks.Add(1)
		_, _ = w.Write([]byte(`{"database":"ok","version":"10.4.2"}`))
	}))
	t.Cleanup(moved.Close)

	movedURL, err := url.Parse(moved.URL)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	movedURL.User = url.UserPassword("admin", "user-secret")
	movedURL.RawQuery = "token=query-secret"
	usersURL := movedURL.String()
	stored.Metadata["url"] = usersURL
	if _, err := f.provider.UpdateConnectionById("", &connections.ConnectionPayload{
		ID:       stored.ID,
		Kind:     stored.Kind,
		SubType:  stored.SubType,
		Type:     stored.ConnectionType,
		Name:     stored.Name,
		Status:   stored.Status,
		MetaData: stored.Metadata,
	}, stored.ID.String()); err != nil {
		t.Fatalf("change url: %v", err)
	}

	f.discover()

	if got := f.connected().Metadata["url"]; got != usersURL {
		t.Fatalf("url = %v, want the user's %s", got, usersURL)
	}
	if movedChecks.Load() == 0 || discoveredChecks.Load() != 0 {
		t.Fatalf("checks: user's URL %d, discovered URL %d; want the user's URL only", movedChecks.Load(), discoveredChecks.Load())
	}
	var reported, leaked int64
	if err := f.db.Model(&events.Event{}).Where("description LIKE ?", "Auto Registered% at "+moved.URL).Count(&reported).Error; err != nil {
		t.Fatalf("count events: %v", err)
	}
	if reported != 1 {
		t.Fatalf("%d auto-registration events name the user's host, want 1", reported)
	}
	if err := f.db.Model(&events.Event{}).Where("description LIKE ? OR description LIKE ?", "%user-secret%", "%query-secret%").Count(&leaked).Error; err != nil {
		t.Fatalf("count events: %v", err)
	}
	if leaked != 0 {
		t.Fatalf("%d events carry the credentials in the user's URL, want 0", leaked)
	}
}

// credentialReadCounter counts the credential reads made through a provider.
type credentialReadCounter struct {
	models.Provider
	reads atomic.Int32
}

func (c *credentialReadCounter) GetCredentialByID(token string, id core.Uuid) (*models.Credential, int, error) {
	c.reads.Add(1)
	return c.Provider.GetCredentialByID(token, id)
}

// Discovery leaves a connection the user ignored alone, so it has no reason to
// read the credential linked to it: with the remote provider every read is a
// request, and a read that fails would be logged on every sync.
func TestHandleRegistrationSkipsTheCredentialOfAnIgnoredConnection(t *testing.T) {
	f := newDiscoveryFlow(t)
	f.discover()
	stored := f.connected()

	credential, err := f.provider.SaveUserCredential("", &models.Credential{
		Name:   "grafana-key",
		UserId: uuid.UUID(f.data.MeshsyncDataHandler.UserID),
		Type:   "grafana",
		Secret: core.Map{"secret": "token"},
	})
	if err != nil {
		t.Fatalf("save credential: %v", err)
	}
	if _, err := f.provider.UpdateConnectionById("", &connections.ConnectionPayload{
		ID:           stored.ID,
		Kind:         stored.Kind,
		SubType:      stored.SubType,
		Type:         stored.ConnectionType,
		Name:         stored.Name,
		Status:       connections.IGNORED,
		MetaData:     stored.Metadata,
		CredentialID: &credential.ID,
	}, stored.ID.String()); err != nil {
		t.Fatalf("link credential and ignore: %v", err)
	}

	counter := &credentialReadCounter{Provider: f.provider}
	f.data.MeshsyncDataHandler.Provider = counter
	f.discover()

	if got := counter.reads.Load(); got != 0 {
		t.Fatalf("rediscovery read the credential %d times, want 0", got)
	}
	if got := f.stored().Status; got != connections.IGNORED {
		t.Fatalf("status = %q, want %q", got, connections.IGNORED)
	}
}

// A connection the user deleted through the API must stay deleted when
// MeshSync discovers its service again (issue #27063). Deleting from the
// Connections table is covered by TestHandleRegistrationKeepsAStatusTheUserSet.
func TestHandleRegistrationLeavesAConnectionDeletedThroughTheAPIDeleted(t *testing.T) {
	f := newDiscoveryFlow(t)
	f.discover()
	f.connected()
	if _, err := f.provider.DeleteConnection(nil, f.id); err != nil {
		t.Fatalf("delete connection: %v", err)
	}
	before, eventsBefore := f.stored(), f.count(&events.Event{})

	f.discover()

	after := f.stored()
	if !after.DeletedAt.Valid {
		t.Fatalf("connection = %+v, want it to stay deleted", after)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("connection = %+v, want it unchanged: %+v", after, before)
	}
	if got := f.count(&events.Event{}); got != eventsBefore {
		t.Fatalf("stored %d events, want %d", got, eventsBefore)
	}
}

// Re-creating a deleted connection without a status stores an empty status.
// Discovery registers and connects such a connection like a new one.
func TestHandleRegistrationConnectsARecreatedConnectionWithoutAStatus(t *testing.T) {
	f := newDiscoveryFlow(t)
	f.discover()
	created := f.connected()
	if _, err := f.provider.DeleteConnection(nil, f.id); err != nil {
		t.Fatalf("delete connection: %v", err)
	}
	if _, err := f.provider.SaveConnection(&connections.ConnectionPayload{
		ID:       f.id,
		Kind:     created.Kind,
		Type:     created.ConnectionType,
		SubType:  created.SubType,
		Name:     created.Name,
		MetaData: created.Metadata,
	}, "", false); err != nil {
		t.Fatalf("re-create connection: %v", err)
	}
	if got := f.stored().Status; got != "" {
		t.Fatalf("status after re-creating = %q, want it empty", got)
	}

	f.discover()

	f.connected()
}
