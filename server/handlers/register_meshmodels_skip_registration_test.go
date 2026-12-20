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
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models"
)

// A file import with registration skipped must still produce the model on
// disk. It used to drop the upload along with its temporary file while the
// client reported a generated model.
func TestRegisterMeshmodels_SkipRegistration_RetainsGeneratedModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	h, provider := newDeleteConnectionFixture(t)

	modelDefinition := []byte(`{
  "schemaVersion": "models.meshery.io/v1beta1",
  "name": "retained-model",
  "displayName": "Retained Model",
  "version": "1.2.3",
  "category": {"name": "Uncategorized"},
  "subCategory": "Uncategorized",
  "registrant": {"kind": "github", "hostname": "github.com"},
  "status": "enabled",
  "metadata": {}
}`)
	payload, err := json.Marshal(map[string]interface{}{
		"uploadType": "file",
		"register":   false,
		"importBody": map[string]interface{}{
			"file_name":  "model.json",
			"model_file": base64.StdEncoding.EncodeToString(modelDefinition),
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/meshmodels/register", strings.NewReader(string(payload)))
	rec := httptest.NewRecorder()

	h.RegisterMeshmodels(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "registration skipped") || !strings.Contains(body, "retained-model") {
		t.Errorf("expected the response to report the retained model, got: %s", body)
	}

	modelPath := filepath.Join(home, utils.RegistryLocation, "retained-model", "1.2.3", utils.DefVersion, "model.json")
	data, err := os.ReadFile(modelPath)
	if err != nil {
		t.Fatalf("expected the generated model at %s, got: %v", modelPath, err)
	}

	var retained struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &retained); err != nil {
		t.Fatalf("unmarshal retained model: %v", err)
	}
	if retained.Name != "retained-model" {
		t.Errorf("retained model name = %q, want %q", retained.Name, "retained-model")
	}
}
