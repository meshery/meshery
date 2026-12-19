package handlers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	gopolicies "github.com/meshery/meshery/server/policies"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	pattern "github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Designs saved before schemas v1.3.152 spell a component's model and
// registrant keys in snake_case, and published catalog designs also carry the
// registrant's environments, sub_type and credential_id. These tests push one
// such design through each handler that decodes a stored design and then
// returns or saves it, and require every value to survive.
const (
	legacyModelID      = "0a0a0a0a-0a0a-4a0a-8a0a-0a0a0a0a0a0a"
	legacyOwnerID      = "0b0b0b0b-0b0b-4b0b-8b0b-0b0b0b0b0b0b"
	legacyOrgID        = "0c0c0c0c-0c0c-4c0c-8c0c-0c0c0c0c0c0c"
	legacyCredentialID = "0d0d0d0d-0d0d-4d0d-8d0d-0d0d0d0d0d0d"
)

const legacyDesignJSON = `{
  "id": "11111111-1111-4111-8111-111111111111",
  "name": "legacy-design",
  "schemaVersion": "designs.meshery.io/v1beta3",
  "version": "0.0.1",
  "customTopLevel": {"buildId": 9007199254740993},
  "components": [{
    "id": "22222222-2222-4222-8222-222222222222",
    "schemaVersion": "components.meshery.io/v1beta1",
    "version": "v1.0.0",
    "displayName": "web",
    "description": "",
    "customComponent": {"enabled": true},
    "format": "JSON",
    "model": {
      "id": "33333333-3333-4333-8333-333333333333",
      "name": "kubernetes",
      "version": "v1.31.0",
      "displayName": "Kubernetes",
      "connection_id": "` + legacyModelID + `",
      "components_count": 7,
      "relationships_count": 5,
      "created_at": "2024-01-02T03:04:05Z",
      "updated_at": "2024-02-03T04:05:06Z",
      "registrant": {
        "id": "` + legacyModelID + `",
        "name": "github",
        "kind": "github",
        "type": "registry",
        "sub_type": "git",
        "credential_id": "` + legacyCredentialID + `",
        "user_id": "` + legacyOwnerID + `",
        "created_at": "2024-01-02T03:04:05Z",
        "updated_at": "2024-02-03T04:05:06Z",
        "environments": [{
          "id": "44444444-4444-4444-8444-444444444444",
          "name": "prod",
          "organization_id": "` + legacyOrgID + `",
          "created_at": "2024-03-04T05:06:07Z",
          "updated_at": "2024-03-05T05:06:07Z"
        }]
      }
    },
    "component": {"kind": "Deployment", "version": "apps/v1", "schema": "{}"},
    "configuration": {"spec": {"replicas": 3}}
  }]
}`

// firstComponent returns the first component of a design file, as the JSON the
// design is saved and returned as.
func firstComponent(t *testing.T, designFile string) map[string]any {
	t.Helper()
	var doc struct {
		Components []map[string]any `json:"components"`
	}
	require.NoError(t, json.Unmarshal([]byte(designFile), &doc), designFile)
	require.NotEmpty(t, doc.Components, designFile)
	return doc.Components[0]
}

// requireLegacyValuesKept asserts every legacy value in legacyDesignJSON is in
// the design under its current key. designFile may be JSON or YAML.
func requireLegacyValuesKept(t *testing.T, designFile string) {
	t.Helper()
	var pf any
	require.NoError(t, encoding.Unmarshal([]byte(designFile), &pf))
	asJSON, err := json.Marshal(pf)
	require.NoError(t, err)
	comp := firstComponent(t, string(asJSON))

	model, ok := comp["model"].(map[string]any)
	require.True(t, ok, "component has no model: %s", asJSON)
	assert.Equal(t, legacyModelID, model["registrantId"], "registrantId")
	assert.EqualValues(t, 7, model["componentsCount"], "componentsCount")
	assert.EqualValues(t, 5, model["relationshipsCount"], "relationshipsCount")
	assert.Contains(t, model["createdAt"], "2024-01-02T03:04:05", "model createdAt")

	reg, ok := model["registrant"].(map[string]any)
	require.True(t, ok, "model has no registrant: %s", asJSON)
	assert.Equal(t, legacyOwnerID, reg["owner"], "registrant owner")
	assert.Equal(t, "git", reg["subType"], "registrant subType")
	assert.Equal(t, legacyCredentialID, reg["credentialId"], "registrant credentialId")
	assert.Contains(t, reg["createdAt"], "2024-01-02T03:04:05", "registrant createdAt")
	assert.Contains(t, reg["updatedAt"], "2024-02-03T04:05:06", "registrant updatedAt")

	envs, ok := reg["environments"].([]any)
	require.True(t, ok && len(envs) == 1, "registrant environments: %s", asJSON)
	env := envs[0].(map[string]any)
	assert.Equal(t, legacyOrgID, env["organizationId"], "environment organizationId")
	assert.Contains(t, env["createdAt"], "2024-03-04T05:06:07", "environment createdAt")

}

// TestGetMesheryPatternHandler_LegacyDesignKeepsRegistrant reads a stored design
// written before the model and registrant keys were renamed.
func TestGetMesheryPatternHandler_LegacyDesignKeepsRegistrant(t *testing.T) {
	f := newPatternPOSTFixture(t)
	id := uuid.Must(uuid.NewV4())
	require.NoError(t, f.db.Create(&models.MesheryPattern{ID: &id, Name: "legacy", PatternFile: legacyDesignJSON, Visibility: models.Private}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/"+id.String(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": id.String()})
	rec := httptest.NewRecorder()
	f.h.GetMesheryPatternHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, f.provider)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var got struct {
		PatternFile string `json:"patternFile"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.NotEmpty(t, got.PatternFile, rec.Body.String())
	requireLegacyValuesKept(t, got.PatternFile)
}

// TestHandlePatternPOST_LegacyDesignKeepsRegistrant saves a design the editor
// opened from an older save and checks what is stored.
func TestHandlePatternPOST_LegacyDesignKeepsRegistrant(t *testing.T) {
	f := newPatternPOSTFixture(t)
	body, err := json.Marshal(map[string]any{
		"name":       "legacy-design",
		"designFile": json.RawMessage(legacyDesignJSON),
	})
	require.NoError(t, err)
	f.post(t, string(body))

	var stored models.MesheryPattern
	require.NoError(t, f.db.First(&stored, "name = ?", "legacy-design").Error)
	// A save stores a component's model as a reference, so the registrant's
	// other keys are not stored; the reference must still name its model and
	// registrant.
	requireModelReferenceKept(t, stored.PatternFile)

	dec := json.NewDecoder(strings.NewReader(stored.PatternFile))
	dec.UseNumber()
	var saved map[string]any
	require.NoError(t, dec.Decode(&saved))
	customTopLevel, ok := saved["customTopLevel"].(map[string]any)
	require.True(t, ok)
	buildID, ok := customTopLevel["buildId"].(json.Number)
	require.True(t, ok)
	assert.Equal(t, "9007199254740993", buildID.String())
	assert.Equal(t, map[string]any{"enabled": true}, firstComponent(t, stored.PatternFile)["customComponent"])
}

func requireModelReferenceKept(t *testing.T, designFile string) {
	t.Helper()
	comp := firstComponent(t, designFile)
	ref, ok := comp["modelReference"].(map[string]any)
	require.True(t, ok, "component has no modelReference: %s", designFile)
	assert.Equal(t, "kubernetes", ref["name"])
	assert.Equal(t, "v1.31.0", ref["version"])
	assert.Equal(t, "github", ref["registrant"].(map[string]any)["kind"])
}

// TestDownloadMesheryPatternHandler_OCIExportKeepsLegacyRegistrant reads
// design.yml back out of an OCI export of a stored legacy design.
func TestDownloadMesheryPatternHandler_OCIExportKeepsLegacyRegistrant(t *testing.T) {
	requireLegacyValuesKept(t, fileFromImageTarball(t, legacyOCIExport(t), "design.yml"))
}

// legacyOCIExport exports the stored legacy design as an OCI image and
// returns the image tarball.
func legacyOCIExport(t *testing.T) []byte {
	t.Helper()
	log, err := logger.New("test", logger.Options{})
	require.NoError(t, err)
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "legacy-oci.db")})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(events.Event{}, models.MesheryPattern{}))
	rm, err := registry.NewRegistryManager(&db)
	require.NoError(t, err)

	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config:          &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("Events")},
		log:             log,
		SystemID:        &systemID,
		registryManager: rm,
	}
	patID := uuid.Must(uuid.NewV4())
	prov := &roundtripProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{
			EventsPersister:  &models.EventsPersister{DB: &db},
			GenericPersister: &db,
		},
		patterns: map[string]*models.MesheryPattern{
			patID.String(): {
				ID:            &patID,
				Name:          "legacy-design",
				PatternFile:   legacyDesignJSON,
				SourceContent: []byte(legacyDesignJSON),
				Type:          sql.NullString{String: "design", Valid: true},
			},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String()+"?oci=true", nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
	req.Header.Set("token", "test-token")
	rec := httptest.NewRecorder()
	h.DownloadMesheryPatternHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, prov)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	return rec.Body.Bytes()
}

// TestConvertFileToDesign_LegacyDesignKeepsRegistrant imports an old design as
// a JSON file, a YAML file and an OCI archive.
func TestConvertFileToDesign_LegacyDesignKeepsRegistrant(t *testing.T) {
	var asYAML any
	require.NoError(t, json.Unmarshal([]byte(legacyDesignJSON), &asYAML))
	yamlBytes, err := encoding.Marshal(asYAML)
	require.NoError(t, err)

	archive := legacyOCIExport(t)

	tests := []struct {
		name     string
		fileName string
		data     []byte
	}{
		{"json file", "legacy.json", []byte(legacyDesignJSON)},
		{"yaml file", "legacy.yml", yamlBytes},
		{"oci archive exported from a legacy design", "legacy.tar", archive},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			log, err := logger.New("test", logger.Options{})
			require.NoError(t, err)
			got, _, err := ConvertFileToDesign(FileToImport{FileName: tc.fileName, Data: tc.data}, nil, log)
			require.NoError(t, err)
			out, err := encoding.Marshal(got)
			require.NoError(t, err)
			requireLegacyValuesKept(t, string(out))
		})
	}
}

// fileFromImageTarball returns the named file from the first layer of an image
// tarball that holds it.
func fileFromImageTarball(t *testing.T, tarball []byte, name string) string {
	t.Helper()
	tr := tar.NewReader(bytes.NewReader(tarball))
	for {
		h, err := tr.Next()
		require.NoError(t, err, "%s not found in the image tarball", name)
		data, err := io.ReadAll(tr)
		require.NoError(t, err)
		if found, ok := fileInTar(data, name); ok {
			return found
		}
		_ = h
	}
}

func fileInTar(data []byte, name string) (string, bool) {
	var r io.Reader = bytes.NewReader(data)
	if zr, err := gzip.NewReader(bytes.NewReader(data)); err == nil {
		r = zr
	}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err != nil {
			return "", false
		}
		if strings.HasSuffix(h.Name, name) {
			b, err := io.ReadAll(tr)
			if err != nil {
				return "", false
			}
			return string(b), true
		}
	}
}

// TestEvaluateDesign_LegacyDesignKeepsRegistrant sends a legacy-keyed design
// through relationship evaluation, which decodes the request body into a design
// and returns the whole design.
func TestEvaluateDesign_LegacyDesignKeepsRegistrant(t *testing.T) {
	var req pattern.EvaluationRequest
	body := `{"design":` + legacyDesignJSON + `}`
	require.NoError(t, json.Unmarshal([]byte(body), &req))

	h := &Handler{log: newTestLogger(t), GoEngine: gopolicies.NewGoEngine(newTestLogger(t))}
	res, err := h.EvaluateDesign(context.Background(), req, MAX_RE_EVALUATION_DEPTH)
	require.NoError(t, err)

	out, err := json.Marshal(res.Design)
	require.NoError(t, err)
	// The evaluation design holds a component's model as a reference only.
	requireModelReferenceKept(t, string(out))
}

// TestConvertFileToDesign_ArchiveWithTwoDesignFiles imports an OCI image whose
// layer holds two design.yml files. Only the one meshkit selects (the last
// match) is imported; the other must not leak into the result.
func TestConvertFileToDesign_ArchiveWithTwoDesignFiles(t *testing.T) {
	first := strings.Replace(legacyDesignJSON, `"displayName": "web"`, `"displayName": "first"`, 1)
	last := strings.Replace(legacyDesignJSON, `"displayName": "web"`, `"displayName": "last"`, 1)
	require.NotEqual(t, legacyDesignJSON, last)

	var layer bytes.Buffer
	tw := tar.NewWriter(&layer)
	for _, f := range []struct{ name, content string }{{"a/design.yml", first}, {"b/design.yml", last}} {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.content))}))
		_, err := tw.Write([]byte(f.content))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	l, err := tarball.LayerFromOpener(func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(layer.Bytes())), nil })
	require.NoError(t, err)
	img, err := mutate.AppendLayers(empty.Image, l)
	require.NoError(t, err)
	ref, err := name.NewTag("two-designs:latest")
	require.NoError(t, err)
	var archive bytes.Buffer
	require.NoError(t, tarball.Write(ref, img, &archive))

	log, err := logger.New("test", logger.Options{})
	require.NoError(t, err)
	got, _, err := ConvertFileToDesign(FileToImport{FileName: "two.tar", Data: archive.Bytes()}, nil, log)
	require.NoError(t, err)
	out, err := encoding.Marshal(got)
	require.NoError(t, err)
	assert.Equal(t, "last", firstComponent(t, string(out))["displayName"])
	requireLegacyValuesKept(t, string(out))
}
