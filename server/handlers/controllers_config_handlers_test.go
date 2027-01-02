package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	libmeshsync "github.com/meshery/meshsync/pkg/lib/meshsync"
	"github.com/meshery/schemas/models/core"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
	schemasConnection "github.com/meshery/schemas/models/v1beta3/connection"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRestartEmbeddedMeshSyncIfConnectedSkipsDisconnectedMachine(t *testing.T) {
	machineCtx := &kubernetes.MachineCtx{}
	machineCtx.SetDisconnected(true)

	called := false
	restarted := restartEmbeddedMeshSyncIfConnected(machineCtx, func(models.K8sContext) {
		called = true
	})

	if restarted {
		t.Fatal("expected restart to be skipped for a disconnected machine")
	}
	if called {
		t.Fatal("restart callback ran for a disconnected machine")
	}
}

func TestRestartEmbeddedMeshSyncIfConnectedUsesContextSnapshot(t *testing.T) {
	machineCtx := &kubernetes.MachineCtx{}
	machineCtx.K8sContext.Name = "test-context"

	called := false
	restarted := restartEmbeddedMeshSyncIfConnected(machineCtx, func(k8sCtx models.K8sContext) {
		called = true
		if k8sCtx.Name != "test-context" {
			t.Errorf("callback received context name %q, want %q", k8sCtx.Name, "test-context")
		}
	})

	if !restarted {
		t.Fatal("expected restart to run for a connected machine")
	}
	if !called {
		t.Fatal("restart callback was not invoked")
	}
}

// The four controllers-configuration endpoints are the only way the layered
// document is written and read, so this file covers them at the wire: what
// they reject and with which status code, what shape the layered GET returns,
// and what an empty document does at each layer. The cluster-propagation half
// of the same feature is covered by
// server/models/controllers_config_apply_test.go; in the endpoint wire tests
// below, the state-machine tracker is deliberately nil so an apply is a no-op
// and every assertion is about storage, layering and validation - which is
// exactly the part that must hold with no cluster in reach. The tracked
// connection tests later in this file populate the tracker to verify
// disconnect serialization and snapshot handling.

// controllersConfigFakeProvider is a connection store standing in for a
// provider. It hands out deep copies on read, so a handler that mutates the
// metadata map it was given cannot silently mutate the "persisted" state - the
// same separation a real provider has across the wire, and the thing that
// makes the inherit round-trip assertions meaningful.
type controllersConfigFakeProvider struct {
	*models.DefaultLocalProvider
	stored map[core.Uuid]*connections.Connection
	events []events.Event
}

func newControllersConfigFakeProvider() *controllersConfigFakeProvider {
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	return &controllersConfigFakeProvider{
		DefaultLocalProvider: base,
		stored:               map[core.Uuid]*connections.Connection{},
	}
}

func (p *controllersConfigFakeProvider) GetConnectionByID(_ string, connectionID core.Uuid) (*connections.Connection, int, error) {
	conn, ok := p.stored[connectionID]
	if !ok {
		return nil, http.StatusNotFound, connections.ErrControllersConfigInvalid("connection not found")
	}
	return copyConnection(conn), http.StatusOK, nil
}

func (p *controllersConfigFakeProvider) UpdateConnectionById(_ string, payload *connections.ConnectionPayload, connID string) (*connections.Connection, error) {
	id, err := uuid.FromString(connID)
	if err != nil {
		return nil, err
	}
	conn, ok := p.stored[id]
	if !ok {
		return nil, connections.ErrControllersConfigInvalid("connection not found")
	}
	updated := copyConnection(conn)
	updated.Metadata = copyMetadata(payload.MetaData)
	p.stored[id] = updated
	return copyConnection(updated), nil
}

// PersistEvent is recorded rather than written: the handlers emit events on
// every write path and a DefaultLocalProvider with no events persister would
// panic.
func (p *controllersConfigFakeProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	p.events = append(p.events, event)
	return models.PersistedEvent{Event: &event, Disposition: models.EventCreated}, nil
}

func copyConnection(conn *connections.Connection) *connections.Connection {
	dup := *conn
	dup.Metadata = copyMetadata(conn.Metadata)
	return &dup
}

func copyMetadata(metadata core.Map) core.Map {
	if metadata == nil {
		return nil
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return core.Map{}
	}
	dup := core.Map{}
	if err := json.Unmarshal(encoded, &dup); err != nil {
		return core.Map{}
	}
	return dup
}

func newControllersConfigTestHandler(t *testing.T) (*Handler, *controllersConfigFakeProvider) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	// database.Handler embeds a *sync.Mutex that the settings accessors take;
	// composite-literal construction has to supply it or the first Lock()
	// nil-derefs.
	dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
	if err := dbHandler.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config: &models.HandlerConfig{
			EventBroadcaster: models.NewBroadcaster("test"),
		},
		log:       newTestLogger(t),
		dbHandler: dbHandler,
		SystemID:  &systemID,
		// The built-in default is embedded; pinning the server default to
		// operator keeps the seeded connection's materialized mode and the
		// resolved mode in step, so no test here accidentally exercises the
		// mode-change teardown path (which needs a live state machine).
		MeshsyncDefaultDeploymentMode: connections.MeshsyncDeploymentModeOperator,
		// Deliberately nil: an apply to a cluster is then a no-op, so these
		// tests assert only storage, layering and validation.
		ConnectionToStateMachineInstanceTracker: nil,
	}
	return h, newControllersConfigFakeProvider()
}

// seedKubernetesConnection registers a Kubernetes connection whose materialized
// deployment mode already matches the server default, i.e. a connection at rest.
func seedKubernetesConnection(p *controllersConfigFakeProvider, override *controllersconfig.MesheryControllersConfig) core.Uuid {
	id := uuid.Must(uuid.NewV4())
	metadata := core.Map{
		connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeOperator),
	}
	if override != nil {
		_ = connections.SetControllersConfigToMetadata(metadata, override)
	}
	p.stored[id] = &connections.Connection{
		ID:             id,
		Name:           "test-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		SubType:        "orchestrator",
		Metadata:       metadata,
	}
	return id
}

func testUser() *models.User {
	return &models.User{ID: uuid.Must(uuid.NewV4())}
}

func withToken(req *http.Request) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
}

// putDefaults drives PUT /api/system/controllers/config.
func putDefaults(h *Handler, p models.Provider, body string) *httptest.ResponseRecorder {
	req := withToken(httptest.NewRequest(http.MethodPut, "/api/system/controllers/config", bytes.NewBufferString(body)))
	rec := httptest.NewRecorder()
	h.UpdateControllersDefaultConfig(rec, req, nil, testUser(), p)
	return rec
}

// getDefaults drives GET /api/system/controllers/config.
func getDefaults(h *Handler, p models.Provider) *httptest.ResponseRecorder {
	req := withToken(httptest.NewRequest(http.MethodGet, "/api/system/controllers/config", nil))
	rec := httptest.NewRecorder()
	h.GetControllersDefaultConfig(rec, req, nil, testUser(), p)
	return rec
}

// putConnectionConfig drives
// PUT /api/integrations/connections/{connectionId}/controllers/config through
// mux so the {connectionId} path variable resolves the way it does in the
// router.
func putConnectionConfig(h *Handler, p models.Provider, connectionID string, body string) *httptest.ResponseRecorder {
	req := withToken(httptest.NewRequest(http.MethodPut,
		"/api/integrations/connections/"+connectionID+"/controllers/config", bytes.NewBufferString(body)))
	req = mux.SetURLVars(req, map[string]string{"connectionId": connectionID})
	rec := httptest.NewRecorder()
	h.UpdateConnectionControllersConfig(rec, req, nil, testUser(), p)
	return rec
}

// getConnectionConfig drives
// GET /api/integrations/connections/{connectionId}/controllers/config.
func getConnectionConfig(h *Handler, p models.Provider, connectionID string) *httptest.ResponseRecorder {
	req := withToken(httptest.NewRequest(http.MethodGet,
		"/api/integrations/connections/"+connectionID+"/controllers/config", nil))
	req = mux.SetURLVars(req, map[string]string{"connectionId": connectionID})
	rec := httptest.NewRecorder()
	h.GetConnectionControllersConfig(rec, req, nil, testUser(), p)
	return rec
}

func decodeControllersConfig(t *testing.T, rec *httptest.ResponseRecorder) *controllersconfig.MesheryControllersConfig {
	t.Helper()
	cfg := &controllersconfig.MesheryControllersConfig{}
	if err := json.Unmarshal(rec.Body.Bytes(), cfg); err != nil {
		t.Fatalf("failed to decode controllers config response %q: %v", rec.Body.String(), err)
	}
	return cfg
}

func decodeLayered(t *testing.T, rec *httptest.ResponseRecorder) *controllersconfig.ConnectionControllersConfig {
	t.Helper()
	layered := &controllersconfig.ConnectionControllersConfig{}
	if err := json.Unmarshal(rec.Body.Bytes(), layered); err != nil {
		t.Fatalf("failed to decode layered response %q: %v", rec.Body.String(), err)
	}
	return layered
}

// A server that has never had defaults set must answer with an empty document
// carrying the schema-version discriminator, not with a 404 or a bare `null`:
// clients key the whole editor off "every field absent means built-in".
func TestGetControllersDefaultConfig_UnsetReturnsEmptyStampedDocument(t *testing.T) {
	h, p := newControllersConfigTestHandler(t)

	rec := getDefaults(h, p)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	cfg := decodeControllersConfig(t, rec)
	if string(cfg.SchemaVersion) != connections.ControllersConfigSchemaVersion {
		t.Fatalf("schemaVersion = %q, want %q", cfg.SchemaVersion, connections.ControllersConfigSchemaVersion)
	}
	if cfg.Operator != nil || cfg.Meshsync != nil || cfg.Broker != nil {
		t.Fatalf("expected an empty defaults document, got %s", rec.Body.String())
	}
}

// The write endpoint must persist and echo the stored document, and a
// subsequent read must return the same thing: the editor reloads from the GET,
// so an echo that is not what was stored would silently lose the save.
func TestUpdateControllersDefaultConfig_PersistsAndReadsBack(t *testing.T) {
	h, p := newControllersConfigTestHandler(t)

	body := `{"meshsync":{"replicas":3,"debugLogging":true},"broker":{"service":{"type":"NodePort"}}}`
	rec := putDefaults(h, p, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	for name, got := range map[string]*controllersconfig.MesheryControllersConfig{
		"PUT echo": decodeControllersConfig(t, rec),
		"GET read": decodeControllersConfig(t, getDefaults(h, p)),
	} {
		if got.Meshsync == nil || got.Meshsync.Replicas == nil || *got.Meshsync.Replicas != 3 {
			t.Fatalf("%s: meshsync.replicas not persisted: %+v", name, got.Meshsync)
		}
		if got.Meshsync.DebugLogging == nil || !*got.Meshsync.DebugLogging {
			t.Fatalf("%s: meshsync.debugLogging not persisted: %+v", name, got.Meshsync)
		}
		if got.Broker == nil || got.Broker.Service == nil || got.Broker.Service.Type == nil ||
			*got.Broker.Service.Type != controllersconfig.NodePort {
			t.Fatalf("%s: broker.service.type not persisted: %+v", name, got.Broker)
		}
		if string(got.SchemaVersion) != connections.ControllersConfigSchemaVersion {
			t.Fatalf("%s: schemaVersion = %q, want %q", name, got.SchemaVersion, connections.ControllersConfigSchemaVersion)
		}
	}
}

// Returning every field to Inherit at the server-wide layer means posting an
// empty document, and that must clear the stored defaults rather than leave the
// last-saved values in place. Proven from the store, not just from the
// response, so a handler that echoes an empty document while still holding the
// old one cannot pass.
func TestUpdateControllersDefaultConfig_EmptyDocumentClearsDefaults(t *testing.T) {
	h, p := newControllersConfigTestHandler(t)

	if rec := putDefaults(h, p, `{"meshsync":{"replicas":3}}`); rec.Code != http.StatusOK {
		t.Fatalf("seed status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	stored, err := models.GetControllersConfigDefaults(h.dbHandler)
	if err != nil || stored == nil || stored.Meshsync == nil {
		t.Fatalf("precondition: defaults were not stored (err=%v, stored=%+v)", err, stored)
	}

	rec := putDefaults(h, p, `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	stored, err = models.GetControllersConfigDefaults(h.dbHandler)
	if err != nil {
		t.Fatalf("reading defaults back: %v", err)
	}
	if stored != nil {
		t.Fatalf("expected the stored defaults to be cleared, got %+v", stored)
	}
	if cfg := decodeControllersConfig(t, rec); cfg.Meshsync != nil || cfg.Broker != nil || cfg.Operator != nil {
		t.Fatalf("expected an empty document in the response, got %s", rec.Body.String())
	}
}

// Every guardrail the schema cannot express is enforced by the server on both
// write endpoints, and rejection is a 400 that names the offending field -
// never a 500 and never a silent accept. Both endpoints share
// readControllersConfigPayload, so both are driven here: a future endpoint that
// forgets to call it fails this table.
func TestControllersConfigWriteEndpoints_RejectInvalidDocuments(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantCode int
		wantMsg  string
	}{
		{
			name:     "meshsync.replicas below range",
			body:     `{"meshsync":{"replicas":0}}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "meshsync.replicas must be between 1 and 10",
		},
		{
			name:     "meshsync.replicas above range",
			body:     `{"meshsync":{"replicas":11}}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "meshsync.replicas must be between 1 and 10",
		},
		{
			name:     "broker.replicas above range",
			body:     `{"broker":{"replicas":11}}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "broker.replicas must be between 1 and 10",
		},
		{
			name:     "watchList sets both whitelist and blacklist",
			body:     `{"meshsync":{"watchList":{"whitelist":[{"resource":"pods.v1."}],"blacklist":["deployments.v1.apps"]}}}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "whitelist and blacklist are mutually exclusive",
		},
		{
			name:     "watchList whitelist entry without a resource",
			body:     `{"meshsync":{"watchList":{"whitelist":[{"events":["ADDED"]}]}}}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "whitelist entries must set resource",
		},
		{
			name:     "loadBalancerClass without service.type LoadBalancer",
			body:     `{"broker":{"service":{"type":"ClusterIP","loadBalancerClass":"service.k8s.aws/nlb"}}}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "broker.service.loadBalancerClass is only valid when broker.service.type is LoadBalancer",
		},
		{
			name:     "loadBalancerSourceRanges without service.type LoadBalancer",
			body:     `{"broker":{"service":{"type":"NodePort","loadBalancerSourceRanges":["10.0.0.0/8"]}}}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "broker.service.loadBalancerSourceRanges is only valid when broker.service.type is LoadBalancer",
		},
		{
			name:     "unknown broker.service.type",
			body:     `{"broker":{"service":{"type":"Headless"}}}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "broker.service.type must be one of ClusterIP, NodePort, LoadBalancer",
		},
		{
			name:     "unknown operator.deploymentMode",
			body:     `{"operator":{"deploymentMode":"sidecar"}}`,
			wantCode: http.StatusBadRequest,
			// The quoted mode names are JSON-escaped in the error body, so
			// match up to them.
			wantMsg: "operator.deploymentMode must be either",
		},
		{
			name:     "malformed JSON body",
			body:     `{"meshsync":`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("server defaults", func(t *testing.T) {
				h, p := newControllersConfigTestHandler(t)
				rec := putDefaults(h, p, tc.body)
				assertRejected(t, rec, tc.wantCode, tc.wantMsg)
				stored, err := models.GetControllersConfigDefaults(h.dbHandler)
				if err != nil {
					t.Fatalf("reading defaults back: %v", err)
				}
				if stored != nil {
					t.Fatalf("a rejected document must not be persisted, got %+v", stored)
				}
			})

			t.Run("connection override", func(t *testing.T) {
				h, p := newControllersConfigTestHandler(t)
				connectionID := seedKubernetesConnection(p, nil)
				rec := putConnectionConfig(h, p, connectionID.String(), tc.body)
				assertRejected(t, rec, tc.wantCode, tc.wantMsg)
				if _, exists := p.stored[connectionID].Metadata[connections.ControllersConfigMetadataKey]; exists {
					t.Fatalf("a rejected document must not be written to the connection's metadata")
				}
			})
		})
	}
}

func assertRejected(t *testing.T, rec *httptest.ResponseRecorder, wantCode int, wantMsg string) {
	t.Helper()
	if rec.Code != wantCode {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, wantCode, rec.Body.String())
	}
	if wantMsg != "" && !strings.Contains(rec.Body.String(), wantMsg) {
		t.Fatalf("expected the response to name the offending field with %q, got: %s", wantMsg, rec.Body.String())
	}
}

// The per-connection GET is the editor's entire data source: it has to expose
// each precedence layer separately (so a field can be shown as inherited or
// overridden) plus the resolved effective document. All three keys are part of
// the contract even when a layer is empty.
func TestGetConnectionControllersConfig_LayeredResponseShape(t *testing.T) {
	h, p := newControllersConfigTestHandler(t)

	if rec := putDefaults(h, p, `{"meshsync":{"version":"v1.0.2"}}`); rec.Code != http.StatusOK {
		t.Fatalf("seeding defaults: status %d, body %s", rec.Code, rec.Body.String())
	}
	replicas := 4
	connectionID := seedKubernetesConnection(p, &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{Replicas: &replicas},
	})

	rec := getConnectionConfig(h, p, connectionID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	// Assert on the raw JSON keys too: the layer names are the wire contract
	// the UI keys its inherit/override indicators off.
	for _, key := range []string{`"override"`, `"default"`, `"effective"`} {
		if !strings.Contains(rec.Body.String(), key) {
			t.Fatalf("layered response is missing the %s layer: %s", key, rec.Body.String())
		}
	}

	layered := decodeLayered(t, rec)
	if layered.Override == nil || layered.Override.Meshsync == nil || layered.Override.Meshsync.Replicas == nil ||
		*layered.Override.Meshsync.Replicas != 4 {
		t.Fatalf("override layer does not carry the connection's own meshsync.replicas: %s", rec.Body.String())
	}
	if layered.Override.Meshsync.Version != nil {
		t.Fatalf("override layer must carry only what the connection set, not the inherited meshsync.version: %s", rec.Body.String())
	}
	if layered.Default == nil || layered.Default.Meshsync == nil || layered.Default.Meshsync.Version == nil ||
		*layered.Default.Meshsync.Version != "v1.0.2" {
		t.Fatalf("default layer does not carry the server-wide meshsync.version: %s", rec.Body.String())
	}
	// The effective document reports the deployment mode the connection
	// actually runs, which is what clients gate the inert fields on.
	if layered.Effective.Operator == nil || layered.Effective.Operator.DeploymentMode == nil ||
		*layered.Effective.Operator.DeploymentMode != controllersconfig.Operator {
		t.Fatalf("effective document does not report the resolved operator.deploymentMode: %s", rec.Body.String())
	}
}

// Precedence, end to end through the endpoints: the per-connection override
// wins over the server-wide default, which wins over the built-in default.
// Each of the three layers contributes at least one field to `effective`, so a
// regression in any single link of the chain fails here.
func TestGetConnectionControllersConfig_PrecedenceOverrideBeatsDefaultBeatsBuiltIn(t *testing.T) {
	h, p := newControllersConfigTestHandler(t)

	// Server-wide default: meshsync.replicas=3 (to be overridden) and
	// broker.replicas=4 (nothing overrides it, so it must survive).
	if rec := putDefaults(h, p, `{"meshsync":{"replicas":3},"broker":{"replicas":4}}`); rec.Code != http.StatusOK {
		t.Fatalf("seeding defaults: status %d, body %s", rec.Code, rec.Body.String())
	}
	overrideReplicas := 5
	connectionID := seedKubernetesConnection(p, &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{Replicas: &overrideReplicas},
	})

	layered := decodeLayered(t, getConnectionConfig(h, p, connectionID.String()))

	if layered.Effective.Meshsync == nil || layered.Effective.Meshsync.Replicas == nil ||
		*layered.Effective.Meshsync.Replicas != 5 {
		t.Fatalf("override must beat the server-wide default for meshsync.replicas, got %+v", layered.Effective.Meshsync)
	}
	if layered.Effective.Broker == nil || layered.Effective.Broker.Replicas == nil ||
		*layered.Effective.Broker.Replicas != 4 {
		t.Fatalf("server-wide default must supply broker.replicas when the connection does not, got %+v", layered.Effective.Broker)
	}
	// Nothing sets these at either editable layer, so the built-in default is
	// the only thing that can be answering.
	if layered.Effective.Meshsync.RedactSecrets == nil || *layered.Effective.Meshsync.RedactSecrets {
		t.Fatalf("built-in default must supply meshsync.redactSecrets=false, got %+v", layered.Effective.Meshsync.RedactSecrets)
	}
	if layered.Effective.Broker.Service == nil || layered.Effective.Broker.Service.Type == nil ||
		*layered.Effective.Broker.Service.Type != controllersconfig.ClusterIP {
		t.Fatalf("built-in default must supply broker.service.type=ClusterIP, got %+v", layered.Effective.Broker.Service)
	}
}

// Inherit round-trip: a field set on the connection and then returned to
// Inherit must LEAVE the stored override document, not linger at its last
// value, and the lower layer must apply again. The write endpoint therefore
// has to replace the override wholesale rather than merge into it - a merging
// write would make Inherit unreachable for any field ever set.
func TestUpdateConnectionControllersConfig_InheritRoundTripRemovesField(t *testing.T) {
	h, p := newControllersConfigTestHandler(t)

	if rec := putDefaults(h, p, `{"meshsync":{"replicas":3}}`); rec.Code != http.StatusOK {
		t.Fatalf("seeding defaults: status %d, body %s", rec.Code, rec.Body.String())
	}
	connectionID := seedKubernetesConnection(p, nil)

	// Override meshsync.replicas on the connection.
	if rec := putConnectionConfig(h, p, connectionID.String(), `{"meshsync":{"replicas":7,"debugLogging":true}}`); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	stored := storedOverride(t, p, connectionID)
	if stored == nil || stored.Meshsync == nil || stored.Meshsync.Replicas == nil || *stored.Meshsync.Replicas != 7 {
		t.Fatalf("precondition: meshsync.replicas was not stored as an override, got %+v", stored)
	}

	// Return meshsync.replicas to Inherit while keeping the sibling field set,
	// so this cannot pass by simply clearing the whole override.
	rec := putConnectionConfig(h, p, connectionID.String(), `{"meshsync":{"debugLogging":true}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	stored = storedOverride(t, p, connectionID)
	if stored == nil || stored.Meshsync == nil {
		t.Fatalf("the sibling override must survive, got %+v", stored)
	}
	if stored.Meshsync.Replicas != nil {
		t.Fatalf("meshsync.replicas must leave the stored override document, still present as %d", *stored.Meshsync.Replicas)
	}
	if stored.Meshsync.DebugLogging == nil || !*stored.Meshsync.DebugLogging {
		t.Fatalf("meshsync.debugLogging must remain overridden, got %+v", stored.Meshsync.DebugLogging)
	}

	// The lower layer applies again for the field that was released.
	layered := decodeLayered(t, rec)
	if layered.Effective.Meshsync == nil || layered.Effective.Meshsync.Replicas == nil ||
		*layered.Effective.Meshsync.Replicas != 3 {
		t.Fatalf("the server-wide default must apply again once the override is released, got %+v", layered.Effective.Meshsync)
	}
	if layered.Override == nil || layered.Override.Meshsync == nil || layered.Override.Meshsync.Replicas != nil {
		t.Fatalf("the response's override layer must no longer carry meshsync.replicas: %s", rec.Body.String())
	}
}

// Clearing every field at the connection layer removes the override key from
// the connection's metadata entirely - it does not persist an empty husk that
// later readers would have to special-case - and the server-wide default
// applies again.
func TestUpdateConnectionControllersConfig_EmptyDocumentClearsOverride(t *testing.T) {
	h, p := newControllersConfigTestHandler(t)

	if rec := putDefaults(h, p, `{"meshsync":{"replicas":3}}`); rec.Code != http.StatusOK {
		t.Fatalf("seeding defaults: status %d, body %s", rec.Code, rec.Body.String())
	}
	replicas := 9
	connectionID := seedKubernetesConnection(p, &controllersconfig.MesheryControllersConfig{
		Meshsync: &controllersconfig.MeshSyncConfig{Replicas: &replicas},
	})

	rec := putConnectionConfig(h, p, connectionID.String(), `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	if _, exists := p.stored[connectionID].Metadata[connections.ControllersConfigMetadataKey]; exists {
		t.Fatalf("the override key must be removed from metadata, still present: %+v",
			p.stored[connectionID].Metadata[connections.ControllersConfigMetadataKey])
	}
	layered := decodeLayered(t, rec)
	if layered.Override != nil {
		t.Fatalf("the response must report no override layer, got %+v", layered.Override)
	}
	if layered.Effective.Meshsync == nil || layered.Effective.Meshsync.Replicas == nil ||
		*layered.Effective.Meshsync.Replicas != 3 {
		t.Fatalf("the server-wide default must apply again, got %+v", layered.Effective.Meshsync)
	}
}

// Both per-connection endpoints resolve {connectionId} through the same helper,
// which must reject a malformed id and a non-Kubernetes connection with 400
// rather than reaching the store with uuid.Nil or writing a controllers
// configuration onto, say, a Grafana connection.
func TestConnectionControllersConfigEndpoints_RejectUnusableConnections(t *testing.T) {
	nonKubernetes := func(p *controllersConfigFakeProvider) core.Uuid {
		id := uuid.Must(uuid.NewV4())
		p.stored[id] = &connections.Connection{
			ID: id, Name: "grafana", Kind: "grafana", ConnectionType: "observability", SubType: "metrics",
			Metadata: core.Map{},
		}
		return id
	}

	cases := []struct {
		name    string
		id      func(p *controllersConfigFakeProvider) string
		wantMsg string
	}{
		{
			name:    "malformed connection id",
			id:      func(*controllersConfigFakeProvider) string { return "not-a-uuid" },
			wantMsg: "",
		},
		{
			name:    "non-kubernetes connection",
			id:      func(p *controllersConfigFakeProvider) string { return nonKubernetes(p).String() },
			wantMsg: "Kubernetes connections only",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("GET", func(t *testing.T) {
				h, p := newControllersConfigTestHandler(t)
				rec := getConnectionConfig(h, p, tc.id(p))
				assertRejected(t, rec, http.StatusBadRequest, tc.wantMsg)
				if strings.Contains(rec.Body.String(), uuid.Nil.String()) {
					t.Fatalf("response must not echo the zero UUID: %s", rec.Body.String())
				}
			})
			t.Run("PUT", func(t *testing.T) {
				h, p := newControllersConfigTestHandler(t)
				rec := putConnectionConfig(h, p, tc.id(p), `{"meshsync":{"replicas":2}}`)
				assertRejected(t, rec, http.StatusBadRequest, tc.wantMsg)
			})
		})
	}
}

// storedOverride reads the override back out of the provider's persisted
// connection, which is the only place the round-trip can honestly be observed.
func storedOverride(t *testing.T, p *controllersConfigFakeProvider, connectionID core.Uuid) *controllersconfig.MesheryControllersConfig {
	t.Helper()
	conn, ok := p.stored[connectionID]
	if !ok {
		t.Fatalf("connection %s is not in the store", connectionID)
	}
	cfg, err := connections.ControllersConfigFromMetadata(conn.Metadata)
	if err != nil {
		t.Fatalf("reading the stored override: %v", err)
	}
	return cfg
}

// TestReconcileInheritedDeploymentMode_SkipsConnectionWithUnparseableOverride
// pins the fault reported on #21146: an override that merely fails to parse used
// to be treated as no override at all. Resolution then produced the server-wide
// default, that differed from the materialized mode, and the connection was
// reconciled - tearing down and redeploying MeshSync into a mode the user never
// chose, on the strength of corrupt data. Unreadable is unknown intent, not
// absent intent, so the connection must be left exactly as it is.
func TestReconcileInheritedDeploymentMode_SkipsConnectionWithUnparseableOverride(t *testing.T) {
	h, provider := newControllersConfigTestHandler(t)

	// A connection materialized as embedded, carrying an override that cannot
	// be decoded, while the server-wide default says operator. Treating the
	// override as absent would resolve to operator and reconcile.
	id := uuid.Must(uuid.NewV4())
	connection := &connections.Connection{
		ID:   id,
		Kind: "kubernetes",
		Metadata: core.Map{
			connections.ControllersConfigMetadataKey:      "{not json",
			connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
		},
	}
	provider.stored[id] = copyConnection(connection)

	operatorMode := controllersconfig.MesheryOperatorConfigDeploymentMode(connections.MeshsyncDeploymentModeOperator)
	serverDefaults := &controllersconfig.MesheryControllersConfig{
		Operator: &controllersconfig.MesheryOperatorConfig{DeploymentMode: &operatorMode},
	}

	newEvent := func() *events.EventBuilder {
		return events.NewEvent().FromSystem(*h.SystemID).WithCategory("connection").WithAction("update")
	}
	h.reconcileInheritedDeploymentMode(connection, serverDefaults, "token", uuid.Must(uuid.NewV4()), provider, newEvent)

	persisted := connections.MeshsyncDeploymentModeFromMetadata(provider.stored[id].Metadata)
	if persisted != connections.MeshsyncDeploymentModeEmbedded {
		t.Fatalf("an unparseable override must not persist a new materialization; stored mode is now %q", persisted)
	}
	if mode := connections.MeshsyncDeploymentModeFromMetadata(connection.Metadata); mode != connections.MeshsyncDeploymentModeEmbedded {
		t.Fatalf("the in-memory materialized mode must be left untouched, got %q", mode)
	}
	if raw := connection.Metadata[connections.ControllersConfigMetadataKey]; raw != "{not json" {
		t.Fatalf("the unreadable override must be left intact for deliberate correction, got %#v", raw)
	}
}

type trackedControllersConfigTestSetup struct {
	handler    *Handler
	provider   *lockedEventsProvider
	connID     core.Uuid
	userID     core.Uuid
	machine    *machines.StateMachine
	machineCtx *kubernetes.MachineCtx
	ctrlHelper *models.MesheryControllersHelper
	k8sCtx     models.K8sContext
}

func newTrackedControllersConfigTestSetup(t *testing.T, mode connections.MeshsyncDeploymentMode) *trackedControllersConfigTestSetup {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get SQL database: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
	if err := dbHandler.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	log := newTestLogger(t)
	systemID := uuid.Must(uuid.NewV4())
	userID := uuid.Must(uuid.NewV4())
	connID := uuid.Must(uuid.NewV4())

	baseProvider := newControllersConfigFakeProvider()
	metadata := core.Map{
		connections.MeshsyncDeploymentModeMetadataKey: string(mode),
	}
	baseProvider.stored[connID] = &connections.Connection{
		ID:             connID,
		Name:           "test-cluster",
		Kind:           "kubernetes",
		ConnectionType: "platform",
		SubType:        "orchestrator",
		Metadata:       metadata,
	}
	provider := &lockedEventsProvider{controllersConfigFakeProvider: baseProvider}

	k8sCtx := models.K8sContext{
		ID:           "ctx-" + connID.String(),
		Name:         "test-cluster",
		ConnectionID: connID.String(),
		Server:       "https://127.0.0.1:1",
		Cluster: map[string]interface{}{
			"name":    "test-cluster",
			"cluster": map[string]interface{}{"server": "https://127.0.0.1:1"},
		},
		Auth: map[string]interface{}{
			"name": "test-user",
			"user": map[string]interface{}{"token": "test-token"},
		},
	}

	ctrlHelper := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		dbHandler,
		nil,
		nil,
		&systemID,
	)
	ctrlHelper.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		<-ctx.Done()
		return nil
	})
	ctrlHelper.SetMeshsyncDeploymentMode(mode)
	t.Cleanup(func() {
		ctrlHelper.RemoveMeshSyncDataHandler(context.Background(), k8sCtx.ID)
	})

	machineCtx := &kubernetes.MachineCtx{
		K8sContext:         k8sCtx,
		MesheryCtrlsHelper: ctrlHelper,
		OperatorTracker:    models.NewOperatorTracker(false),
	}
	machine, err := kubernetes.New(connID.String(), userID, log)
	if err != nil {
		t.Fatalf("failed to create Kubernetes state machine: %v", err)
	}
	machine.Context = machineCtx

	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{},
	}
	tracker.Add(connID, machine)

	h := &Handler{
		config: &models.HandlerConfig{
			EventBroadcaster: models.NewBroadcaster("test"),
		},
		log:                                     log,
		dbHandler:                               dbHandler,
		SystemID:                                &systemID,
		MeshsyncDefaultDeploymentMode:           mode,
		ConnectionToStateMachineInstanceTracker: tracker,
	}

	return &trackedControllersConfigTestSetup{
		handler:    h,
		provider:   provider,
		connID:     connID,
		userID:     userID,
		machine:    machine,
		machineCtx: machineCtx,
		ctrlHelper: ctrlHelper,
		k8sCtx:     k8sCtx,
	}
}

func (s *trackedControllersConfigTestSetup) newEventBuilder() func() *events.EventBuilder {
	return func() *events.EventBuilder {
		return events.NewEvent().ActedUpon(s.connID).FromOwner(s.userID).FromSystem(*s.handler.SystemID).WithCategory("connection").WithAction("update")
	}
}

func TestApplyControllersConfigToConnection_EmbeddedRestartsWhenConnected(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)

	s.ctrlHelper.AddMeshsyncDataHandlers(context.Background(), s.k8sCtx, s.userID, *s.handler.SystemID, s.provider)
	before := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext()
	if before == nil {
		t.Fatal("precondition: expected initial embedded MeshSync data handler to be attached")
	}

	s.handler.applyControllersConfigToConnection(
		context.Background(),
		s.connID,
		s.provider.stored[s.connID].Metadata,
		"test-token",
		s.userID,
		s.provider,
		s.newEventBuilder(),
	)

	after := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext()
	if after == nil {
		t.Fatal("expected embedded MeshSync data handler to be reattached for connected connection")
	}
	if after == before {
		t.Fatal("expected embedded MeshSync data handler to be replaced on restart")
	}
	if err := s.ctrlHelper.ResyncMeshsync(context.Background()); err != nil {
		t.Fatalf("expected ResyncMeshsync to succeed after restart, got: %v", err)
	}

	persisted := s.provider.snapshot()
	if len(persisted) != 1 {
		t.Fatalf("persisted events = %d, want 1", len(persisted))
	}
	if !strings.Contains(persisted[0].Description, "embedded MeshSync restarted") {
		t.Fatalf("unexpected event description %q", persisted[0].Description)
	}
}

func TestApplyControllersConfigToConnection_EmbeddedSkipsDisconnectedAndSuppressesEvent(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)
	s.machineCtx.SetDisconnected(true)

	s.handler.applyControllersConfigToConnection(
		context.Background(),
		s.connID,
		s.provider.stored[s.connID].Metadata,
		"test-token",
		s.userID,
		s.provider,
		s.newEventBuilder(),
	)

	if got := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext(); got != nil {
		t.Fatalf("expected no MeshSync data handler for disconnected connection, got %v", got)
	}
	if err := s.ctrlHelper.ResyncMeshsync(context.Background()); err == nil {
		t.Fatal("expected ResyncMeshsync to fail when handler is absent on disconnected connection")
	}
	if persisted := s.provider.snapshot(); len(persisted) != 0 {
		t.Fatalf("expected no apply events for disconnected connection, got %+v", persisted)
	}

	rec := putConnectionConfig(s.handler, s.provider, s.connID.String(), `{"meshsync":{"outputNamespaces":["default"]}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT controllers config status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	if got := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext(); got != nil {
		t.Fatalf("expected UpdateConnectionControllersConfig not to attach handler on disconnected connection, got %v", got)
	}
	for _, event := range s.provider.snapshot() {
		if strings.Contains(event.Description, "restarted") {
			t.Fatalf("unexpected restart event from UpdateConnectionControllersConfig on disconnected connection: %+v", event)
		}
	}
}

// savedNamespacesRunner records the output namespaces every embedded MeshSync run
// is started with.
func savedNamespacesRunner(s *trackedControllersConfigTestSetup) <-chan []string {
	started := make(chan []string, 8)
	s.ctrlHelper.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, setters ...libmeshsync.OptionsSetter) error {
		options := libmeshsync.Options{}
		for _, set := range setters {
			set(&options)
		}
		started <- options.OnlyK8sNamespaces
		<-ctx.Done()
		return nil
	})
	return started
}

// A PUT that was held up can reach the restart with metadata from before a newer
// save. Embedded MeshSync has to run with what is saved, and keep running as it is
// when that can't be read or the newer save moved the connection to operator mode.
func TestApplyControllersConfigToConnection_EmbeddedRestartsWithWhatIsSavedNow(t *testing.T) {
	embedded := string(connections.MeshsyncDeploymentModeEmbedded)
	config := func(mode, namespace string) core.Map {
		return core.Map{
			connections.MeshsyncDeploymentModeMetadataKey: mode,
			connections.ControllersConfigMetadataKey:      `{"operator":{"deploymentMode":"` + mode + `"},"meshsync":{"outputNamespaces":["` + namespace + `"]}}`,
		}
	}
	for _, tt := range []struct {
		name        string
		saved       core.Map
		wantRestart bool
		wantError   bool
	}{
		{name: "newer save", saved: config(embedded, "team-b"), wantRestart: true},
		{name: "newer save left embedded mode", saved: config("operator", "team-b")},
		{name: "connection can't be read", wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)
			started := savedNamespacesRunner(s)
			s.provider.stored[s.connID].Metadata = tt.saved
			if tt.saved == nil {
				delete(s.provider.stored, s.connID)
			}

			deferred := s.handler.applyControllersConfigToConnection(context.Background(), s.connID, config(embedded, "team-a"), "test-token", s.userID, s.provider, s.newEventBuilder())
			if deferred {
				t.Error("a connected connection reported its settings as deferred")
			}

			persisted := s.provider.snapshot()
			if tt.wantError {
				if len(persisted) != 1 || persisted[0].Severity != events.Error {
					t.Errorf("events = %+v, want one error", persisted)
				}
			} else if tt.wantRestart != (len(persisted) == 1) {
				t.Errorf("events = %+v, want a restart event: %v", persisted, tt.wantRestart)
			}
			if !tt.wantRestart {
				if s.ctrlHelper.GetMeshSyncDataHandlersForEachContext() != nil {
					t.Fatal("embedded MeshSync was restarted")
				}
				return
			}
			select {
			case namespaces := <-started:
				if len(namespaces) != 1 || namespaces[0] != "team-b" {
					t.Fatalf("restarted with namespaces %v, want the saved team-b", namespaces)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("embedded MeshSync was not restarted")
			}
		})
	}
}

// Two overlapping saves: the first request reads the saved settings and is held
// up, the second one is saved and applied meanwhile. Whatever the order, the last
// run has to use the settings of the second save.
func TestApplyControllersConfigToConnection_EmbeddedOverlappingSavesEndWithTheNewest(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)
	started := savedNamespacesRunner(s)
	settings := func(namespace string) core.Map {
		return core.Map{
			connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
			connections.ControllersConfigMetadataKey:      `{"operator":{"deploymentMode":"embedded"},"meshsync":{"outputNamespaces":["` + namespace + `"]}}`,
		}
	}
	apply := func(provider models.Provider, namespace string) {
		s.handler.applyControllersConfigToConnection(context.Background(), s.connID, settings(namespace), "test-token", s.userID, provider, s.newEventBuilder())
	}

	s.provider.stored[s.connID].Metadata = settings("team-a")
	secondRead, secondDone := make(chan struct{}), make(chan struct{})
	second := &heldReadProvider{lockedEventsProvider: s.provider, afterRead: func() { close(secondRead) }}
	held := &heldReadProvider{lockedEventsProvider: s.provider, afterRead: func() {
		s.provider.stored[s.connID].Metadata = settings("team-b")
		go func() { defer close(secondDone); apply(second, "team-b") }()
		// Hold this restart until the second one waits for it. Without the lock
		// the second one reads the connection instead.
		waitForBlockedEmbeddedRestart(t, secondRead)
	}}
	firstDone := make(chan struct{})
	go func() { defer close(firstDone); apply(held, "team-a") }()
	for _, done := range []chan struct{}{firstDone, secondDone} {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("an apply did not finish")
		}
	}

	var last []string
	for range 2 {
		select {
		case last = <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("expected two embedded MeshSync runs")
		}
	}
	if len(last) != 1 || last[0] != "team-b" {
		t.Fatalf("the last run uses namespaces %v, want team-b", last)
	}
}

// A mode switch that arrives while an embedded restart is in flight has to wait
// for it. The restart has already read "embedded", so running the switch first
// would let the restart apply the older settings on top of the new mode.
func TestApplyControllersConfigToConnection_ModeSwitchWaitsForEmbeddedRestart(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)
	savedNamespacesRunner(s)
	metadata := s.provider.stored[s.connID].Metadata

	switched := make(chan struct{})
	held := &heldReadProvider{lockedEventsProvider: s.provider, afterRead: func() {
		s.provider.stored[s.connID].Metadata = core.Map{connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeOperator)}
		go func() {
			defer close(switched)
			outcome, err := s.handler.reconcileMeshsyncDeploymentMode(context.Background(), s.connID, connections.MeshsyncDeploymentModeOperator, "test-token", s.userID, s.provider)
			if err != nil || outcome != modeReconcileDone {
				t.Errorf("mode switch: outcome = %v, err = %v", outcome, err)
			}
		}()
		waitForBlockedEmbeddedRestart(t, switched)
	}}
	s.handler.applyControllersConfigToConnection(context.Background(), s.connID, metadata, "test-token", s.userID, held, s.newEventBuilder())

	select {
	case <-switched:
	case <-time.After(10 * time.Second):
		t.Fatal("the mode switch did not finish")
	}
	if mode := s.ctrlHelper.GetMeshsyncDeploymentMode(); mode != connections.MeshsyncDeploymentModeOperator {
		t.Errorf("mode = %q, want operator", mode)
	}
}

// A save can land after a switch to embedded mode was saved and before the switch
// runs. That save finds MeshSync still in operator mode and leaves its settings to
// the switch, so the switch has to use what is saved when its turn comes.
func TestModeSwitchUsesWhatIsSavedWhenItRuns(t *testing.T) {
	const toEmbedded = `{"operator":{"deploymentMode":"embedded"},"meshsync":{"outputNamespaces":["team-a"]}}`
	embedded := schemasConnection.ConnectionActionRequestMode(connections.MeshsyncDeploymentModeEmbedded)
	switches := map[string]func(*trackedControllersConfigTestSetup, models.Provider) int{
		"controllers config PUT": func(s *trackedControllersConfigTestSetup, p models.Provider) int {
			return putConnectionConfig(s.handler, p, s.connID.String(), toEmbedded).Code
		},
		"setMeshsyncMode action": func(s *trackedControllersConfigTestSetup, p models.Provider) int {
			rec := httptest.NewRecorder()
			s.handler.setMeshsyncDeploymentModeAction(rec, withToken(httptest.NewRequest(http.MethodPost, "/", nil)), s.connID, schemasConnection.ConnectionActionRequest{Mode: &embedded}, testUser(), p)
			return rec.Code
		},
	}
	for name, switchMode := range switches {
		t.Run(name, func(t *testing.T) {
			s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
			started := savedNamespacesRunner(s)
			provider := &heldSaveProvider{lockedEventsProvider: s.provider, afterSave: func() {
				rec := putConnectionConfig(s.handler, s.provider, s.connID.String(), strings.ReplaceAll(toEmbedded, "team-a", "team-b"))
				if rec.Code != http.StatusOK {
					t.Errorf("newer save: status = %d: %s", rec.Code, rec.Body.String())
				}
			}}
			if code := switchMode(s, provider); code != http.StatusOK {
				t.Fatalf("status = %d, want 200", code)
			}
			select {
			case namespaces := <-started:
				if len(namespaces) != 1 || namespaces[0] != "team-b" {
					t.Fatalf("embedded MeshSync started with namespaces %v, want the saved team-b", namespaces)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("embedded MeshSync was not started")
			}
		})
	}
}

// A switch must not report success when a newer save changed the mode again, or
// when the saved settings can't be read.
func TestModeSwitchDoesNotReportSuccessWhenItDidNotRun(t *testing.T) {
	for _, tt := range []struct {
		name       string
		afterSave  func(*trackedControllersConfigTestSetup)
		wantStatus int
		wantErrors int
	}{
		{
			name: "newer save went back to operator mode",
			afterSave: func(s *trackedControllersConfigTestSetup) {
				s.provider.stored[s.connID].Metadata = core.Map{connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeOperator)}
			},
			wantStatus: http.StatusOK,
		},
		{
			name:       "connection can't be read",
			afterSave:  func(s *trackedControllersConfigTestSetup) { delete(s.provider.stored, s.connID) },
			wantStatus: http.StatusInternalServerError,
			wantErrors: 1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
			provider := &heldSaveProvider{lockedEventsProvider: s.provider, afterSave: func() { tt.afterSave(s) }}

			rec := putConnectionConfig(s.handler, provider, s.connID.String(), `{"operator":{"deploymentMode":"embedded"}}`)
			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			persisted := s.provider.snapshot()
			if len(persisted) != tt.wantErrors || (tt.wantErrors == 1 && persisted[0].Severity != events.Error) {
				t.Errorf("events = %+v, want %d error events and nothing else", persisted, tt.wantErrors)
			}
			if mode := s.ctrlHelper.GetMeshsyncDeploymentMode(); mode != connections.MeshsyncDeploymentModeOperator {
				t.Errorf("mode = %q, want operator", mode)
			}
			if s.ctrlHelper.GetMeshSyncDataHandlersForEachContext() != nil {
				t.Error("embedded MeshSync was started")
			}
		})
	}
}

// heldSaveProvider runs afterSave once a connection has been saved.
type heldSaveProvider struct {
	*lockedEventsProvider
	afterSave func()
}

func (p *heldSaveProvider) UpdateConnectionById(token string, payload *connections.ConnectionPayload, id string) (*connections.Connection, error) {
	connection, err := p.lockedEventsProvider.UpdateConnectionById(token, payload, id)
	p.afterSave()
	return connection, err
}

// failingReadProvider fails the reads of a connection while failing is set.
type failingReadProvider struct {
	*lockedEventsProvider
	failing atomic.Bool
}

func (p *failingReadProvider) GetConnectionByID(token string, id core.Uuid) (*connections.Connection, int, error) {
	if p.failing.Load() {
		return nil, http.StatusBadGateway, errors.New("provider is down")
	}
	return p.lockedEventsProvider.GetConnectionByID(token, id)
}

// When a mode switch fails after the mode was saved, the connection says
// "embedded" while MeshSync still runs in operator mode. Asking for the same mode
// again has to run the switch, and only then: a further request changes nothing.
func TestFailedModeSwitchCanBeRetried(t *testing.T) {
	const toEmbedded = `{"operator":{"deploymentMode":"embedded"}}`
	embedded := schemasConnection.ConnectionActionRequestMode(connections.MeshsyncDeploymentModeEmbedded)
	switches := map[string]func(*testing.T, *trackedControllersConfigTestSetup, models.Provider){
		"controllers config PUT": func(_ *testing.T, s *trackedControllersConfigTestSetup, p models.Provider) {
			putConnectionConfig(s.handler, p, s.connID.String(), toEmbedded)
		},
		"setMeshsyncMode action": func(_ *testing.T, s *trackedControllersConfigTestSetup, p models.Provider) {
			s.handler.setMeshsyncDeploymentModeAction(httptest.NewRecorder(), withToken(httptest.NewRequest(http.MethodPost, "/", nil)), s.connID, schemasConnection.ConnectionActionRequest{Mode: &embedded}, testUser(), p)
		},
		"server-wide default": func(t *testing.T, s *trackedControllersConfigTestSetup, p models.Provider) {
			mode := controllersconfig.MesheryOperatorConfigDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
			defaults := &controllersconfig.MesheryControllersConfig{Operator: &controllersconfig.MesheryOperatorConfig{DeploymentMode: &mode}}
			if err := models.SaveControllersConfigDefaults(s.handler.dbHandler, defaults); err != nil {
				t.Fatalf("save defaults: %v", err)
			}
			s.handler.reapplyControllersConfigToTrackedConnections("test-token", s.userID, p)
		},
	}
	for name, switchMode := range switches {
		t.Run(name, func(t *testing.T) {
			s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
			savedNamespacesRunner(s)
			reads := &failingReadProvider{lockedEventsProvider: s.provider}
			modeEvents := func(severity events.EventSeverity) (found []events.Event) {
				for _, event := range s.provider.snapshot() {
					if event.Severity == severity && (severity == events.Error || event.Metadata["meshsyncDeploymentModeNew"] != nil) {
						found = append(found, event)
					}
				}
				return found
			}
			waitFor := func(what string, done func() bool) {
				t.Helper()
				for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatalf("timed out waiting for %s, events = %+v", what, s.provider.snapshot())
					}
				}
			}

			switchMode(t, s, &saveThenFailProvider{failingReadProvider: reads})
			waitFor("the failed switch", func() bool { return len(modeEvents(events.Error)) > 0 })
			if mode := connections.MeshsyncDeploymentModeFromMetadata(s.provider.stored[s.connID].Metadata); mode != connections.MeshsyncDeploymentModeEmbedded {
				t.Fatalf("saved mode = %q, want embedded", mode)
			}
			if mode := s.ctrlHelper.GetMeshsyncDeploymentMode(); mode != connections.MeshsyncDeploymentModeOperator {
				t.Fatalf("running mode = %q after the failed switch, want operator", mode)
			}

			failures := len(modeEvents(events.Error))
			reads.failing.Store(false)
			switchMode(t, s, reads)
			waitFor("the retried switch", func() bool { return len(modeEvents(events.Informational)) > 0 })
			if mode := s.ctrlHelper.GetMeshsyncDeploymentMode(); mode != connections.MeshsyncDeploymentModeEmbedded {
				t.Errorf("running mode = %q after the retry, want embedded", mode)
			}
			if s.ctrlHelper.GetMeshSyncDataHandlersForEachContext() == nil {
				t.Error("embedded MeshSync was not started")
			}
			old := fmt.Sprint(modeEvents(events.Informational)[0].Metadata["meshsyncDeploymentModeOld"])
			if old != string(connections.MeshsyncDeploymentModeOperator) {
				t.Errorf("reported old mode = %q, want operator", old)
			}

			switchMode(t, s, reads)
			if got := len(modeEvents(events.Informational)); got != 1 {
				t.Errorf("mode change events = %d after asking again, want 1", got)
			}
			if got := len(modeEvents(events.Error)); got != failures {
				t.Errorf("error events = %d after the retry, want no more than the %d of the failed switch", got, failures)
			}
		})
	}
}

// saveThenFailProvider fails every read once a connection has been saved.
type saveThenFailProvider struct{ *failingReadProvider }

func (p *saveThenFailProvider) UpdateConnectionById(token string, payload *connections.ConnectionPayload, id string) (*connections.Connection, error) {
	connection, err := p.failingReadProvider.UpdateConnectionById(token, payload, id)
	p.failing.Store(true)
	return connection, err
}

// Two requests for the same mode can overlap. The second one finds the switch done
// when it has its turn, and must not tear MeshSync down again.
func TestOverlappingModeSwitchesRunOnce(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
	savedNamespacesRunner(s)
	s.provider.stored[s.connID].Metadata = core.Map{connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded)}
	for i, want := range []modeReconcileOutcome{modeReconcileDone, modeReconcileUnchanged} {
		outcome, err := s.handler.reconcileMeshsyncDeploymentMode(context.Background(), s.connID, connections.MeshsyncDeploymentModeEmbedded, "test-token", s.userID, s.provider)
		if err != nil || outcome != want {
			t.Fatalf("switch %d: outcome = %v, err = %v, want outcome %v", i+1, outcome, err, want)
		}
	}
}

// Only a switch that is going to run may end the pending retry. If it is
// superseded, or can't tell, MeshSync stays in operator mode and the retry still
// has settings to bring to the cluster.
func TestModeSwitchEndsThePendingRetryOnlyWhenItRuns(t *testing.T) {
	const operator, embedded = connections.MeshsyncDeploymentModeOperator, connections.MeshsyncDeploymentModeEmbedded
	for _, tt := range []struct {
		name        string
		saved       connections.MeshsyncDeploymentMode
		switchTo    connections.MeshsyncDeploymentMode
		readFails   bool
		wantOutcome modeReconcileOutcome
		wantPending bool
	}{
		{name: "superseded by a newer save", saved: operator, switchTo: embedded, wantOutcome: modeReconcileSuperseded, wantPending: true},
		{name: "saved settings can't be read", saved: embedded, switchTo: embedded, readFails: true, wantOutcome: modeReconcileDeferred, wantPending: true},
		{name: "already in that mode", saved: operator, switchTo: operator, wantOutcome: modeReconcileUnchanged, wantPending: true},
		{name: "runs", saved: embedded, switchTo: embedded, wantOutcome: modeReconcileDone},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newTrackedControllersConfigTestSetup(t, operator)
			savedNamespacesRunner(s)
			t.Cleanup(s.machineCtx.StopControllersConfigRetry)
			pending := func(context.Context, logger.Handler, *mesherykube.Client, *controllersconfig.MesheryControllersConfig) (*models.ControllersConfigApplyResult, error) {
				return &models.ControllersConfigApplyResult{Pending: true}, nil
			}
			if _, err := s.machineCtx.ApplyControllersConfig(context.Background(), s.machineCtx.LifecycleContext(), nil, nil, pending); err != nil {
				t.Fatalf("apply: %v", err)
			}
			s.provider.stored[s.connID].Metadata = core.Map{connections.MeshsyncDeploymentModeMetadataKey: string(tt.saved)}
			provider := &failingReadProvider{lockedEventsProvider: s.provider}
			provider.failing.Store(tt.readFails)

			outcome, err := s.handler.reconcileMeshsyncDeploymentMode(context.Background(), s.connID, tt.switchTo, "test-token", s.userID, provider)
			if outcome != tt.wantOutcome || (err != nil) != tt.readFails {
				t.Fatalf("outcome = %v, err = %v, want outcome %v", outcome, err, tt.wantOutcome)
			}
			if got := controllersConfigRetryPending(s.machineCtx); got != tt.wantPending {
				t.Errorf("retry pending = %v, want %v", got, tt.wantPending)
			}
		})
	}
}

// controllersConfigRetryPending reports whether a retry is pending. A retry that
// has been stopped is unregistered before the stop returns.
func controllersConfigRetryPending(m *kubernetes.MachineCtx) bool {
	return !reflect.ValueOf(m).Elem().FieldByName("controllersConfigRetry").IsNil()
}

// waitForBlockedEmbeddedRestart returns once another goroutine waits for its turn
// in RunEmbeddedRestart. It fails the test when overtook is closed first.
func waitForBlockedEmbeddedRestart(t *testing.T, overtook <-chan struct{}) {
	t.Helper()
	buf := make([]byte, 1<<20)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		select {
		case <-overtook:
			t.Error("the second change did not wait for the embedded restart")
			return
		default:
		}
		for _, stack := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			if strings.Contains(stack, "sync.(*Mutex).Lock") && strings.Contains(stack, ".RunEmbeddedRestart(") {
				return
			}
		}
	}
	t.Error("the second change never reached the embedded restart")
}

// heldReadProvider runs afterRead once a connection has been read.
type heldReadProvider struct {
	*lockedEventsProvider
	afterRead func()
}

func (p *heldReadProvider) GetConnectionByID(token string, id core.Uuid) (*connections.Connection, int, error) {
	connection, status, err := p.lockedEventsProvider.GetConnectionByID(token, id)
	p.afterRead()
	return connection, status, err
}

// The response of a save looks the same whether or not the cluster got the
// settings, so a deferred one has to be told by one event.
func TestUpdateConnectionControllersConfig_DeferredSaveEmitsOneEvent(t *testing.T) {
	for _, mode := range []connections.MeshsyncDeploymentMode{connections.MeshsyncDeploymentModeOperator, connections.MeshsyncDeploymentModeEmbedded} {
		for state, defers := range map[string]func(*trackedControllersConfigTestSetup){
			"disconnected": func(s *trackedControllersConfigTestSetup) { s.machineCtx.SetDisconnected(true) },
			"not tracked": func(s *trackedControllersConfigTestSetup) {
				s.handler.ConnectionToStateMachineInstanceTracker = &machines.ConnectionToStateMachineInstanceTracker{}
			},
		} {
			for change, body := range map[string]string{
				"settings":           `{"meshsync":{"outputNamespaces":["default"]}}`,
				"mode to embedded":   `{"operator":{"deploymentMode":"embedded"}}`,
				"mode to operator":   `{"operator":{"deploymentMode":"operator"}}`,
				"override withdrawn": `{}`,
			} {
				t.Run(string(mode)+"/"+state+"/"+change, func(t *testing.T) {
					s := newTrackedControllersConfigTestSetup(t, mode)
					defers(s)
					rec := putConnectionConfig(s.handler, s.provider, s.connID.String(), body)
					if rec.Code != http.StatusOK {
						t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
					}
					requireDeferredEvent(t, s.provider.snapshot())
				})
			}
		}
	}
}

func requireDeferredEvent(t *testing.T, persisted []events.Event) {
	t.Helper()
	if len(persisted) != 1 || persisted[0].Severity != events.Informational || !strings.Contains(persisted[0].Description, "saved for connection test-cluster") || !strings.Contains(persisted[0].Description, "next connects") {
		t.Fatalf("events = %+v, want only the deferred save", persisted)
	}
}

func TestApplyControllersConfigToConnection_EmbeddedConcurrentDisconnectSerialization(t *testing.T) {
	for i := 0; i < 20; i++ {
		s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)
		s.ctrlHelper.AddMeshsyncDataHandlers(context.Background(), s.k8sCtx, s.userID, *s.handler.SystemID, s.provider)
		if s.ctrlHelper.GetMeshSyncDataHandlersForEachContext() == nil {
			t.Fatal("precondition: expected initial embedded MeshSync data handler")
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)

		go func() {
			defer wg.Done()
			<-start
			s.handler.applyControllersConfigToConnection(
				context.Background(),
				s.connID,
				s.provider.stored[s.connID].Metadata,
				"test-token",
				s.userID,
				s.provider,
				s.newEventBuilder(),
			)
		}()

		go func() {
			defer wg.Done()
			<-start
			if _, _, err := (&kubernetes.DisconnectAction{}).Execute(context.Background(), s.machineCtx, nil); err != nil {
				t.Errorf("DisconnectAction failed: %v", err)
			}
		}()

		close(start)
		wg.Wait()

		deadline := time.Now().Add(2 * time.Second)
		for s.ctrlHelper.GetMeshSyncDataHandlersForEachContext() != nil && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if got := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext(); got != nil {
			t.Fatalf("iteration %d: MeshSync data handler remained attached after disconnect: %v", i, got)
		}

		eventsBefore := len(s.provider.snapshot())
		s.handler.applyControllersConfigToConnection(
			context.Background(),
			s.connID,
			s.provider.stored[s.connID].Metadata,
			"test-token",
			s.userID,
			s.provider,
			s.newEventBuilder(),
		)
		if got := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext(); got != nil {
			t.Fatalf("iteration %d: handler reattached after disconnect completed", i)
		}
		if err := s.ctrlHelper.ResyncMeshsync(context.Background()); err == nil {
			t.Fatalf("iteration %d: expected ResyncMeshsync error after disconnect", i)
		}
		if eventsAfter := len(s.provider.snapshot()); eventsAfter != eventsBefore {
			t.Fatalf("iteration %d: disconnected reapply emitted %d unexpected event(s)", i, eventsAfter-eventsBefore)
		}
	}
}

func TestApplyControllersConfigToConnection_OperatorUsesSnapshotUnderConcurrentRefresh(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
	s.machineCtx.OperatorTracker = models.NewOperatorTracker(true)

	type appliedClusterTarget struct {
		host        string
		bearerToken string
	}
	wantA := appliedClusterTarget{host: "https://127.0.0.1:1", bearerToken: "token-a"}
	wantB := appliedClusterTarget{host: "https://127.0.0.2:1", bearerToken: "token-b"}

	var (
		observedMu sync.Mutex
		observed   []appliedClusterTarget
	)
	s.handler.applyControllersConfigToCluster = func(
		_ context.Context,
		_ logger.Handler,
		kubeClient *mesherykube.Client,
		_ *controllersconfig.MesheryControllersConfig,
	) (*models.ControllersConfigApplyResult, error) {
		if kubeClient == nil {
			t.Error("applyControllersConfigToCluster received nil kubeClient")
			return &models.ControllersConfigApplyResult{}, nil
		}
		observedMu.Lock()
		observed = append(observed, appliedClusterTarget{
			host:        kubeClient.RestConfig.Host,
			bearerToken: kubeClient.RestConfig.BearerToken,
		})
		observedMu.Unlock()
		return &models.ControllersConfigApplyResult{}, nil
	}

	ctxA := models.K8sContext{
		ID:           s.k8sCtx.ID,
		Name:         s.k8sCtx.Name,
		ConnectionID: s.k8sCtx.ConnectionID,
		Server:       wantA.host,
		Cluster:      map[string]interface{}{"name": "test-cluster", "cluster": map[string]interface{}{"server": wantA.host}},
		Auth:         map[string]interface{}{"name": "test-user", "user": map[string]interface{}{"token": wantA.bearerToken}},
	}
	ctxB := models.K8sContext{
		ID:           s.k8sCtx.ID,
		Name:         s.k8sCtx.Name,
		ConnectionID: s.k8sCtx.ConnectionID,
		Server:       wantB.host,
		Cluster:      map[string]interface{}{"name": "test-cluster", "cluster": map[string]interface{}{"server": wantB.host}},
		Auth:         map[string]interface{}{"name": "test-user", "user": map[string]interface{}{"token": wantB.bearerToken}},
	}
	if _, err := s.machineCtx.RefreshK8sContext(ctxA, events.NewEvent(), s.handler.log); err != nil {
		t.Fatalf("initial RefreshK8sContext failed: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 30; i++ {
			target := ctxA
			if i%2 == 0 {
				target = ctxB
			}
			if _, err := s.machineCtx.RefreshK8sContext(target, events.NewEvent(), s.handler.log); err != nil {
				t.Errorf("RefreshK8sContext failed: %v", err)
				return
			}
		}
	}()

	const applyCount = 10
	for i := 0; i < applyCount; i++ {
		s.handler.applyControllersConfigToConnection(
			context.Background(),
			s.connID,
			s.provider.stored[s.connID].Metadata,
			"test-token",
			s.userID,
			s.provider,
			s.newEventBuilder(),
		)
	}
	<-done

	observedMu.Lock()
	gotTargets := append([]appliedClusterTarget(nil), observed...)
	observedMu.Unlock()

	if len(gotTargets) != applyCount {
		t.Fatalf("applyControllersConfigToCluster invocations = %d, want %d", len(gotTargets), applyCount)
	}
	for i, got := range gotTargets {
		if got != wantA && got != wantB {
			t.Fatalf("invocation %d received inconsistent RestConfig snapshot %+v (want %+v or %+v)", i, got, wantA, wantB)
		}
	}

	persisted := s.provider.snapshot()
	if len(persisted) != applyCount {
		t.Fatalf("persisted events = %d, want %d: %+v", len(persisted), applyCount, persisted)
	}
	for i, ev := range persisted {
		if ev.Severity != events.Informational || ev.Description != "Controllers configuration applied to the cluster." {
			t.Fatalf("event %d = (severity=%s, description=%q), want informational cluster-apply event", i, ev.Severity, ev.Description)
		}
	}
}

func TestApplyControllersConfigToConnection_OperatorSuppressesSuccessAfterDisconnect(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)

	applyStarted := make(chan struct{})
	resumeApply := make(chan struct{})
	applyDone := make(chan struct{})

	s.handler.applyControllersConfigToCluster = func(
		ctx context.Context,
		_ logger.Handler,
		_ *mesherykube.Client,
		_ *controllersconfig.MesheryControllersConfig,
	) (*models.ControllersConfigApplyResult, error) {
		close(applyStarted)
		<-resumeApply
		return &models.ControllersConfigApplyResult{}, nil
	}

	go func() {
		defer close(applyDone)
		s.handler.applyControllersConfigToConnection(
			context.Background(),
			s.connID,
			s.provider.stored[s.connID].Metadata,
			"test-token",
			s.userID,
			s.provider,
			s.newEventBuilder(),
		)
	}()

	select {
	case <-applyStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for operator cluster apply to start")
	}

	if _, _, err := (&kubernetes.DisconnectAction{}).Execute(context.Background(), s.machineCtx, nil); err != nil {
		close(resumeApply)
		t.Fatalf("DisconnectAction failed: %v", err)
	}

	close(resumeApply)

	select {
	case <-applyDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for operator cluster apply to finish")
	}

	for _, ev := range s.provider.snapshot() {
		if ev.Description == "Controllers configuration applied to the cluster." {
			t.Fatalf("unexpected cluster-apply success event after disconnect: %+v", ev)
		}
	}
}

func TestApplyControllersConfigToConnection_OperatorSkipsDisconnectedAndSuppressesEvent(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
	s.machineCtx.SetDisconnected(true)

	s.handler.applyControllersConfigToConnection(
		context.Background(),
		s.connID,
		s.provider.stored[s.connID].Metadata,
		"test-token",
		s.userID,
		s.provider,
		s.newEventBuilder(),
	)

	if handlers := s.ctrlHelper.GetControllerHandlersForEachContext(); len(handlers) != 0 {
		t.Fatalf("expected no controller handlers attached on disconnected operator apply, got %d", len(handlers))
	}
	if persisted := s.provider.snapshot(); len(persisted) != 0 {
		t.Fatalf("expected no operator apply events when disconnected, got %+v", persisted)
	}
}

func TestModeReconciliation_DisconnectedDoesNotAttachMeshsyncHandler(t *testing.T) {
	t.Run("reconcileMeshsyncDeploymentMode", func(t *testing.T) {
		s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
		s.machineCtx.SetDisconnected(true)

		outcome, err := s.handler.reconcileMeshsyncDeploymentMode(
			context.Background(),
			s.connID,
			connections.MeshsyncDeploymentModeEmbedded,
			"test-token",
			s.userID,
			s.provider,
		)
		if err != nil {
			t.Fatalf("unexpected error for disconnected mode reconcile: %v", err)
		}
		if outcome != modeReconcileDeferred {
			t.Fatal("expected disconnected mode reconciliation to be skipped")
		}

		if got := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext(); got != nil {
			t.Fatalf("expected no MeshSync data handler when disconnected, got %v", got)
		}
		if err := s.ctrlHelper.ResyncMeshsync(context.Background()); err == nil {
			t.Fatal("expected ResyncMeshsync to fail when disconnected reconcile skipped")
		}
	})

	t.Run("reapplyControllersConfigToTrackedConnections", func(t *testing.T) {
		s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
		s.machineCtx.SetDisconnected(true)

		// Change server-wide default deployment mode to embedded so
		// reconcileInheritedDeploymentMode triggers reconcileMeshsyncDeploymentMode.
		embeddedMode := controllersconfig.MesheryOperatorConfigDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
		defaults := &controllersconfig.MesheryControllersConfig{
			Operator: &controllersconfig.MesheryOperatorConfig{DeploymentMode: &embeddedMode},
		}
		if err := models.SaveControllersConfigDefaults(s.handler.dbHandler, defaults); err != nil {
			t.Fatalf("failed to save server defaults: %v", err)
		}
		// Seed connection without explicit override so it inherits the server default.
		s.provider.stored[s.connID].Metadata = core.Map{
			connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeOperator),
		}

		s.handler.reapplyControllersConfigToTrackedConnections("test-token", s.userID, s.provider)

		if got := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext(); got != nil {
			t.Fatalf("expected reapply not to attach MeshSync handler for disconnected connection, got %v", got)
		}
		if err := s.ctrlHelper.ResyncMeshsync(context.Background()); err == nil {
			t.Fatal("expected ResyncMeshsync to fail when disconnected")
		}
		if persisted := s.provider.snapshot(); len(persisted) != 0 {
			t.Fatalf("expected no events for disconnected reapply, got %+v", persisted)
		}
	})

	t.Run("UpdateConnectionControllersConfig mode change", func(t *testing.T) {
		s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
		s.machineCtx.SetDisconnected(true)

		rec := putConnectionConfig(s.handler, s.provider, s.connID.String(), `{"operator":{"deploymentMode":"embedded"}}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}

		if got := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext(); got != nil {
			t.Fatalf("expected UpdateConnectionControllersConfig mode switch not to attach MeshSync handler when disconnected, got %v", got)
		}
		if err := s.ctrlHelper.ResyncMeshsync(context.Background()); err == nil {
			t.Fatal("expected ResyncMeshsync to fail when disconnected")
		}
		requireDeferredEvent(t, s.provider.snapshot())
	})

	t.Run("concurrent disconnect during mode reconciliation", func(t *testing.T) {
		for i := 0; i < 20; i++ {
			s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeOperator)
			s.provider.stored[s.connID].Metadata[connections.MeshsyncDeploymentModeMetadataKey] = string(connections.MeshsyncDeploymentModeEmbedded)

			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)

			go func() {
				defer wg.Done()
				<-start
				if _, err := s.handler.reconcileMeshsyncDeploymentMode(
					context.Background(),
					s.connID,
					connections.MeshsyncDeploymentModeEmbedded,
					"test-token",
					s.userID,
					s.provider,
				); err != nil {
					t.Errorf("reconcileMeshsyncDeploymentMode failed: %v", err)
				}
			}()

			go func() {
				defer wg.Done()
				<-start
				if _, _, err := (&kubernetes.DisconnectAction{}).Execute(context.Background(), s.machineCtx, nil); err != nil {
					t.Errorf("DisconnectAction failed: %v", err)
				}
			}()

			close(start)
			wg.Wait()

			deadline := time.Now().Add(2 * time.Second)
			for s.ctrlHelper.GetMeshSyncDataHandlersForEachContext() != nil && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if got := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext(); got != nil {
				t.Fatalf("iteration %d: MeshSync data handler remained attached after concurrent disconnect: %v", i, got)
			}
		}
	})
}

// When the embedded restart cannot start because the prior run is still
// exiting, applyControllersConfigToConnection must not announce that MeshSync
// was restarted. The restart is deferred, and the helper attaches the
// replacement on its own once the prior run has exited.
func TestApplyControllersConfigToConnection_EmbeddedRestartDeferredBehindSlowExitSuppressesEvent(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)

	var mu sync.Mutex
	runs := 0
	releaseRun1 := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseRun1) }) }
	t.Cleanup(release)
	s.ctrlHelper.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		mu.Lock()
		runs++
		n := runs
		mu.Unlock()
		<-ctx.Done()
		if n == 1 {
			// Outlive the helper's stop wait, like a run that is slow to wind down.
			<-releaseRun1
		}
		return nil
	})
	runCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return runs
	}

	s.ctrlHelper.AddMeshsyncDataHandlers(context.Background(), s.k8sCtx, s.userID, *s.handler.SystemID, s.provider)
	if s.ctrlHelper.GetMeshSyncDataHandlersForEachContext() == nil {
		t.Fatal("precondition: expected initial embedded MeshSync data handler to be attached")
	}

	s.handler.applyControllersConfigToConnection(
		context.Background(),
		s.connID,
		s.provider.stored[s.connID].Metadata,
		"test-token",
		s.userID,
		s.provider,
		s.newEventBuilder(),
	)

	if got := s.ctrlHelper.GetMeshSyncDataHandlersForEachContext(); got != nil {
		t.Fatalf("expected no handler while the prior run is still exiting, got %v", got)
	}
	if persisted := s.provider.snapshot(); len(persisted) != 0 {
		t.Fatalf("expected no apply event when the restart was deferred, got %+v", persisted)
	}

	release()
	deadline := time.Now().Add(2 * time.Second)
	for s.ctrlHelper.GetMeshSyncDataHandlersForEachContext() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if s.ctrlHelper.GetMeshSyncDataHandlersForEachContext() == nil {
		t.Fatal("expected the deferred restart to attach a handler once the prior run exited")
	}
	if got := runCount(); got != 2 {
		t.Fatalf("expected the redrive to start run 2, got %d runs", got)
	}
}

// TestUpdateConnectionControllersConfig_ModeChangeBeforeConnectionIsTracked pins
// that changing the mode right after a server restart, when no state machine
// tracks the connection yet, saves the mode and answers with the new document.
func TestUpdateConnectionControllersConfig_ModeChangeBeforeConnectionIsTracked(t *testing.T) {
	h, provider := newControllersConfigTestHandler(t)
	h.ConnectionToStateMachineInstanceTracker = &machines.ConnectionToStateMachineInstanceTracker{}
	connID := seedKubernetesConnection(provider, nil)

	rec := putConnectionConfig(h, provider, connID.String(), `{"operator":{"deploymentMode":"embedded"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	if got := decodeLayered(t, rec).Effective.Operator; got == nil || got.DeploymentMode == nil || string(*got.DeploymentMode) != "embedded" {
		t.Fatalf("effective operator config = %+v, want embedded mode", got)
	}
	if mode := connections.MeshsyncDeploymentModeFromMetadata(provider.stored[connID].Metadata); mode != connections.MeshsyncDeploymentModeEmbedded {
		t.Errorf("saved mode = %q, want embedded", mode)
	}
	for _, event := range provider.events {
		if event.Severity == events.Error {
			t.Errorf("unexpected error event: %s", event.Description)
		}
	}
}

func TestStoppedEmbeddedMeshSyncIsStartedAgain(t *testing.T) {
	embedded := schemasConnection.ConnectionActionRequestMode(connections.MeshsyncDeploymentModeEmbedded)
	switches := map[string]func(*trackedControllersConfigTestSetup){
		"setMeshsyncMode action": func(s *trackedControllersConfigTestSetup) {
			s.handler.setMeshsyncDeploymentModeAction(httptest.NewRecorder(), withToken(httptest.NewRequest(http.MethodPost, "/", nil)), s.connID, schemasConnection.ConnectionActionRequest{Mode: &embedded}, testUser(), s.provider)
		},
		"controllers config PUT": func(s *trackedControllersConfigTestSetup) {
			putConnectionConfig(s.handler, s.provider, s.connID.String(), `{"operator":{"deploymentMode":"embedded"}}`)
		},
	}
	for name, switchMode := range switches {
		t.Run(name, func(t *testing.T) {
			s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)
			var runs atomic.Int32
			s.ctrlHelper.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
				if runs.Add(1) == 1 {
					return errors.New("first run exits")
				}
				<-ctx.Done()
				return nil
			})
			s.ctrlHelper.AddMeshsyncDataHandlers(context.Background(), s.k8sCtx, s.userID, *s.handler.SystemID, s.provider)
			for deadline := time.Now().Add(10 * time.Second); !s.ctrlHelper.EmbeddedMeshsyncStopped(); time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the first run did not exit")
				}
			}

			switchMode(s)

			for deadline := time.Now().Add(10 * time.Second); runs.Load() < 2 || s.ctrlHelper.EmbeddedMeshsyncStopped(); time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("embedded MeshSync was not started again, runs = %d", runs.Load())
				}
			}
		})
	}
}

func TestEmbeddedSaveBeforeFirstSetupStaysPending(t *testing.T) {
	s := newTrackedControllersConfigTestSetup(t, connections.MeshsyncDeploymentModeEmbedded)
	s.ctrlHelper.SetMeshsyncDeploymentMode("")

	deferred := s.handler.applyControllersConfigToConnection(context.Background(), s.connID, s.provider.stored[s.connID].Metadata, "test-token", s.userID, s.provider, s.newEventBuilder())

	if !deferred {
		t.Error("the save was reported as applied before MeshSync was set up")
	}
	if s.ctrlHelper.GetMeshSyncDataHandlersForEachContext() != nil {
		t.Error("MeshSync was attached before the first setup")
	}
}
