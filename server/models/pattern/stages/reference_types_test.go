package stages

import (
	"encoding/json"
	"reflect"
	"testing"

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
			const ref = "$(#ref.components.0.configuration.port)"
			raw, err := json.Marshal(map[string]interface{}{
				"components": []interface{}{
					map[string]interface{}{"displayName": "source", "configuration": map[string]interface{}{"port": 8080}},
					map[string]interface{}{"displayName": "target", "configuration": map[string]interface{}{"port": ref}},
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
			data.RestoreReferenceTypes(target, tt.schema)
			if got := target.Configuration["port"]; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("port = %#v, want %#v", got, tt.want)
			}
		})
	}
}
