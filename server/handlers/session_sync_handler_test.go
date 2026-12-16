package handlers

import (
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

	req := httptest.NewRequest(http.MethodGet, "/api/system/sync", nil)
	rec := httptest.NewRecorder()

	h.SessionSyncHandler(rec, req, &models.Preference{}, &models.User{}, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
}
