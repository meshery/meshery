package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/registration"
)

// importFolder runs the registration steps of RegisterMeshmodels on a folder
// and returns the response body the client receives.
func importFolder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	store := models.NewRegistrationFailureLogHandler()
	helper := registration.NewRegistrationHelper(t.TempDir(), nil, store)
	helper.Register(registration.NewDir(dir))

	var mu sync.Mutex
	var response models.RegistryAPIResponse
	(&Handler{}).handleRegistrationAndError(helper, &mu, &response, store)
	body, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// TestImportResponseSaysWhyEntitiesFailed checks that the import response
// carries the reason each entity was refused, for mesheryctl and the UI.
func TestImportResponseSaysWhyEntitiesFailed(t *testing.T) {
	const model = `{"schemaVersion":"models.meshery.io/v1beta1","name":"my-model"}`

	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "component with an unsupported schemaVersion",
			files: map[string]string{
				"model.json":          model,
				"components/pod.json": `{"schemaVersion":"components.meshery.io/v1alpha1","displayName":"Pod"}`,
			},
			want: "Not a valid component definition",
		},
		{
			name: "package without a model definition",
			files: map[string]string{
				"components/pod.json": `{"schemaVersion":"components.meshery.io/v1beta2","displayName":"Pod"}`,
			},
			want: "model definition not found in imported package",
		},
		{
			// A MeshKit error already; it must stay as it is.
			name: "model without a registrant",
			files: map[string]string{
				"model.json":          model,
				"components/pod.json": `{"schemaVersion":"components.meshery.io/v1beta2","displayName":"Pod"}`,
			},
			want: "does not have registrant information",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := importFolder(t, tt.files)
			if !strings.Contains(body, tt.want) {
				t.Errorf("response does not contain %q: %s", tt.want, body)
			}
		})
	}
}
