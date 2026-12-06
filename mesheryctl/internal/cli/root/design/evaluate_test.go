package design

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"gopkg.in/yaml.v3"
)

// TestSaveEvaluatedDesignKeepsAdditionalProperties ensures the YAML output keeps the
// open-ended keys schema types hold in AdditionalProperties (yaml:"-"), so it carries
// the same data as the JSON output.
func TestSaveEvaluatedDesignKeepsAdditionalProperties(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	design := pattern.PatternFile{
		Name: "eval-test",
		Metadata: &pattern.PatternFile_Metadata{
			AdditionalProperties: map[string]interface{}{"designKey": "kept"},
		},
		Components: []*component.ComponentDefinition{{
			DisplayName: "redis",
			Metadata: component.ComponentDefinition_Metadata{
				AdditionalProperties: map[string]interface{}{
					"whiteboardData": map[string]interface{}{"style": map[string]interface{}{"z-index": 1000}},
					"dependsOn":      []interface{}{"default"},
				},
			},
			Styles: &core.ComponentStyles{
				AdditionalProperties: map[string]interface{}{"x": 8.5, "y": 7.5, "label": "a\u0085b\u007fc\u0080d"},
			},
		}},
	}

	dir := t.TempDir()
	jsonFile := filepath.Join(dir, "out.json")
	if err := saveEvaluatedDesign(design, jsonFile, "json"); err != nil {
		t.Fatalf("json: %v", err)
	}
	want := decodeGeneric(t, jsonFile, json.Unmarshal)

	for _, format := range []string{"yaml", ""} {
		out := filepath.Join(dir, "out-"+format+".yaml")
		if err := saveEvaluatedDesign(design, out, format); err != nil {
			t.Fatalf("format %q: %v", format, err)
		}
		got := decodeGeneric(t, out, yaml.Unmarshal)
		comp := got["components"].([]interface{})[0].(map[string]interface{})
		for _, k := range []string{"whiteboardData", "dependsOn"} {
			if _, ok := comp["metadata"].(map[string]interface{})[k]; !ok {
				t.Errorf("format %q: metadata.%s missing", format, k)
			}
		}
		for _, k := range []string{"x", "y"} {
			if _, ok := comp["styles"].(map[string]interface{})[k]; !ok {
				t.Errorf("format %q: styles.%s missing", format, k)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("format %q: yaml output differs from json output\nyaml: %v\njson: %v", format, got, want)
		}
	}
}

// decodeGeneric reads a file into a generic map, normalised through JSON so YAML and
// JSON decodes compare equal (yaml.v3 yields int where encoding/json yields float64).
func decodeGeneric(t *testing.T, path string, unmarshal func([]byte, interface{}) error) map[string]interface{} {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v interface{}
	if err := unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}
