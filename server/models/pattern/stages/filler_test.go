package stages

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

// Test_fillMapString tests composite URLs, multi-reference strings, repeated references, scalar formatting, error handling, and non-reprocessing.
func Test_fillMapString(t *testing.T) {
	flattened := map[string]interface{}{
		"services.api.name":       "api-gateway",
		"services.api.host":       "10.0.0.1",
		"services.api.port":       float64(8080),
		"services.api.replicas":   3,
		"services.api.enabled":    true,
		"services.api.rawPattern": "$(#ref.services.other.ignored)",
	}

	tests := []struct {
		name       string
		input      string
		wantResult string
		wantOk     bool
		wantErrSub string
	}{
		{
			name:       "No reference present",
			input:      "regular string without references",
			wantResult: "",
			wantOk:     false,
		},
		{
			name:       "Exact single reference",
			input:      "$(#ref.services.api.name)",
			wantResult: "api-gateway",
			wantOk:     true,
		},
		{
			name:       "Composite string preserves prefix and suffix",
			input:      "http://$(#ref.services.api.name):8080/healthz",
			wantResult: "http://api-gateway:8080/healthz",
			wantOk:     true,
		},
		{
			name:       "Multiple references on single line",
			input:      "$(#ref.services.api.host):$(#ref.services.api.port)",
			wantResult: "10.0.0.1:8080",
			wantOk:     true,
		},
		{
			name:       "Repeated same reference",
			input:      "/api/$(#ref.services.api.name)/v1/$(#ref.services.api.name)",
			wantResult: "/api/api-gateway/v1/api-gateway",
			wantOk:     true,
		},
		{
			name:       "Numeric and boolean scalars formatted cleanly",
			input:      "replicas=$(#ref.services.api.replicas)&enabled=$(#ref.services.api.enabled)",
			wantResult: "replicas=3&enabled=true",
			wantOk:     true,
		},
		{
			name:       "Resolved value containing reference pattern is not reprocessed",
			input:      "$(#ref.services.api.rawPattern)",
			wantResult: "$(#ref.services.other.ignored)",
			wantOk:     true,
		},
		{
			name:       "Invalid reference returns error",
			input:      "http://$(#ref.services.unknown.host):8080",
			wantErrSub: "invalid reference query: services.unknown.host",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotResult, gotOk, err := fillMapString(tt.input, flattened)
			if tt.wantErrSub != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrSub) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErrSub, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotOk != tt.wantOk {
				t.Errorf("fillMapString() gotOk = %v, want %v", gotOk, tt.wantOk)
			}
			if gotResult != tt.wantResult {
				t.Errorf("fillMapString() gotResult = %v, want %v", gotResult, tt.wantResult)
			}
		})
	}
}

// Test_fillMap verifies that fillMap recursively traverses nested maps and multi-dimensional slices.
func Test_fillMap(t *testing.T) {
	flattened := map[string]interface{}{
		"host": "localhost",
		"port": float64(9090),
		"db":   "mydb",
	}

	input := map[string]interface{}{
		"url": "http://$(#ref.host):$(#ref.port)/query",
		"nested": map[string]interface{}{
			"conn": "$(#ref.db)",
		},
		"list": []interface{}{
			"direct-$(#ref.host)",
			map[string]interface{}{
				"port": "$(#ref.port)",
			},
			[]interface{}{
				"nested-slice-$(#ref.db)",
			},
		},
	}

	filled, err := fillMap(input, flattened)
	if err != nil {
		t.Fatalf("fillMap failed: %v", err)
	}

	if filled["url"] != "http://localhost:9090/query" {
		t.Errorf("expected composite url, got %v", filled["url"])
	}

	nested, ok := filled["nested"].(map[string]interface{})
	if !ok || nested["conn"] != "mydb" {
		t.Errorf("expected nested conn 'mydb', got %v", nested)
	}

	list, ok := filled["list"].([]interface{})
	if !ok || len(list) != 3 {
		t.Fatalf("expected list of length 3, got %v", list)
	}

	if list[0] != "direct-localhost" {
		t.Errorf("expected list[0] 'direct-localhost', got %v", list[0])
	}

	innerMap, ok := list[1].(map[string]interface{})
	if !ok || innerMap["port"] != "9090" {
		t.Errorf("expected innerMap port '9090', got %v", innerMap)
	}

	innerSlice, ok := list[2].([]interface{})
	if !ok || len(innerSlice) != 1 || innerSlice[0] != "nested-slice-mydb" {
		t.Errorf("expected innerSlice[0] 'nested-slice-mydb', got %v", innerSlice)
	}
}

// TestFiller_StageEndToEnd verifies full end-to-end execution of the Filler stage on an unmarshaled design pattern.
func TestFiller_StageEndToEnd(t *testing.T) {
	rawDesign := `{
		"id": "11111111-2222-3333-4444-555555555555",
		"name": "filler-test-design",
		"schemaVersion": "designs.meshery.io/v1beta1",
		"version": "1.0.0",
		"components": [
			{
				"id": "11111111-1111-1111-1111-111111111111",
				"displayName": "database",
				"component": {
					"kind": "StatefulSet",
					"version": "v1"
				},
				"model": {
					"name": "kubernetes",
					"model": {
						"version": "v1.25.0"
					}
				},
				"configuration": {
					"metadata": {
						"namespace": "production"
					},
					"spec": {
						"serviceName": "db-service",
						"port": 5432
					}
				},
				"metadata": {}
			},
			{
				"id": "22222222-2222-2222-2222-222222222222",
				"displayName": "backend",
				"component": {
					"kind": "Deployment",
					"version": "$(#ref.components.0.component.version)"
				},
				"model": {
					"name": "kubernetes",
					"model": {
						"version": "$(#ref.components.0.model.model.version)"
					}
				},
				"configuration": {
					"metadata": {
						"namespace": "$(#ref.components.0.configuration.metadata.namespace)"
					},
					"spec": {
						"databaseUrl": "postgres://$(#ref.components.0.configuration.spec.serviceName):$(#ref.components.0.configuration.spec.port)/prod_db",
						"endpoints": [
							"http://$(#ref.components.0.configuration.spec.serviceName):$(#ref.components.0.configuration.spec.port)/status"
						]
					}
				},
				"metadata": {
					"dependsOn": [
						"$(#ref.components.0.displayName)"
					]
				}
			}
		]
	}`

	var p pattern.PatternFile
	if err := json.Unmarshal([]byte(rawDesign), &p); err != nil {
		t.Fatalf("failed to unmarshal test design: %v", err)
	}

	data := &Data{
		Pattern: &p,
	}

	var stageErr error
	Filler(true)(data, nil, func(d *Data, err error) {
		stageErr = err
	})

	if stageErr != nil {
		t.Fatalf("Filler stage returned error: %v", stageErr)
	}

	c2 := p.Components[1]

	// Check version reference resolved
	if c2.Component.Version != "v1" {
		t.Errorf("expected component version 'v1', got %q", c2.Component.Version)
	}
	if c2.Model.Model.Version != "v1.25.0" {
		t.Errorf("expected model version 'v1.25.0', got %q", c2.Model.Model.Version)
	}

	// Check namespace reference resolved
	meta, ok := c2.Configuration["metadata"].(map[string]interface{})
	if !ok || meta["namespace"] != "production" {
		t.Errorf("expected namespace 'production', got %v", meta["namespace"])
	}

	// Check composite databaseUrl preserved prefixes, suffixes, and multiple references
	spec, ok := c2.Configuration["spec"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected spec map in configuration, got %v", c2.Configuration["spec"])
	}

	expectedDBURL := "postgres://db-service:5432/prod_db"
	if spec["databaseUrl"] != expectedDBURL {
		t.Errorf("expected databaseUrl %q, got %v", expectedDBURL, spec["databaseUrl"])
	}

	endpoints, ok := spec["endpoints"].([]interface{})
	if !ok || len(endpoints) != 1 {
		t.Fatalf("expected endpoints slice with 1 element, got %v", spec["endpoints"])
	}
	expectedEndpoint := "http://db-service:5432/status"
	if endpoints[0] != expectedEndpoint {
		t.Errorf("expected endpoints[0] %q, got %v", expectedEndpoint, endpoints[0])
	}

	// Check dependsOn resolved
	dependsOn, ok := c2.Metadata.AdditionalProperties["dependsOn"].([]string)
	if !ok || len(dependsOn) != 1 || dependsOn[0] != "database" {
		t.Errorf("expected dependsOn ['database'], got %v", c2.Metadata.AdditionalProperties["dependsOn"])
	}
}

func TestFill_PreservesTextAroundReferences(t *testing.T) {
	rawDesign := `{
		"name": "affix-design",
		"components": [
			{
				"id": "11111111-1111-1111-1111-111111111111",
				"displayName": "api",
				"component": {
					"kind": "Stateful$(#ref.kind)",
					"version": "$(#ref.group)/$(#ref.release)"
				},
				"model": {
					"name": "kubernetes",
					"model": {
						"version": "v$(#ref.major).0"
					}
				},
				"configuration": {
					"metadata": {
						"namespace": "team-$(#ref.env)-apps"
					}
				},
				"metadata": {
					"dependsOn": ["$(#ref.db)-replica", "cache"]
				}
			}
		]
	}`

	var p pattern.PatternFile
	if err := json.Unmarshal([]byte(rawDesign), &p); err != nil {
		t.Fatalf("failed to unmarshal test design: %v", err)
	}

	err := fill(&p, map[string]interface{}{
		"kind":    "Set",
		"group":   "apps",
		"release": "v1",
		"major":   float64(1),
		"env":     "prod",
		"db":      "db",
	})
	if err != nil {
		t.Fatalf("fill returned error: %v", err)
	}

	c := p.Components[0]
	meta, ok := c.Configuration["metadata"].(map[string]interface{})
	if !ok || meta["namespace"] != "team-prod-apps" {
		t.Errorf("expected namespace 'team-prod-apps', got %v", meta["namespace"])
	}
	dependsOn, ok := c.Metadata.AdditionalProperties["dependsOn"].([]string)
	if !ok || len(dependsOn) != 2 || dependsOn[0] != "db-replica" || dependsOn[1] != "cache" {
		t.Errorf("expected dependsOn ['db-replica' 'cache'], got %v", c.Metadata.AdditionalProperties["dependsOn"])
	}
	if c.Component.Kind != "StatefulSet" {
		t.Errorf("expected kind 'StatefulSet', got %q", c.Component.Kind)
	}
	if c.Component.Version != "apps/v1" {
		t.Errorf("expected component version 'apps/v1', got %q", c.Component.Version)
	}
	if c.Model.Model.Version != "v1.0" {
		t.Errorf("expected model version 'v1.0', got %q", c.Model.Model.Version)
	}
}

func TestFill_UnresolvedEmbeddedReferenceReturnsError(t *testing.T) {
	const designTemplate = `{
		"name": "unresolved-design",
		"components": [
			{
				"id": "11111111-1111-1111-1111-111111111111",
				"displayName": "api",
				"component": {
					"kind": %q,
					"version": %q
				},
				"model": {
					"name": "kubernetes",
					"model": {
						"version": %q
					}
				},
				"configuration": {
					"metadata": {
						"namespace": %q
					}
				},
				"metadata": {
					"dependsOn": [%q]
				}
			}
		]
	}`

	tests := []struct {
		name         string
		kind         string
		version      string
		modelVersion string
		namespace    string
		dependsOn    string
		wantErr      string
	}{
		{"namespace", "StatefulSet", "apps/v1", "v1.25.0", "team-$(#ref.missing)-apps", "cache", `namespace reference for "api: StatefulSet"`},
		{"dependsOn", "StatefulSet", "apps/v1", "v1.25.0", "prod", "$(#ref.missing)-replica", `reference "dependsOn"`},
		{"component version", "StatefulSet", "apps/$(#ref.missing)", "v1.25.0", "prod", "cache", `reference "component version"`},
		{"model version", "StatefulSet", "apps/v1", "v$(#ref.missing).0", "prod", "cache", `reference "model version"`},
		{"kind", "Stateful$(#ref.missing)", "apps/v1", "v1.25.0", "prod", "cache", `"kind" reference`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rawDesign := fmt.Sprintf(designTemplate, tt.kind, tt.version, tt.modelVersion, tt.namespace, tt.dependsOn)

			var p pattern.PatternFile
			if err := json.Unmarshal([]byte(rawDesign), &p); err != nil {
				t.Fatalf("failed to unmarshal test design: %v", err)
			}

			err := fill(&p, map[string]interface{}{})
			if err == nil {
				t.Fatalf("expected an error for an unresolved reference in %s, got nil", tt.name)
			}
			if !strings.Contains(err.Error(), "missing") {
				t.Errorf("expected error to mention the unresolved key 'missing', got %v", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected error to contain %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestFill_ResolvesMultipleReferencesInOneField(t *testing.T) {
	rawDesign := `{
		"name": "multi-ref-design",
		"components": [
			{
				"id": "11111111-1111-1111-1111-111111111111",
				"displayName": "api",
				"component": {
					"kind": "Deployment",
					"version": "apps/v1"
				},
				"model": {
					"name": "kubernetes",
					"model": {
						"version": "v1.25.0"
					}
				},
				"configuration": {
					"metadata": {
						"namespace": "$(#ref.env)-$(#ref.team)-$(#ref.region)"
					}
				},
				"metadata": {
					"dependsOn": ["$(#ref.db)-$(#ref.role)-$(#ref.db)", "cache"]
				}
			}
		]
	}`

	var p pattern.PatternFile
	if err := json.Unmarshal([]byte(rawDesign), &p); err != nil {
		t.Fatalf("failed to unmarshal test design: %v", err)
	}

	err := fill(&p, map[string]interface{}{
		"env":    "prod",
		"team":   "platform",
		"region": "eu",
		"db":     "db",
		"role":   "replica",
	})
	if err != nil {
		t.Fatalf("fill returned error: %v", err)
	}

	c := p.Components[0]
	meta, ok := c.Configuration["metadata"].(map[string]interface{})
	if !ok || meta["namespace"] != "prod-platform-eu" {
		t.Errorf("expected namespace 'prod-platform-eu', got %v", meta["namespace"])
	}
	dependsOn, ok := c.Metadata.AdditionalProperties["dependsOn"].([]string)
	if !ok || len(dependsOn) != 2 || dependsOn[0] != "db-replica-db" || dependsOn[1] != "cache" {
		t.Errorf("expected dependsOn ['db-replica-db' 'cache'], got %v", c.Metadata.AdditionalProperties["dependsOn"])
	}
}

func TestFill_NamespaceValueContainingReferenceIsResolvedAgainByConfiguration(t *testing.T) {
	rawDesign := `{
		"name": "nested-ref-design",
		"components": [
			{
				"id": "11111111-1111-1111-1111-111111111111",
				"displayName": "api",
				"component": {
					"kind": "Deployment",
					"version": "apps/v1"
				},
				"model": {
					"name": "kubernetes",
					"model": {
						"version": "v1.25.0"
					}
				},
				"configuration": {
					"metadata": {
						"namespace": "team-$(#ref.env)"
					}
				},
				"metadata": {
					"dependsOn": ["$(#ref.env)"]
				}
			}
		]
	}`

	var p pattern.PatternFile
	if err := json.Unmarshal([]byte(rawDesign), &p); err != nil {
		t.Fatalf("failed to unmarshal test design: %v", err)
	}

	err := fill(&p, map[string]interface{}{
		"env":    "$(#ref.region)-x",
		"region": "eu",
	})
	if err != nil {
		t.Fatalf("fill returned error: %v", err)
	}

	c := p.Components[0]
	meta, ok := c.Configuration["metadata"].(map[string]interface{})
	if !ok || meta["namespace"] != "team-eu-x" {
		t.Errorf("expected namespace 'team-eu-x', got %v", meta["namespace"])
	}
	dependsOn, ok := c.Metadata.AdditionalProperties["dependsOn"].([]string)
	if !ok || len(dependsOn) != 1 || dependsOn[0] != "$(#ref.region)-x" {
		t.Errorf("expected dependsOn ['$(#ref.region)-x'], got %v", c.Metadata.AdditionalProperties["dependsOn"])
	}
}

func TestPatternHasFillerReferences_SkipsCleanDesigns(t *testing.T) {
	cleanJSON := `{
		"name": "clean-design",
		"components": [
			{
				"id": "11111111-1111-1111-1111-111111111111",
				"displayName": "web",
				"component": {"kind": "Deployment", "version": "apps/v1"},
				"model": {"name": "kubernetes", "model": {"version": "v1.25.0"}},
				"configuration": {
					"metadata": {"namespace": "default"},
					"spec": {"env": ["$(POD_NAME)", "$HOME"]}
				},
				"metadata": {"dependsOn": ["db"]}
			}
		]
	}`
	var cleanPattern pattern.PatternFile
	if err := json.Unmarshal([]byte(cleanJSON), &cleanPattern); err != nil {
		t.Fatalf("unmarshal clean design: %v", err)
	}
	if patternHasFillerReferences(&cleanPattern) {
		t.Fatal("expected clean design without $(#ref...) to bypass full-design flattening")
	}

	var stageErr error
	nextCalled := false
	Filler(false)(&Data{Pattern: &cleanPattern}, nil, func(_ *Data, err error) {
		nextCalled = true
		stageErr = err
	})
	if !nextCalled || stageErr != nil {
		t.Fatalf("Filler on clean design: nextCalled=%v err=%v", nextCalled, stageErr)
	}
	deps, ok := cleanPattern.Components[0].Metadata.AdditionalProperties["dependsOn"].([]string)
	if !ok || len(deps) != 1 || deps[0] != "db" {
		t.Fatalf("expected clean design dependsOn normalized to []string{\"db\"}, got %#v", cleanPattern.Components[0].Metadata.AdditionalProperties["dependsOn"])
	}

	// Malformed dependsOn must still be rejected when there are no $(#ref...) references.
	badJSON := `{
		"name": "bad-deps-design",
		"components": [{
			"id": "11111111-1111-1111-1111-111111111111",
			"displayName": "web",
			"component": {"kind": "Deployment", "version": "apps/v1"},
			"model": {"name": "kubernetes", "model": {"version": "v1.25.0"}},
			"metadata": {"dependsOn": "not-a-list"}
		}]
	}`
	var badDepsPattern pattern.PatternFile
	if err := json.Unmarshal([]byte(badJSON), &badDepsPattern); err != nil {
		t.Fatalf("unmarshal bad deps design: %v", err)
	}
	var badErr error
	Filler(true)(&Data{Pattern: &badDepsPattern}, nil, func(_ *Data, err error) {
		badErr = err
	})
	if badErr == nil {
		t.Fatal("expected malformed dependsOn on reference-free design to be rejected")
	}

	// Verify detection across each supported reference target field.
	refJSON := `{
		"name": "ref-design",
		"components": [
			{
				"id": "22222222-2222-2222-2222-222222222222",
				"displayName": "worker",
				"component": {"kind": "Deployment", "version": "apps/v1"},
				"model": {"name": "kubernetes", "model": {"version": "v1.25.0"}},
				"metadata": {"dependsOn": ["$(#ref.components.0.displayName)"]}
			}
		]
	}`
	var refPattern pattern.PatternFile
	if err := json.Unmarshal([]byte(refJSON), &refPattern); err != nil {
		t.Fatalf("unmarshal ref design: %v", err)
	}
	if !patternHasFillerReferences(&refPattern) {
		t.Fatal("expected $(#ref...) inside dependsOn to be detected")
	}
}
