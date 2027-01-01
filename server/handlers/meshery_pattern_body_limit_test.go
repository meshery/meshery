package handlers

import (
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

// TestCatalogPatternHandlers_RejectOversizedBody verifies that the design
// clone, publish and unpublish handlers answer 413 to a body larger than
// maxCatalogPatternPayloadSize.
func TestCatalogPatternHandlers_RejectOversizedBody(t *testing.T) {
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
	provider := &models.DefaultLocalProvider{EventsPersister: &models.EventsPersister{DB: &db}, GenericPersister: &db}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	body := `{"name":"` + strings.Repeat("a", maxCatalogPatternPayloadSize) + `"}`

	handlers := map[string]func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider){
		"clone":     h.CloneMesheryPatternHandler,
		"publish":   h.PublishCatalogPatternHandler,
		"unpublish": h.UnPublishCatalogPatternHandler,
	}
	for name, handle := range handlers {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			req = mux.SetURLVars(req, map[string]string{"id": uuid.Must(uuid.NewV4()).String()})
			rec := httptest.NewRecorder()

			handle(rec, req, nil, user, provider)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected status %d, got %d (body=%q)", http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
			}
			assertMeshkitErrorBody(t, rec, ErrRequestBodyCode)
		})
	}
}
