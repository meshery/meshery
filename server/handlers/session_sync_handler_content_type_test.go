package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

// TestSessionSyncHandlerSetsJSONContentType pins that the JSON session payload
// is labelled as JSON. Without an explicit header net/http sniffs the body and
// serves `text/plain; charset=utf-8`, so clients that key off Content-Type
// treat the session sync response as plain text.
func TestSessionSyncHandlerSetsJSONContentType(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	h := &Handler{
		config: &models.HandlerConfig{AdapterTracker: newMockAdaptersTracker()},
		log:    log,
	}
	provider := &userSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}

	pref := &models.Preference{SelectedOrganizationID: "session-sync-test-org"}

	req := httptest.NewRequest(http.MethodGet, "/api/system/sync", nil)
	rec := httptest.NewRecorder()

	h.SessionSyncHandler(rec, req, pref, &models.User{}, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	// The committed response header is what clients see: a header set after the
	// body is written would not reach them, so assert on the written response.
	if ct := rec.Result().Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("committed Content-Type = %q, want application/json", ct)
	}
	if !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("body is not valid JSON: %s", rec.Body.String())
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("session sync body is not a JSON object: %v", err)
	}
	// An empty object or a null payload also decodes, so pin that the session
	// payload carries the preference it was handed: the preferences object is
	// inlined, so the value must appear at the top level.
	raw, ok := got["selectedOrganizationId"]
	if !ok {
		t.Fatalf("session sync body has no selectedOrganizationId; body: %s", rec.Body.String())
	}
	var orgID string
	if err := json.Unmarshal(raw, &orgID); err != nil {
		t.Fatalf("selectedOrganizationId is not a string: %v", err)
	}
	if orgID != pref.SelectedOrganizationID {
		t.Fatalf("selectedOrganizationId = %q, want %q", orgID, pref.SelectedOrganizationID)
	}
}

// TestSessionSyncHandlerMarshalFailureReturnsMeshkitError pins that an encoding
// failure is reported as a JSON MeshKit error with HTTP 500, rather than a
// committed success response or a partially written payload. json.Marshal
// refuses a preference carrying a value that has no JSON representation (a
// channel here), so the handler must not have written a 200 header first.
func TestSessionSyncHandlerMarshalFailureReturnsMeshkitError(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	h := &Handler{
		config: &models.HandlerConfig{AdapterTracker: newMockAdaptersTracker()},
		log:    log,
	}
	provider := &userSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}

	pref := &models.Preference{
		DashboardPreferences: map[string]interface{}{"unsupported": make(chan int)},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/system/sync", nil)
	rec := httptest.NewRecorder()

	h.SessionSyncHandler(rec, req, pref, &models.User{}, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	if ct := rec.Result().Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("committed Content-Type = %q, want application/json; charset=utf-8", ct)
	}
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not a JSON object: %v; body: %s", err, rec.Body.String())
	}
	if body.Code != models.ErrMarshalCode {
		t.Fatalf("error code = %q, want %q; body: %s", body.Code, models.ErrMarshalCode, rec.Body.String())
	}
	if body.Error == "" {
		t.Fatalf("error body has no message: %s", rec.Body.String())
	}
}
