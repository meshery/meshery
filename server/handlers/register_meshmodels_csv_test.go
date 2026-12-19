package handlers

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	schemav1beta1 "github.com/meshery/schemas/models/v1beta1"
)

// A CSV import without a relationships CSV (mesheryctl sends an empty data URL for it) must reach
// MeshKit with no relationships source. A path to an empty file used to be parsed and to fail with EOF.
func TestRegisterMeshmodels_CSVWithoutRelationships(t *testing.T) {
	csvDir := filepath.Join("..", "..", "mesheryctl", "templates", "template-csvs")
	dataURL := func(name string) string {
		data, err := os.ReadFile(filepath.Join(csvDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return "data:text/csv;base64," + base64.StdEncoding.EncodeToString(data)
	}

	tests := []struct {
		name          string
		relationships string
	}{
		{"no relationships CSV", "data:text/csv;base64,"},
		{"with the relationships CSV", dataURL("Relationships.csv")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			h, provider := newDeleteConnectionFixture(t)
			var importRequest schemav1beta1.ImportRequest
			importRequest.UploadType = "csv"
			importRequest.ImportBody.ModelCsv = dataURL("Models.csv")
			importRequest.ImportBody.ComponentCsv = dataURL("Components.csv")
			importRequest.ImportBody.RelationshipCSV = tc.relationships
			body, err := json.Marshal(importRequest)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/meshmodels/register", strings.NewReader(string(body)))
			rec := httptest.NewRecorder()

			h.RegisterMeshmodels(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
			}
		})
	}
}
