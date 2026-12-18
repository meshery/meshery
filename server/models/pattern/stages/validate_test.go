package stages

import (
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

func TestValidateWorkloadWithCacheReusesSchemaAndDetectsChange(t *testing.T) {
	cache := map[string]validatorSchemaCacheEntry{}
	def1 := componentWithSchema("Replicas", "integer")
	def1.ID[0] = 1
	def2 := componentWithSchema("Replicas", "integer")
	def2.ID[0] = 2

	if err := validateWorkloadWithCache(map[string]interface{}{"replicas": 2}, def1, cache); err != nil {
		t.Fatalf("first validation failed: %v", err)
	}
	if len(cache) != 1 {
		t.Fatalf("expected 1 cached schema entry, got %d", len(cache))
	}
	key := componentSchemaCacheKey(def1)
	firstPtr := cache[key].schema

	if err := validateWorkloadWithCache(map[string]interface{}{"replicas": 5}, def2, cache); err != nil {
		t.Fatalf("second validation failed: %v", err)
	}
	if len(cache) != 1 || cache[key].schema != firstPtr {
		t.Fatalf("expected repeated validation across distinct component IDs to reuse compiled *jsonschema.Schema")
	}

	// Mutating the definition schema must invalidate and reload cleanly.
	updatedDef := componentWithSchema("Replicas", "string")
	updatedDef.ID[0] = 3
	if err := validateWorkloadWithCache(map[string]interface{}{"replicas": "five"}, updatedDef, cache); err != nil {
		t.Fatalf("updated schema validation failed: %v", err)
	}
	if cache[key].schema == firstPtr {
		t.Fatalf("expected schema update to replace the cached compiled schema")
	}
}
