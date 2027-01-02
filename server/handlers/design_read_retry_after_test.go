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
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/registry"
)

// rateLimitedPatternProvider answers every design read with err, as a remote
// provider does when it rate limits the request.
type rateLimitedPatternProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *rateLimitedPatternProvider) GetMesheryPattern(_ *http.Request, _ string, _ string) ([]byte, error) {
	return nil, p.err
}

// rateLimitedReadErr is a design read error as GetMesheryPattern returns it
// for a remote 429 with Retry-After: 7.
func rateLimitedReadErr() error {
	return httputil.WithProviderRetryAfter(httputil.WithProviderStatus(fmt.Errorf("rate limited"), http.StatusTooManyRequests), "7")
}

// TestHandleProviderPatternGetError_ForwardsRetryAfterWithoutMeshkitBody pins
// that the design view keeps the provider's delay when the body is not a
// MeshKit error. ErrGetPattern replaces the error there, which dropped the
// delay, so the client got the default instead of 7.
func TestHandleProviderPatternGetError_ForwardsRetryAfterWithoutMeshkitBody(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"empty body", ""},
		{"non-JSON body", "upstream busy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{}
			rec := httptest.NewRecorder()
			h.handleProviderPatternGetError(rec, nil, uuid.Must(uuid.NewV4()), []byte(tc.body), rateLimitedReadErr(), nil, "test-token")
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("status = %d, want 429 (body: %s)", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != "7" {
				t.Errorf("Retry-After = %q, want the provider's 7", got)
			}
		})
	}
}

// TestDownloadMesheryPatternHandler_ForwardsProviderRetryAfter pins the same
// for a design download, which also answers with ErrGetPattern.
func TestDownloadMesheryPatternHandler_ForwardsProviderRetryAfter(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: t.TempDir() + "/retry.db"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(events.Event{}, models.MesheryPattern{}); err != nil {
		t.Fatal(err)
	}
	rm, err := registry.NewRegistryManager(&db)
	if err != nil {
		t.Fatal(err)
	}
	systemID, userID := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	h := &Handler{config: &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("Events")}, log: log, SystemID: &systemID, registryManager: rm}
	base := &models.DefaultLocalProvider{EventsPersister: &models.EventsPersister{DB: &db}, GenericPersister: &db}
	provider := &rateLimitedPatternProvider{DefaultLocalProvider: base, err: rateLimitedReadErr()}

	patternID := uuid.Must(uuid.NewV4())
	req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patternID.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patternID.String()})
	req.Header.Set("token", "test-token")
	rec := httptest.NewRecorder()
	h.DownloadMesheryPatternHandler(rec, req, nil, &models.User{ID: userID}, provider)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "7" {
		t.Errorf("Retry-After = %q, want the provider's 7", got)
	}
}

// TestCloneMesheryPatternHandler_KeepsProviderReadStatus pins that cloning
// answers a failed design read with the provider's status (401, 403, 404, 429
// with Retry-After, 5xx), returns 404 for missing local designs
// (ErrResultNotFound), and falls back to 500 when no provider status is set.
func TestCloneMesheryPatternHandler_KeepsProviderReadStatus(t *testing.T) {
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
		{"unauthorized", httputil.WithProviderStatus(fmt.Errorf("unauthorized"), http.StatusUnauthorized), http.StatusUnauthorized, ""},
		{"rate limited", rateLimitedReadErr(), http.StatusTooManyRequests, "7"},
		{"forbidden", httputil.WithProviderStatus(fmt.Errorf("forbidden"), http.StatusForbidden), http.StatusForbidden, ""},
		{"not found", httputil.WithProviderStatus(fmt.Errorf("not found"), http.StatusNotFound), http.StatusNotFound, ""},
		{"bad gateway", httputil.WithProviderStatus(fmt.Errorf("bad gateway"), http.StatusBadGateway), http.StatusBadGateway, ""},
		{"missing local design", models.ErrResultNotFound(fmt.Errorf("record not found")), http.StatusNotFound, ""},
		{"no provider status", fmt.Errorf("database error"), http.StatusInternalServerError, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &rateLimitedPatternProvider{DefaultLocalProvider: base, err: tc.err}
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

// TestCloneMesheryPatternHandler_LocalProviderReadErrors exercises the real
// DefaultLocalProvider read path so missing designs return 404 while local
// database errors return 500 instead of 404.
func TestCloneMesheryPatternHandler_LocalProviderReadErrors(t *testing.T) {
	for _, tc := range []struct {
		name       string
		closeDB    bool
		wantStatus int
	}{
		{"missing design returns 404", false, http.StatusNotFound},
		{"database failure returns 500", true, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log, err := logger.New("test", logger.Options{})
			if err != nil {
				t.Fatal(err)
			}
			db, err := database.New(database.Options{Engine: database.SQLITE, Filename: t.TempDir() + "/local-clone.db"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.DBClose() })
			if err := db.AutoMigrate(events.Event{}, models.MesheryPattern{}); err != nil {
				t.Fatal(err)
			}
			if tc.closeDB {
				if err := db.DBClose(); err != nil {
					t.Fatal(err)
				}
			}
			systemID, userID := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
			h := &Handler{config: &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("Events")}, log: log, SystemID: &systemID}
			provider := &models.DefaultLocalProvider{
				EventsPersister:         &models.EventsPersister{DB: &db},
				MesheryPatternPersister: &models.MesheryPatternPersister{DB: &db},
				GenericPersister:        &db,
			}

			patternID := uuid.Must(uuid.NewV4())
			req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/"+patternID.String(), strings.NewReader(`{"name":"copy"}`))
			req = mux.SetURLVars(req, map[string]string{"id": patternID.String()})
			rec := httptest.NewRecorder()
			h.CloneMesheryPatternHandler(rec, req, nil, &models.User{ID: userID}, provider)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			decoded := decodeErrorBody(t, rec.Body.Bytes())
			if decoded.Code != ErrGetPatternCode {
				t.Errorf("error code = %q, want %q (body: %s)", decoded.Code, ErrGetPatternCode, rec.Body.String())
			}
			if !tc.closeDB && !strings.Contains(rec.Body.String(), "The record in the database does not exist.") {
				t.Errorf("expected body to include ErrResultNotFound cause, got: %s", rec.Body.String())
			}
		})
	}
}
