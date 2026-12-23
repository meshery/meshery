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
	"strconv"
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

// TestDesignFileAsYAML_MetadataLargeInteger covers a metadata integer above
// 2^53, which a float64 cannot hold: 9007199254740993 used to be written as
// 9.007199254740992e+15 for a design stored as JSON.
func TestDesignFileAsYAML_MetadataLargeInteger(t *testing.T) {
	tests := []struct {
		name     string
		format   string
		metadata string
	}{
		{"JSON", designJSONFormat, `"metadata":{"revision":9007199254740993,"build":{"ids":[9007199254740993]}},`},
		{"YAML", designYAMLFormat, "metadata:\n  revision: 9007199254740993\n  build:\n    ids: [9007199254740993]\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := designFileAsYAML(fmt.Sprintf(tt.format, tt.metadata))
			require.NoError(t, err)

			assert.Contains(t, string(out), "revision: 9007199254740993")
			var got struct {
				Metadata struct {
					Revision int64 `yaml:"revision"`
					Build    struct {
						IDs []int64 `yaml:"ids"`
					} `yaml:"build"`
				} `yaml:"metadata"`
			}
			require.NoError(t, yaml.Unmarshal(out, &got), string(out))
			assert.Equal(t, int64(9007199254740993), got.Metadata.Revision, string(out))
			assert.Equal(t, []int64{9007199254740993}, got.Metadata.Build.IDs, string(out))
		})
	}
}

// TestDesignFileAsYAML_MetadataValues covers metadata values that are copied
// from the stored design as they are written there: strings that look like
// another type, JSON escapes the YAML parser rejects, a repeated key and YAML
// aliases, whose anchors the encoded design does not have.
func TestDesignFileAsYAML_MetadataValues(t *testing.T) {
	tests := []struct {
		name       string
		designFile string
		want       map[string]any
	}{
		{
			"JSON strings that look like another type",
			fmt.Sprintf(designJSONFormat, `"metadata":{"zip":"01234","flag":"true","none":"null","ratio":"1.0","empty":""},`),
			map[string]any{"zip": "01234", "flag": "true", "none": "null", "ratio": "1.0", "empty": ""},
		},
		{
			"JSON escapes",
			fmt.Sprintf(designJSONFormat, `"metadata":{"path":"a\/b","mood":"\ud83d\ude00","text":"one\ntwo"},`),
			map[string]any{"path": "a/b", "mood": "😀", "text": "one\ntwo"},
		},
		{
			"JSON repeated key",
			fmt.Sprintf(designJSONFormat, `"metadata":{"team":"blue","tier":1,"team":"green"},`),
			map[string]any{"team": "green", "tier": 1},
		},
		{
			"YAML scalars",
			fmt.Sprintf(designYAMLFormat, "metadata:\n  port: 8080\n  ratio: 0.5\n  enabled: true\n  none: null\n  zip: \"01234\"\n  flag: 'true'\n  text: |\n    one\n    two\n"),
			map[string]any{"port": 8080, "ratio": 0.5, "enabled": true, "none": nil, "zip": "01234", "flag": "true", "text": "one\ntwo\n"},
		},
		{
			"YAML alias to an anchor in the metadata",
			fmt.Sprintf(designYAMLFormat, "metadata:\n  base: &base {tier: gold, ids: [1, 2]}\n  copy: *base\n"),
			map[string]any{
				"base": map[string]any{"tier": "gold", "ids": []any{1, 2}},
				"copy": map[string]any{"tier": "gold", "ids": []any{1, 2}},
			},
		},
		{
			"YAML alias to an anchor outside the metadata",
			"defaults: &defaults {tier: gold}\n" + fmt.Sprintf(designYAMLFormat, "metadata:\n  plan: *defaults\n"),
			map[string]any{"plan": map[string]any{"tier": "gold"}},
		},
		{
			"YAML metadata that is an alias",
			"defaults: &defaults {team: blue}\n" + fmt.Sprintf(designYAMLFormat, "metadata: *defaults\n"),
			map[string]any{"team": "blue"},
		},
		{
			"YAML merge key",
			"defaults: &defaults\n  team: platform\n" + fmt.Sprintf(designYAMLFormat, "metadata:\n  <<: *defaults\n  revision: 5\n"),
			map[string]any{"team": "platform", "revision": 5},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := designFileAsYAML(tt.designFile)
			require.NoError(t, err)

			var got map[string]any
			require.NoError(t, yaml.Unmarshal(out, &got), string(out))
			assert.Equal(t, tt.want, got["metadata"], string(out))
			assert.Equal(t, "web", got["name"])
		})
	}
}

// TestDesignFileAsYAML_MetadataAliasesThatDoNotEnd covers YAML aliases that
// cannot be written out: an anchor whose value holds an alias to itself, and
// aliases nested so that a small design expands to millions of values.
func TestDesignFileAsYAML_MetadataAliasesThatDoNotEnd(t *testing.T) {
	var nested strings.Builder
	nested.WriteString("metadata:\n  l0: &l0 [x, x, x, x, x, x, x, x, x, x]\n")
	for level := 1; level <= 8; level++ {
		fmt.Fprintf(&nested, "  l%d: &l%d [%s]\n", level, level, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*l%d, ", level-1), 10), ", "))
	}

	tests := []struct {
		name     string
		metadata string
		wantErr  string
	}{
		{"anchor that contains itself", "metadata:\n  loop: &loop [*loop]\n", `anchor "loop" contains itself`},
		{"nested aliases", nested.String(), "aliases expand to more than the design holds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := designFileAsYAML(fmt.Sprintf(designYAMLFormat, tt.metadata))
			require.Error(t, err)
			assert.ErrorContains(t, err, tt.wantErr)
			assert.Nil(t, out)
		})
	}
}

// TestDesignFileAsYAML_HeavilyReusedAnchor covers a valid design that shares
// one anchored block between many components, so it expands to more values
// than it has bytes.
func TestDesignFileAsYAML_HeavilyReusedAnchor(t *testing.T) {
	const components, variables = 40, 60
	var designFile strings.Builder
	designFile.WriteString("name: web\nenv: &env\n")
	for i := range variables {
		fmt.Fprintf(&designFile, "- {name: V%d, value: v}\n", i)
	}
	designFile.WriteString("components:\n")
	designFile.WriteString(strings.Repeat("- configuration: {env: *env}\n", components))

	out, err := designFileAsYAML(designFile.String())
	require.NoError(t, err)

	var got struct {
		Components []struct {
			Configuration map[string][]map[string]string `yaml:"configuration"`
		} `yaml:"components"`
	}
	require.NoError(t, yaml.Unmarshal(out, &got))
	require.Len(t, got.Components, components)
	for _, component := range got.Components {
		require.Len(t, component.Configuration["env"], variables)
		assert.Equal(t, map[string]string{"name": "V59", "value": "v"}, component.Configuration["env"][variables-1])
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

// TestDesignFileAsYAML_KeepsStoredValues covers what the design type cannot
// hold: unknown metadata inside components and relationships, a configuration
// integer above 2^53 and metadata supplied by a merge key at the root.
func TestDesignFileAsYAML_KeepsStoredValues(t *testing.T) {
	type item struct {
		Metadata      map[string]any `yaml:"metadata"`
		Configuration map[string]any `yaml:"configuration"`
	}
	tests := []struct {
		name       string
		designFile string
	}{
		{
			"JSON",
			`{"name":"web","metadata":{"team":"blue"},"components":[{"metadata":{"custom":"keep-me","nested":{"ids":[9007199254740993]}},"configuration":{"ids":[9007199254740993]}}],"relationships":[{"metadata":{"custom":"keep-me","nested":{"ids":[9007199254740993]}}}]}`,
		},
		{
			"YAML aliases and a root merge key",
			"defaults: &defaults {custom: keep-me, nested: {ids: [9007199254740993]}}\n<<: {metadata: {team: blue}}\nname: web\ncomponents:\n- metadata: *defaults\n  configuration: {ids: [9007199254740993]}\nrelationships:\n- metadata: {<<: *defaults}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := designFileAsYAML(tt.designFile)
			require.NoError(t, err)

			var got struct {
				Metadata      map[string]any `yaml:"metadata"`
				Components    []item         `yaml:"components"`
				Relationships []item         `yaml:"relationships"`
			}
			require.NoError(t, yaml.Unmarshal(out, &got), string(out))
			assert.Equal(t, map[string]any{"team": "blue"}, got.Metadata, string(out))
			require.Len(t, got.Components, 1)
			require.Len(t, got.Relationships, 1)
			assert.Equal(t, "keep-me", got.Components[0].Metadata["custom"], string(out))
			assert.Equal(t, map[string]any{"ids": []any{9007199254740993}}, got.Components[0].Metadata["nested"], string(out))
			assert.Equal(t, map[string]any{"ids": []any{9007199254740993}}, got.Components[0].Configuration, string(out))
			assert.Equal(t, "keep-me", got.Relationships[0].Metadata["custom"], string(out))
			assert.Equal(t, map[string]any{"ids": []any{9007199254740993}}, got.Relationships[0].Metadata["nested"], string(out))
		})
	}
}

// TestDesignFileAsYAML_ModelMetadataAndStyles covers unknown keys and integers
// above 2^53 in a component's model metadata and styles.
func TestDesignFileAsYAML_ModelMetadataAndStyles(t *testing.T) {
	tests := []struct {
		name       string
		designFile string
	}{
		{"JSON", `{"name":"web","components":[{"model":{"name":"kubernetes","metadata":{"source_uri":"git://models","revision":9007199254740993}},"styles":{"custom":"keep-me","revision":9007199254740993}}],"relationships":[]}`},
		{"YAML", "name: web\ncomponents:\n- model:\n    name: kubernetes\n    metadata: {source_uri: 'git://models', revision: 9007199254740993}\n  styles: {custom: keep-me, revision: 9007199254740993}\nrelationships: []\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := designFileAsYAML(tt.designFile)
			require.NoError(t, err)

			var got struct {
				Components []struct {
					Model struct {
						Name     string         `yaml:"name"`
						Metadata map[string]any `yaml:"metadata"`
					} `yaml:"model"`
					Styles map[string]any `yaml:"styles"`
				} `yaml:"components"`
			}
			require.NoError(t, yaml.Unmarshal(out, &got), string(out))
			require.Len(t, got.Components, 1)
			component := got.Components[0]
			assert.Equal(t, "kubernetes", component.Model.Name)
			assert.Equal(t, "git://models", component.Model.Metadata["source_uri"], string(out))
			assert.Equal(t, 9007199254740993, component.Model.Metadata["revision"], string(out))
			assert.Equal(t, "keep-me", component.Styles["custom"], string(out))
			assert.Equal(t, 9007199254740993, component.Styles["revision"], string(out))
		})
	}
}

// TestDesignFileAsYAML_TabLedMultilineStrings covers restored keys and values
// that start with a tab and span lines, which a YAML literal block cannot hold.
func TestDesignFileAsYAML_TabLedMultilineStrings(t *testing.T) {
	const value = "\tindented\nline"
	tests := []struct {
		name       string
		designFile string
	}{
		{"JSON", `{"name":"web","metadata":{"\tindented\nline":"\tindented\nline"},"components":[{"metadata":{"note":"\tindented\nline"}}],"relationships":[{"metadata":{"note":"\tindented\nline"}}]}`},
		{"YAML", "name: web\nmetadata: {\"\\tindented\\nline\": \"\\tindented\\nline\"}\ncomponents:\n- metadata: {note: \"\\tindented\\nline\"}\nrelationships:\n- metadata: {note: \"\\tindented\\nline\"}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := designFileAsYAML(tt.designFile)
			require.NoError(t, err)

			type item struct {
				Metadata map[string]any `yaml:"metadata"`
			}
			var got struct {
				Metadata      map[string]any `yaml:"metadata"`
				Components    []item         `yaml:"components"`
				Relationships []item         `yaml:"relationships"`
			}
			require.NoError(t, yaml.Unmarshal(out, &got), string(out))
			assert.Equal(t, map[string]any{value: value}, got.Metadata, string(out))
			require.Len(t, got.Components, 1)
			require.Len(t, got.Relationships, 1)
			assert.Equal(t, value, got.Components[0].Metadata["note"], string(out))
			assert.Equal(t, value, got.Relationships[0].Metadata["note"], string(out))
		})
	}
}

// TestDesignFileAsYAML_TabLedSchemaStrings covers strings that start with a tab
// and span lines in fields the design type itself encodes, next to strings the
// export must still write so that they read back unchanged.
func TestDesignFileAsYAML_TabLedSchemaStrings(t *testing.T) {
	const value = "\t#!/bin/sh\necho"
	others := map[string]any{
		"script":                 "#!/bin/sh\necho one\n",
		"indented":               "  two\n\tthree  \n\n",
		"crlf":                   "a\r\nb",
		"flowChars":              "[a, {b: c}] # d",
		"long":                   strings.Repeat("word ", 60) + "\tend ",
		"looksLike":              []any{"true", "null", "01234", "<<", "", " padded "},
		"empty":                  map[string]any{},
		"none":                   []any{},
		strings.Repeat("k", 200): "long key",
	}
	configuration := map[string]any{"run.sh": value, value: "key"}
	for key, other := range others {
		configuration[key] = other
	}
	designFile, err := json.Marshal(map[string]any{
		"name":          value,
		"schemaVersion": "designs.meshery.io/v1beta1",
		"components": []any{map[string]any{
			"displayName":   "web",
			"configuration": configuration,
			"model":         map[string]any{"metadata": map[string]any{"svgColor": value}},
		}},
		"relationships": []any{},
	})
	require.NoError(t, err)

	out, err := designFileAsYAML(string(designFile))
	require.NoError(t, err)

	var got struct {
		Name       string `yaml:"name"`
		Components []struct {
			Configuration map[string]any `yaml:"configuration"`
			Model         struct {
				Metadata map[string]any `yaml:"metadata"`
			} `yaml:"model"`
		} `yaml:"components"`
	}
	require.NoError(t, yaml.Unmarshal(out, &got), string(out))
	assert.Equal(t, value, got.Name, string(out))
	require.Len(t, got.Components, 1)
	assert.Equal(t, configuration, got.Components[0].Configuration, string(out))
	assert.Equal(t, value, got.Components[0].Model.Metadata["svgColor"], string(out))
}

// TestDesignFileAsYAML_UnusedValuesAreNotCopied covers values the export does
// not restore, at the root and inside a component, that cannot be copied: an
// anchor that holds an alias to itself. The design decodes without them, so the
// export does too. The restored values still follow an alias and a merge key to
// an anchor in a value that is not restored.
func TestDesignFileAsYAML_UnusedValuesAreNotCopied(t *testing.T) {
	designFile := "defaults: &defaults {tier: gold}\n" +
		"scratch: &loop [*loop]\n" +
		"name: web\n" +
		"metadata:\n  plan: *defaults\n" +
		"components:\n" +
		"- scratch: &inner {self: *inner}\n" +
		"  metadata: {<<: *defaults, custom: keep-me}\n" +
		"  configuration: {plan: *defaults}\n" +
		"relationships:\n" +
		"- scratch: *loop\n" +
		"  metadata: *defaults\n"

	out, err := designFileAsYAML(designFile)
	require.NoError(t, err)

	type item struct {
		Metadata      map[string]any `yaml:"metadata"`
		Configuration map[string]any `yaml:"configuration"`
	}
	var got struct {
		Metadata      map[string]any `yaml:"metadata"`
		Components    []item         `yaml:"components"`
		Relationships []item         `yaml:"relationships"`
	}
	require.NoError(t, yaml.Unmarshal(out, &got), string(out))
	gold := map[string]any{"tier": "gold"}
	assert.Equal(t, map[string]any{"plan": gold}, got.Metadata, string(out))
	require.Len(t, got.Components, 1)
	require.Len(t, got.Relationships, 1)
	assert.Equal(t, "gold", got.Components[0].Metadata["tier"], string(out))
	assert.Equal(t, "keep-me", got.Components[0].Metadata["custom"], string(out))
	assert.Equal(t, map[string]any{"plan": gold}, got.Components[0].Configuration, string(out))
	assert.Equal(t, "gold", got.Relationships[0].Metadata["tier"], string(out))
}

// TestDesignFileAsYAML_LargeMetadata covers metadata with many keys the schema
// does not name. Every one is restored, next to a key the schema does name.
func TestDesignFileAsYAML_LargeMetadata(t *testing.T) {
	const keys = 50_000
	var metadata strings.Builder
	metadata.WriteString(`"metadata":{"resolvedAliases":{}`)
	for i := range keys {
		fmt.Fprintf(&metadata, `,"key%d":%d`, i, 9007199254740993+i)
	}
	metadata.WriteString(`},`)

	out, err := designFileAsYAML(fmt.Sprintf(designJSONFormat, metadata.String()))
	require.NoError(t, err)

	// The result is read as nodes: decoding a mapping into a Go value compares
	// each of its keys with every other one.
	var doc yaml.Node
	require.NoError(t, yaml.Unmarshal(out, &doc))
	require.Len(t, doc.Content, 1)
	metadataNode := yamlValue(doc.Content[0], "metadata")
	require.NotNil(t, metadataNode)
	got := make(map[string]string, keys+1)
	for i := 0; i+1 < len(metadataNode.Content); i += 2 {
		got[metadataNode.Content[i].Value] = metadataNode.Content[i+1].Value
	}
	require.Len(t, metadataNode.Content, 2*(keys+1))
	require.Len(t, got, keys+1)
	assert.Contains(t, got, "resolvedAliases")
	for i := range keys {
		require.Equal(t, strconv.Itoa(9007199254740993+i), got[fmt.Sprintf("key%d", i)])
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
	t.Cleanup(func() { _ = db.DBClose() })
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
