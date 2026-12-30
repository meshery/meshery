package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/catalog/v1alpha1"
	"github.com/meshery/meshkit/models/events"
	"gorm.io/gorm"
)

// storedDesignFile is a design file with a component, so a test can tell it
// apart from the empty design a request without designFile would produce.
const storedDesignFile = "name: demo\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.3\ncomponents:\n- id: 11111111-1111-1111-1111-111111111111\n  displayName: stored-component\n"

type patternPOSTFixture struct {
	h        *Handler
	provider *models.DefaultLocalProvider
	db       *database.Handler
}

func newPatternPOSTFixture(t *testing.T) patternPOSTFixture {
	t.Helper()
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&models.MesheryPattern{}, &events.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	systemID := uuid.Must(uuid.NewV4())
	return patternPOSTFixture{
		h: &Handler{config: &models.HandlerConfig{}, log: newTestLogger(t), SystemID: &systemID},
		provider: &models.DefaultLocalProvider{
			MesheryPatternPersister: &models.MesheryPatternPersister{DB: &db},
			EventsPersister:         &models.EventsPersister{DB: &db},
		},
		db: &db,
	}
}

func (f patternPOSTFixture) post(t *testing.T, body string) {
	t.Helper()
	rec := f.doPost(body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func (f patternPOSTFixture) doPost(body string) *httptest.ResponseRecorder {
	return f.doPostWithProvider(body, f.provider)
}

func (f patternPOSTFixture) doPostWithProvider(body string, provider models.Provider) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/pattern", strings.NewReader(body))
	rec := httptest.NewRecorder()
	f.h.handlePatternPOST(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	return rec
}

func (f patternPOSTFixture) load(t *testing.T, id uuid.UUID) models.MesheryPattern {
	t.Helper()
	var got models.MesheryPattern
	if err := f.db.First(&got, "id = ?", id).Error; err != nil {
		t.Fatalf("load %s: %v", id, err)
	}
	return got
}

func (f patternPOSTFixture) seed(t *testing.T, id uuid.UUID) {
	t.Helper()
	if err := f.db.Create(&models.MesheryPattern{ID: &id, Name: "demo", PatternFile: storedDesignFile, Visibility: models.Private}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
}

// latestEvent returns the most recently persisted event. handlePatternPOST
// records exactly one saved-design event per successful save, which the
// EventsPersister writes synchronously to the fixture's database.
func (f patternPOSTFixture) latestEvent(t *testing.T) events.Event {
	t.Helper()
	var ev events.Event
	if err := f.db.Order("created_at desc").First(&ev).Error; err != nil {
		t.Fatalf("load persisted event: %v", err)
	}
	return ev
}

// onlySavedDesign returns the single design row the fixture holds, failing if
// there is not exactly one with an ID.
func (f patternPOSTFixture) onlySavedDesign(t *testing.T) models.MesheryPattern {
	t.Helper()
	var rows []models.MesheryPattern
	if err := f.db.Find(&rows).Error; err != nil {
		t.Fatalf("load designs: %v", err)
	}
	if len(rows) != 1 || rows[0].ID == nil {
		t.Fatalf("want exactly one saved design with an ID, got %d rows", len(rows))
	}
	return rows[0]
}

// TestHandlePatternPOST_ResaveKeepsStoredFields saves an existing imported
// design through POST /api/pattern with the body the design editor sends (id,
// name, designFile) and checks that the columns the body does not carry
// survive in the database.
func TestHandlePatternPOST_ResaveKeepsStoredFields(t *testing.T) {
	f := newPatternPOSTFixture(t)
	db := f.db

	id := uuid.Must(uuid.NewV4())
	created := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	source := []byte("apiVersion: v1\nkind: Namespace\nmetadata:\n  name: demo\n")
	if err := db.Create(&models.MesheryPattern{
		ID:            &id,
		Name:          "demo",
		PatternFile:   "name: demo\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents: []\n",
		Visibility:    models.Public,
		CatalogData:   v1alpha1.CatalogData{PatternInfo: "stored info"},
		Type:          sql.NullString{String: string(models.K8sManifest), Valid: true},
		SourceContent: source,
		CreatedAt:     &created,
	}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	f.post(t, `{"id":"`+id.String()+`","name":"demo","designFile":{"id":"`+id.String()+
		`","name":"demo","schemaVersion":"designs.meshery.io/v1beta1","version":"0.0.1","components":[],"relationships":[]}}`)

	got := f.load(t, id)
	if string(got.SourceContent) != string(source) {
		t.Errorf("source_content = %q, want %q", got.SourceContent, source)
	}
	if got.Type.String != string(models.K8sManifest) {
		t.Errorf("type = %+v, want %q", got.Type, models.K8sManifest)
	}
	if got.CreatedAt == nil || !got.CreatedAt.Equal(created) {
		t.Errorf("created_at = %v, want %v", got.CreatedAt, created)
	}
	if got.Visibility != models.Public {
		t.Errorf("visibility = %q, want %q", got.Visibility, models.Public)
	}
	if got.CatalogData.PatternInfo != "stored info" {
		t.Errorf("catalog_data.patternInfo = %q, want %q", got.CatalogData.PatternInfo, "stored info")
	}
}

func TestHandlePatternPOST_OmittedDesignFileKeepsStoredDesign(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())
	f.seed(t, id)

	f.post(t, `{"id":"`+id.String()+`","name":"renamed","visibility":"public"}`)

	got := f.load(t, id)
	if got.PatternFile != storedDesignFile {
		t.Errorf("pattern_file = %q, want the stored design %q", got.PatternFile, storedDesignFile)
	}
	if got.Name != "renamed" || got.Visibility != models.Public {
		t.Errorf("name/visibility = %q/%q, want the supplied renamed/public", got.Name, got.Visibility)
	}
}

func TestHandlePatternPOST_SuppliedDesignFileReplacesStoredDesign(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())
	f.seed(t, id)

	f.post(t, `{"id":"`+id.String()+`","name":"demo","designFile":{"id":"`+id.String()+
		`","name":"supplied-design","schemaVersion":"designs.meshery.io/v1beta1","version":"0.0.3","components":[],"relationships":[]}}`)

	got := f.load(t, id)
	if !strings.Contains(got.PatternFile, "supplied-design") || strings.Contains(got.PatternFile, "stored-component") {
		t.Errorf("pattern_file = %q, want the supplied design", got.PatternFile)
	}
	if !strings.Contains(got.PatternFile, "0.0.4") {
		t.Errorf("pattern_file = %q, want the version bumped to 0.0.4", got.PatternFile)
	}
}

// A request without designFile can lose an insert race to another save of the
// same ID; the fallback update must keep the winner's design file too.
func TestHandlePatternPOST_OmittedDesignFileKeepsWinnerDesignOnInsertConflict(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())

	fired := false
	if err := f.db.Callback().Create().Before("gorm:create").Register("test:concurrent_insert", func(tx *gorm.DB) {
		if fired || tx.Statement.Table != "meshery_patterns" {
			return
		}
		fired = true
		tx.Session(&gorm.Session{NewDB: true}).Exec(
			"INSERT INTO meshery_patterns (id, name, pattern_file, visibility) VALUES (?, ?, ?, ?)",
			id, "winner", storedDesignFile, models.Public)
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	f.post(t, `{"id":"`+id.String()+`","name":"loser"}`)

	if !fired {
		t.Fatalf("insert path was not taken")
	}
	got := f.load(t, id)
	if got.PatternFile != storedDesignFile {
		t.Errorf("pattern_file = %q, want the winner's design %q", got.PatternFile, storedDesignFile)
	}
	if got.Visibility != models.Public {
		t.Errorf("visibility = %q, want the winner's %q", got.Visibility, models.Public)
	}
}

// New designs saved without designFile still get a row and a design file, as
// before field presence was tracked.
func TestHandlePatternPOST_OmittedDesignFileStillInsertsNewDesign(t *testing.T) {
	for name, idField := range map[string]string{
		"unknown ID":   `"id":"` + uuid.Must(uuid.NewV4()).String() + `",`,
		"generated ID": ``,
	} {
		t.Run(name, func(t *testing.T) {
			f := newPatternPOSTFixture(t)
			req := httptest.NewRequest(http.MethodPost, "/api/pattern", strings.NewReader(`{`+idField+`"name":"new-design"}`))
			rec := httptest.NewRecorder()
			f.h.handlePatternPOST(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, f.provider)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}

			var saved []models.MesheryPattern
			if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || len(saved) != 1 || saved[0].ID == nil {
				t.Fatalf("decode response %s: %v", rec.Body.String(), err)
			}
			got := f.load(t, *saved[0].ID)
			if got.Name != "new-design" || got.Visibility != models.Private {
				t.Errorf("name/visibility = %q/%q, want new-design/private", got.Name, got.Visibility)
			}
			if got.PatternFile == "" {
				t.Errorf("pattern_file is empty, want the empty design stored as before")
			}
		})
	}
}

type meshkitErrorResponse struct {
	Error                string   `json:"error"`
	Code                 string   `json:"code"`
	Severity             string   `json:"severity"`
	ProbableCause        []string `json:"probableCause"`
	SuggestedRemediation []string `json:"suggestedRemediation"`
	LongDescription      []string `json:"longDescription"`
}

func assertPublishedVisibilityErrorResponse(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want application/json; charset=utf-8", got)
	}
	var resp meshkitErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode MeshKit error body %q: %v", rec.Body.String(), err)
	}
	if resp.Code != models.ErrPublishedVisibilityCode {
		t.Errorf("error code = %q, want %q", resp.Code, models.ErrPublishedVisibilityCode)
	}
	if resp.Error == "" || resp.Severity == "" {
		t.Errorf("error/severity = %q/%q, want non-empty", resp.Error, resp.Severity)
	}
	if len(resp.LongDescription) == 0 {
		t.Errorf("longDescription is empty in response %s", rec.Body.String())
	}
	if len(resp.ProbableCause) == 0 {
		t.Errorf("probableCause is empty in response %s", rec.Body.String())
	}
	if len(resp.SuggestedRemediation) == 0 {
		t.Errorf("suggestedRemediation is empty in response %s", rec.Body.String())
	}
}

func TestHandlePatternPOST_RejectsPublishedVisibility(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "canonical", body: `{"name":"catalog-spoof","visibility":"published"}`},
		{name: "variant", body: `{"name":"catalog-spoof","visibility":" Published "}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatternPOSTFixture(t)
			rec := f.doPost(tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			assertPublishedVisibilityErrorResponse(t, rec)
			var count int64
			if err := f.db.Model(&models.MesheryPattern{}).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Fatalf("published create wrote %d rows, want 0", count)
			}
		})
	}
}

func TestHandlePatternPOST_RejectsPublishedResave(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())
	f.seed(t, id)

	rec := f.doPost(`{"id":"` + id.String() + `","name":"promoted","visibility":"Published"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	assertPublishedVisibilityErrorResponse(t, rec)
	got := f.load(t, id)
	if got.Name != "demo" || got.Visibility != models.Private {
		t.Errorf("stored name/visibility = %q/%q, want demo/private", got.Name, got.Visibility)
	}
}

func TestHandlePatternUpdate_RejectsPublishedVisibility(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())
	f.seed(t, id)

	body := `{"name":"envelope","patternData":{"id":"` + id.String() + `","name":"promoted","visibility":"Published"}}`
	req := httptest.NewRequest(http.MethodPut, "/api/pattern/manifest", strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"sourcetype": "manifest"})
	rec := httptest.NewRecorder()
	f.h.handlePatternUpdate(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, f.provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	assertPublishedVisibilityErrorResponse(t, rec)
	got := f.load(t, id)
	if got.Name != "demo" || got.Visibility != models.Private {
		t.Errorf("stored name/visibility = %q/%q, want demo/private", got.Name, got.Visibility)
	}
}

type failingPatternSaveProvider struct {
	*models.DefaultLocalProvider
	resp []byte
	err  error
}

func (p *failingPatternSaveProvider) SaveMesheryPattern(_ string, _ *models.MesheryPattern) ([]byte, error) {
	return p.resp, p.err
}

func TestHandlePatternUpdate_PreservesUpstreamProviderStatus(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newPatternPOSTFixture(t)
			id := uuid.Must(uuid.NewV4())
			f.seed(t, id)

			upstreamErr := models.ErrInvalidDesignVersion("not-semver", fmt.Errorf("upstream rejected design"))
			upstreamBody, err := json.Marshal(upstreamErr)
			if err != nil {
				t.Fatalf("marshal upstream error: %v", err)
			}
			provider := &failingPatternSaveProvider{
				DefaultLocalProvider: f.provider,
				resp:                 upstreamBody,
				err:                  httputil.WithProviderStatus(upstreamErr, status),
			}

			body := `{"name":"envelope","patternData":{"id":"` + id.String() + `","name":"demo"}}`
			req := httptest.NewRequest(http.MethodPut, "/api/pattern/manifest", strings.NewReader(body))
			req = mux.SetURLVars(req, map[string]string{"sourcetype": "manifest"})
			rec := httptest.NewRecorder()
			f.h.handlePatternUpdate(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			if rec.Code != status {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, status, rec.Body.String())
			}
			var resp meshkitErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode MeshKit error body %q: %v", rec.Body.String(), err)
			}
			if resp.Code != models.ErrInvalidDesignVersionCode {
				t.Fatalf("error code = %q, want %q", resp.Code, models.ErrInvalidDesignVersionCode)
			}
		})
	}
}

func TestHandlePatternUpdate_UntaggedInternalSaveErrorReturnsInternalServerError(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())
	f.seed(t, id)

	internalErr := models.ErrDBPut(fmt.Errorf("database unavailable"))
	internalBody, err := json.Marshal(internalErr)
	if err != nil {
		t.Fatalf("marshal internal error: %v", err)
	}
	provider := &failingPatternSaveProvider{
		DefaultLocalProvider: f.provider,
		resp:                 internalBody,
		err:                  internalErr,
	}

	body := `{"name":"envelope","patternData":{"id":"` + id.String() + `","name":"demo"}}`
	req := httptest.NewRequest(http.MethodPut, "/api/pattern/manifest", strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"sourcetype": "manifest"})
	rec := httptest.NewRecorder()
	f.h.handlePatternUpdate(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	var resp meshkitErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode MeshKit error body %q: %v", rec.Body.String(), err)
	}
	if resp.Code != models.ErrDBPutCode {
		t.Fatalf("error code = %q, want %q", resp.Code, models.ErrDBPutCode)
	}
}

func TestHandlePatternPOST_PreservesUpstreamProviderStatus(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newPatternPOSTFixture(t)

			upstreamErr := models.ErrInvalidDesignVersion("not-semver", fmt.Errorf("upstream rejected design"))
			upstreamBody, err := json.Marshal(upstreamErr)
			if err != nil {
				t.Fatalf("marshal upstream error: %v", err)
			}
			provider := &failingPatternSaveProvider{
				DefaultLocalProvider: f.provider,
				resp:                 upstreamBody,
				err:                  httputil.WithProviderStatus(upstreamErr, status),
			}

			rec := f.doPostWithProvider(`{"name":"demo"}`, provider)

			if rec.Code != status {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, status, rec.Body.String())
			}
			var resp meshkitErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode MeshKit error body %q: %v", rec.Body.String(), err)
			}
			if resp.Code != models.ErrInvalidDesignVersionCode {
				t.Fatalf("error code = %q, want %q", resp.Code, models.ErrInvalidDesignVersionCode)
			}
		})
	}
}

func TestHandlePatternPOST_UntaggedInternalSaveErrorReturnsInternalServerError(t *testing.T) {
	f := newPatternPOSTFixture(t)

	internalErr := models.ErrDBPut(fmt.Errorf("database unavailable"))
	internalBody, err := json.Marshal(internalErr)
	if err != nil {
		t.Fatalf("marshal internal error: %v", err)
	}
	provider := &failingPatternSaveProvider{
		DefaultLocalProvider: f.provider,
		resp:                 internalBody,
		err:                  internalErr,
	}

	rec := f.doPostWithProvider(`{"name":"demo"}`, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	var resp meshkitErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode MeshKit error body %q: %v", rec.Body.String(), err)
	}
	if resp.Code != models.ErrDBPutCode {
		t.Fatalf("error code = %q, want %q", resp.Code, models.ErrDBPutCode)
	}
}

func TestCloneMesheryPatternHandler_ConvertsPublishedLegacyDesign(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())
	legacy := "name: legacy\nversion: 0.0.1\nservices: {}\n"
	if err := f.db.Create(&models.MesheryPattern{
		ID:          &id,
		Name:        "legacy",
		PatternFile: legacy,
		Visibility:  models.Published,
	}).Error; err != nil {
		t.Fatalf("seed legacy design: %v", err)
	}

	provider := &mockCloneProvider{DefaultLocalProvider: f.provider, token: "test-token"}
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/"+id.String(), strings.NewReader(`{"name":"legacy-copy"}`))
	req = mux.SetURLVars(req, map[string]string{"id": id.String()})
	rec := httptest.NewRecorder()
	f.h.CloneMesheryPatternHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	source := f.load(t, id)
	if source.Visibility != models.Published {
		t.Errorf("source visibility = %q, want %q", source.Visibility, models.Published)
	}
	if source.PatternFile == legacy {
		t.Errorf("legacy source design was not converted and persisted")
	}

	var clone models.MesheryPattern
	if err := f.db.First(&clone, "name = ?", "legacy-copy").Error; err != nil {
		t.Fatalf("load clone: %v", err)
	}
	if clone.Visibility != models.Private {
		t.Errorf("clone visibility = %q, want %q", clone.Visibility, models.Private)
	}
	if clone.ID == nil || *clone.ID == id {
		t.Errorf("clone ID = %v, want a new ID", clone.ID)
	}
}

type failingConvertedSaveProvider struct {
	*models.DefaultLocalProvider
	resp []byte
	err  error
}

func (p *failingConvertedSaveProvider) SaveConvertedMesheryPattern(_ *models.MesheryPattern) ([]byte, error) {
	return p.resp, p.err
}

func seedLegacyDesign(t *testing.T, f patternPOSTFixture) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV4())
	if err := f.db.Create(&models.MesheryPattern{
		ID:          &id,
		Name:        "legacy",
		PatternFile: "name: legacy\nversion: 0.0.1\nservices: {}\n",
		Visibility:  models.Published,
	}).Error; err != nil {
		t.Fatalf("seed legacy design: %v", err)
	}
	return id
}

func cloneLegacyDesign(t *testing.T, f patternPOSTFixture, id uuid.UUID, provider models.Provider) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/"+id.String(), strings.NewReader(`{"name":"legacy-copy"}`))
	req = mux.SetURLVars(req, map[string]string{"id": id.String()})
	rec := httptest.NewRecorder()
	f.h.CloneMesheryPatternHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	return rec
}

func TestCloneMesheryPatternHandler_PreservesConvertedSaveProviderStatus(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newPatternPOSTFixture(t)
			id := seedLegacyDesign(t, f)

			upstreamErr := models.ErrInvalidDesignVersion("not-semver", fmt.Errorf("upstream rejected design"))
			upstreamBody, err := json.Marshal(upstreamErr)
			if err != nil {
				t.Fatalf("marshal upstream error: %v", err)
			}
			provider := &failingConvertedSaveProvider{
				DefaultLocalProvider: f.provider,
				resp:                 upstreamBody,
				err:                  httputil.WithProviderStatus(upstreamErr, status),
			}

			rec := cloneLegacyDesign(t, f, id, provider)

			if rec.Code != status {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, status, rec.Body.String())
			}
			var resp meshkitErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode MeshKit error body %q: %v", rec.Body.String(), err)
			}
			if resp.Code != models.ErrInvalidDesignVersionCode {
				t.Fatalf("error code = %q, want %q", resp.Code, models.ErrInvalidDesignVersionCode)
			}
		})
	}
}

func TestCloneMesheryPatternHandler_UntaggedConvertedSaveErrorReturnsInternalServerError(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := seedLegacyDesign(t, f)

	internalErr := models.ErrDBPut(fmt.Errorf("database unavailable"))
	internalBody, err := json.Marshal(internalErr)
	if err != nil {
		t.Fatalf("marshal internal error: %v", err)
	}
	provider := &failingConvertedSaveProvider{DefaultLocalProvider: f.provider, resp: internalBody, err: internalErr}

	rec := cloneLegacyDesign(t, f, id, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	var resp meshkitErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode MeshKit error body %q: %v", rec.Body.String(), err)
	}
	if resp.Code != models.ErrDBPutCode {
		t.Fatalf("error code = %q, want %q", resp.Code, models.ErrDBPutCode)
	}
}

func TestCloneMesheryPatternHandler_ConvertedSaveValidationErrorReturnsBadRequest(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := seedLegacyDesign(t, f)

	validationErr := models.ErrInvalidDesignVersion("not-semver", fmt.Errorf("invalid design version"))
	validationBody, err := json.Marshal(validationErr)
	if err != nil {
		t.Fatalf("marshal validation error: %v", err)
	}
	provider := &failingConvertedSaveProvider{DefaultLocalProvider: f.provider, resp: validationBody, err: validationErr}

	rec := cloneLegacyDesign(t, f, id, provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	var resp meshkitErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode MeshKit error body %q: %v", rec.Body.String(), err)
	}
	if resp.Code != models.ErrInvalidDesignVersionCode {
		t.Fatalf("error code = %q, want %q", resp.Code, models.ErrInvalidDesignVersionCode)
	}
}

// A conversion save failure must surface the same status a user save would:
// the provider's tagged status verbatim, 500 for an untagged internal failure,
// and 400 only for a known client-validation code.
func TestVerifyAndConvertToDesignRendersConvertedSaveStatus(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")
	h := &Handler{registryManager: rm, log: newTestLogger(t)}
	ctx := context.WithValue(t.Context(), models.TokenCtxKey, "test-token")

	upstreamErr := models.ErrInvalidDesignVersion("not-semver", fmt.Errorf("upstream rejected design"))
	upstreamBody, err := json.Marshal(upstreamErr)
	if err != nil {
		t.Fatalf("marshal upstream error: %v", err)
	}
	internalErr := models.ErrDBPut(fmt.Errorf("database unavailable"))
	internalBody, err := json.Marshal(internalErr)
	if err != nil {
		t.Fatalf("marshal internal error: %v", err)
	}

	cases := []struct {
		name       string
		resp       []byte
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "tagged provider status",
			resp:       upstreamBody,
			err:        httputil.WithProviderStatus(upstreamErr, http.StatusUnauthorized),
			wantStatus: http.StatusUnauthorized,
			wantCode:   models.ErrInvalidDesignVersionCode,
		},
		{
			name:       "untagged internal failure",
			resp:       internalBody,
			err:        internalErr,
			wantStatus: http.StatusInternalServerError,
			wantCode:   models.ErrDBPutCode,
		},
		{
			name:       "untagged validation failure",
			resp:       upstreamBody,
			err:        upstreamErr,
			wantStatus: http.StatusBadRequest,
			wantCode:   models.ErrInvalidDesignVersionCode,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := uuid.Must(uuid.NewV4())
			snapshot := &models.MesheryPattern{
				ID:            &id,
				Name:          "demo.yaml",
				Type:          sql.NullString{String: string(models.K8sManifest), Valid: true},
				SourceContent: []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: demo\n"),
			}
			provider := &failingConvertedSaveProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}, resp: tc.resp, err: tc.err}

			err := h.VerifyAndConvertToDesign(ctx, snapshot, provider)
			if err == nil {
				t.Fatal("expected conversion save failure to be returned")
			}
			if got := providerStatusOrInternal(err); got != tc.wantStatus {
				t.Fatalf("status = %d, want %d", got, tc.wantStatus)
			}
			if got := meshkiterrors.GetCode(err); got != tc.wantCode {
				t.Fatalf("code = %q, want %q", got, tc.wantCode)
			}
		})
	}
}

// Regression tests for #25967: the saved-design event must describe the
// persisted design, not the request payload.

// Case 1: on create, the event links to the persisted design ID, not the zero
// UUID the request carried.
func TestHandlePatternPOST_EventLinksPersistedDesignOnCreate(t *testing.T) {
	f := newPatternPOSTFixture(t)

	f.post(t, `{"name":"web","designFile":{"name":"web","schemaVersion":"designs.meshery.io/v1beta1","version":"1.2.3","components":[],"relationships":[]}}`)

	id := f.onlySavedDesign(t).ID.String()
	ev := f.latestEvent(t)

	if ev.Action != models.Create {
		t.Errorf("action = %q, want %q", ev.Action, models.Create)
	}
	if got := fmt.Sprint(ev.Metadata[models.EventMetadataDesignID]); got != id {
		t.Errorf("designId = %q, want the persisted ID %s", got, id)
	}
	link, _ := ev.Metadata[models.EventMetadataDesignLink].(string)
	if !strings.Contains(link, id) || strings.Contains(link, uuid.Nil.String()) {
		t.Errorf("designLink = %q, want it to carry %s and not the zero UUID", link, id)
	}
}

// Case 2: on a full update, the event reports the version the save persisted
// (a patch bump), not the version the client submitted.
func TestHandlePatternPOST_EventReportsSavedVersionOnUpdate(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())
	f.seed(t, id)

	f.post(t, `{"id":"`+id.String()+`","name":"demo","designFile":{"id":"`+id.String()+
		`","name":"demo","schemaVersion":"designs.meshery.io/v1beta1","version":"0.0.3","components":[],"relationships":[]}}`)

	if got := f.load(t, id); !strings.Contains(got.PatternFile, "0.0.4") {
		t.Fatalf("precondition: stored pattern_file = %q, want the version bumped to 0.0.4", got.PatternFile)
	}

	ev := f.latestEvent(t)
	if ev.Action != models.Update {
		t.Errorf("action = %q, want %q", ev.Action, models.Update)
	}
	if got := fmt.Sprint(ev.Metadata[models.EventMetadataDesignVersion]); got != "0.0.4" {
		t.Errorf("designVersion = %q, want the saved 0.0.4, not the submitted 0.0.3", got)
	}
	if title, _ := ev.Metadata[models.EventMetadataHistoryTitle].(string); !strings.Contains(title, "0.0.4") {
		t.Errorf("historyTitle = %q, want it to carry the saved version 0.0.4", title)
	}
	if !strings.Contains(ev.Description, "0.0.4") {
		t.Errorf("description = %q, want the saved version 0.0.4", ev.Description)
	}
}

// Case 3: a rename-only save (no design file) emits an update event that
// carries the renamed design's name, version and real ID, not a create event
// with an empty name and the zero UUID.
func TestHandlePatternPOST_RenameOnlyEmitsUpdateEvent(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())
	f.seed(t, id)

	f.post(t, `{"id":"`+id.String()+`","name":"web-renamed"}`)

	ev := f.latestEvent(t)
	if ev.Action != models.Update {
		t.Errorf("action = %q, want %q (a rename updates an existing design)", ev.Action, models.Update)
	}
	if got := fmt.Sprint(ev.Metadata[models.EventMetadataDesignID]); got != id.String() {
		t.Errorf("designId = %q, want the renamed design %s", got, id)
	}
	if ev.ActedUpon.String() != id.String() {
		t.Errorf("actedUpon = %s, want the renamed design %s", ev.ActedUpon, id)
	}
	if link, _ := ev.Metadata[models.EventMetadataDesignLink].(string); link == "" || !strings.Contains(link, id.String()) || strings.Contains(link, uuid.Nil.String()) {
		t.Errorf("designLink = %q, want a link that carries %s and not the zero UUID", link, id)
	}
	if name := fmt.Sprint(ev.Metadata[models.EventMetadataDesignName]); name != "web-renamed" {
		t.Errorf("designName = %q, want the renamed design name", name)
	}
	if ver := fmt.Sprint(ev.Metadata[models.EventMetadataDesignVersion]); ver != "0.0.3" {
		t.Errorf("designVersion = %q, want the stored 0.0.3", ver)
	}
}

// A supplied ID that names no stored design is still a create: ID presence
// alone must not classify the save as an update (#25967 review).
func TestHandlePatternPOST_EventCreateActionForUnknownSuppliedID(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4()) // never seeded

	f.post(t, `{"id":"`+id.String()+`","name":"web","designFile":{"id":"`+id.String()+
		`","name":"web","schemaVersion":"designs.meshery.io/v1beta1","version":"1.2.3","components":[],"relationships":[]}}`)

	ev := f.latestEvent(t)
	if ev.Action != models.Create {
		t.Errorf("action = %q, want %q for a save of a design that did not exist", ev.Action, models.Create)
	}
	if got := fmt.Sprint(ev.Metadata[models.EventMetadataDesignID]); got != id.String() {
		t.Errorf("designId = %q, want the persisted ID %s", got, id)
	}
}

// transientGetProvider makes the pre-save existence read fail with a
// non-not-found error while the save itself still succeeds on the embedded
// local provider.
type transientGetProvider struct {
	*models.DefaultLocalProvider
}

func (p *transientGetProvider) GetMesheryPattern(_ *http.Request, _ string, _ string) ([]byte, error) {
	return nil, fmt.Errorf("transient read failure")
}

// A transient existence-read error must not downgrade an existing design to a
// create: the save still updates the stored row, so the event stays an update
// (#25967 review).
func TestHandlePatternPOST_TransientExistenceReadDoesNotDowngradeToCreate(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())
	f.seed(t, id)
	provider := &transientGetProvider{DefaultLocalProvider: f.provider}

	rec := f.doPostWithProvider(`{"id":"`+id.String()+`","name":"demo","designFile":{"id":"`+id.String()+
		`","name":"demo","schemaVersion":"designs.meshery.io/v1beta1","version":"0.0.3","components":[],"relationships":[]}}`, provider)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	ev := f.latestEvent(t)
	if ev.Action != models.Update {
		t.Errorf("action = %q, want %q (a transient read error must not classify an existing design as create)", ev.Action, models.Update)
	}
}

// A zero UUID supplied as a non-nil ID is not a reference to a stored design,
// so the save is a create on both provider paths (#25967 review).
func TestHandlePatternPOST_ZeroUUIDSuppliedIDIsCreate(t *testing.T) {
	f := newPatternPOSTFixture(t)
	zero := uuid.Nil

	f.post(t, `{"id":"`+zero.String()+`","name":"web","designFile":{"id":"`+zero.String()+
		`","name":"web","schemaVersion":"designs.meshery.io/v1beta1","version":"1.2.3","components":[],"relationships":[]}}`)

	if ev := f.latestEvent(t); ev.Action != models.Create {
		t.Errorf("action = %q, want %q for a zero-UUID save", ev.Action, models.Create)
	}
}

// persistedDesign keeps the stored row's identity even when its design file
// cannot be decoded, so a rename-only save never loses its ID and name; a
// response with no row is the only genuine fallback (#25967 review).
func TestPersistedDesign_UndecodableFileKeepsRowIdentity(t *testing.T) {
	id := uuid.Must(uuid.NewV4())

	file, ok := persistedDesign([]byte(`[{"id":"` + id.String() + `","name":"web-renamed","patternFile":"@@ not a design @@"}]`))
	if !ok {
		t.Fatal("ok = false, want true: an existing row's identity must be kept")
	}
	if file.ID.String() != id.String() {
		t.Errorf("id = %s, want %s", file.ID, id)
	}
	if file.Name != "web-renamed" {
		t.Errorf("name = %q, want web-renamed", file.Name)
	}

	if _, ok := persistedDesign([]byte(`[]`)); ok {
		t.Error("ok = true for an empty array, want false (no row to describe)")
	}
	if _, ok := persistedDesign([]byte(`{"not":"an array"}`)); ok {
		t.Error("ok = true for a non-array response, want false")
	}
}

func TestDesignPostPayload_TracksDesignFilePresence(t *testing.T) {
	cases := map[string]struct {
		body string
		want bool
	}{
		"designFile":       {`{"designFile":{"name":"d"}}`, true},
		"patternFile":      {`{"patternFile":{"name":"d"}}`, true},
		"design_file":      {`{"design_file":{"name":"d"}}`, true},
		"pattern_file":     {`{"pattern_file":{"name":"d"}}`, true},
		"empty designFile": {`{"designFile":{}}`, true},
		"absent":           {`{"name":"d"}`, false},
		"null designFile":  {`{"designFile":null}`, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var p DesignPostPayload
			if err := json.Unmarshal([]byte(tc.body), &p); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if p.designFilePresent != tc.want {
				t.Errorf("designFilePresent = %v, want %v", p.designFilePresent, tc.want)
			}
		})
	}

	var reused DesignPostPayload
	_ = json.Unmarshal([]byte(`{"designFile":{"name":"d"}}`), &reused)
	if err := json.Unmarshal([]byte(`{"name":"d"}`), &reused); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if reused.designFilePresent {
		t.Errorf("designFilePresent stayed true on a reused payload without a design file")
	}
}

func TestHandlePatternUpdate_WithoutIDDoesNotPanicWhenProviderLeavesIDUnset(t *testing.T) {
	f := newPatternPOSTFixture(t)
	savedID := uuid.Must(uuid.NewV4())
	// Like the remote provider, return the saved design without setting the ID of the request's pattern.
	provider := &failingPatternSaveProvider{
		DefaultLocalProvider: f.provider,
		resp:                 []byte(`[{"id":"` + savedID.String() + `","name":"demo"}]`),
	}

	body := `{"name":"envelope","patternData":{"name":"demo"}}`
	req := httptest.NewRequest(http.MethodPut, "/api/pattern/manifest", strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"sourcetype": "manifest"})
	rec := httptest.NewRecorder()
	f.h.handlePatternUpdate(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), savedID.String()) {
		t.Fatalf("body = %s, want the saved design %s", rec.Body.String(), savedID)
	}
}
