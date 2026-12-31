package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
)

// sweepFailingProvider answers each call these handlers make with err, as a
// remote provider does when the backend refuses it.
type sweepFailingProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *sweepFailingProvider) SaveConnection(_ *connections.ConnectionPayload, _ string, _ bool) (*connections.Connection, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) GetConnections(_ *http.Request, _ string, _, _ int, _, _ string, _ string, _, _, _ []string, _ string) (*connections.ConnectionPage, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) GetK8sContexts(_, _, _, _, _ string, _ string, _ bool) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) SaveUserCredential(_ string, _ *models.Credential) (*models.Credential, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) GetUserCredentials(_ *http.Request, _ string, _, _ int, _, _ string) (*models.CredentialsPage, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) GetEventTypes(_ string, _ core.Uuid, _ core.Uuid) (models.EventTypesResponse, error) {
	return models.EventTypesResponse{}, p.err
}

func (p *sweepFailingProvider) BulkUpdateEventStatus(_ string, _ []*core.Uuid, _ string) error {
	return p.err
}

func (p *sweepFailingProvider) BulkDeleteEvent(_ string, _ []*core.Uuid) error {
	return p.err
}

func (p *sweepFailingProvider) DeleteEvent(_ string, _ core.Uuid) error {
	return p.err
}

func (p *sweepFailingProvider) PersistClientEvent(_ events.Event, _ string) (models.PersistedEvent, error) {
	return models.PersistedEvent{}, p.err
}

func (p *sweepFailingProvider) SMPTestConfigStore(_ *http.Request, _ *perfprofile.PerformanceTestConfig) (string, error) {
	return "", p.err
}

func (p *sweepFailingProvider) SMPTestConfigGet(_ *http.Request, _ string) (*perfprofile.PerformanceTestConfig, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) SMPTestConfigFetch(_ *http.Request, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) SaveMesheryFilter(_ string, _ *models.MesheryFilter) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) RemoteFilterFile(_ *http.Request, _, _ string, _ bool, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) GetMesheryFilters(_, _, _, _, _ string, _ []string) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) GetCatalogMesheryFilters(_ string, _, _, _, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) GetMesheryPatterns(_, _, _, _, _ string, _ string, _ []string, _ string, _ []string) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) GetCatalogMesheryPatterns(_ string, _, _, _, _ string, _ string, _, _, _, _, _, _, _ []string) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) DeleteMesheryPatterns(_ *http.Request, _ models.MesheryPatternDeleteRequestBody) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) GetCredentialByID(_ string, _ core.Uuid) (*models.Credential, int, error) {
	return nil, httputil.StatusForProviderError(p.err, http.StatusInternalServerError), p.err
}

func (p *sweepFailingProvider) UpdateUserCredential(_ *http.Request, _ *models.Credential) (*models.Credential, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) DeleteUserCredential(_ *http.Request, _ core.Uuid) (*models.Credential, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) SMPTestConfigDelete(_ *http.Request, _ string) error {
	return p.err
}

func (p *sweepFailingProvider) GetMesheryFilterFile(_ *http.Request, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) GetMesheryFilter(_ *http.Request, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) DeleteMesheryFilter(_ *http.Request, _ string) ([]byte, error) {
	return nil, p.err
}

func (p *sweepFailingProvider) DeleteMesheryPattern(_ *http.Request, _ string) ([]byte, error) {
	return nil, p.err
}

// TestRemoteHandlers_AnswerWithProviderStatus pins that each handler answers a failed
// provider call with the provider's status and Retry-After. They answered
// every failure with 500, and the MeshKit error each writes keeps only the
// error text, so a 429 also lost its delay. An error with no provider status,
// such as the local provider's, still answers 500.
func TestRemoteHandlers_AnswerWithProviderStatus(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: t.TempDir() + "/status.db"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(events.Event{}); err != nil {
		t.Fatal(err)
	}
	systemID, userID := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	h := &Handler{config: &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("Events")}, log: log, SystemID: &systemID}
	base := &models.DefaultLocalProvider{EventsPersister: &models.EventsPersister{DB: &db}, GenericPersister: &db}

	type handlerFunc func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider)
	id := uuid.Must(uuid.NewV4()).String()
	perfTest := `{"name":"t","duration":"10s","clients":[{"protocol":"http","loadGenerator":"fortio","endpointUrls":["http://example.com"]}]}`
	clientEvent := `{"actedUpon":"` + id + `","action":"test","category":"test","severity":"informational","description":"d"}`
	routes := []struct {
		name   string
		method string
		path   string
		body   string
		vars   map[string]string
		fn     handlerFunc
	}{
		{"save connection", http.MethodPost, "/api/integrations/connections", `{"name":"c","kind":"prometheus","type":"telemetry","subType":"monitoring","status":"connected"}`, nil, h.SaveConnection},
		{"list connections", http.MethodGet, "/api/integrations/connections?page=0&pagesize=10", "", nil, h.GetConnections},
		{"list connections by kind", http.MethodGet, "/api/integrations/connections/kubernetes?page=0&pagesize=10", "", map[string]string{"connectionKind": "kubernetes"}, h.GetConnectionsByKind},
		{"list kubernetes contexts", http.MethodGet, "/api/system/kubernetes/contexts?page=0&pagesize=10", "", nil, h.GetAllContexts},
		{"save credential", http.MethodPost, "/api/integrations/credentials", `{"name":"c","type":"prometheus"}`, nil, h.SaveUserCredential},
		{"list credentials", http.MethodGet, "/api/integrations/credentials?page=0&pagesize=10", "", nil, h.GetUserCredentials},
		{"event types", http.MethodGet, "/api/v2/events/types", "", nil, h.GetEventTypes},
		{"bulk update events", http.MethodPut, "/api/events/status/bulk", `{"status":"read","ids":["` + id + `"]}`, nil, h.BulkUpdateEventStatus},
		{"bulk delete events", http.MethodDelete, "/api/events/bulk", `{"ids":["` + id + `"]}`, nil, h.BulkDeleteEvent},
		{"delete event", http.MethodDelete, "/api/events/" + id, "", map[string]string{"id": id}, h.DeleteEvent},
		{"client event", http.MethodPost, "/api/events", clientEvent, nil, h.ClientEventHandler},
		{"store test preference", http.MethodPost, "/api/user/prefs/perf", perfTest, nil, h.UserTestPreferenceStore},
		{"list test preferences", http.MethodGet, "/api/user/prefs/perf?page=0&pagesize=10", "", nil, h.UserTestPreferenceGet},
		{"get test preference", http.MethodGet, "/api/user/prefs/perf?uuid=" + id, "", nil, h.UserTestPreferenceGet},
		{"save filter", http.MethodPost, "/api/filter", `{"filterData":{"name":"f"},"save":true}`, nil, h.FilterFileRequestHandler},
		{"import filter", http.MethodPost, "/api/filter", `{"url":"https://example.com/f.wasm"}`, nil, h.FilterFileRequestHandler},
		{"list filters", http.MethodGet, "/api/filter?page=0&pagesize=10", "", nil, h.GetMesheryFiltersHandler},
		{"list catalog filters", http.MethodGet, "/api/catalog/content/filter?page=0&pagesize=10", "", nil, h.GetCatalogMesheryFiltersHandler},
		{"list designs", http.MethodGet, "/api/pattern?page=0&pagesize=10", "", nil, h.GetMesheryPatternsHandler},
		{"list catalog designs", http.MethodGet, "/api/catalog/content/pattern?page=0&pagesize=10", "", nil, h.GetCatalogMesheryPatternsHandler},
		{"delete designs", http.MethodPost, "/api/patterns/delete", `{"patterns":[{"id":"` + id + `","name":"d"}]}`, nil, h.DeleteMultiMesheryPatternsHandler},
		{"get credential", http.MethodGet, "/api/integrations/credentials/" + id, "", map[string]string{"credentialID": id}, h.GetUserCredentialByID},
		{"update credential", http.MethodPut, "/api/integrations/credentials", `{"id":"` + id + `","name":"c","type":"prometheus"}`, nil, h.UpdateUserCredential},
		{"delete credential", http.MethodDelete, "/api/integrations/credentials?credentialId=" + id, "", nil, h.DeleteUserCredential},
		{"delete test preference", http.MethodDelete, "/api/user/prefs/perf?uuid=" + id, "", nil, h.UserTestPreferenceDelete},
		{"get filter file", http.MethodGet, "/api/filter/file/" + id, "", map[string]string{"id": id}, h.GetMesheryFilterFileHandler},
		{"get filter", http.MethodGet, "/api/filter/" + id, "", map[string]string{"id": id}, h.GetMesheryFilterHandler},
		{"delete filter", http.MethodDelete, "/api/filter/" + id, "", map[string]string{"id": id}, h.DeleteMesheryFilterHandler},
		{"delete design", http.MethodDelete, "/api/pattern/" + id, "", map[string]string{"id": id}, h.DeleteMesheryPatternHandler},
	}
	cases := []struct {
		name           string
		err            error
		wantStatus     int
		wantRetryAfter string
	}{
		{"rate limited", httputil.WithProviderRetryAfter(httputil.WithProviderStatus(fmt.Errorf("rate limited"), http.StatusTooManyRequests), "7"), http.StatusTooManyRequests, "7"},
		{"rate limited without a delay", httputil.WithProviderStatus(fmt.Errorf("rate limited"), http.StatusTooManyRequests), http.StatusTooManyRequests, "1"},
		{"forbidden", httputil.WithProviderStatus(fmt.Errorf("forbidden"), http.StatusForbidden), http.StatusForbidden, ""},
		{"no provider status", fmt.Errorf("failed"), http.StatusInternalServerError, ""},
	}

	for _, rt := range routes {
		for _, tc := range cases {
			t.Run(rt.name+"/"+tc.name, func(t *testing.T) {
				provider := &sweepFailingProvider{DefaultLocalProvider: base, err: tc.err}
				req := withTokenContext(httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body)))
				if rt.vars != nil {
					req = mux.SetURLVars(req, rt.vars)
				}
				req.Header.Set("token", "test-token")
				rec := httptest.NewRecorder()
				rt.fn(rec, req, nil, &models.User{ID: userID}, provider)

				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if got := rec.Header().Get("Retry-After"); got != tc.wantRetryAfter {
					t.Errorf("Retry-After = %q, want %q", got, tc.wantRetryAfter)
				}
			})
		}
	}
}
