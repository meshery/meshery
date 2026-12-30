package core

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/v1beta1/category"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta2/model"
	componentv1beta3 "github.com/meshery/schemas/models/v1beta3/component"
)

// captureCoreStdout replaces the process-wide os.Stdout. Tests that use it must
// not call t.Parallel, or the capture can pick up unrelated output.
func captureCoreStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("close pipe reader: %v", err)
		}
	}()
	os.Stdout = w
	defer func() { os.Stdout = old }()

	fn()
	if err := w.Close(); err != nil {
		t.Fatalf("close pipe: %v", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read pipe: %v", err)
	}
	return string(out)
}

func TestDePrettifyNilMapIsSilentAndReturnsEmptyMap(t *testing.T) {
	var got map[string]interface{}
	out := captureCoreStdout(t, func() {
		got = Format.DePrettify(nil, false)
	})
	if out != "" {
		t.Fatalf("DePrettify wrote to stdout: %q", out)
	}
	if got == nil {
		t.Fatal("DePrettify(nil, false) returned nil, want an empty map")
	}
	if len(got) != 0 {
		t.Fatalf("DePrettify(nil, false) = %#v, want an empty map", got)
	}
}

func TestDePrettifyLegacyDictionaryKeysIsSilent(t *testing.T) {
	tests := []struct {
		name     string
		input    map[string]interface{}
		isSchema bool
		want     map[string]interface{}
	}{
		{
			name: "flat dictionary keys",
			input: map[string]interface{}{
				"CA Bundle":            "a",
				"MeshSync":             "b",
				"additionalProperties": "c",
				"mTLS":                 "d",
			},
			want: map[string]interface{}{
				"caBundle":             "a",
				"MeshSync":             "b",
				"additionalProperties": "c",
				"mTLS":                 "d",
			},
		},
		{
			name: "nested map keys",
			input: map[string]interface{}{
				"TLS Settings": map[string]interface{}{
					"CA Bundle": "bundle",
					"mTLS":      "on",
				},
			},
			want: map[string]interface{}{
				"TLSSettings": map[string]interface{}{
					"caBundle": "bundle",
					"mTLS":     "on",
				},
			},
		},
		{
			name:     "schema string values and special keys",
			isSchema: true,
			input: map[string]interface{}{
				"Display Name": "CA Bundle",
				"anyOf": []interface{}{
					map[string]interface{}{
						"Field Name": "Mesh Sync",
					},
				},
				"enum": []interface{}{"CA Bundle", "Mesh Sync"},
			},
			want: map[string]interface{}{
				"DisplayName": "caBundle",
				"anyOf": []interface{}{
					map[string]interface{}{
						"FieldName": "MeshSync",
					},
				},
				"enum": []interface{}{"CA Bundle", "Mesh Sync"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got map[string]interface{}
			out := captureCoreStdout(t, func() {
				got = Format.DePrettify(tt.input, tt.isSchema)
			})
			if out != "" {
				t.Fatalf("DePrettify wrote to stdout: %q", out)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("DePrettify() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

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
	seedTestComponentWithNamespaceScope(t, reg, kind, apiVersion, false)
}

// seedNamespacedTestComponent registers a namespaced component definition,
// so imports exercise the default-namespace assignment.
func seedNamespacedTestComponent(t *testing.T, reg *registry.RegistryManager, kind, apiVersion string) {
	t.Helper()
	seedTestComponentWithNamespaceScope(t, reg, kind, apiVersion, true)
}

func seedTestComponentWithNamespaceScope(t *testing.T, reg *registry.RegistryManager, kind, apiVersion string, isNamespaced bool) {
	t.Helper()

	enabled := componentv1beta3.Enabled
	comp := componentv1beta3.ComponentDefinition{
		DisplayName:   kind,
		SchemaVersion: "core.meshery.io/v1beta1",
		Status:        &enabled,
		Metadata: componentv1beta3.ComponentDefinition_Metadata{
			IsNamespaced:         isNamespaced,
			AdditionalProperties: map[string]interface{}{"isNamespaced": isNamespaced},
		},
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

func TestNewPatternFileFromK8sManifest_EmptyTypedListIsNamedInError(t *testing.T) {
	// Arrange: a typed list with no items, as `kubectl get deployments -o
	// yaml` emits for an empty namespace, in both spellings.
	for _, items := range []string{"items: []", "items: null"} {
		t.Run(items, func(t *testing.T) {
			reg := newEmptyTestRegistry(t)
			manifest := "apiVersion: apps/v1\nkind: DeploymentList\n" + items + "\n"

			// Act
			design, err := NewPatternFileFromK8sManifest(manifest, "deployments.yaml", true, reg)

			// Assert: still the empty-manifest error, but it names the
			// empty list instead of only saying the manifest is empty.
			if !errors.Is(err, ErrEmptyK8sManifest) {
				t.Fatalf("expected ErrEmptyK8sManifest, got: %v", err)
			}
			for _, want := range []string{"empty list", "apps/v1 DeploymentList"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected error to contain %q, got: %v", want, err)
				}
			}
			if len(design.Components) != 0 {
				t.Errorf("expected 0 components, got %d", len(design.Components))
			}
		})
	}
}

func TestNewPatternFileFromK8sManifest_EmptyListAlongsideResourceImports(t *testing.T) {
	// Arrange: an empty typed list next to a real resource.
	reg := newEmptyTestRegistry(t)
	seedTestComponent(t, reg, "Deployment", "apps/v1")
	manifest := `apiVersion: apps/v1
kind: DeploymentList
items: []
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
`

	// Act
	design, err := NewPatternFileFromK8sManifest(manifest, "deployments.yaml", true, reg)

	// Assert: the empty list contributes nothing and does not fail the
	// import of the resource that is there.
	if err != nil {
		t.Fatalf("expected import to succeed, got: %v", err)
	}
	if len(design.Components) != 1 || design.Components[0].DisplayName != "web" {
		t.Errorf("expected only the web component, got %d components", len(design.Components))
	}
}

func TestNewPatternFileFromK8sManifest_GenericListExpandsIntoItems(t *testing.T) {
	// Arrange: a generic List, whose items carry their own kind and
	// apiVersion and may mix kinds.
	reg := newEmptyTestRegistry(t)
	seedTestComponent(t, reg, "Deployment", "apps/v1")
	seedTestComponent(t, reg, "Service", "v1")
	manifest := `apiVersion: v1
kind: List
items:
- apiVersion: apps/v1
  kind: Deployment
  metadata:
    name: web
- apiVersion: v1
  kind: Service
  metadata:
    name: web
`

	// Act
	design, err := NewPatternFileFromK8sManifest(manifest, "web.yaml", false, reg)

	// Assert: one component per item, each keeping its own kind/version.
	if err != nil {
		t.Fatalf("expected generic list import to succeed, got: %v", err)
	}
	if len(design.Components) != 2 {
		t.Fatalf("expected 2 components, got %d", len(design.Components))
	}
	want := []struct{ kind, version string }{{"Deployment", "apps/v1"}, {"Service", "v1"}}
	for i, w := range want {
		comp := design.Components[i]
		if comp.Component.Kind != w.kind || comp.Component.Version != w.version {
			t.Errorf("component %d: expected %s %s, got %s %s", i, w.version, w.kind, comp.Component.Version, comp.Component.Kind)
		}
	}
}

func TestNewPatternFileFromK8sManifest_MalformedListItemWithIgnoreErrors(t *testing.T) {
	// Arrange: a typed list with one valid item and one malformed item.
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
	design, err := NewPatternFileFromK8sManifest(manifest, "deployments.yaml", true, reg)

	// Assert: with ignoreErrors the malformed item is dropped and the
	// valid item still imports.
	if err != nil {
		t.Fatalf("expected import to succeed with ignoreErrors, got: %v", err)
	}
	if len(design.Components) != 1 || design.Components[0].DisplayName != "web" {
		t.Fatalf("expected only the web component, got %d components", len(design.Components))
	}

	// A list whose only item is malformed must still fail loudly and name
	// the item, rather than returning an empty design.
	onlyMalformed := `apiVersion: apps/v1
kind: DeploymentList
items:
- not-a-resource
`
	_, err = NewPatternFileFromK8sManifest(onlyMalformed, "deployments.yaml", true, reg)
	if err == nil || !strings.Contains(err.Error(), "apps/v1 DeploymentList item 0") {
		t.Errorf("expected error naming the malformed item, got: %v", err)
	}
}

func TestNewPatternFileFromK8sManifest_NestedTypedListExpandsIntoItems(t *testing.T) {
	// Arrange: a typed list nested inside another typed list; the inner
	// items omit kind and apiVersion.
	reg := newEmptyTestRegistry(t)
	seedTestComponent(t, reg, "Deployment", "apps/v1")
	manifest := `apiVersion: apps/v1
kind: DeploymentList
items:
- kind: DeploymentList
  items:
  - metadata:
      name: web
  - metadata:
      name: api
`

	// Act
	design, err := NewPatternFileFromK8sManifest(manifest, "deployments.yaml", false, reg)

	// Assert: the inner list expands the same way as the outer one.
	if err != nil {
		t.Fatalf("expected nested list import to succeed, got: %v", err)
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

func TestNewPatternFileFromK8sManifest_MetadataLessListItemGetsDefaultNamespace(t *testing.T) {
	// Arrange: a typed-list item with no metadata at all, resolving to a
	// namespaced component. The default-namespace assignment writes into
	// the metadata map, so a nil map would panic here.
	reg := newEmptyTestRegistry(t)
	seedNamespacedTestComponent(t, reg, "Deployment", "apps/v1")
	manifest := `apiVersion: apps/v1
kind: DeploymentList
items:
- spec:
    replicas: 1
`

	// Act
	design, err := NewPatternFileFromK8sManifest(manifest, "deployments.yaml", false, reg)

	// Assert: the item imports and carries the default namespace.
	if err != nil {
		t.Fatalf("expected metadata-less list item import to succeed, got: %v", err)
	}
	if len(design.Components) != 1 {
		t.Fatalf("expected 1 component, got %d", len(design.Components))
	}
	metadata, ok := design.Components[0].Configuration["metadata"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected metadata map in configuration, got %T", design.Components[0].Configuration["metadata"])
	}
	if metadata["namespace"] != "default" {
		t.Errorf("expected default namespace, got %v", metadata["namespace"])
	}
}

func TestNewPatternFileFromK8sManifest_NonStringKindOrAPIVersionIsMalformed(t *testing.T) {
	// Arrange: typed-list items whose kind/apiVersion is present but not a
	// string. Filling in the list defaults would silently turn these
	// malformed items into valid Deployments.
	for _, item := range []string{"kind: 123", "apiVersion: false"} {
		t.Run(item, func(t *testing.T) {
			reg := newEmptyTestRegistry(t)
			seedTestComponent(t, reg, "Deployment", "apps/v1")
			manifest := "apiVersion: apps/v1\nkind: DeploymentList\nitems:\n- " + item + "\n  metadata:\n    name: web\n"

			// Act
			_, err := NewPatternFileFromK8sManifest(manifest, "deployments.yaml", false, reg)

			// Assert: the item is reported as malformed, by reference.
			if err == nil || !strings.Contains(err.Error(), "apps/v1 DeploymentList item 0") {
				t.Errorf("expected error naming the malformed item, got: %v", err)
			}
		})
	}
}

func TestNewPatternFileFromK8sManifest_ListItemConversionFailureNamesPosition(t *testing.T) {
	// Arrange: a generic List nested in a typed list whose item has no
	// kind, so it only fails when conversion runs, after expansion. The
	// error must still identify which list item failed.
	manifest := `apiVersion: apps/v1
kind: DeploymentList
items:
- apiVersion: v1
  kind: List
  items:
  - apiVersion: apps/v1
    metadata:
      name: web
`

	for _, ignoreErrors := range []bool{false, true} {
		reg := newEmptyTestRegistry(t)
		seedTestComponent(t, reg, "Deployment", "apps/v1")

		// Act
		_, err := NewPatternFileFromK8sManifest(manifest, "deployments.yaml", ignoreErrors, reg)

		// Assert: both error paths name the item's list position.
		if err == nil || !strings.Contains(err.Error(), "v1 List item 0") {
			t.Errorf("ignoreErrors=%v: expected error naming the list item position, got: %v", ignoreErrors, err)
		}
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

func TestDePrettifyKeepsSpacesInCurrentDesigns(t *testing.T) {
	t.Run("caBundle marker", func(t *testing.T) {
		input := map[string]interface{}{"caBundle": "bundle", "My First Group": "x"}
		if got := Format.DePrettify(input, false); !reflect.DeepEqual(got, input) {
			t.Fatalf("DePrettify() = %#v, want %#v", got, input)
		}
	})

	input := func() map[string]interface{} {
		return map[string]interface{}{
			"spec": map[string]interface{}{
				"targetNamespace": "home",
				"values": map[string]interface{}{
					"services": []interface{}{
						map[string]interface{}{"My First Group": "a"},
					},
					"env":   map[string]interface{}{"a b": "one", "ab": "two"},
					"ports": map[interface{}]interface{}{8080: "http", "my key": "b"},
				},
			},
		}
	}
	want := input()
	want["spec"].(map[string]interface{})["values"].(map[string]interface{})["ports"] = map[string]interface{}{"8080": "http", "my key": "b"}

	got := Format.DePrettify(input(), false)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DePrettify() = %#v, want %#v", got, want)
	}
	if again := Format.DePrettify(got, false); !reflect.DeepEqual(again, want) {
		t.Fatalf("second DePrettify() = %#v, want %#v", again, want)
	}
}

func TestDePrettifyRestoresPrettifiedDesigns(t *testing.T) {
	want := map[string]interface{}{
		"spec": map[string]interface{}{
			"clusterIP":  "None",
			"ports":      []interface{}{map[string]interface{}{"targetPort": 80}},
			"caBundle":   "bundle",
			"ipFamilies": []interface{}{"IPv4"},
		},
	}
	prettified := map[string]interface{}{
		"spec": map[string]interface{}{
			"cluster IP":  "None",
			"ports":       []interface{}{map[string]interface{}{"target Port": 80}},
			"CA Bundle":   "bundle",
			"ip Families": []interface{}{"IPv4"},
		},
	}
	if got := Format.DePrettify(prettified, false); !reflect.DeepEqual(got, want) {
		t.Fatalf("DePrettify() = %#v, want %#v", got, want)
	}
}
