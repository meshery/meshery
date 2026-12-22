package core

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/v1beta1/category"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta2/model"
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
			name:         "given versioned tar.gz file when DesignNameFromFileName then preserve version dots",
			fileName:     "shop-1.2.3.tar.gz",
			expectedName: "shop-1.2.3",
		},
		{
			name:         "given uppercase tar.gz file when DesignNameFromFileName then strip compound extension case-insensitively",
			fileName:     "shop-1.2.3.TAR.GZ",
			expectedName: "shop-1.2.3",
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
func newEmptyTestRegistry(t testing.TB) *registry.RegistryManager {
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

// seedTestComponent registers one component definition in the registry, so
// manifest imports can resolve it the way a seeded server would.
func seedTestComponent(t *testing.T, reg *registry.RegistryManager, kind, apiVersion string) {
	t.Helper()

	enabled := componentv1beta3.Enabled
	comp := componentv1beta3.ComponentDefinition{
		DisplayName:   kind,
		SchemaVersion: "core.meshery.io/v1beta1",
		Status:        &enabled,
		Component: componentv1beta3.Component{
			Kind:    kind,
			Version: apiVersion,
			Schema:  `{"properties":{}}`,
		},
		Model: &model.ModelDefinition{
			Name:          "kubernetes",
			DisplayName:   "Kubernetes",
			SchemaVersion: "models.meshery.io/v1beta1",
			Version:       "v1.25.0",
			Model:         model.Model{Version: "v1.25.0"},
			Category:      category.CategoryDefinition{Name: "Orchestration"},
			Status:        model.Enabled,
		},
	}

	id, err := comp.GenerateID()
	if err != nil {
		t.Fatalf("failed to generate a component id: %v", err)
	}
	comp.ID = id

	registrant := connection.Connection{
		Name:    "pattern-test-registrant",
		Kind:    "kubernetes",
		Type:    "platform",
		SubType: "orchestration",
		Status:  connection.ConnectionStatusConnected,
	}

	if _, _, err := reg.RegisterEntity(registry.RegistrantHostToV1beta3(registrant), &comp); err != nil {
		t.Fatalf("failed to register the component definition: %v", err)
	}
}

func TestNewPatternFileFromK8sManifest_TypedListExpandsIntoItems(t *testing.T) {
	// Arrange: `kubectl get deployments -o yaml` output — a DeploymentList
	// whose items omit kind and apiVersion.
	reg := newEmptyTestRegistry(t)
	seedTestComponent(t, reg, "Deployment", "apps/v1")
	manifest := `apiVersion: apps/v1
kind: DeploymentList
items:
- metadata:
    name: web
  spec:
    replicas: 2
- metadata:
    name: api
  spec:
    replicas: 1
`

	// Act
	design, err := NewPatternFileFromK8sManifest(manifest, "deployments.yaml", false, reg)

	// Assert: one Deployment component per item, not one DeploymentList.
	if err != nil {
		t.Fatalf("expected typed list import to succeed, got: %v", err)
	}
	if len(design.Components) != 2 {
		t.Fatalf("expected 2 components, got %d", len(design.Components))
	}
	for i, wantName := range []string{"web", "api"} {
		comp := design.Components[i]
		if comp.DisplayName != wantName {
			t.Errorf("component %d: expected name %q, got %q", i, wantName, comp.DisplayName)
		}
		if comp.Component.Kind != "Deployment" || comp.Component.Version != "apps/v1" {
			t.Errorf("component %d: expected apps/v1 Deployment, got %s %s", i, comp.Component.Version, comp.Component.Kind)
		}
	}
}

func TestNewPatternFileFromK8sManifest_MalformedListItemIsReported(t *testing.T) {
	// Arrange: a typed list whose second item is not a resource map.
	reg := newEmptyTestRegistry(t)
	seedTestComponent(t, reg, "Deployment", "apps/v1")
	manifest := `apiVersion: apps/v1
kind: DeploymentList
items:
- metadata:
    name: web
- not-a-resource
`

	// Act
	_, err := NewPatternFileFromK8sManifest(manifest, "deployments.yaml", false, reg)

	// Assert: the malformed item is named instead of silently skipped.
	if err == nil || !strings.Contains(err.Error(), "apps/v1 DeploymentList item 1") {
		t.Errorf("expected error naming the malformed item, got: %v", err)
	}
}

func TestNewPatternFileFromK8sManifest_TypedListWithoutItemsImportsAsItself(t *testing.T) {
	// Arrange: a kind ending in List but carrying no items, empty registry.
	reg := newEmptyTestRegistry(t)
	manifest := `apiVersion: apps/v1
kind: DeploymentList
metadata:
  name: web
`

	// Act
	_, err := NewPatternFileFromK8sManifest(manifest, "deployments.yaml", true, reg)

	// Assert: it is treated as a single (unmatched) resource, not expanded
	// away into an empty manifest.
	if err == nil || !strings.Contains(err.Error(), "apps/v1 DeploymentList") {
		t.Errorf("expected error naming the unmatched DeploymentList, got: %v", err)
	}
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

func TestNewPatternFileFromCytoscapeJSJSON_RetainsComponents(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantPos bool
	}{
		{"no position", `{"elements":[{"scratch":{"_data":{"displayName":"a"}}}]}`, false},
		{"with position", `{"elements":[{"position":{"x":1,"y":2},"scratch":{"_data":{"displayName":"a"}}}]}`, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pf, err := NewPatternFileFromCytoscapeJSJSON("my-design", []byte(tc.input))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(pf.Components) != 1 {
				t.Fatalf("expected 1 component, got %d", len(pf.Components))
			}
			c := pf.Components[0]
			if c.DisplayName != "a" {
				t.Fatalf("expected component %q, got %q", "a", c.DisplayName)
			}
			if !tc.wantPos {
				return
			}
			if c.Styles == nil || c.Styles.Position == nil {
				t.Fatalf("expected position to be set")
			}
			if c.Styles.Position.X != 1 || c.Styles.Position.Y != 2 {
				t.Fatalf("expected position (1, 2), got (%v, %v)", c.Styles.Position.X, c.Styles.Position.Y)
			}
		})
	}
}
