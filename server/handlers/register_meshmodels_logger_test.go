package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
)

// When the registry logger cannot be set up, a CSV import must stop after
// reporting that error. It used to keep going, so the client got a second
// JSON document appended to the 500 body and a second error event was stored.
func TestRegisterMeshmodels_CSVLoggerFailure_StopsAfterOneError(t *testing.T) {
	loggerErr := errors.New("mkdir /home/meshery/.meshery: read-only file system")
	calls := 0
	orig := setRegistryLogger
	setRegistryLogger = func(bool) error {
		calls++
		return loggerErr
	}
	t.Cleanup(func() { setRegistryLogger = orig })

	h, provider := newDeleteConnectionFixture(t)
	body := `{"uploadType":"csv","importBody":{"modelCsv":"","componentCsv":"","relationshipCsv":""}}`
	req := httptest.NewRequest(http.MethodPost, "/api/meshmodels/register", strings.NewReader(body))
	rec := httptest.NewRecorder()

	h.RegisterMeshmodels(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	if calls != 1 {
		t.Fatalf("setRegistryLogger called %d times, want 1", calls)
	}
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}

	dec := json.NewDecoder(strings.NewReader(rec.Body.String()))
	var first map[string]any
	if err := dec.Decode(&first); err != nil {
		t.Fatalf("decode response body: %v; body: %s", err, rec.Body.String())
	}
	if msg, _ := first["error"].(string); !strings.Contains(msg, "Error setting logger") {
		t.Fatalf("error = %q, want it to mention the logger failure", msg)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		t.Fatalf("response body holds more than one JSON document: %s", rec.Body.String())
	}

	var stored []events.Event
	if err := provider.GenericPersister.Find(&stored).Error; err != nil {
		t.Fatalf("load events: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("stored %d events, want 1: %+v", len(stored), stored)
	}
	if stored[0].Description != "Error setting logger" {
		t.Fatalf("event description = %q, want %q", stored[0].Description, "Error setting logger")
	}
	if stored[0].Severity != events.Error {
		t.Fatalf("event severity = %q, want %q", stored[0].Severity, events.Error)
	}
}
