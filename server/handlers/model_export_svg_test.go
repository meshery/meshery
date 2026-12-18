package handlers

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/category"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/model"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	compv1beta3 "github.com/meshery/schemas/models/v1beta3/component"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testSVG    = `<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`
	testSecret = "MESHERY-SVG-TRAVERSAL-SECRET"
)

// setupSVGRoot points meshmodelSVGRootDir at a fresh meshmodels directory
// holding kubernetes/color/pod-color.svg, with a secret file beside it (outside
// the root) and a symlink inside the root that targets the secret.
func setupSVGRoot(t *testing.T) (root, secretPath string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "meshmodels")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "kubernetes", "color"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "kubernetes", "color", "pod-color.svg"), []byte(testSVG), 0o644))
	secretPath = filepath.Join(base, "secret.svg")
	require.NoError(t, os.WriteFile(secretPath, []byte(testSecret), 0o600))
	if err := os.Symlink(secretPath, filepath.Join(root, "kubernetes", "color", "link.svg")); err != nil {
		t.Logf("symlink not created: %v", err)
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "kubernetes", "color", "notes.txt"), []byte(testSecret), 0o644))

	prev := meshmodelSVGRootDir
	meshmodelSVGRootDir = root
	t.Cleanup(func() { meshmodelSVGRootDir = prev })
	return root, secretPath
}

func TestReadMeshmodelSVG(t *testing.T) {
	_, secretPath := setupSVGRoot(t)

	got, err := readMeshmodelSVG(meshmodelSVGPathPrefix + "kubernetes/color/pod-color.svg")
	require.NoError(t, err)
	assert.Equal(t, testSVG, got)

	rejected := []string{
		"",
		"../../etc/passwd",
		"/etc/passwd",
		secretPath,
		meshmodelSVGPathPrefix + "../secret.svg",
		meshmodelSVGPathPrefix + "kubernetes/../../secret.svg",
		meshmodelSVGPathPrefix + "kubernetes/color/link.svg",
		meshmodelSVGPathPrefix + "kubernetes/color/notes.txt",
		meshmodelSVGPathPrefix + "kubernetes/color",
		meshmodelSVGPathPrefix + "kubernetes/color/missing.svg",
		meshmodelSVGPathPrefix + "kubernetes/color/pod-color.svg\x00.svg",
	}
	for _, p := range rejected {
		t.Run(fmt.Sprintf("%q", p), func(t *testing.T) {
			got, err := readMeshmodelSVG(p)
			assert.Error(t, err)
			assert.NotContains(t, got, testSecret)
		})
	}
}

func TestReadMeshmodelSVG_SizeCap(t *testing.T) {
	root, _ := setupSVGRoot(t)
	big := make([]byte, maxMeshmodelSVGSize+1)
	require.NoError(t, os.WriteFile(filepath.Join(root, "big.svg"), big, 0o644))
	_, err := readMeshmodelSVG(meshmodelSVGPathPrefix + "big.svg")
	assert.Error(t, err)
}

func TestHydrateSVGs(t *testing.T) {
	setupSVGRoot(t)

	m := &model.ModelDefinition{Metadata: &model.ModelDefinition_Metadata{
		SvgColor: meshmodelSVGPathPrefix + "kubernetes/color/pod-color.svg",
		SvgWhite: "../../../../../etc/passwd",
	}}
	err := hydrateModelSVGs(m)
	assert.Error(t, err)
	assert.Equal(t, testSVG, m.Metadata.SvgColor)
	assert.Empty(t, m.Metadata.SvgWhite, "rejected path must be cleared, not exported")

	assert.NoError(t, hydrateModelSVGs(&model.ModelDefinition{}), "nil metadata must not panic")
	assert.NoError(t, hydrateComponentSVGs(&compv1beta3.ComponentDefinition{}), "nil styles must not panic")

	c := &compv1beta3.ComponentDefinition{Styles: &core.ComponentStyles{
		SvgColor:    testSVG,
		SvgComplete: meshmodelSVGPathPrefix + "kubernetes/color/pod-color.svg",
	}}
	assert.NoError(t, hydrateComponentSVGs(c))
	assert.Equal(t, testSVG, c.Styles.SvgColor, "inline svg must be kept")
	assert.Equal(t, testSVG, c.Styles.SvgComplete)
}

// TestExportModel_SVGPathTraversal verifies that a model or component whose
// stored svg path traverses out of the meshmodels icon directory does not
// leak the target file into the exported archive.
func TestExportModel_SVGPathTraversal(t *testing.T) {
	root, secretPath := setupSVGRoot(t)
	// legacy reaches the secret through the old reader, which read
	// "../../" + path relative to the working directory, so this test fails
	// if the unchecked ReplaceSVGData reads are restored.
	cwd, err := os.Getwd()
	require.NoError(t, err)
	legacyRel, err := filepath.Rel(filepath.Join(cwd, "..", ".."), secretPath)
	require.NoError(t, err)
	legacy := filepath.ToSlash(legacyRel)
	// prefixed passes the prefix check and escapes the root with "..".
	rootRel, err := filepath.Rel(filepath.Dir(root), secretPath)
	require.NoError(t, err)
	prefixed := meshmodelSVGPathPrefix + "../" + filepath.ToSlash(rootRel)

	rm, _ := newTestRegistryDB(t)
	modelName := "svg-traversal-model"
	conn := connection.Connection{
		Name:    "test-registrant",
		Kind:    modelName,
		Type:    "platform",
		SubType: "orchestration",
		Status:  connection.ConnectionStatusConnected,
	}
	m := &model.ModelDefinition{
		Name:          modelName,
		DisplayName:   "SVG Traversal Model",
		SchemaVersion: "models.meshery.io/v1beta1",
		Version:       "v1.0.0",
		Model:         model.Model{Version: "v1.0.0"},
		Category:      category.CategoryDefinition{Name: "Orchestration"},
		Status:        model.Enabled,
		Metadata: &model.ModelDefinition_Metadata{
			SvgColor: legacy,
			SvgWhite: prefixed,
		},
	}
	id, err := m.GenerateID()
	require.NoError(t, err)
	m.ID = id
	_, _, err = rm.RegisterEntity(registry.RegistrantHostToV1beta3(conn), m)
	require.NoError(t, err)

	comp := &compv1beta3.ComponentDefinition{
		SchemaVersion: "components.meshery.io/v1beta1",
		Version:       "v1.0.0",
		DisplayName:   "Leaky",
		Component:     compv1beta3.Component{Kind: "Leaky", Version: "v1", Schema: "{}"},
		Model: &modelv1beta2.ModelDefinition{
			Name:          modelName,
			SchemaVersion: "models.meshery.io/v1beta1",
			Version:       "v1.0.0",
			Model:         modelv1beta2.Model{Version: "v1.0.0"},
		},
		Styles: &core.ComponentStyles{SvgColor: legacy, SvgWhite: prefixed, SvgComplete: legacy},
	}
	_, _, err = rm.RegisterEntity(registry.RegistrantHostToV1beta3(conn), comp)
	require.NoError(t, err)

	log, err := logger.New("model_export_svg_test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/registry/export?name=%s&fileType=tar", modelName), nil)
	rw := httptest.NewRecorder()
	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode, rw.Body.String())

	gz, err := gzip.NewReader(rw.Body)
	require.NoError(t, err)
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	sawComponent := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		assert.NotContains(t, string(body), testSecret, "archive entry %s leaked a file outside the svg root", hdr.Name)
		assert.NotContains(t, string(body), legacy, "archive entry %s carried a rejected svg path", hdr.Name)
		if strings.Contains(hdr.Name, "/components/") {
			sawComponent = true
		}
	}
	assert.True(t, sawComponent, "export should contain the component so its svg fields were exercised")
}
