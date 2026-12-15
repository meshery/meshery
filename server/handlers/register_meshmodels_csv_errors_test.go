package handlers

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
)

// A bad relationship CSV must be reported as a relationship CSV problem. The
// error event used to name the Model CSV, which sent users to the wrong file.
func TestRegisterMeshmodels_CSVBadRelationshipCSV_NamesRelationshipCSV(t *testing.T) {
	// The CSV branch opens registry log files under $HOME.
	t.Setenv("HOME", t.TempDir())

	csvDataURL := "data:text/csv;base64," + base64.StdEncoding.EncodeToString([]byte("a,b\n1,2\n"))
	reqBody, err := json.Marshal(map[string]any{
		"uploadType": "csv",
		"importBody": map[string]string{
			"model_csv":        csvDataURL,
			"component_csv":    csvDataURL,
			"relationship_csv": "not a data URL",
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	h, provider := newDeleteConnectionFixture(t)
	req := httptest.NewRequest(http.MethodPost, "/api/meshmodels/register", strings.NewReader(string(reqBody)))
	rec := httptest.NewRecorder()

	h.RegisterMeshmodels(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	var stored []events.Event
	if err := provider.GenericPersister.Find(&stored).Error; err != nil {
		t.Fatalf("load events: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("stored %d events, want 1: %+v", len(stored), stored)
	}
	if want := "Error fetching or decoding Relationship CSV"; stored[0].Description != want {
		t.Fatalf("event description = %q, want %q", stored[0].Description, want)
	}
}
