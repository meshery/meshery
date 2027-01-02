package stages

import (
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/meshery/schemas/models/v1beta2/component"
)

// componentWithSchema returns a component definition whose configuration
// schema requires "replicas" to have the given JSON type.
func componentWithSchema(kind, replicasType string) component.ComponentDefinition {
	return component.ComponentDefinition{
		Component: component.Component{
			Kind:    kind,
			Version: "v1",
			Schema: `{"type":"object","properties":{"replicas":{"type":"` +
				replicasType + `"}},"required":["replicas"]}`,
		},
	}
}

func TestValidateWorkload(t *testing.T) {
	integerReplicas := componentWithSchema("IntegerKind", "integer")

	tests := []struct {
		name    string
		config  map[string]interface{}
		def     component.ComponentDefinition
		wantErr bool
	}{
		{
			name:   "configuration matching the schema is accepted",
			config: map[string]interface{}{"replicas": 3},
			def:    integerReplicas,
		},
		{
			name:    "configuration violating the schema is rejected",
			config:  map[string]interface{}{"replicas": "three"},
			def:     integerReplicas,
			wantErr: true,
		},
		{
			name:    "a schema that cannot be parsed is reported",
			config:  map[string]interface{}{"replicas": 3},
			def:     component.ComponentDefinition{Component: component.Component{Schema: "{not json"}},
			wantErr: true,
		},
		{
			name:   "an annotation component without a schema is skipped",
			config: map[string]interface{}{"anything": true},
			def: component.ComponentDefinition{
				Metadata: component.ComponentDefinition_Metadata{IsAnnotation: true},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateWorkload(tt.config, tt.def)
			if tt.wantErr && err == nil {
				t.Fatal("expected a validation error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
		})
	}
}

// TestValidateWorkloadConcurrent validates two components with conflicting
// schemas from many goroutines at once. Each configuration is valid for its
// own component and invalid for the other, so a validation that picks up the
// other goroutine's schema fails the test.
func TestValidateWorkloadConcurrent(t *testing.T) {
	integerReplicas := componentWithSchema("IntegerKind", "integer")
	stringReplicas := componentWithSchema("StringKind", "string")
	integerConfig := map[string]interface{}{"replicas": 3}
	stringConfig := map[string]interface{}{"replicas": "three"}

	const workers = 8
	const iterations = 200

	var wg sync.WaitGroup
	errs := make(chan error, workers*iterations)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				var err error
				if (w+i)%2 == 0 {
					err = validateWorkload(integerConfig, integerReplicas)
				} else {
					err = validateWorkload(stringConfig, stringReplicas)
				}
				if err != nil {
					errs <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)

	failures := 0
	for err := range errs {
		if failures == 0 {
			t.Errorf("a valid configuration was rejected: %v", err)
		}
		failures++
	}
	if failures > 0 {
		t.Errorf("%d of %d concurrent validations used the wrong schema", failures, workers*iterations)
	}
}

func definitionWithSchema(schema string) component.ComponentDefinition {
	return component.ComponentDefinition{Component: component.Component{Kind: "Test", Version: "v1", Schema: schema}}
}

// validateWorkload keeps the error prefixes it had with qri-io/jsonschema.
func TestValidateWorkloadErrorPrefixes(t *testing.T) {
	tests := []struct {
		name       string
		def        component.ComponentDefinition
		config     map[string]interface{}
		wantPrefix string
		wantIn     string
	}{
		{
			name:       "configuration that doesn't match",
			def:        componentWithSchema("IntegerKind", "integer"),
			config:     map[string]interface{}{"replicas": "three"},
			wantPrefix: "invalid settings: ",
			wantIn:     "/replicas",
		},
		{
			name:       "schema that isn't JSON",
			def:        definitionWithSchema("{not json"),
			config:     map[string]interface{}{},
			wantPrefix: "failed to create schema: ",
		},
		{
			name:       "schema with an unresolved $ref",
			def:        definitionWithSchema(`{"type": "object", "properties": {"a": {"$ref": "string"}}}`),
			config:     map[string]interface{}{"a": "x"},
			wantPrefix: "failed to create schema: ",
			wantIn:     `unresolved $ref "string"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateWorkload(tt.config, tt.def)
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !strings.HasPrefix(err.Error(), tt.wantPrefix) {
				t.Errorf("expected prefix %q, got %q", tt.wantPrefix, err.Error())
			}
			if tt.wantIn != "" && !strings.Contains(err.Error(), tt.wantIn) {
				t.Errorf("expected %q in %q", tt.wantIn, err.Error())
			}
		})
	}
}

// Component schemas are OpenAPI 3.0 Schema Objects. These configurations were
// rejected with qri-io/jsonschema and are valid for their schemas.
func TestValidateWorkloadOpenAPISchemas(t *testing.T) {
	tests := []struct {
		name   string
		schema string
		config map[string]interface{}
	}{
		{
			name:   "null on a nullable field",
			schema: `{"type": "object", "properties": {"replicas": {"type": "integer", "nullable": true}}}`,
			config: map[string]interface{}{"replicas": nil},
		},
		{
			name:   "boolean exclusiveMinimum (chaos components)",
			schema: `{"type": "object", "properties": {"duration": {"type": "integer", "minimum": 0, "exclusiveMinimum": true}}}`,
			config: map[string]interface{}{"duration": 5},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validateWorkload(tt.config, definitionWithSchema(tt.schema)); err != nil {
				t.Fatalf("expected the configuration to be valid, got %v", err)
			}
		})
	}
}

func TestHydrateFreeFormFields(t *testing.T) {
	const schema = `{"type": "object", "properties": {"spec": {"type": "object", "properties": {
		"note": {"type": "string"},
		"values": {"type": "string", "format": "textarea"},
		"patches": {"type": "array", "items": {"type": "string", "format": "textarea"}},
		"plugins": {"type": "object", "additionalProperties": {"type": "string", "format": "textarea"}}
	}}}}`
	object := map[string]interface{}{"a": map[string]interface{}{"b": int64(1)}}

	tests := []struct {
		name   string
		schema string
		spec   map[string]interface{}
		want   map[string]interface{}
	}{
		{"YAML text", schema, map[string]interface{}{"values": "a:\n  b: 1\n"}, map[string]interface{}{"values": object}},
		{"JSON text", schema, map[string]interface{}{"values": `{"a": {"b": 1}}`}, map[string]interface{}{"values": object}},
		{"items of a list", schema, map[string]interface{}{"patches": []interface{}{"a: {b: 1}"}}, map[string]interface{}{"patches": []interface{}{object}}},
		{"values of a map", schema, map[string]interface{}{"plugins": map[string]interface{}{"x": "a: {b: 1}"}}, map[string]interface{}{"plugins": map[string]interface{}{"x": object}}},
		{"already an object", schema, map[string]interface{}{"values": map[string]interface{}{"a": "b: 1"}}, map[string]interface{}{"values": map[string]interface{}{"a": "b: 1"}}},
		{"text that is not an object", schema, map[string]interface{}{"values": "plain"}, map[string]interface{}{"values": "plain"}},
		{"empty text", schema, map[string]interface{}{"values": ""}, map[string]interface{}{"values": ""}},
		{"broken YAML", schema, map[string]interface{}{"values": "a: ["}, map[string]interface{}{"values": "a: ["}},
		// The next cases expect what kubectl makes of the same text: YAML 1.1
		// reads the keys on, yes and no as booleans, at any depth.
		{"keys that YAML reads as booleans", schema, map[string]interface{}{"values": "on: 1\nnested:\n  on: 2\n  no: 3\n"}, map[string]interface{}{"values": map[string]interface{}{"true": int64(1), "nested": map[string]interface{}{"true": int64(2), "false": int64(3)}}}},
		{"quoted keys", schema, map[string]interface{}{"values": "\"on\": 1\nnested:\n  \"on\": 2\n"}, map[string]interface{}{"values": map[string]interface{}{"on": int64(1), "nested": map[string]interface{}{"on": int64(2)}}}},
		{"integer that a float cannot hold", schema, map[string]interface{}{"values": "a: 9007199254740993"}, map[string]interface{}{"values": map[string]interface{}{"a": int64(9007199254740993)}}},
		{"duplicate key", schema, map[string]interface{}{"values": "a: {b: 1, b: 2}"}, map[string]interface{}{"values": "a: {b: 1, b: 2}"}},
		{"number that JSON cannot hold", schema, map[string]interface{}{"values": "a: .nan"}, map[string]interface{}{"values": "a: .nan"}},
		{"leading document marker", schema, map[string]interface{}{"values": "---\na: {b: 1}\n"}, map[string]interface{}{"values": object}},
		{"second document", schema, map[string]interface{}{"values": "a: 1\n---\nb: 2\n"}, map[string]interface{}{"values": "a: 1\n---\nb: 2\n"}},
		{"broken second document", schema, map[string]interface{}{"values": "a: 1\n---\nb: ["}, map[string]interface{}{"values": "a: 1\n---\nb: ["}},
		{"ordinary string field", schema, map[string]interface{}{"note": "a: 1"}, map[string]interface{}{"note": "a: 1"}},
		{"field that is not in the schema", schema, map[string]interface{}{"other": "a: 1"}, map[string]interface{}{"other": "a: 1"}},
		{"broken schema", `{"textarea"`, map[string]interface{}{"values": "a: 1"}, map[string]interface{}{"values": "a: 1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configuration := map[string]interface{}{"spec": tt.spec}
			hydrateFreeFormFields(tt.schema, configuration)
			if want := map[string]interface{}{"spec": tt.want}; !reflect.DeepEqual(configuration, want) {
				t.Errorf("got %#v, want %#v", configuration, want)
			}
		})
	}
}
