package handlers

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/registration"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta3/component"
)

// A file import with registration skipped must still produce the model on
// disk. It used to drop the upload along with its temporary file while the
// client reported a generated model.
func TestRegisterMeshmodels_SkipRegistration_RetainsGeneratedModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	h, provider := newDeleteConnectionFixture(t)

	modelDefinition := []byte(`{
  "schemaVersion": "models.meshery.io/v1beta1",
  "name": "retained-model",
  "displayName": "Retained Model",
  "version": "1.2.3",
  "category": {"name": "Uncategorized"},
  "subCategory": "Uncategorized",
  "registrant": {"kind": "github", "hostname": "github.com"},
  "status": "enabled",
  "metadata": {}
}`)
	payload, err := json.Marshal(map[string]interface{}{
		"uploadType": "file",
		"register":   false,
		"importBody": map[string]interface{}{
			"file_name":  "model.json",
			"model_file": base64.StdEncoding.EncodeToString(modelDefinition),
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/meshmodels/register", strings.NewReader(string(payload)))
	rec := httptest.NewRecorder()

	h.RegisterMeshmodels(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "registration skipped") || !strings.Contains(body, "retained-model") {
		t.Errorf("expected the response to report the retained model, got: %s", body)
	}

	modelPath := filepath.Join(home, utils.RegistryLocation, "retained-model", "unknown", "1.2.3", "model.json")
	data, err := os.ReadFile(modelPath)
	if err != nil {
		t.Fatalf("expected the generated model at %s, got: %v", modelPath, err)
	}

	var retained struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &retained); err != nil {
		t.Fatalf("unmarshal retained model: %v", err)
	}
	if retained.Name != "retained-model" {
		t.Errorf("retained model name = %q, want %q", retained.Name, "retained-model")
	}
}

// registerMeshmodelsUpload posts data as a file upload to the register
// endpoint, with registration either requested or skipped.
func registerMeshmodelsUpload(t *testing.T, h *Handler, provider models.Provider, fileName string, data []byte, register bool) *httptest.ResponseRecorder {
	t.Helper()

	payload, err := json.Marshal(map[string]interface{}{
		"uploadType": "file",
		"register":   register,
		"importBody": map[string]interface{}{
			"file_name":  fileName,
			"model_file": base64.StdEncoding.EncodeToString(data),
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/meshmodels/register", bytes.NewReader(payload))
	rec := httptest.NewRecorder()
	h.RegisterMeshmodels(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	return rec
}

func zipFiles(t *testing.T, files map[string][]byte) []byte {
	t.Helper()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// A standalone component definition has no model entity. PkgUnit rejects
// that, but the CLI accepts it as a Meshery definition, so generation must
// still retain the component instead of failing the request.
func TestRegisterMeshmodels_SkipRegistration_RetainsComponentOnlyUpload(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	h, provider := newDeleteConnectionFixture(t)

	componentDefinition := []byte(`{
  "schemaVersion": "components.meshery.io/v1beta1",
  "version": "0.1.0",
  "displayName": "Standalone Component",
  "format": "JSON",
  "model": {"name": "standalone-model", "version": "0.1.0", "displayName": "Standalone Model"},
  "component": {"version": "v1", "kind": "StandaloneComponent", "schema": "{}"},
  "capabilities": []
}`)
	rec := registerMeshmodelsUpload(t, h, provider, "component.json", componentDefinition, false)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "registration skipped") || !strings.Contains(body, "standalone-model") {
		t.Errorf("expected the response to report the retained definitions, got: %s", body)
	}

	compDir := filepath.Join(home, utils.RegistryLocation, "standalone-model", "unknown", "0.1.0", "components")
	retained := retainedComponents(t, compDir)
	if len(retained) != 1 {
		t.Fatalf("retained %d components, want 1", len(retained))
	}
	if retained[0].Component.Kind != "StandaloneComponent" {
		t.Errorf("retained component kind = %q, want %q", retained[0].Component.Kind, "StandaloneComponent")
	}
}

// retainedComponents reads every component definition retained in compDir.
func retainedComponents(t *testing.T, compDir string) []component.ComponentDefinition {
	t.Helper()

	entries, err := os.ReadDir(compDir)
	if err != nil {
		t.Fatalf("read components dir: %v", err)
	}
	components := make([]component.ComponentDefinition, 0, len(entries))
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(compDir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		var retained component.ComponentDefinition
		if err := json.Unmarshal(data, &retained); err != nil {
			t.Fatalf("unmarshal %s: %v", entry.Name(), err)
		}
		components = append(components, retained)
	}
	return components
}

// Two standalone components can share a model and version while remaining
// distinct definitions. Retention used to name files by their index within a
// single request, so a second generation request overwrote the first one's
// components/component-0.json even when the kinds differed.
func TestRegisterMeshmodels_SkipRegistration_KeepsDistinctStandaloneComponents(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	h, provider := newDeleteConnectionFixture(t)

	upload := func(displayName, kind string) {
		t.Helper()
		definition := []byte(fmt.Sprintf(`{
  "schemaVersion": "components.meshery.io/v1beta1",
  "version": "0.1.0",
  "displayName": %q,
  "format": "JSON",
  "model": {"name": "shared-model", "version": "0.1.0", "displayName": "Shared Model"},
  "component": {"version": "v1", "kind": %q, "schema": "{}"},
  "capabilities": []
}`, displayName, kind))
		rec := registerMeshmodelsUpload(t, h, provider, "component.json", definition, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("upload %s: status = %d, want %d; body: %s", kind, rec.Code, http.StatusOK, rec.Body.String())
		}
	}

	upload("First Component", "FirstKind")
	upload("Second Component", "SecondKind")

	compDir := filepath.Join(home, utils.RegistryLocation, "shared-model", "unknown", "0.1.0", "components")
	retainedKinds := map[string]bool{}
	for _, definition := range retainedComponents(t, compDir) {
		retainedKinds[definition.Component.Kind] = true
	}
	for _, want := range []string{"FirstKind", "SecondKind"} {
		if !retainedKinds[want] {
			t.Errorf("component kind %q did not survive a later generation request; retained: %v", want, retainedKinds)
		}
	}
}

// Standalone relationships share the same retention directory as components.
// Two relationships of one kind and version that differ in type must both
// survive a later generation request.
func TestRetainGeneratedModel_KeepsRelationshipsAcrossGenerationRequests(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	retain := func(relationshipType string) string {
		t.Helper()
		pkg := registration.PackagingUnit{
			Relationships: []relationship.RelationshipDefinition{{
				Kind:             "edge",
				Version:          "0.1.0",
				RelationshipType: relationshipType,
				Model:            modelv1beta1.ModelReference{Name: "shared-rel-model", Version: "0.1.0"},
			}},
		}
		_, modelPath, err := retainGeneratedModel(&pkg)
		if err != nil {
			t.Fatalf("retain relationship %s: %v", relationshipType, err)
		}
		return modelPath
	}

	modelPath := retain("network")
	if other := retain("mount"); other != modelPath {
		t.Fatalf("both packages should share the model directory: %s != %s", modelPath, other)
	}

	relDir := filepath.Join(modelPath, "relationships")
	entries, err := os.ReadDir(relDir)
	if err != nil {
		t.Fatalf("read relationships dir: %v", err)
	}
	retainedTypes := map[string]bool{}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(relDir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		var retained relationship.RelationshipDefinition
		if err := json.Unmarshal(data, &retained); err != nil {
			t.Fatalf("unmarshal %s: %v", entry.Name(), err)
		}
		retainedTypes[retained.RelationshipType] = true
	}
	for _, want := range []string{"network", "mount"} {
		if !retainedTypes[want] {
			t.Errorf("relationship type %q did not survive a later generation request; retained: %v", want, retainedTypes)
		}
	}
}

// PkgUnit returns a valid model even when a sibling definition could not be
// parsed, recording the failure in the error store. The generation-only
// response must report it rather than claim a clean output.
func TestRegisterMeshmodels_SkipRegistration_ReportsParserFailures(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	h, provider := newDeleteConnectionFixture(t)

	modelDefinition := []byte(`{
  "schemaVersion": "models.meshery.io/v1beta1",
  "name": "partially-valid-model",
  "displayName": "Partially Valid Model",
  "version": "1.2.3",
  "category": {"name": "Uncategorized"},
  "subCategory": "Uncategorized",
  "registrant": {"kind": "github", "hostname": "github.com"},
  "status": "enabled",
  "metadata": {}
}`)
	// getEntity cannot decode a string into the component object.
	brokenComponent := []byte(`{"schemaVersion":"components.meshery.io/v1beta1","component":"not-an-object"}`)
	archive := zipFiles(t, map[string][]byte{
		"model.json":            modelDefinition,
		"broken-component.json": brokenComponent,
	})

	rec := registerMeshmodelsUpload(t, h, provider, "model.zip", archive, false)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var response models.RegistryAPIResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal response: %v; body: %s", err, rec.Body.String())
	}
	if response.EntityCount.TotalErrCount != 1 || response.EntityCount.ErrCompCount != 1 {
		t.Errorf("error counts = %+v, want one component error", response.EntityCount)
	}
	if !strings.Contains(response.ErrMsg, "encountered error for 1 entity") {
		t.Errorf("expected the response to report the parser failure, got: %q", response.ErrMsg)
	}

	modelPath := filepath.Join(home, utils.RegistryLocation, "partially-valid-model", "unknown", "1.2.3", "model.json")
	if _, err := os.Stat(modelPath); err != nil {
		t.Errorf("expected the valid model to be retained at %s, got: %v", modelPath, err)
	}
}

// The model version and the definition version are separate fields. Packages
// that share a name and definition version but differ in model version must
// not land in the same retention directory.
func TestRetainGeneratedModel_SeparatesModelAndDefinitionVersions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	first := registration.PackagingUnit{Model: modelv1beta1.ModelDefinition{
		Name:    "shared-name",
		Version: "1.0.0",
		Model:   modelv1beta1.Model{Version: "1.0.0"},
	}}
	second := registration.PackagingUnit{Model: modelv1beta1.ModelDefinition{
		Name:    "shared-name",
		Version: "1.0.0",
		Model:   modelv1beta1.Model{Version: "2.0.0"},
	}}

	_, firstPath, err := retainGeneratedModel(&first)
	if err != nil {
		t.Fatalf("retain first model: %v", err)
	}
	_, secondPath, err := retainGeneratedModel(&second)
	if err != nil {
		t.Fatalf("retain second model: %v", err)
	}

	if firstPath == secondPath {
		t.Fatalf("both packages were retained at the same path: %s", firstPath)
	}
	for _, path := range []string{firstPath, secondPath} {
		if _, err := os.Stat(filepath.Join(path, "model.json")); err != nil {
			t.Errorf("expected a model definition at %s, got: %v", path, err)
		}
	}
}

// WriteComponentDefinition names a component file after its kind alone and
// skips an existing file, so components that share a kind must be serialized
// separately.
func TestRetainGeneratedModel_KeepsComponentsWithSameKind(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	pkg := registration.PackagingUnit{
		Model: modelv1beta1.ModelDefinition{
			Name:    "multi-version",
			Version: "1.0.0",
			Model:   modelv1beta1.Model{Version: "1.0.0"},
		},
		Components: []component.ComponentDefinition{
			{Component: component.Component{Kind: "Deployment", Version: "apps/v1", Schema: "{}"}},
			{Component: component.Component{Kind: "Deployment", Version: "extensions/v1beta1", Schema: "{}"}},
		},
	}

	_, modelPath, err := retainGeneratedModel(&pkg)
	if err != nil {
		t.Fatalf("retain package: %v", err)
	}

	compDir := filepath.Join(modelPath, "components")
	retained := retainedComponents(t, compDir)
	if len(retained) != 2 {
		t.Fatalf("retained %d components, want 2", len(retained))
	}

	retainedVersions := map[string]bool{}
	for _, definition := range retained {
		retainedVersions[definition.Component.Version] = true
	}
	for _, want := range []string{"apps/v1", "extensions/v1beta1"} {
		if !retainedVersions[want] {
			t.Errorf("component version %q was not retained; got %v", want, retainedVersions)
		}
	}
}

// PkgUnit extracts archive entries with filepath.Join without checking that
// they stay inside the extraction directory, so a generation-only upload of a
// zip containing "../../evil.txt" could write outside the temporary directory
// before any retention check ran. The handler must reject the archive and
// leave the filesystem untouched.
func TestRegisterMeshmodels_SkipRegistration_RejectsUnsafeArchive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// The handler and PkgUnit create their temporary directories under
	// TMPDIR, so the escaped path of a parent-relative entry is predictable.
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	h, provider := newDeleteConnectionFixture(t)

	modelDefinition := []byte(`{
  "schemaVersion": "models.meshery.io/v1beta1",
  "name": "unsafe-archive-model",
  "displayName": "Unsafe Archive Model",
  "version": "1.0.0",
  "category": {"name": "Uncategorized"},
  "subCategory": "Uncategorized",
  "registrant": {"kind": "github", "hostname": "github.com"},
  "status": "enabled",
  "metadata": {}
}`)
	archive := zipFiles(t, map[string][]byte{
		"model.json":     modelDefinition,
		"../../evil.txt": []byte("escaped"),
	})

	rec := registerMeshmodelsUpload(t, h, provider, "model.zip", archive, false)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "Unsafe archive") {
		t.Errorf("expected the response to report the unsafe archive, got: %s", body)
	}
	escaped := filepath.Join(filepath.Dir(tmpRoot), "evil.txt")
	if _, err := os.Stat(escaped); !os.IsNotExist(err) {
		t.Fatalf("archive entry was written outside the temporary directory: %s", escaped)
	}
}

// Registration extracts an uploaded archive through PkgUnit too, so the same
// unsafe archive must be rejected before registration runs.
func TestRegisterMeshmodels_RejectsUnsafeArchiveWhenRegistering(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	h, provider := newDeleteConnectionFixture(t)

	modelDefinition := []byte(`{
  "schemaVersion": "models.meshery.io/v1beta1",
  "name": "registered-unsafe-archive-model",
  "displayName": "Registered Unsafe Archive Model",
  "version": "1.0.0",
  "category": {"name": "Uncategorized"},
  "subCategory": "Uncategorized",
  "registrant": {"kind": "github", "hostname": "github.com"},
  "status": "enabled",
  "metadata": {}
}`)
	archive := zipFiles(t, map[string][]byte{
		"model.json":     modelDefinition,
		"../../evil.txt": []byte("escaped"),
	})

	rec := registerMeshmodelsUpload(t, h, provider, "model.zip", archive, true)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	escaped := filepath.Join(filepath.Dir(tmpRoot), "evil.txt")
	if _, err := os.Stat(escaped); !os.IsNotExist(err) {
		t.Fatalf("archive entry was written outside the temporary directory: %s", escaped)
	}
}

// A nested archive is extracted by PkgUnit too, so traversal inside it must
// be rejected before extraction.
func TestRegisterMeshmodels_RejectsNestedUnsafeArchive(t *testing.T) {
	for _, register := range []bool{false, true} {
		name := "generate"
		if register {
			name = "register"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			tmpRoot := t.TempDir()
			t.Setenv("TMPDIR", tmpRoot)

			h, provider := newDeleteConnectionFixture(t)

			innerArchive := zipFiles(t, map[string][]byte{
				"../../evil.txt": []byte("escaped"),
			})
			archive := zipFiles(t, map[string][]byte{
				"model.json": []byte(`{"schemaVersion":"models.meshery.io/v1beta1","name":"nested-unsafe-model","version":"1.0.0"}`),
				"nested.zip": innerArchive,
			})

			rec := registerMeshmodelsUpload(t, h, provider, "model.zip", archive, register)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			if body := rec.Body.String(); !strings.Contains(body, "Unsafe archive") {
				t.Errorf("expected the response to report the unsafe archive, got: %s", body)
			}
			escaped := filepath.Join(filepath.Dir(tmpRoot), "evil.txt")
			if _, err := os.Stat(escaped); !os.IsNotExist(err) {
				t.Fatalf("nested archive entry was written outside the temporary directory: %s", escaped)
			}
		})
	}
}

// A model definition with no name and no entities has nothing to retain, so
// generation must fail instead of creating an empty directory and returning
// success.
func TestRegisterMeshmodels_SkipRegistration_RejectsNothingToRetain(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	h, provider := newDeleteConnectionFixture(t)

	definition := []byte(`{"schemaVersion":"models.meshery.io/v1beta1","version":"1.0.0"}`)
	rec := registerMeshmodelsUpload(t, h, provider, "model.json", definition, false)

	if rec.Code == http.StatusOK {
		t.Fatalf("status = %d, want a failure; body: %s", rec.Code, rec.Body.String())
	}
	modelDir := filepath.Join(home, utils.RegistryLocation, "model", "unknown", "1.0.0")
	if _, err := os.Stat(modelDir); !os.IsNotExist(err) {
		t.Fatalf("expected no retained model directory at %s, got: %v", modelDir, err)
	}
}

// Relationship-only packages derive their model from rel.Model. The nested
// model version must be carried over so packages with the same name and
// definition version but different model versions stay separate.
func TestRetainGeneratedModel_RelationshipOnlyKeepsModelVersion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	retain := func(modelVersion string) string {
		t.Helper()
		pkg := registration.PackagingUnit{
			Relationships: []relationship.RelationshipDefinition{{
				Kind:             "edge",
				Version:          "0.1.0",
				RelationshipType: "network",
				Model: modelv1beta1.ModelReference{
					Name:    "relationship-version-model",
					Version: "0.1.0",
					Model:   modelv1beta1.Model{Version: modelVersion},
				},
			}},
		}
		_, modelPath, err := retainGeneratedModel(&pkg)
		if err != nil {
			t.Fatalf("retain relationship model version %s: %v", modelVersion, err)
		}
		return modelPath
	}

	firstPath := retain("1.0.0")
	secondPath := retain("2.0.0")
	if firstPath == secondPath {
		t.Fatalf("both relationship packages were retained at the same path: %s", firstPath)
	}
	for _, want := range []string{"1.0.0", "2.0.0"} {
		path := filepath.Join(home, utils.RegistryLocation, "relationship-version-model", want, "0.1.0", "relationships")
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected relationships at %s, got: %v", path, err)
		}
	}
}

// Validating the upload must not reject ordinary archives: both formats
// PkgUnit extracts still generate and retain their model with registration
// skipped.
func TestRegisterMeshmodels_SkipRegistration_AcceptsSafeArchive(t *testing.T) {
	modelDefinition := []byte(`{
  "schemaVersion": "models.meshery.io/v1beta1",
  "name": "safe-archive-model",
  "displayName": "Safe Archive Model",
  "version": "2.0.0",
  "category": {"name": "Uncategorized"},
  "subCategory": "Uncategorized",
  "registrant": {"kind": "github", "hostname": "github.com"},
  "status": "enabled",
  "metadata": {}
}`)

	for _, format := range []string{"zip", "tar.gz"} {
		t.Run(format, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)

			h, provider := newDeleteConnectionFixture(t)

			archive := buildTestArchive(t, format, []archiveTestEntry{
				{name: "model.json", body: modelDefinition},
			})
			rec := registerMeshmodelsUpload(t, h, provider, "model."+format, archive, false)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
			}
			if body := rec.Body.String(); !strings.Contains(body, "safe-archive-model") {
				t.Errorf("expected the response to report the retained model, got: %s", body)
			}
			modelPath := filepath.Join(home, utils.RegistryLocation, "safe-archive-model", "unknown", "2.0.0", "model.json")
			if _, err := os.Stat(modelPath); err != nil {
				t.Errorf("expected the generated model at %s, got: %v", modelPath, err)
			}
		})
	}
}
