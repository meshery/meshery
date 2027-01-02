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

// cloneFailingPatternProvider reads a v1beta3 design and answers the clone
// itself with err, as a remote provider does when the backend refuses it.
type cloneFailingPatternProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *cloneFailingPatternProvider) GetMesheryPattern(_ *http.Request, patternID string, _ string) ([]byte, error) {
	return json.Marshal(map[string]string{
		"id":          patternID,
		"name":        "source",
		"patternFile": "name: source\nschemaVersion: designs.meshery.io/v1beta3\nversion: 0.0.1\ncomponents: []\n",
	})
}

func (p *cloneFailingPatternProvider) CloneMesheryPattern(_ *http.Request, _ string, _ *models.MesheryClonePatternRequestBody) ([]byte, error) {
	return nil, p.err
}

// TestCloneMesheryPatternHandler_KeepsProviderCloneStatus pins that a failed
// clone call answers with the provider's status and, for a 429, with the
// provider's Retry-After. ErrClonePattern keeps only the error text, so the
// delay was lost and the client got the default of 1.
func TestCloneMesheryPatternHandler_KeepsProviderCloneStatus(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: t.TempDir() + "/clone.db"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(events.Event{}, models.MesheryPattern{}); err != nil {
		t.Fatal(err)
	}
	systemID, userID := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	h := &Handler{config: &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("Events")}, log: log, SystemID: &systemID}
	base := &models.DefaultLocalProvider{EventsPersister: &models.EventsPersister{DB: &db}, GenericPersister: &db}

	for _, tc := range []struct {
		name           string
		err            error
		wantStatus     int
		wantRetryAfter string
	}{
		{"rate limited", httputil.WithProviderRetryAfter(httputil.WithProviderStatus(fmt.Errorf("rate limited"), http.StatusTooManyRequests), "7"), http.StatusTooManyRequests, "7"},
		{"rate limited without a delay", httputil.WithProviderStatus(fmt.Errorf("rate limited"), http.StatusTooManyRequests), http.StatusTooManyRequests, "1"},
		{"forbidden", httputil.WithProviderStatus(fmt.Errorf("forbidden"), http.StatusForbidden), http.StatusForbidden, ""},
		{"no provider status", fmt.Errorf("clone failed"), http.StatusInternalServerError, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &cloneFailingPatternProvider{DefaultLocalProvider: base, err: tc.err}
			patternID := uuid.Must(uuid.NewV4())
			req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/"+patternID.String(), strings.NewReader(`{"name":"copy"}`))
			req = mux.SetURLVars(req, map[string]string{"id": patternID.String()})
			req.Header.Set("token", "test-token")
			rec := httptest.NewRecorder()
			h.CloneMesheryPatternHandler(rec, req, nil, &models.User{ID: userID}, provider)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != tc.wantRetryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tc.wantRetryAfter)
			}
		})
	}
}
