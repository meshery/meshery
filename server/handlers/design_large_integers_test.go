package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Intent: an integer above 2^53 in a design configuration comes back unchanged
// from design GET, OCI export and file import. 9007199254740993 is 2^53 + 1,
// the first integer a float64 cannot hold. runAsUser is an int64 in Kubernetes.
const largeInteger = "9007199254740993"

const largeIntegerDesignJSON = `{
  "id": "11111111-1111-4111-8111-111111111111",
  "name": "large-integer",
  "schemaVersion": "designs.meshery.io/v1beta3",
  "version": "0.0.1",
  "components": [{
    "id": "22222222-2222-4222-8222-222222222222",
    "schemaVersion": "components.meshery.io/v1beta1",
    "version": "v1.0.0",
    "displayName": "web",
    "format": "JSON",
    "component": {"kind": "Deployment", "version": "apps/v1", "schema": "{}"},
    "configuration": {"spec": {"replicas": 3, "template": {"spec": {"securityContext": {"runAsUser": ` + largeInteger + `}}}}}
  }]
}`

// largeIntegerDesignYAML is typed out rather than converted from the JSON
// above: converting would round the integer before the code under test runs.
const largeIntegerDesignYAML = `id: 11111111-1111-4111-8111-111111111111
name: large-integer
schemaVersion: designs.meshery.io/v1beta3
version: 0.0.1
components:
  - id: 22222222-2222-4222-8222-222222222222
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: web
    format: JSON
    component:
      kind: Deployment
      version: apps/v1
      schema: "{}"
    configuration:
      spec:
        replicas: 3
        template:
          spec:
            securityContext:
              runAsUser: ` + largeInteger + `
`

// requireLargeIntegerKept reads runAsUser as the text the design file spells it
// with, so the check itself cannot round. A JSON document is also YAML.
func requireLargeIntegerKept(t *testing.T, designFile string) {
	t.Helper()
	var doc struct {
		Components []struct {
			Configuration struct {
				Spec struct {
					Template struct {
						Spec struct {
							SecurityContext struct {
								RunAsUser yaml.Node `yaml:"runAsUser"`
							} `yaml:"securityContext"`
						} `yaml:"spec"`
					} `yaml:"template"`
				} `yaml:"spec"`
			} `yaml:"configuration"`
		} `yaml:"components"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(designFile), &doc), designFile)
	require.Len(t, doc.Components, 1, designFile)
	got := doc.Components[0].Configuration.Spec.Template.Spec.SecurityContext.RunAsUser
	assert.Equal(t, largeInteger, got.Value)
	assert.Equal(t, "!!int", got.Tag)
}

func TestGetMesheryPatternHandler_KeepsLargeInteger(t *testing.T) {
	for name, stored := range map[string]string{"json": largeIntegerDesignJSON, "yaml": largeIntegerDesignYAML} {
		t.Run(name, func(t *testing.T) {
			f := newPatternPOSTFixture(t)
			id := uuid.Must(uuid.NewV4())
			require.NoError(t, f.db.Create(&models.MesheryPattern{ID: &id, Name: "large-integer", PatternFile: stored, Visibility: models.Private}).Error)

			req := httptest.NewRequest(http.MethodGet, "/api/pattern/"+id.String(), nil)
			req = mux.SetURLVars(req, map[string]string{"id": id.String()})
			rec := httptest.NewRecorder()
			f.h.GetMesheryPatternHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, f.provider)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			var got struct {
				PatternFile string `json:"patternFile"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			requireLargeIntegerKept(t, got.PatternFile)
		})
	}
}

func TestDownloadMesheryPatternHandler_OCIExportKeepsLargeInteger(t *testing.T) {
	for name, stored := range map[string]string{"json": largeIntegerDesignJSON, "yaml": largeIntegerDesignYAML} {
		t.Run(name, func(t *testing.T) {
			requireLargeIntegerKept(t, fileFromImageTarball(t, exportAsOCI(t, stored), "design.yml"))
		})
	}
}

// TestDesignFileImportHandler_KeepsLargeInteger posts each file form to the
// import endpoint and reads the design back from the database.
func TestDesignFileImportHandler_KeepsLargeInteger(t *testing.T) {
	tests := []struct {
		fileName string
		data     []byte
	}{
		{"design.json", []byte(largeIntegerDesignJSON)},
		{"design.yml", []byte(largeIntegerDesignYAML)},
		{"design.yaml", []byte(largeIntegerDesignYAML)},
		{"design.tar", exportAsOCI(t, largeIntegerDesignJSON)},
	}
	for _, tc := range tests {
		t.Run(tc.fileName, func(t *testing.T) {
			f := newPatternPOSTFixture(t)
			name := "imported"
			var body pattern.MesheryPatternImportRequestBody
			require.NoError(t, body.FromMesheryPatternImportFilePayload(pattern.MesheryPatternImportFilePayload{
				Name: &name, FileName: tc.fileName, File: tc.data,
			}))
			bodyJSON, err := json.Marshal(body)
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", bytes.NewReader(bodyJSON))
			rec := httptest.NewRecorder()
			f.h.DesignFileImportHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, f.provider)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			var stored models.MesheryPattern
			require.NoError(t, f.db.First(&stored, "name = ?", name).Error)
			require.True(t, strings.HasPrefix(stored.PatternFile, "{"), "import stores the design as JSON: %s", stored.PatternFile)
			requireLargeIntegerKept(t, stored.PatternFile)
		})
	}
}
