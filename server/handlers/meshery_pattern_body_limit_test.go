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
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/events"
)

type catalogBodyLimitSpyProvider struct {
	*models.DefaultLocalProvider
	called bool
}

func (p *catalogBodyLimitSpyProvider) GetMesheryPattern(_ *http.Request, patternID, _ string) ([]byte, error) {
	return json.Marshal(map[string]string{
		"id":          patternID,
		"name":        "source",
		"patternFile": "name: source\nschemaVersion: designs.meshery.io/v1beta3\nversion: 0.0.1\ncomponents: []\n",
	})
}

func (p *catalogBodyLimitSpyProvider) CloneMesheryPattern(_ *http.Request, _ string, _ *models.MesheryClonePatternRequestBody) ([]byte, error) {
	p.called = true
	return []byte(`{}`), nil
}

func (p *catalogBodyLimitSpyProvider) PublishCatalogPattern(_ *http.Request, _ *models.MesheryCatalogPatternRequestBody) ([]byte, error) {
	p.called = true
	return []byte(`{"contentName":"test","status":"pending"}`), nil
}

func (p *catalogBodyLimitSpyProvider) UnPublishCatalogPattern(_ *http.Request, _ *models.MesheryCatalogPatternRequestBody) ([]byte, error) {
	p.called = true
	return []byte(`{"contentName":"test"}`), nil
}

// TestCatalogPatternHandlers_BoundedRequestBody verifies that the design
// clone, publish and unpublish handlers enforce a 4 MiB request body limit:
// a valid JSON payload of exactly 4 MiB is read in full and passed to the
// provider, while a payload of 4 MiB + 1 byte is rejected with 413 and
// ErrRequestBodyCode without invoking the provider.
func TestCatalogPatternHandlers_BoundedRequestBody(t *testing.T) {
	const limit = 4 << 20 // 4 MiB

	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: t.TempDir() + "/limit.db"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(events.Event{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{
		config: &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("Events")},
		log:    newTestLogger(t),
	}
	base := &models.DefaultLocalProvider{EventsPersister: &models.EventsPersister{DB: &db}, GenericPersister: &db}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	designID := uuid.Must(uuid.NewV4()).String()

	pad := func(prefix, suffix string, size int) string {
		return prefix + strings.Repeat("a", size-len(prefix)-len(suffix)) + suffix
	}

	catalogPrefix := fmt.Sprintf(`{"id":%q,"catalogData":{"pad":"`, designID)
	catalogSuffix := `"}}`

	handlers := []struct {
		name    string
		prefix  string
		suffix  string
		success int
		handle  func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider)
	}{
		{
			name:    "clone",
			prefix:  `{"name":"`,
			suffix:  `"}`,
			success: http.StatusOK,
			handle:  h.CloneMesheryPatternHandler,
		},
		{
			name:    "publish",
			prefix:  catalogPrefix,
			suffix:  catalogSuffix,
			success: http.StatusAccepted,
			handle:  h.PublishCatalogPatternHandler,
		},
		{
			name:    "unpublish",
			prefix:  catalogPrefix,
			suffix:  catalogSuffix,
			success: http.StatusOK,
			handle:  h.UnPublishCatalogPatternHandler,
		},
	}

	for _, tc := range handlers {
		t.Run(tc.name+"/exact_limit", func(t *testing.T) {
			provider := &catalogBodyLimitSpyProvider{DefaultLocalProvider: base}
			body := pad(tc.prefix, tc.suffix, limit)
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			req = mux.SetURLVars(req, map[string]string{"id": designID})
			rec := httptest.NewRecorder()

			tc.handle(rec, req, nil, user, provider)

			if rec.Code != tc.success {
				t.Fatalf("expected status %d, got %d (body=%q)", tc.success, rec.Code, rec.Body.String())
			}
			if !provider.called {
				t.Fatalf("provider was not invoked for exact 4 MiB payload")
			}
		})

		t.Run(tc.name+"/over_limit", func(t *testing.T) {
			provider := &catalogBodyLimitSpyProvider{DefaultLocalProvider: base}
			body := pad(tc.prefix, tc.suffix, limit+1)
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			req = mux.SetURLVars(req, map[string]string{"id": designID})
			rec := httptest.NewRecorder()

			tc.handle(rec, req, nil, user, provider)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected status %d, got %d (body=%q)", http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
			if provider.called {
				t.Fatalf("provider must not be invoked for oversized payload")
			}
		})
	}
}
