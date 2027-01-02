package apicontract

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/router"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/meshkit/utils/events"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/category"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/subcategory"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	"github.com/meshery/schemas/models/v1beta2/organization"
	"github.com/meshery/schemas/models/v1beta3/component"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"github.com/meshery/schemas/models/v1beta3/workspace"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

const providerCookie = "meshery-provider"

// TestMain blocks outbound connections, so that responses depend on the seeded
// data alone. The version endpoint, for one, looks up the latest release on
// GitHub.
func TestMain(m *testing.M) {
	http.DefaultTransport.(*http.Transport).DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("outbound connections are blocked in the API contract tests")
	}
	os.Exit(m.Run())
}

// harness serves the real router and handlers, backed by a seeded local
// provider. It listens on a loopback port instead of using a ResponseRecorder
// because net/http itself decides part of the response, such as the content
// type when a handler sets none.
type harness struct {
	server *httptest.Server
	// ids maps the tokens used in contractCase.target, such as
	// {environmentId}, to the ids of the seeded records.
	ids map[string]string
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	log, err := logger.New("apicontract", logger.Options{Output: io.Discard, ErrorOutput: io.Discard})
	require.NoError(t, err)

	db, err := database.New(database.Options{
		Engine:   database.SQLITE,
		Filename: filepath.Join(t.TempDir(), "mesherydb.sql"),
		Logger:   log,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.DBClose() })
	require.NoError(t, models.AutoMigrateSystemTables(&db))

	registryManager, err := registry.NewRegistryManager(&db)
	require.NoError(t, err)

	provider := newLocalProvider(t, &db, log)
	providers := map[string]models.Provider{provider.Name(): provider}
	config := &models.HandlerConfig{
		Providers:              providers,
		ProviderCookieName:     providerCookie,
		ProviderCookieDuration: time.Hour,
		ProviderTracker:        models.NewProviderTracker(providers, log),
		AdapterTracker:         helpers.NewAdaptersTracker(nil),
		KubeConfigFolder:       t.TempDir(),
		EventBroadcaster:       models.NewBroadcaster("Events"),
		SystemEventPersister:   &models.EventsPersister{DB: &db, Log: log},
		K8scontextChannel:      models.NewContextHelper(),
		OperatorTracker:        models.NewOperatorTracker(true),
	}

	// main sets these before it builds the handlers.
	instanceID := core.Uuid(uuid.Must(uuid.NewV4()))
	viper.Set("INSTANCE_ID", &instanceID)
	viper.Set("BUILD", "v1.0.0")
	viper.Set("COMMITSHA", "0000000")
	viper.Set("RELEASE_CHANNEL", "stable")

	handler := handlers.NewHandlerInstance(
		config,
		make(chan struct{}, 10),
		log,
		nil,
		models.NewComponentsRegistrationHelper(log),
		nil,
		&db,
		events.NewEventStreamer(),
		registryManager,
		"",
		&machines.ConnectionToStateMachineInstanceTracker{
			ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{},
		},
		connections.MeshsyncDeploymentModeDefault,
	)
	r := router.NewRouter(context.Background(), handler, 0, http.NotFoundHandler(), http.NotFoundHandler(), router.WithLogger(log))

	seedRegistry(t, registryManager)
	server := httptest.NewServer(r.S)
	t.Cleanup(server.Close)
	server.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &harness{server: server, ids: seedProvider(t, provider)}
}

func newLocalProvider(t *testing.T, db *database.Handler, log logger.Handler) *models.DefaultLocalProvider {
	t.Helper()

	preferences, err := models.NewMapPreferencePersister()
	require.NoError(t, err)

	provider := &models.DefaultLocalProvider{
		MapPreferencePersister:          preferences,
		UserCapabilitiesPersister:       &models.UserCapabilitiesPersister{DB: db},
		ResultPersister:                 &models.MesheryResultsPersister{DB: db},
		SmiResultPersister:              &models.SMIResultsPersister{DB: db},
		TestProfilesPersister:           &models.TestProfilesPersister{DB: db},
		PerformanceProfilesPersister:    &models.PerformanceProfilePersister{DB: db},
		MesheryPatternPersister:         &models.MesheryPatternPersister{DB: db},
		MesheryFilterPersister:          &models.MesheryFilterPersister{DB: db},
		MesheryApplicationPersister:     &models.MesheryApplicationPersister{DB: db},
		MesheryPatternResourcePersister: &models.PatternResourcePersister{DB: db},
		MesheryK8sContextPersister:      &models.MesheryK8sContextPersister{DB: db},
		OrganizationPersister:           &models.OrganizationPersister{DB: db},
		ConnectionPersister:             &models.ConnectionPersister{DB: db},
		EnvironmentPersister:            &models.EnvironmentPersister{DB: db},
		WorkspacePersister:              &models.WorkspacePersister{DB: db},
		KeyPersister:                    &models.KeyPersister{DB: db},
		EventsPersister:                 &models.EventsPersister{DB: db, Log: log},
		GenericPersister:                db,
		Log:                             log,
	}
	provider.Initialize()
	return provider
}

// seedRegistry registers one model with a component, a relationship and a
// connection definition. They are filled in like the definitions under models/
// so that the baseline records what the server does, not gaps in the seed.
func seedRegistry(t *testing.T, rm *registry.RegistryManager) {
	t.Helper()

	host := connection.Connection{
		Kind: "github", Name: "Github", ConnectionType: "registry", Status: connection.ConnectionStatusDiscovered,
	}
	model := &modelv1beta2.ModelDefinition{
		ID:            uuid.Must(uuid.NewV4()),
		SchemaVersion: "models.meshery.io/v1beta1",
		Version:       "v1.0.0",
		Name:          "kubernetes",
		DisplayName:   "Kubernetes",
		Description:   "Container orchestration",
		Status:        modelv1beta2.Enabled,
		SubCategory:   subcategory.SchedulingOrchestration,
		Metadata:      &modelv1beta2.ModelDefinition_Metadata{SvgColor: "<svg/>", SvgWhite: "<svg/>"},
		Model:         modelv1beta2.Model{Version: "v1.30.0"},
		Category:      category.CategoryDefinition{Name: "Orchestration & Management"},
	}

	_, _, err := rm.RegisterEntity(host, model)
	require.NoError(t, err)

	shape := core.Hexagon
	componentStatus := component.ComponentDefinitionStatus("enabled")
	pod := &component.ComponentDefinition{
		ID:            uuid.Must(uuid.NewV4()),
		SchemaVersion: "components.meshery.io/v1beta1",
		Version:       "v1.0.0",
		DisplayName:   "Pod",
		Description:   "The smallest deployable unit",
		Format:        component.JSON,
		Status:        &componentStatus,
		Styles:        &core.ComponentStyles{PrimaryColor: "#326CE5", Shape: &shape},
		Component:     component.Component{Kind: "Pod", Version: "v1", Schema: `{"type":"object"}`},
		Model:         model,
	}
	_, _, err = rm.RegisterEntity(host, pod)
	require.NoError(t, err)

	// Registering a connection starts from the component named after its kind.
	registration := *pod
	registration.ID = uuid.Must(uuid.NewV4())
	registration.DisplayName = "PrometheusConnection"
	registration.Component.Kind = "PrometheusConnection"
	_, _, err = rm.RegisterEntity(host, &registration)
	require.NoError(t, err)

	relationshipStatus := relationship.RelationshipDefinitionStatus("enabled")
	_, _, err = rm.RegisterEntity(host, &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		SchemaVersion:    "relationships.meshery.io/v1alpha3",
		Version:          "v1.0.0",
		Kind:             "edge",
		RelationshipType: "non-binding",
		SubType:          "mount",
		Status:           &relationshipStatus,
		ModelId:          pod.ModelID,
		Model: modelv1beta1.ModelReference{
			Name:  model.Name,
			Model: modelv1beta1.Model{Version: model.Model.Version},
		},
	})
	require.NoError(t, err)

	definition := &connection.ConnectionDefinition{
		Name: "Kubernetes", Kind: "kubernetes", ConnectionType: "platform", SubType: "orchestration",
		Status:         connection.ConnectionStatusDiscovered,
		ModelReference: &modelv1beta1.ModelReference{Name: model.Name, Version: "v1.0.0"},
	}
	definition.ID, err = definition.GenerateID()
	require.NoError(t, err)
	_, _, err = rm.RegisterEntity(host, definition)
	require.NoError(t, err)
}

// seedProvider stores one record of each kind the cases read, plus disposable
// ones for the cases that delete.
func seedProvider(t *testing.T, provider *models.DefaultLocalProvider) map[string]string {
	t.Helper()

	orgID := core.Uuid(uuid.Must(uuid.NewV4()))
	_, err := provider.OrganizationPersister.SaveOrganization(&organization.Organization{
		ID: orgID, Name: "Contract Org", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})
	require.NoError(t, err)
	_, err = provider.SaveUsersKey("", []models.Key{{
		ID: uuid.Must(uuid.NewV4()), Function: "View", Category: "Workspaces", Subcategory: "Access",
	}})
	require.NoError(t, err)

	saveEnvironment := func(name string) string {
		raw, err := provider.SaveEnvironment(nil, &environment.EnvironmentPayload{Name: name, OrgID: orgID}, "", true)
		return savedID(t, raw, err)
	}
	saveWorkspace := func(name string) string {
		raw, err := provider.SaveWorkspace(nil, &workspace.WorkspacePayload{Name: name, OrganizationID: orgID}, "", true)
		return savedID(t, raw, err)
	}
	ids := map[string]string{
		"orgId":                   orgID.String(),
		"userId":                  models.LocalProviderUserID.String(),
		"environmentId":           saveEnvironment("staging"),
		"disposableEnvironmentId": saveEnvironment("disposable"),
		"workspaceId":             saveWorkspace("platform"),
		"disposableWorkspaceId":   saveWorkspace("disposable"),
		// unknownId is well formed but never stored.
		"unknownId": "99999999-9999-4999-8999-999999999999",
	}

	conn, err := provider.SaveConnection(&connections.ConnectionPayload{
		Name: "prometheus", Kind: "prometheus", Type: "telemetry", SubType: "metrics",
		Status: connections.REGISTERED, MetaData: map[string]any{"url": "http://prometheus.invalid"},
	}, "", true)
	require.NoError(t, err)
	ids["connectionId"] = conn.ID.String()

	credential, err := provider.SaveUserCredential("", &models.Credential{
		Name: "prometheus-token", Type: "token", UserId: models.LocalProviderUserID, Secret: core.Map{"token": "example"},
	})
	require.NoError(t, err)
	ids["credentialId"] = credential.ID.String()

	raw, err := provider.SavePerformanceProfile("", &models.PerformanceProfile{
		Name: "baseline", LoadGenerators: []string{"fortio"}, Endpoints: []string{"http://example.invalid"},
		Duration: "30s", ConcurrentRequest: 1,
	})
	ids["performanceProfileId"] = savedID(t, raw, err)

	raw, err = provider.SaveMesheryPattern("", &models.MesheryPattern{
		Name:        "web app",
		PatternFile: "name: web app\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents: []\nrelationships: []\n",
	})
	require.NoError(t, err)
	var designs []struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(raw, &designs))
	require.Len(t, designs, 1)
	_, err = provider.AddDesignToWorkspace(nil, ids["workspaceId"], designs[0].ID)
	require.NoError(t, err)

	_, err = provider.AddEnvironmentToWorkspace(nil, ids["workspaceId"], ids["environmentId"])
	require.NoError(t, err)
	_, err = provider.AddConnectionToEnvironment(nil, ids["environmentId"], ids["connectionId"])
	require.NoError(t, err)
	return ids
}

func savedID(t *testing.T, raw []byte, err error) string {
	t.Helper()
	require.NoError(t, err)
	var saved struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(raw, &saved))
	require.NotEmpty(t, saved.ID, "saved record has no id: %s", raw)
	return saved.ID
}

// response is what a client received.
type response struct {
	status int
	header http.Header
	body   []byte
}

// do sends the request for a case as a client that chose the local provider.
func (h *harness) do(t *testing.T, c contractCase) (*http.Request, response) {
	t.Helper()

	fill := func(s string) string {
		for token, id := range h.ids {
			s = strings.ReplaceAll(s, "{"+token+"}", id)
		}
		return s
	}
	req, err := http.NewRequest(c.method, h.server.URL+fill(c.target), strings.NewReader(fill(c.body)))
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{Name: providerCookie, Value: models.LocalProviderName})
	if c.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := h.server.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return req, response{status: resp.StatusCode, header: resp.Header, body: body}
}
