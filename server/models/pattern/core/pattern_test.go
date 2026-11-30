package core

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	schemascore "github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/category"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta2/component"
	componentv1beta3 "github.com/meshery/schemas/models/v1beta3/component"
)

func TestDesignNameFromFileName(t *testing.T) {
	tests := []struct {
		name         string
		fileName     string
		expectedName string
	}{
		{
			name:         "given regular yaml file when DesignNameFromFileName then return name",
			fileName:     "my-deployment.yaml",
			expectedName: "my-deployment",
		},
		{
			name:         "given regular yml file when DesignNameFromFileName then return name",
			fileName:     "my-deployment.yml",
			expectedName: "my-deployment",
		},
		{
			name:         "given tar.gz file when DesignNameFromFileName then strip compound extension",
			fileName:     "my-chart.tar.gz",
			expectedName: "my-chart",
		},
		{
			name:         "given json file when DesignNameFromFileName then return name",
			fileName:     "config.json",
			expectedName: "config",
		},
		{
			name:         "given filename with multiple dots when DesignNameFromFileName then strip only last extension",
			fileName:     "my.k8s.deployment.yaml",
			expectedName: "my.k8s.deployment",
		},
		{
			name:         "given empty filename when DesignNameFromFileName then return empty",
			fileName:     "",
			expectedName: "",
		},
		{
			name:         "given filename without extension when DesignNameFromFileName then return as is",
			fileName:     "mydesign",
			expectedName: "mydesign",
		},
		{
			name:         "given tgz file when DesignNameFromFileName then strip extension",
			fileName:     "helm-chart.tgz",
			expectedName: "helm-chart",
		},
		{
			name:         "given extension only when DesignNameFromFileName then return empty",
			fileName:     ".yaml",
			expectedName: "",
		},
		{
			name:         "given tar.gz extension only when DesignNameFromFileName then return empty",
			fileName:     ".tar.gz",
			expectedName: "",
		},
		{
			name:         "given unsupported xls extension when DesignNameFromFileName then still strip extension",
			fileName:     "spreadsheet.xls",
			expectedName: "spreadsheet",
		},
		{
			name:         "given unsupported zip extension when DesignNameFromFileName then still strip extension",
			fileName:     "archive.zip",
			expectedName: "archive",
		},
		{
			name:         "given unsupported exe extension when DesignNameFromFileName then still strip extension",
			fileName:     "installer.exe",
			expectedName: "installer",
		},
		{
			name:         "given unsupported tar extension when DesignNameFromFileName then strip last suffix only",
			fileName:     "archive.tar",
			expectedName: "archive",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := DesignNameFromFileName(tt.fileName)
			if result != tt.expectedName {
				t.Errorf("expected %q, got %q", tt.expectedName, result)
			}
		})
	}
}

// newEmptyTestRegistry builds a file-backed registry holding zero registered
// components, reproducing the startup window in which a fresh server has not
// finished model registration yet (meshmodel schema exists, but no rows).
func newEmptyTestRegistry(t *testing.T) *registry.RegistryManager {
	t.Helper()

	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "registry.db")})
	if err != nil {
		t.Fatalf("failed to open a database: %v", err)
	}

	reg, err := registry.NewRegistryManager(&db)
	if err != nil {
		t.Fatalf("failed to build a registry manager: %v", err)
	}

	return reg
}

func TestNewPatternFileFromK8sManifest_AllResourcesUnmatched(t *testing.T) {
	// Arrange: a valid two-resource manifest and an empty registry
	reg := newEmptyTestRegistry(t)
	manifest := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
---
apiVersion: v1
kind: Service
metadata:
  name: web
`

	// Act
	design, err := NewPatternFileFromK8sManifest(manifest, "web.yaml", true, reg)

	// Assert: the import must fail loudly and name the unmatched resources
	// instead of silently returning a design with zero components.
	if err == nil {
		t.Fatalf("expected an error when no manifest resources match a registered component, got a design with %d components and no error", len(design.Components))
	}
	for _, want := range []string{"apps/v1 Deployment", "v1 Service"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected error to name %q, got: %v", want, err)
		}
	}
}

func TestNewPatternFileFromK8sManifest_EmptyManifest(t *testing.T) {
	// Arrange
	reg := newEmptyTestRegistry(t)

	// Act
	_, err := NewPatternFileFromK8sManifest("", "empty.yaml", true, reg)

	// Assert: the pre-existing empty-manifest error must be preserved
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("expected an \"empty manifest\" error, got: %v", err)
	}
}

func seedTestK8sComponent(t *testing.T, reg *registry.RegistryManager, kind, apiVersion string, isNamespaced bool) {
	t.Helper()

	conn := connection.Connection{
		Name:    "test-registrant",
		Kind:    "kubernetes",
		Type:    "platform",
		SubType: "orchestration",
		Status:  connection.ConnectionStatusConnected,
	}
	enabled := componentv1beta3.Enabled
	bgColor := "#326ce5"
	shape := schemascore.Shape("round-rectangle")

	comp := componentv1beta3.ComponentDefinition{
		DisplayName:   kind,
		SchemaVersion: "components.meshery.io/v1beta1",
		Version:       "v1.0.0",
		Status:        &enabled,
		Component: componentv1beta3.Component{
			Kind:    kind,
			Version: apiVersion,
			Schema:  `{"type":"object","properties":{}}`,
		},
		Metadata: componentv1beta3.ComponentDefinition_Metadata{
			IsNamespaced: isNamespaced,
		},
		Model: &model.ModelDefinition{
			Name:          "kubernetes",
			DisplayName:   "Kubernetes",
			SchemaVersion: "models.meshery.io/v1beta1",
			Version:       "v1.0.0",
			Model:         model.Model{Version: "v1.25.0"},
			Category:      category.CategoryDefinition{Name: "Orchestration & Management"},
			Status:        model.Enabled,
		},
		Styles: &schemascore.ComponentStyles{
			BackgroundColor: &bgColor,
			PrimaryColor:    "#326ce5",
			Shape:           &shape,
		},
	}

	id, err := comp.GenerateID()
	if err != nil {
		t.Fatalf("GenerateID failed: %v", err)
	}
	comp.ID = id

	_, _, err = reg.RegisterEntity(registry.RegistrantHostToV1beta3(conn), &comp)
	if err != nil {
		t.Fatalf("RegisterEntity(%s) failed: %v", kind, err)
	}
}

func TestIsNamespacedComponent(t *testing.T) {
	t.Run("returns false for nil component", func(t *testing.T) {
		if isNamespacedComponent(nil) {
			t.Fatal("expected false for nil component")
		}
	})

	t.Run("returns true for JSON-unmarshaled component with typed IsNamespaced field", func(t *testing.T) {
		raw := `{"metadata":{"isNamespaced":true}}`
		var comp component.ComponentDefinition
		if err := json.Unmarshal([]byte(raw), &comp); err != nil {
			t.Fatalf("unmarshal failed: %v", err)
		}
		if _, exists := comp.Metadata.AdditionalProperties["isNamespaced"]; exists {
			t.Fatalf("expected UnmarshalJSON to strip isNamespaced from AdditionalProperties")
		}
		if !isNamespacedComponent(&comp) {
			t.Fatal("expected isNamespacedComponent to return true when Metadata.IsNamespaced is true")
		}
	})

	t.Run("preserves fallback for legacy AdditionalProperties isNamespaced", func(t *testing.T) {
		comp := &component.ComponentDefinition{}
		comp.Metadata.AdditionalProperties = map[string]interface{}{
			"isNamespaced": true,
		}
		if !isNamespacedComponent(comp) {
			t.Fatal("expected isNamespacedComponent to return true for legacy AdditionalProperties")
		}
	})

	t.Run("returns false for cluster-scoped component", func(t *testing.T) {
		comp := &component.ComponentDefinition{
			Metadata: component.ComponentDefinition_Metadata{
				IsNamespaced: false,
			},
		}
		if isNamespacedComponent(comp) {
			t.Fatal("expected false for cluster-scoped component")
		}
	})

	t.Run("uses OR migration semantics when typed IsNamespaced is false and legacy AdditionalProperties is true", func(t *testing.T) {
		comp := &component.ComponentDefinition{
			Metadata: component.ComponentDefinition_Metadata{
				IsNamespaced: false,
				AdditionalProperties: map[string]interface{}{
					"isNamespaced": true,
				},
			},
		}
		if !isNamespacedComponent(comp) {
			t.Fatal("expected true under OR migration semantics when legacy AdditionalProperties[\"isNamespaced\"] is true")
		}
	})

	t.Run("uses OR migration semantics when typed IsNamespaced is true and legacy AdditionalProperties is false", func(t *testing.T) {
		comp := &component.ComponentDefinition{
			Metadata: component.ComponentDefinition_Metadata{
				IsNamespaced: true,
				AdditionalProperties: map[string]interface{}{
					"isNamespaced": false,
				},
			},
		}
		if !isNamespacedComponent(comp) {
			t.Fatal("expected true when typed Metadata.IsNamespaced is true even if legacy AdditionalProperties[\"isNamespaced\"] is false")
		}
	})
}

func TestAssignNamespaceForNamespacedScopedComp(t *testing.T) {
	t.Run("assigns default namespace without panic when metadata is nil", func(t *testing.T) {
		decl := &component.ComponentDefinition{
			Metadata: component.ComponentDefinition_Metadata{IsNamespaced: true},
		}
		got := assignNamespaceForNamespacedScopedComp(decl, nil, decl)
		metaMap, ok := got.Configuration["metadata"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected metadata map in Configuration, got %T", got.Configuration["metadata"])
		}
		if metaMap["namespace"] != "default" {
			t.Errorf("expected namespace %q, got %v", "default", metaMap["namespace"])
		}
	})

	t.Run("does not pollute Configuration with nil metadata for cluster-scoped component", func(t *testing.T) {
		decl := &component.ComponentDefinition{
			Metadata:      component.ComponentDefinition_Metadata{IsNamespaced: false},
			Configuration: map[string]interface{}{},
		}
		got := assignNamespaceForNamespacedScopedComp(decl, nil, decl)
		if _, exists := got.Configuration["metadata"]; exists {
			t.Errorf("expected no metadata key when metadata is nil and component is cluster-scoped, got %v", got.Configuration["metadata"])
		}
	})

	t.Run("preserves explicit namespace on namespaced component", func(t *testing.T) {
		decl := &component.ComponentDefinition{
			Metadata:      component.ComponentDefinition_Metadata{IsNamespaced: true},
			Configuration: map[string]interface{}{},
		}
		meta := map[string]interface{}{"name": "web", "namespace": "production"}
		got := assignNamespaceForNamespacedScopedComp(decl, meta, decl)
		metaMap, ok := got.Configuration["metadata"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected metadata map in Configuration, got %T", got.Configuration["metadata"])
		}
		if metaMap["namespace"] != "production" {
			t.Errorf("expected namespace %q, got %v", "production", metaMap["namespace"])
		}
	})

	t.Run("returns nil safely when declaration is nil", func(t *testing.T) {
		if got := assignNamespaceForNamespacedScopedComp(nil, nil, nil); got != nil {
			t.Errorf("expected nil, got %+v", got)
		}
	})
}

func TestNewPatternFileFromK8sManifest_NamespaceAssignment(t *testing.T) {
	reg := newEmptyTestRegistry(t)
	seedTestK8sComponent(t, reg, "Deployment", "apps/v1", true)
	seedTestK8sComponent(t, reg, "ClusterRole", "rbac.authorization.k8s.io/v1", false)

	t.Run("assigns default namespace for namespaced manifest without namespace", func(t *testing.T) {
		manifest := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
`
		design, err := NewPatternFileFromK8sManifest(manifest, "web.yaml", false, reg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(design.Components) != 1 {
			t.Fatalf("expected 1 component, got %d", len(design.Components))
		}
		comp := design.Components[0]
		if !comp.Metadata.IsNamespaced {
			t.Errorf("expected Metadata.IsNamespaced to be true")
		}
		meta, ok := comp.Configuration["metadata"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected metadata map in configuration, got %T", comp.Configuration["metadata"])
		}
		if meta["namespace"] != "default" {
			t.Errorf("expected metadata.namespace %q, got %v", "default", meta["namespace"])
		}
	})

	t.Run("does not panic when namespaced manifest omits metadata block", func(t *testing.T) {
		manifest := `apiVersion: apps/v1
kind: Deployment
spec:
  replicas: 1
`
		design, err := NewPatternFileFromK8sManifest(manifest, "no-meta.yaml", false, reg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(design.Components) != 1 {
			t.Fatalf("expected 1 component, got %d", len(design.Components))
		}
		meta, ok := design.Components[0].Configuration["metadata"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected metadata map in configuration, got %T", design.Components[0].Configuration["metadata"])
		}
		if meta["namespace"] != "default" {
			t.Errorf("expected metadata.namespace %q, got %v", "default", meta["namespace"])
		}
	})

	t.Run("preserves explicit namespace on namespaced manifest", func(t *testing.T) {
		manifest := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: staging
`
		design, err := NewPatternFileFromK8sManifest(manifest, "staging.yaml", false, reg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(design.Components) != 1 {
			t.Fatalf("expected 1 component, got %d", len(design.Components))
		}
		meta, ok := design.Components[0].Configuration["metadata"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected metadata map in configuration, got %T", design.Components[0].Configuration["metadata"])
		}
		if meta["namespace"] != "staging" {
			t.Errorf("expected metadata.namespace %q, got %v", "staging", meta["namespace"])
		}
	})

	t.Run("does not assign default namespace to cluster-scoped manifest", func(t *testing.T) {
		manifest := `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: reader
`
		design, err := NewPatternFileFromK8sManifest(manifest, "cluster-role.yaml", false, reg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(design.Components) != 1 {
			t.Fatalf("expected 1 component, got %d", len(design.Components))
		}
		comp := design.Components[0]
		if comp.Metadata.IsNamespaced {
			t.Errorf("expected Metadata.IsNamespaced to be false")
		}
		meta, ok := comp.Configuration["metadata"].(map[string]interface{})
		if !ok {
			t.Fatalf("expected metadata map in configuration, got %T", comp.Configuration["metadata"])
		}
		if ns, exists := meta["namespace"]; exists {
			t.Errorf("expected no namespace for cluster-scoped resource, got %v", ns)
		}
	})
}
