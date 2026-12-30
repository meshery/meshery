package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
)

// catalogFailingProvider answers the catalog publish and unpublish calls and
// the filter clone with err, as a remote provider does when the backend
// refuses them.
type catalogFailingProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *catalogFailingProvider) PublishCatalogPattern(_ *http.Request, _ *models.MesheryCatalogPatternRequestBody) ([]byte, error) {
	return nil, p.err
}

func (p *catalogFailingProvider) UnPublishCatalogPattern(_ *http.Request, _ *models.MesheryCatalogPatternRequestBody) ([]byte, error) {
	return nil, p.err
}

func (p *catalogFailingProvider) PublishCatalogFilter(_ *http.Request, _ *models.MesheryCatalogFilterRequestBody) ([]byte, error) {
	return nil, p.err
}

func (p *catalogFailingProvider) UnPublishCatalogFilter(_ *http.Request, _ *models.MesheryCatalogFilterRequestBody) ([]byte, error) {
	return nil, p.err
}

func (p *catalogFailingProvider) CloneMesheryFilter(_ *http.Request, _ string, _ *models.MesheryCloneFilterRequestBody) ([]byte, error) {
	return nil, p.err
}

// TestCatalogAndFilterCloneHandlers_KeepProviderStatus pins that the catalog
// publish and unpublish handlers and the filter clone handler answer a failed
// provider call with the provider's status and Retry-After. The publish and
// unpublish handlers answered every failure with 500, and the MeshKit error
// each handler writes keeps only the error text, so a 429 lost its delay. A
// provider 404 whose body could not be read still answers with a MeshKit error.
func TestCatalogAndFilterCloneHandlers_KeepProviderStatus(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: t.TempDir() + "/catalog.db"})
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
	handlers := []struct {
		name string
		path string
		body string
		fn   handlerFunc
	}{
		{"publish design", "/api/pattern/catalog/publish", `{"id":"%s"}`, h.PublishCatalogPatternHandler},
		{"unpublish design", "/api/pattern/catalog/unpublish", `{"id":"%s"}`, h.UnPublishCatalogPatternHandler},
		{"publish filter", "/api/filter/catalog/publish", `{"id":"%s"}`, h.PublishCatalogFilterHandler},
		{"unpublish filter", "/api/filter/catalog/unpublish", `{"id":"%s"}`, h.UnPublishCatalogFilterHandler},
		{"clone filter", "/api/filter/clone/%s", `{"name":"copy"}`, h.CloneMesheryFilterHandler},
	}
	cases := []struct {
		name           string
		err            error
		wantStatus     int
		wantRetryAfter string
		wantMeshKit    bool
	}{
		{"rate limited", httputil.WithProviderRetryAfter(httputil.WithProviderStatus(fmt.Errorf("rate limited"), http.StatusTooManyRequests), "7"), http.StatusTooManyRequests, "7", false},
		{"rate limited without a delay", httputil.WithProviderStatus(fmt.Errorf("rate limited"), http.StatusTooManyRequests), http.StatusTooManyRequests, "1", false},
		{"forbidden", httputil.WithProviderStatus(fmt.Errorf("forbidden"), http.StatusForbidden), http.StatusForbidden, "", false},
		{"not found with a body cut short", httputil.WithProviderStatus(models.ErrDataRead(fmt.Errorf("unexpected EOF"), "response body"), http.StatusNotFound), http.StatusNotFound, "", true},
		{"no provider status", fmt.Errorf("failed"), http.StatusInternalServerError, "", false},
	}

	for _, hc := range handlers {
		for _, tc := range cases {
			t.Run(hc.name+"/"+tc.name, func(t *testing.T) {
				provider := &catalogFailingProvider{DefaultLocalProvider: base, err: tc.err}
				id := uuid.Must(uuid.NewV4()).String()
				path := hc.path
				if strings.Contains(path, "%s") {
					path = fmt.Sprintf(path, id)
				}
				body := hc.body
				if strings.Contains(body, "%s") {
					body = fmt.Sprintf(body, id)
				}
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				req = mux.SetURLVars(req, map[string]string{"id": id})
				req.Header.Set("token", "test-token")
				rec := httptest.NewRecorder()
				hc.fn(rec, req, nil, &models.User{ID: userID}, provider)

				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if got := rec.Header().Get("Retry-After"); got != tc.wantRetryAfter {
					t.Errorf("Retry-After = %q, want %q", got, tc.wantRetryAfter)
				}
				if tc.wantMeshKit {
					var body struct {
						Code string `json:"code"`
					}
					if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code == "" {
						t.Errorf("body has no MeshKit code (err: %v, body: %s)", err, rec.Body.String())
					}
				}
			})
		}
	}
}
