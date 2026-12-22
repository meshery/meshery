package handlers

import (
	"archive/tar"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// TestDownloadMesheryPatternHandler_OCIExportDesignNames exports designs as OCI
// images. The design name becomes the image's repository name, so a name with
// characters a repository name does not allow used to fail the export.
func TestDownloadMesheryPatternHandler_OCIExportDesignNames(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	require.NoError(t, err)

	db, err := database.New(database.Options{
		Engine:   database.SQLITE,
		Filename: filepath.Join(t.TempDir(), "oci-export.db"),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(events.Event{}, models.MesheryPattern{}))

	rm, err := registry.NewRegistryManager(&db)
	require.NoError(t, err)

	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		config: &models.HandlerConfig{
			EventBroadcaster: models.NewBroadcaster("Events"),
		},
		log:             log,
		SystemID:        &systemID,
		registryManager: rm,
	}
	user := &models.User{
		ID:        uuid.Must(uuid.NewV4()),
		FirstName: "Test",
		LastName:  "User",
	}
	baseProvider := &models.DefaultLocalProvider{
		EventsPersister:  &models.EventsPersister{DB: &db},
		GenericPersister: &db,
	}

	tests := []struct {
		name           string
		designName     string
		wantRepository string
	}{
		// Names that already exported keep the repository name they had.
		{"nginx-demo", "nginx-demo", "nginx-demo"},
		{"Nginx Demo v2.0", "Nginx Demo v2.0", "nginxdemov2.0"},
		// Names that used to fail the export.
		{"My Design (1)", "My Design (1)", "mydesign-1"},
		{"nginx: prod", "nginx: prod", "nginx-prod"},
		{"nginx/prod", "nginx/prod", "nginx-prod"},
		{"a", "a", "a-design"},
		{"300-character name", strings.Repeat("a", 300), strings.Repeat("a", 255)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			patID := uuid.Must(uuid.NewV4())
			designFile := fmt.Sprintf("name: %q\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents: []\n", tt.designName)
			prov := &roundtripProvider{
				DefaultLocalProvider: baseProvider,
				patterns: map[string]*models.MesheryPattern{
					patID.String(): {
						ID:            &patID,
						Name:          tt.designName,
						PatternFile:   designFile,
						SourceContent: []byte(designFile),
						Type:          sql.NullString{String: "design", Valid: true},
					},
				},
			}

			req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String()+"?oci=true", nil)
			req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
			req.Header.Set("token", "test-token")
			rec := httptest.NewRecorder()

			h.DownloadMesheryPatternHandler(rec, req, nil, user, prov)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Equal(t, "application/tar", rec.Header().Get("Content-Type"))
			assert.Equal(t, []string{tt.wantRepository + ":latest"}, ociTarballRepoTags(t, rec.Body.Bytes()))
		})
	}
}

// designWithMetadataJSON is a design whose metadata holds keys the design
// schema does not name, one of them nested.
const designWithMetadataJSON = `{
  "name": "web",
  "version": "1.2.3",
  "schemaVersion": "designs.meshery.io/v1beta1",
  "metadata": {
    "team": "blue",
    "release": {"channel": "prod", "stages": [{"name": "canary", "weight": 10}]},
    "replicas": 3,
    "ratio": 1.5,
    "canary": true,
    "owners": ["ana", "bo"]
  },
  "components": [{
    "id": "11111111-1111-4111-8111-111111111111",
    "displayName": "web",
    "component": {"kind": "ConfigMap", "version": "v1"},
    "configuration": {
      "metadata": {"name": "web"},
      "data": {"region": "west"}
    }
  }],
  "relationships": []
}`

// TestDownloadMesheryPatternHandler_OCIExportKeepsDesignMetadata reads
// design.yml back out of an OCI export and checks the design's metadata, which
// used to be written as an empty map.
func TestDownloadMesheryPatternHandler_OCIExportKeepsDesignMetadata(t *testing.T) {
	var asYAML any
	require.NoError(t, json.Unmarshal([]byte(designWithMetadataJSON), &asYAML))
	designWithMetadataYAML, err := yaml.Marshal(asYAML)
	require.NoError(t, err)

	tests := []struct {
		name       string
		designFile string
	}{
		{"design stored as JSON", designWithMetadataJSON},
		{"design stored as YAML", string(designWithMetadataYAML)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			designYAML := fileFromImageTarball(t, exportDesignAsOCI(t, "web", tt.designFile), "design.yml")

			var got map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(designYAML), &got), designYAML)

			assert.Equal(t, map[string]any{
				"team": "blue",
				"release": map[string]any{
					"channel": "prod",
					"stages":  []any{map[string]any{"name": "canary", "weight": 10}},
				},
				"replicas": 3,
				"ratio":    1.5,
				"canary":   true,
				"owners":   []any{"ana", "bo"},
			}, got["metadata"], designYAML)

			assert.Equal(t, "web", got["name"])
			assert.Equal(t, "1.2.3", got["version"])
			assert.Equal(t, "designs.meshery.io/v1beta1", got["schemaVersion"])
			relationships, hasRelationships := got["relationships"]
			assert.True(t, hasRelationships, designYAML)
			assert.Equal(t, []any{}, relationships, designYAML)

			components, ok := got["components"].([]any)
			require.True(t, ok && len(components) == 1, "components: %s", designYAML)
			comp := components[0].(map[string]any)
			assert.Equal(t, "11111111-1111-4111-8111-111111111111", comp["id"])
			assert.Equal(t, "web", comp["displayName"])
			assert.Equal(t, "ConfigMap", comp["component"].(map[string]any)["kind"])
			assert.Equal(t, "v1", comp["component"].(map[string]any)["version"])
			assert.Equal(t, map[string]any{
				"metadata": map[string]any{"name": "web"},
				"data":     map[string]any{"region": "west"},
			}, comp["configuration"])
		})
	}
}

// designJSONFormat and designYAMLFormat are one design stored as JSON and as
// YAML; %s takes its metadata entry, or nothing.
const (
	designJSONFormat = `{"name":"web","version":"1.2.3","schemaVersion":"designs.meshery.io/v1beta1",%s"components":[],"relationships":[]}`
	designYAMLFormat = "name: web\nversion: 1.2.3\nschemaVersion: designs.meshery.io/v1beta1\n%scomponents: []\nrelationships: []\n"
)

// TestDesignFileAsYAML_Metadata covers the shapes a design's metadata can take.
// Decoding the result into a map also fails on a repeated key.
func TestDesignFileAsYAML_Metadata(t *testing.T) {
	tests := []struct {
		name     string
		format   string
		metadata string
		// want is the metadata value of the encoded design; wantKey is whether
		// the encoded design has a metadata key at all.
		want    any
		wantKey bool
	}{
		{"absent", designJSONFormat, ``, nil, false},
		{"null", designJSONFormat, `"metadata":null,`, nil, false},
		{"empty", designJSONFormat, `"metadata":{},`, map[string]any{}, true},
		{"only a key the schema names", designJSONFormat, `"metadata":{"resolvedAliases":{}},`, map[string]any{"resolvedAliases": map[string]any{}}, true},
		{
			"a key the schema names and others",
			designJSONFormat,
			`"metadata":{"resolvedAliases":{},"team":"blue","tags":["a",1,true,null]},`,
			map[string]any{"resolvedAliases": map[string]any{}, "team": "blue", "tags": []any{"a", 1, true, nil}},
			true,
		},
		{"absent, YAML", designYAMLFormat, ``, nil, false},
		{"null, YAML", designYAMLFormat, "metadata: null\n", nil, false},
		{"empty, YAML", designYAMLFormat, "metadata: {}\n", map[string]any{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := designFileAsYAML(fmt.Sprintf(tt.format, tt.metadata))
			require.NoError(t, err)

			var got map[string]any
			require.NoError(t, yaml.Unmarshal(out, &got), string(out))
			metadata, hasKey := got["metadata"]
			assert.Equal(t, tt.wantKey, hasKey, string(out))
			assert.Equal(t, tt.want, metadata, string(out))
			assert.Equal(t, "web", got["name"])
		})
	}
}

// TestDesignFileAsYAML_MetadataNotAMapping covers metadata that is not a
// mapping. The design does not decode, so the export fails as it did before.
func TestDesignFileAsYAML_MetadataNotAMapping(t *testing.T) {
	tests := []struct {
		name     string
		format   string
		metadata string
		wantErr  string
	}{
		{"string", designJSONFormat, `"metadata":"blue",`, "cannot unmarshal !!str"},
		{"number", designJSONFormat, `"metadata":3,`, "cannot unmarshal !!int"},
		{"array", designJSONFormat, `"metadata":["a","b"],`, "cannot unmarshal !!seq"},
		{"string, YAML", designYAMLFormat, "metadata: blue\n", "cannot unmarshal !!str"},
		{"number, YAML", designYAMLFormat, "metadata: 3\n", "cannot unmarshal !!int"},
		{"array, YAML", designYAMLFormat, "metadata: [a, b]\n", "cannot unmarshal !!seq"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := designFileAsYAML(fmt.Sprintf(tt.format, tt.metadata))
			require.Error(t, err)
			assert.ErrorContains(t, err, tt.wantErr)
			assert.ErrorContains(t, err, "into design.PatternFile_Metadata")
			assert.Nil(t, out)
		})
	}
}

// exportDesignAsOCI stores a design, downloads it as an OCI image and returns
// the image tarball.
func exportDesignAsOCI(t *testing.T, designName, designFile string) []byte {
	t.Helper()
	log, err := logger.New("test", logger.Options{})
	require.NoError(t, err)
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "oci-export.db")})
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
				Name:          designName,
				PatternFile:   designFile,
				SourceContent: []byte(designFile),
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

func TestDesignOCIRepositoryName(t *testing.T) {
	tests := []struct {
		designName string
		want       string
	}{
		// Names that already gave a valid repository name keep it.
		{"nginx-demo", "nginx-demo"},
		{"Untitled Design", "untitleddesign"},
		{"Nginx Demo v2.0", "nginxdemov2.0"},
		{"my_design", "my_design"},
		{"Copy of nginx-demo", "copyofnginx-demo"},
		// Names with characters a repository name does not allow.
		{"My Design (1)", "mydesign-1"},
		{"Design #2", "design-2"},
		{"nginx: prod", "nginx-prod"},
		{"nginx/prod", "nginx-prod"},
		{"nginx, redis", "nginx-redis"},
		{"nginx & redis", "nginx-redis"},
		{"nginx+redis", "nginx-redis"},
		{"café", "caf"},
		{"-nginx", "nginx"},
		// Names too short or with nothing usable left.
		{"a", "a-design"},
		{"a!", "a-design"},
		{"", "design"},
		{"(!)", "design"},
		{strings.Repeat("a", 300), strings.Repeat("a", 255)},
	}

	for _, tt := range tests {
		t.Run(tt.designName, func(t *testing.T) {
			got := designOCIRepositoryName(tt.designName)
			assert.Equal(t, tt.want, got)
			assert.Regexp(t, ociRepositoryNamePattern, got)
			assert.GreaterOrEqual(t, len(got), ociRepositoryNameMinLength)
			assert.LessOrEqual(t, len(got), ociRepositoryNameMaxLength)
		})
	}
}

// ociTarballRepoTags returns the RepoTags recorded in the manifest.json of an
// image tarball.
func ociTarballRepoTags(t *testing.T, tarball []byte) []string {
	t.Helper()
	var manifest []struct {
		RepoTags []string `json:"RepoTags"`
	}
	tr := tar.NewReader(bytes.NewReader(tarball))
	for {
		header, err := tr.Next()
		require.NoError(t, err, "manifest.json not found in the image tarball")
		if header.Name == "manifest.json" {
			require.NoError(t, json.NewDecoder(tr).Decode(&manifest))
			break
		}
	}
	require.Len(t, manifest, 1)
	return manifest[0].RepoTags
}
