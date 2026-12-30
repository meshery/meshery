package stages

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

// The shapes the registered Kubernetes component schemas use: allOf around
// every nested object, and int-or-string as a oneOf.
const referenceTypesSchema = `{"properties":{
	"data":{"additionalProperties":{"type":"string"},"type":"object"},
	"free":{"x-kubernetes-preserve-unknown-fields":true},
	"spec":{"allOf":[{"type":"object","properties":{
		"replicas":{"type":"integer","format":"int32"},
		"paused":{"type":"boolean"},
		"ports":{"type":"array","items":{"allOf":[{"type":"object","properties":{
			"name":{"type":"string"},
			"port":{"type":"integer"},
			"targetPort":{"allOf":[{"format":"int-or-string","oneOf":[{"type":"integer"},{"type":"string"}]}]}}}]}},
		"env":{"type":"array","items":{"type":"object","properties":{"value":{"type":"string"}}}}}}]}}}`

func TestReferenceKeepsTheTypeItsFieldTakes(t *testing.T) {
	const port, paused = "$(#ref.components.0.configuration.port)", "$(#ref.components.0.configuration.paused)"
	raw, err := json.Marshal(map[string]interface{}{
		"components": []interface{}{
			map[string]interface{}{"displayName": "source", "configuration": map[string]interface{}{"port": 8080, "paused": true, "text": "8080"}},
			map[string]interface{}{"displayName": "target", "configuration": map[string]interface{}{
				"data":  map[string]interface{}{"PORT": port},
				"free":  map[string]interface{}{"port": port},
				"other": port,
				"spec": map[string]interface{}{
					"replicas": port,
					"paused":   paused,
					"ports": []interface{}{
						map[string]interface{}{"name": "http-" + port, "port": port, "targetPort": port},
						map[string]interface{}{"targetPort": "$(#ref.components.0.configuration.text)"},
					},
					"env": []interface{}{map[string]interface{}{"value": port}},
				},
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var design pattern.PatternFile
	if err := json.Unmarshal(raw, &design); err != nil {
		t.Fatal(err)
	}

	data := &Data{Pattern: &design}
	Filler(true)(data, nil, func(_ *Data, err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	target := design.Components[1]
	data.RestoreReferenceTypes(target, referenceTypesSchema)

	want := map[string]interface{}{
		"data":  map[string]interface{}{"PORT": "8080"},
		"free":  map[string]interface{}{"port": "8080"},
		"other": "8080",
		"spec": map[string]interface{}{
			"replicas": float64(8080),
			"paused":   true,
			"ports": []interface{}{
				map[string]interface{}{"name": "http-8080", "port": float64(8080), "targetPort": float64(8080)},
				map[string]interface{}{"targetPort": "8080"},
			},
			"env": []interface{}{map[string]interface{}{"value": "8080"}},
		},
	}
	if !reflect.DeepEqual(target.Configuration, want) {
		t.Errorf("configuration = %#v\nwant %#v", target.Configuration, want)
	}
}

// fillPort fills the port of a component from the source value, restores the
// type with schema and returns the result.
func fillPort(t *testing.T, source interface{}, schema string) interface{} {
	t.Helper()
	target := &component.ComponentDefinition{Configuration: map[string]interface{}{"port": "$(#ref.components.0.configuration.port)"}}
	data := &Data{Pattern: &pattern.PatternFile{Components: []*component.ComponentDefinition{
		{Configuration: map[string]interface{}{"port": source}},
		target,
	}}}
	Filler(true)(data, nil, func(_ *Data, err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	data.RestoreReferenceTypes(target, schema)
	return target.Configuration["port"]
}

func TestReferenceRestoresTypesThroughSchemaCombinators(t *testing.T) {
	tests := []struct {
		name   string
		schema string
		want   interface{}
	}{
		{
			name:   "oneOf accepts integer branch",
			schema: `{"oneOf":[{"type":"object","properties":{"port":{"type":"integer"}}},{"type":"object","properties":{"port":{"type":"boolean"}}}]}`,
			want:   float64(8080),
		},
		{
			name:   "oneOf rejects value for string branches",
			schema: `{"oneOf":[{"type":"object","properties":{"port":{"type":"string"}}},{"type":"object","properties":{"port":{"type":"string"}}}]}`,
			want:   "8080",
		},
		{
			name:   "allOf rejects value for string branch",
			schema: `{"allOf":[{"type":"object","properties":{"port":{"type":"integer"}}},{"type":"object","properties":{"port":{"type":"string"}}}]}`,
			want:   "8080",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fillPort(t, 8080, tt.schema); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("port = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// The schema check has to report the constraint a value breaks, not its type.
func TestReferenceRestoresTheTypeOfAValueThatBreaksAConstraint(t *testing.T) {
	tests := []struct {
		name   string
		source interface{}
		field  string
		want   interface{}
	}{
		{"above the maximum", 8080, `{"type":"integer","maximum":1024}`, float64(8080)},
		{"below the minimum", 80, `{"type":"integer","minimum":1024}`, float64(80)},
		{"not in the enum", 8080, `{"type":"integer","enum":[80,443]}`, float64(8080)},
		{"above the maximum in allOf", 8080, `{"allOf":[{"type":"integer"},{"maximum":1024}]}`, float64(8080)},
		{"a fraction is not an integer", 80.5, `{"type":"integer"}`, "80.5"},
		{"a boolean is not an integer", true, `{"type":"integer"}`, "true"},
		{"only the text is valid", 8080, `{"anyOf":[{"type":"integer","maximum":1024},{"type":"string"}]}`, "8080"},
		{"neither the value nor the text is valid", 8080, `{"anyOf":[{"type":"integer","maximum":1024},{"type":"string","maxLength":2}]}`, float64(8080)},
		{"enum without a type", 8080, `{"enum":[8080]}`, float64(8080)},
		{"not in the enum without a type", 8080, `{"enum":[80,443]}`, float64(8080)},
		{"not in the enum of text without a type", 8080, `{"enum":["80","443"]}`, "8080"},
		{"not in the enum of numbers and text", 8080, `{"enum":[80,"http"]}`, float64(8080)},
		{"a boolean and an enum of numbers", true, `{"enum":[80,443]}`, "true"},
		{"enum of text without a type", 8080, `{"enum":["8080"]}`, "8080"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fillPort(t, tt.source, `{"properties":{"port":`+tt.field+`}}`); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("port = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// Filler looks references up in a JSON copy of the design, so a number of any
// Go type arrives as a float64.
func TestReferenceKeepsNumbersOfEveryGoType(t *testing.T) {
	for _, source := range []interface{}{8080, int32(8080), int64(8080), uint16(8080), float32(8080), float64(8080), json.Number("8080")} {
		if got := fillPort(t, source, `{"properties":{"port":{"type":"integer"}}}`); got != float64(8080) {
			t.Errorf("port from %T = %#v, want a float64", source, got)
		}
	}
}
