package handlers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	_models "github.com/meshery/meshkit/models/meshmodel/core/v1beta1"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/category"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/model"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	compv1beta3 "github.com/meshery/schemas/models/v1beta3/component"
	connv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newTestRegistryDB(t *testing.T) (*registry.RegistryManager, *database.Handler) {
	t.Helper()
	db, err := database.New(database.Options{
		Filename: filepath.Join(t.TempDir(), "registry.db"),
		Engine:   "sqlite",
	})
	require.NoError(t, err, "failed to create test database")
	t.Cleanup(func() {
		_ = db.DBClose()
	})
	rm, err := registry.NewRegistryManager(&db)
	require.NoError(t, err, "failed to create registry manager")
	return rm, &db
}

func TestGetAllMeshmodelComponentsDistinguishesEmptyRegistryFromReadFailure(t *testing.T) {
	rm, db := newTestRegistryDB(t)
	log, err := logger.New("registry-components-test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}
	server := httptest.NewServer(http.HandlerFunc(h.GetAllMeshmodelComponents))
	t.Cleanup(server.Close)
	getComponents := func() (int, []byte) {
		t.Helper()
		resp, err := server.Client().Get(server.URL + "/api/registry/components")
		require.NoError(t, err)
		defer func() {
			assert.NoError(t, resp.Body.Close())
		}()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, body
	}

	emptyStatus, emptyBody := getComponents()
	require.Equal(t, http.StatusOK, emptyStatus)
	var emptyResponse models.MeshmodelComponentsDuplicateAPIResponse
	require.NoError(t, json.Unmarshal(emptyBody, &emptyResponse))
	assert.Zero(t, emptyResponse.TotalCount)
	assert.Empty(t, emptyResponse.Components)

	require.NoError(t, db.DBClose())
	failedStatus, failedBody := getComponents()
	assert.Equal(t, http.StatusInternalServerError, failedStatus)
	assert.Contains(t, string(failedBody), ErrGetMeshModelsCode)
}

func seedTestExportModel(t *testing.T, rm *registry.RegistryManager, modelName string) {
	t.Helper()
	seedTestExportModelWithDisplayName(t, rm, modelName, "Test Model")
}

// seedTestExportModelWithDisplayName seeds a model with an explicit display
// name and returns its ID, so tests can assert which model a name resolves to
// and name candidates in ambiguity errors.
func seedTestExportModelWithDisplayName(t *testing.T, rm *registry.RegistryManager, modelName, displayName string) uuid.UUID {
	t.Helper()
	return seedTestExportModelWithVersion(t, rm, modelName, displayName, "v1.0.0")
}

func seedTestExportModelWithVersion(t *testing.T, rm *registry.RegistryManager, modelName, displayName, version string) uuid.UUID {
	t.Helper()
	conn := connection.Connection{
		Name:    "test-registrant",
		Kind:    modelName,
		Type:    "platform",
		SubType: "orchestration",
		Status:  connection.ConnectionStatusConnected,
	}
	m := &model.ModelDefinition{
		Name:          modelName,
		DisplayName:   displayName,
		SchemaVersion: "models.meshery.io/v1beta1",
		Version:       version,
		Model:         model.Model{Version: version},
		Category:      category.CategoryDefinition{Name: "Orchestration"},
		Status:        model.Enabled,
		Metadata:      &model.ModelDefinition_Metadata{},
	}
	_, _, err := rm.RegisterEntity(registry.RegistrantHostToV1beta3(conn), m)
	require.NoError(t, err, "seedTestExportModelWithVersion: RegisterEntity failed")
	// Create assigns the stored row ID to m.ID; it is not the identity ID
	// GenerateID returns.
	require.NotEqual(t, uuid.Nil, m.ID, "seedTestExportModelWithVersion: model was not stored with an ID")
	return m.ID
}

// seedTestExportModelVersion seeds a model with explicit version strings,
// so a traversal version can be registered for export testing.
func seedTestExportModelVersion(t *testing.T, rm *registry.RegistryManager, modelName, modelVersion, innerVersion string) {
	t.Helper()
	conn := connection.Connection{
		Name:    "test-registrant",
		Kind:    modelName,
		Type:    "platform",
		SubType: "orchestration",
		Status:  connection.ConnectionStatusConnected,
	}
	m := &model.ModelDefinition{
		Name:          modelName,
		DisplayName:   "Test Model",
		SchemaVersion: "models.meshery.io/v1beta1",
		Version:       modelVersion,
		Model:         model.Model{Version: innerVersion},
		Category:      category.CategoryDefinition{Name: "Orchestration"},
		Status:        model.Enabled,
		Metadata:      &model.ModelDefinition_Metadata{},
	}
	id, err := m.GenerateID()
	require.NoError(t, err)
	m.ID = id
	_, _, err = rm.RegisterEntity(registry.RegistrantHostToV1beta3(conn), m)
	require.NoError(t, err, "seedTestExportModelVersion: RegisterEntity failed")
}

// TestExportModel_VersionTraversal verifies that a model version containing
// path separators cannot make the export write outside the per-request temp
// directory (CWE-22). The export joins model.Model.Version and model.Version
// into the working directory, so either field carrying ".." escapes it.
func TestExportModel_VersionTraversal(t *testing.T) {
	suffix := make([]byte, 8)
	_, err := rand.Read(suffix)
	require.NoError(t, err)
	probeName := "meshery-traversal-probe-" + hex.EncodeToString(suffix)
	probePath := filepath.Join(os.TempDir(), probeName)
	t.Cleanup(func() {
		_ = os.RemoveAll(probePath)
	})

	tests := []struct {
		name         string
		modelVersion string
		innerVersion string
	}{
		{"model version traverses", "../../../" + probeName, "v1"},
		{"inner model version traverses", "v1", "../../../" + probeName},
		{"both versions traverse", "../../../" + probeName, "../../../" + probeName},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rm, _ := newTestRegistryDB(t)
			modelName := "traversal-model"
			seedTestExportModelVersion(t, rm, modelName, tt.modelVersion, tt.innerVersion)

			log, err := logger.New("component_handler_test", logger.Options{})
			require.NoError(t, err)

			h := &Handler{
				registryManager: rm,
				log:             log,
			}

			req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/meshmodels/models/export?name=%s&fileType=tar", modelName), nil)
			rw := httptest.NewRecorder()

			h.ExportModel(rw, req)

			resp := rw.Result()
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
			_, statErr := os.Stat(probePath)
			assert.True(t, os.IsNotExist(statErr), "export wrote outside the temp dir: %s exists", probePath)
		})
	}
}

// TestRegisterMeshmodelComponents_VersionTraversal verifies that registration
// rejects a component whose model version carries a traversal string, in
// either the outer version or the embedded model version, so a hostile
// version cannot be planted through the registration endpoint.
func TestRegisterMeshmodelComponents_VersionTraversal(t *testing.T) {
	tests := []struct {
		name         string
		version      string
		innerVersion string
	}{
		{"outer version traverses", "../../../escaped", "v1"},
		{"embedded version traverses", "v1", "../../../escaped"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rm, _ := newTestRegistryDB(t)

			log, err := logger.New("component_handler_test", logger.Options{})
			require.NoError(t, err)

			h := &Handler{
				registryManager: rm,
				log:             log,
			}

			comp := compv1beta3.ComponentDefinition{
				Model: &modelv1beta2.ModelDefinition{
					Name:    "traversal-model",
					Version: tt.version,
					Model:   modelv1beta2.Model{Version: tt.innerVersion},
				},
			}
			entityBytes, err := json.Marshal(comp)
			require.NoError(t, err)

			payload := registry.MeshModelRegistrantData{
				Connection: connv1beta3.Connection{},
				EntityType: entity.ComponentDefinition,
				Entity:     entityBytes,
			}
			body, err := json.Marshal(payload)
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, "/api/registry/components", bytes.NewReader(body))
			rw := httptest.NewRecorder()

			h.RegisterMeshmodelComponents(rw, req)

			resp := rw.Result()
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		})
	}
}

func TestExportModel_NotFound(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)

	h := &Handler{
		registryManager: rm,
		log:             log,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?name=non-existent-model", nil)
	rw := httptest.NewRecorder()

	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestExportModel_RequiresNameOrID(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)

	h := &Handler{registryManager: rm, log: log}
	req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export", nil)
	rw := httptest.NewRecorder()

	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, rw.Body.String(), "either model id or model name is required")
}

// TestExportModel_RejectsIDAndName verifies that selecting by both id and
// name is rejected, matching the CLI contract. Without the guard the filter
// would accept both (and, when they point at the same model, export it).
func TestExportModel_RejectsIDAndName(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	id := seedTestExportModelWithDisplayName(t, rm, "both-selectors-model", "Both Selectors Model")

	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/meshmodels/models/export?id=%s&name=both-selectors-model&fileType=tar", id), nil)
	rw := httptest.NewRecorder()

	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, rw.Body.String(), "only one of model id or model name may be specified")
}

func TestExportModel_OCI(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	modelName := "oci-model"
	seedTestExportModel(t, rm, modelName)

	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)

	h := &Handler{
		registryManager: rm,
		log:             log,
	}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/meshmodels/models/export?name=%s&fileType=oci", modelName), nil)
	rw := httptest.NewRecorder()

	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "application/x-tar", resp.Header.Get("Content-Type"))
	assert.NotEmpty(t, rw.Body.Bytes())
}

func TestExportModelValidatesFormatAndFileType(t *testing.T) {
	for _, tc := range []struct{ query, param string }{
		{"outputFormat=yml", "outputFormat"}, {"output_format=JSON", "output_format"},
		{"fileType=zip", "fileType"}, {"file_type=OCI", "file_type"},
	} {
		t.Run("invalid/"+tc.param, func(t *testing.T) {
			rm, _ := newTestRegistryDB(t)
			seedTestExportModel(t, rm, "model")
			log, err := logger.New("component_handler_test", logger.Options{})
			require.NoError(t, err)
			h := &Handler{registryManager: rm, log: log}
			rw := httptest.NewRecorder()
			h.ExportModel(rw, httptest.NewRequest(http.MethodGet, "/api/registry/export?name=model&"+tc.query, nil))
			assert.Equal(t, http.StatusBadRequest, rw.Code)
			assert.Contains(t, rw.Header().Get("Content-Type"), "application/json")
			var body map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &body))
			assert.Contains(t, rw.Body.String(), tc.param)
		})
	}

	for _, tc := range []struct{ query, param string }{
		{"outputFormat=json&outputFormat=yaml", "outputFormat"},
		{"output_format=json&output_format=yaml", "output_format"},
		{"outputFormat=json&output_format=json&output_format=yaml", "output_format"},
		{"fileType=oci&fileType=tar", "fileType"},
		{"file_type=oci&file_type=tar", "file_type"},
		{"fileType=oci&file_type=oci&file_type=tar", "file_type"},
		{"outputFormat=&outputFormat=yaml", "outputFormat"},
	} {
		t.Run("repeated/"+tc.query, func(t *testing.T) {
			rm, _ := newTestRegistryDB(t)
			seedTestExportModel(t, rm, "model")
			log, err := logger.New("component_handler_test", logger.Options{})
			require.NoError(t, err)
			h := &Handler{registryManager: rm, log: log}
			rw := httptest.NewRecorder()
			h.ExportModel(rw, httptest.NewRequest(http.MethodGet, "/api/registry/export?name=model&"+tc.query, nil))
			assert.Equal(t, http.StatusBadRequest, rw.Code)
			assert.Contains(t, rw.Header().Get("Content-Type"), "application/json")
			var body map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &body))
			assert.Contains(t, rw.Body.String(), tc.param)
		})
	}

	t.Run("accepts supported combinations", func(t *testing.T) {
		for _, format := range []string{"json", "yaml"} {
			for _, fileType := range []string{"oci", "tar"} {
				t.Run(format+"/"+fileType, func(t *testing.T) {
					rm, _ := newTestRegistryDB(t)
					seedTestExportModel(t, rm, "valid-export-model")
					log, err := logger.New("component_handler_test", logger.Options{})
					require.NoError(t, err)
					h := &Handler{registryManager: rm, log: log}

					req := httptest.NewRequest(http.MethodGet, "/api/registry/export?name=valid-export-model&outputFormat="+format+"&fileType="+fileType, nil)
					rw := httptest.NewRecorder()
					h.ExportModel(rw, req)

					assert.Equal(t, http.StatusOK, rw.Code)
					assert.NotEmpty(t, rw.Body.Bytes())
					if fileType == "oci" {
						assert.Equal(t, "application/x-tar", rw.Header().Get("Content-Type"))
						assertExportArchiveContains(t, rw.Body.Bytes(), format, true)
					} else {
						assert.Equal(t, "application/gzip", rw.Header().Get("Content-Type"))
						assertExportArchiveContains(t, rw.Body.Bytes(), format, false)
					}
				})
			}
		}
	})

	t.Run("empty canonical values fall back to legacy", func(t *testing.T) {
		rm, _ := newTestRegistryDB(t)
		seedTestExportModel(t, rm, "empty-canonical-model")
		log, err := logger.New("component_handler_test", logger.Options{})
		require.NoError(t, err)
		h := &Handler{registryManager: rm, log: log}
		req := httptest.NewRequest(http.MethodGet, "/api/registry/export?name=empty-canonical-model&outputFormat=&output_format=yaml&fileType=&file_type=tar", nil)
		rw := httptest.NewRecorder()

		h.ExportModel(rw, req)

		assert.Equal(t, http.StatusOK, rw.Code)
		assert.Equal(t, "application/gzip", rw.Header().Get("Content-Type"))
		assertExportArchiveContains(t, rw.Body.Bytes(), "yaml", false)
	})
}

func assertExportArchiveContains(t *testing.T, archive []byte, format string, oci bool) {
	t.Helper()
	var entries map[string][]byte
	if oci {
		archivePath := filepath.Join(t.TempDir(), "export.tar")
		require.NoError(t, os.WriteFile(archivePath, archive, 0600))
		img, err := tarball.ImageFromPath(archivePath, nil)
		require.NoError(t, err)
		layers, err := img.Layers()
		require.NoError(t, err)
		require.NotEmpty(t, layers)
		entries = map[string][]byte{}
		for _, layer := range layers {
			rc, err := layer.Uncompressed()
			require.NoError(t, err)
			layerData, err := io.ReadAll(rc)
			require.NoError(t, rc.Close())
			require.NoError(t, err)
			for name, content := range readTarEntries(t, layerData, false) {
				entries[name] = content
			}
		}
	} else {
		entries = readTarEntries(t, archive, true)
	}
	want, other := "model."+format, "model.json"
	if format == "json" {
		other = "model.yaml"
	}
	var foundWant, foundOther bool
	for name := range entries {
		switch filepath.Base(name) {
		case want:
			foundWant = true
		case other:
			foundOther = true
		}
	}
	assert.True(t, foundWant, "expected archive to contain %s", want)
	assert.False(t, foundOther, "did not expect archive to contain %s", other)
}

func readTarEntries(t *testing.T, data []byte, gzipCompressed bool) map[string][]byte {
	t.Helper()
	var r io.Reader = bytes.NewReader(data)
	if gzipCompressed {
		gz, err := gzip.NewReader(r)
		require.NoError(t, err)
		defer func() {
			require.NoError(t, gz.Close())
		}()
		r = gz
	}
	entries := map[string][]byte{}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		content, err := io.ReadAll(tr)
		require.NoError(t, err)
		entries[hdr.Name] = content
	}
	return entries
}

// exportedModelName reads the model name from the model.json inside a
// tar.gz export response.
func exportedModelName(t *testing.T, rw *httptest.ResponseRecorder) string {
	t.Helper()
	gzReader, err := gzip.NewReader(bytes.NewReader(rw.Body.Bytes()))
	require.NoError(t, err)
	defer func() {
		require.NoError(t, gzReader.Close())
	}()
	tr := tar.NewReader(gzReader)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		if filepath.Base(hdr.Name) != "model.json" {
			continue
		}
		var def model.ModelDefinition
		require.NoError(t, json.NewDecoder(tr).Decode(&def))
		return def.Name
	}
	t.Fatal("model.json not found in export archive")
	return ""
}

// TestExportModel_ExactNameMatchWins verifies that an exact model name wins
// over partial matches. The registry orders matches by display name, so the
// aerospike model comes first and used to be the one exported for
// "kubernetes".
func TestExportModel_ExactNameMatchWins(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestExportModelWithDisplayName(t, rm, "aerospike-kubernetes-operator", "Aerospike Kubernetes Operator")
	seedTestExportModelWithDisplayName(t, rm, "kubernetes", "Kubernetes")

	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}

	req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?name=kubernetes&fileType=tar", nil)
	rw := httptest.NewRecorder()

	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "kubernetes", exportedModelName(t, rw))
	assert.Contains(t, resp.Header.Get("Content-Disposition"), `filename="kubernetes.tar.gz"`)
}

// TestExportModel_ExactNameVersionMismatchDoesNotFallBack verifies that an
// exact model name with a version the exact model does not have returns 404
// instead of falling back to a partial name match that happens to carry the
// requested version.
func TestExportModel_ExactNameVersionMismatchDoesNotFallBack(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestExportModelWithVersion(t, rm, "kubernetes", "Kubernetes", "v1.0.0")
	seedTestExportModelWithVersion(t, rm, "aerospike-kubernetes-operator", "Aerospike Kubernetes Operator", "v0.7.2")

	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}

	tests := []struct {
		name      string
		query     string
		wantCode  int
		wantModel string
	}{
		{
			name:     "exact name with missing version",
			query:    "name=kubernetes&version=v0.7.2",
			wantCode: http.StatusNotFound,
		},
		{
			name:      "exact name with matching version",
			query:     "name=kubernetes&version=v1.0.0",
			wantCode:  http.StatusOK,
			wantModel: "kubernetes",
		},
		{
			name:      "partial name with matching version",
			query:     "name=aerospike-kubernetes&version=v0.7.2",
			wantCode:  http.StatusOK,
			wantModel: "aerospike-kubernetes-operator",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?"+tt.query+"&fileType=tar", nil)
			rw := httptest.NewRecorder()

			h.ExportModel(rw, req)

			resp := rw.Result()
			defer func() {
				_ = resp.Body.Close()
			}()
			require.Equal(t, tt.wantCode, resp.StatusCode)
			if tt.wantModel != "" {
				assert.Equal(t, tt.wantModel, exportedModelName(t, rw))
			} else {
				assert.Contains(t, rw.Body.String(), "model with name kubernetes version v0.7.2 has not been found")
			}
		})
	}
}

// TestExportModel_UniquePartialName verifies that a partial name still
// exports when it matches exactly one model.
func TestExportModel_UniquePartialName(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestExportModel(t, rm, "unique-partial-model")

	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}

	req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?name=unique-part&fileType=tar", nil)
	rw := httptest.NewRecorder()

	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "unique-partial-model", exportedModelName(t, rw))
}

// TestExportModel_AmbiguousPartialName verifies that a partial name matching
// several models is an error that lists every candidate, instead of silently
// exporting the first one.
func TestExportModel_AmbiguousPartialName(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	aerospikeID := seedTestExportModelWithDisplayName(t, rm, "aerospike-kubernetes-operator", "Aerospike Kubernetes Operator")
	kubernetesID := seedTestExportModelWithDisplayName(t, rm, "kubernetes", "Kubernetes")

	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}

	req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?name=kube&fileType=tar", nil)
	rw := httptest.NewRecorder()

	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()
	require.Equal(t, http.StatusConflict, resp.StatusCode)

	var errResp struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &errResp))
	assert.Contains(t, errResp.Error, fmt.Sprintf("aerospike-kubernetes-operator (id: %s", aerospikeID))
	assert.Contains(t, errResp.Error, fmt.Sprintf("kubernetes (id: %s", kubernetesID))
}

// TestExportModel_AmbiguousPartialNameNotTruncated verifies that the greedy
// fallback sees the full match set. The registry applies Limit/Offset only
// when the filter sets them and ExportModel leaves both at zero, so every
// match must be reported even when there are more than the server's default
// page size. A paginated query here would either truncate the candidate list
// or make a partial name look unique.
func TestExportModel_AmbiguousPartialNameNotTruncated(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	const modelCount = DefaultPageSizeForMeshModelComponents + 5
	ids := make(map[string]uuid.UUID, modelCount)
	for i := 0; i < modelCount; i++ {
		name := fmt.Sprintf("page-model-%02d", i)
		ids[name] = seedTestExportModelWithDisplayName(t, rm, name, fmt.Sprintf("Page Model %02d", i))
	}

	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}

	req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?name=page-model&fileType=tar", nil)
	rw := httptest.NewRecorder()

	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()
	require.Equal(t, http.StatusConflict, resp.StatusCode)

	var errResp struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &errResp))
	for name, id := range ids {
		assert.Contains(t, errResp.Error, fmt.Sprintf("%s (id: %s", name, id), "candidate %s is missing from the ambiguity error", name)
	}
}

// TestExportModel_ByID verifies that a model can be exported by ID even when
// its name partially matches other models.
func TestExportModel_ByID(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestExportModelWithDisplayName(t, rm, "kubernetes", "Kubernetes")
	wantedID := seedTestExportModelWithDisplayName(t, rm, "by-id-model", "By ID Model")

	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/meshmodels/models/export?id=%s&fileType=tar", wantedID), nil)
	rw := httptest.NewRecorder()

	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "by-id-model", exportedModelName(t, rw))
}

func TestOCIRepositoryName(t *testing.T) {
	tests := []struct {
		name     string
		expected string
	}{
		{"istio-base", "istio-base"},
		{"aws-api-gateway-operator", "aws-api-gateway-operator"},
		{"cert_manager.v1", "cert_manager.v1"},
		{"confidential containers", "confidential-containers"},
		{"container network interface (cni)", "container-network-interface-cni"},
		{"open policy agent (opa)", "open-policy-agent-opa"},
		{"Piraeus Datastore", "piraeus-datastore"},
		{"open cluster management", "open-cluster-management"},
		{"(!)", "model"},
		{" (istio) ", "istio"},
		{"Istio.Base", "istio-base"},
		{"A", "a-model"},
		{strings.Repeat("a", 300), strings.Repeat("a", 255)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ociRepositoryName(tt.name)
			assert.Equal(t, tt.expected, got)
			assert.Regexp(t, ociRepositoryNamePattern, got)
			assert.GreaterOrEqual(t, len(got), ociRepositoryNameMinLength)
			assert.LessOrEqual(t, len(got), ociRepositoryNameMaxLength)
		})
	}
}

func TestExportModel_OCINameNotValidRepository(t *testing.T) {
	for _, modelName := range []string{"container network interface (cni)", "A"} {
		t.Run(modelName, func(t *testing.T) {
			rm, _ := newTestRegistryDB(t)
			seedTestExportModel(t, rm, modelName)

			log, err := logger.New("component_handler_test", logger.Options{})
			require.NoError(t, err)

			h := &Handler{
				registryManager: rm,
				log:             log,
			}

			req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?fileType=oci&name="+url.QueryEscape(modelName), nil)
			rw := httptest.NewRecorder()

			h.ExportModel(rw, req)

			resp := rw.Result()
			assert.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, "application/x-tar", resp.Header.Get("Content-Type"))
			assert.NotEmpty(t, rw.Body.Bytes())

			// The tar must carry the sanitized name, not just any valid reference.
			var manifest []struct {
				RepoTags []string `json:"RepoTags"`
			}
			tr := tar.NewReader(bytes.NewReader(rw.Body.Bytes()))
			for {
				header, err := tr.Next()
				require.NoError(t, err)
				if header.Name == "manifest.json" {
					require.NoError(t, json.NewDecoder(tr).Decode(&manifest))
					break
				}
			}
			require.Len(t, manifest, 1)
			assert.Equal(t, []string{ociRepositoryName(modelName) + ":latest"}, manifest[0].RepoTags)
		})
	}
}

func TestExportModel_Concurrent(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	modelName := "concurrent-model"
	seedTestExportModel(t, rm, modelName)

	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)

	h := &Handler{
		registryManager: rm,
		log:             log,
	}

	const concurrency = 10
	var wg sync.WaitGroup
	errs := make(chan error, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/meshmodels/models/export?name=%s&fileType=tar", modelName), nil)
			rw := httptest.NewRecorder()

			h.ExportModel(rw, req)

			resp := rw.Result()
			defer func() {
				_ = resp.Body.Close()
			}()
			if resp.StatusCode != http.StatusOK {
				errs <- fmt.Errorf("worker %d got status %d: %s", workerID, resp.StatusCode, rw.Body.String())
				return
			}

			// Verify the response is a valid gzip archive containing files
			gzReader, err := gzip.NewReader(rw.Body)
			if err != nil {
				errs <- fmt.Errorf("worker %d gzip reader error: %w", workerID, err)
				return
			}

			tr := tar.NewReader(gzReader)
			fileCount := 0
			modelJSONFound := false
			for {
				hdr, err := tr.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					errs <- fmt.Errorf("worker %d tar read error: %w", workerID, err)
					_ = gzReader.Close()
					return
				}
				// Count only regular files; directory headers carry no content.
				if hdr.Typeflag != tar.TypeReg {
					continue
				}
				fileCount++
				if strings.HasSuffix(hdr.Name, "model.json") {
					modelJSONFound = true
				}
			}

			if err := gzReader.Close(); err != nil {
				errs <- fmt.Errorf("worker %d gzip close error: %w", workerID, err)
				return
			}

			if fileCount == 0 {
				errs <- fmt.Errorf("worker %d tar archive was empty", workerID)
				return
			}
			if !modelJSONFound {
				errs <- fmt.Errorf("worker %d tar archive is missing model.json", workerID)
				return
			}
		}(i)
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		assert.NoError(t, err)
	}
}

func TestExportModel_OCIReadError(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	modelName := "oci-read-error-model"
	seedTestExportModel(t, rm, modelName)

	log, err := logger.New("component_handler_test", logger.Options{})
	require.NoError(t, err)

	origReadExportFile := readExportFile
	readExportFile = func(string) ([]byte, error) {
		return nil, os.ErrPermission
	}
	t.Cleanup(func() {
		readExportFile = origReadExportFile
	})

	h := &Handler{
		registryManager: rm,
		log:             log,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?fileType=oci&name="+url.QueryEscape(modelName), nil)
	rw := httptest.NewRecorder()

	h.ExportModel(rw, req)

	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Empty(t, resp.Header.Get("Content-Disposition"))
	assert.NotEqual(t, "application/x-tar", resp.Header.Get("Content-Type"))
	assert.Empty(t, resp.Header.Get("Content-Length"))
	body := rw.Body.String()
	assert.Contains(t, body, ErrExportModelCode)
	assert.Contains(t, body, "OCI artifact read")
}

func TestExportModel_DefinitionWriteErrors(t *testing.T) {
	t.Run("component write error", func(t *testing.T) {
		rm, db := newTestRegistryDB(t)
		modelName := "comp-write-err-model"
		seedTestExportModel(t, rm, modelName)
		var storedModelID string
		require.NoError(t, db.Raw("SELECT id FROM model_dbs WHERE name = ?", modelName).Scan(&storedModelID).Error)

		require.NoError(t, db.Exec("INSERT INTO component_definition_dbs (id, model_id, component, display_name, schema_version, version, metadata, styles) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			uuid.Must(uuid.NewV4()).String(), storedModelID, `{"version":"v1","kind":"missing-dir/broken","schema":""}`, "Broken Component", "components.meshery.io/v1beta3", "v1.0.0", `{}`, `{}`,
		).Error)

		h := &Handler{registryManager: rm, log: newTestLogger(t)}
		req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?fileType=tar&name="+url.QueryEscape(modelName), nil)
		rw := httptest.NewRecorder()
		h.ExportModel(rw, req)

		resp := rw.Result()
		defer func() {
			_ = resp.Body.Close()
		}()
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
		assert.Empty(t, resp.Header.Get("Content-Disposition"))
		assert.NotEqual(t, "application/gzip", resp.Header.Get("Content-Type"))
		assert.Empty(t, resp.Header.Get("Content-Length"))
		var errResp struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		dec := json.NewDecoder(rw.Body)
		require.NoError(t, dec.Decode(&errResp))
		assert.Equal(t, ErrExportModelCode, errResp.Code)
		assert.Contains(t, errResp.Error, "component definition write")
		var trailing any
		assert.ErrorIs(t, dec.Decode(&trailing), io.EOF)
	})

	t.Run("relationship write error", func(t *testing.T) {
		rm, db := newTestRegistryDB(t)
		modelName := "rel-write-err-model"
		seedTestExportModel(t, rm, modelName)
		var storedModelID string
		require.NoError(t, db.Raw("SELECT id FROM model_dbs WHERE name = ?", modelName).Scan(&storedModelID).Error)

		rel := &relationship.RelationshipDefinition{
			ID:               uuid.Must(uuid.NewV4()),
			SchemaVersion:    "relationships.meshery.io/v1alpha3",
			Version:          "v1.0.0",
			Kind:             relationship.RelationshipDefinitionKind("missing-dir/broken"),
			RelationshipType: "binding",
			SubType:          "permission",
		}
		require.NoError(t, db.Create(rel).Error)
		require.NoError(t, db.Exec("UPDATE relationship_definition_dbs SET model_id = ? WHERE id = ?", storedModelID, rel.ID.String()).Error)

		h := &Handler{registryManager: rm, log: newTestLogger(t)}
		req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?fileType=tar&name="+url.QueryEscape(modelName), nil)
		rw := httptest.NewRecorder()
		h.ExportModel(rw, req)

		resp := rw.Result()
		defer func() {
			_ = resp.Body.Close()
		}()
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
		assert.Empty(t, resp.Header.Get("Content-Disposition"))
		assert.NotEqual(t, "application/gzip", resp.Header.Get("Content-Type"))
		assert.Empty(t, resp.Header.Get("Content-Length"))
		var errResp struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		dec := json.NewDecoder(rw.Body)
		require.NoError(t, dec.Decode(&errResp))
		assert.Equal(t, ErrExportModelCode, errResp.Code)
		assert.Contains(t, errResp.Error, "relationship definition write")
		var trailing any
		assert.ErrorIs(t, dec.Decode(&trailing), io.EOF)
	})
}

func newComponentModelTestDB(t *testing.T) *database.Handler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		if strings.Contains(err.Error(), "requires cgo") {
			t.Skip("skipping database test: sqlite requires cgo")
		}
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
	if err := dbHandler.AutoMigrate(
		&registry.Registry{},
		&compv1beta3.ComponentDefinition{},
		&relationship.RelationshipDefinition{},
		&_models.PolicyDefinition{},
		&connv1beta3.ConnectionDefinition{},
		&model.ModelDefinition{},
	); err != nil {
		t.Fatalf("failed to auto migrate model definition and dependencies: %v", err)
	}
	return dbHandler
}

// TestDeleteModel_InvalidUUID verifies that DeleteModel returns HTTP 400 Bad Request
// when supplied with a malformed or invalid UUID identifier.
func TestDeleteModel_InvalidUUID(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/meshmodels/models/invalid-uuid", nil)
	req = mux.SetURLVars(req, map[string]string{
		"id": "invalid-uuid",
	})
	rw := httptest.NewRecorder()

	h.DeleteModel(rw, req, nil, nil, nil)
	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// TestDeleteModel_NotFound verifies that DeleteModel returns HTTP 404 Not Found
// when attempting to delete a model whose ID does not exist in the database.
func TestDeleteModel_NotFound(t *testing.T) {
	dbHandler := newComponentModelTestDB(t)
	h := &Handler{
		config:    &models.HandlerConfig{},
		log:       newTestLogger(t),
		dbHandler: dbHandler,
	}

	missingID := uuid.Must(uuid.NewV4()).String()
	req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/meshmodels/models/%s", missingID), nil)
	req = mux.SetURLVars(req, map[string]string{
		"id": missingID,
	})
	rw := httptest.NewRecorder()

	h.DeleteModel(rw, req, nil, nil, nil)
	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "deleting non-existent model must return HTTP 404")
	assert.Contains(t, rw.Body.String(), fmt.Sprintf("model with id %s not found", missingID))
}

// TestDeleteModel_Success verifies that DeleteModel returns HTTP 204 No Content
// and removes the model record from the database when a valid model ID is provided.
func TestDeleteModel_Success(t *testing.T) {
	dbHandler := newComponentModelTestDB(t)
	h := &Handler{
		config:    &models.HandlerConfig{},
		log:       newTestLogger(t),
		dbHandler: dbHandler,
	}

	modelID := uuid.Must(uuid.NewV4())
	modelRecord := model.ModelDefinition{
		ID:   modelID,
		Name: "test-model",
	}
	require.NoError(t, dbHandler.Create(&modelRecord).Error)

	req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/meshmodels/models/%s", modelID.String()), nil)
	req = mux.SetURLVars(req, map[string]string{
		"id": modelID.String(),
	})
	rw := httptest.NewRecorder()

	h.DeleteModel(rw, req, nil, nil, nil)
	resp := rw.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusNoContent, resp.StatusCode, "deleting existing model must return HTTP 204")

	var count int64
	dbHandler.Model(&model.ModelDefinition{}).Where("id = ?", modelID).Count(&count)
	assert.Equal(t, int64(0), count, "model record must be deleted from database")
}

// TestDeleteModel_ConnectionDefinitions verifies that deleting a model removes
// every copy of its connection definitions with their registry rows, and leaves
// the definitions of any other model alone.
func TestDeleteModel_ConnectionDefinitions(t *testing.T) {
	const name, version, registrantKind = "test-model", "v1.0.0", "github"

	tests := []struct {
		name           string
		modelName      string
		modelVersion   string
		registrantKind string
		copies         int
		wantLeft       int64
	}{
		{"own definition", name, version, registrantKind, 1, 0},
		{"two copies of the same definition", name, version, registrantKind, 2, 0},
		{"another version of the model", name, "v2.0.0", registrantKind, 1, 1},
		{"another model", "other-model", version, registrantKind, 1, 1},
		{"another registrant kind", name, version, "artifacthub", 1, 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rm, db := newTestRegistryDB(t)
			h := &Handler{log: newTestLogger(t), dbHandler: db}

			modelDef := model.ModelDefinition{
				Name:       name,
				Model:      model.Model{Version: version},
				Registrant: connection.Connection{Kind: registrantKind},
			}
			_, _, err := rm.RegisterEntity(connv1beta3.Connection{Kind: registrantKind}, &modelDef)
			require.NoError(t, err)

			ids := make([]uuid.UUID, 0, tc.copies)
			for range tc.copies {
				def := connv1beta3.ConnectionDefinition{
					Name: "Test Connection",
					Kind: "test-connection",
					ModelReference: &model.ModelReference{
						Name:       tc.modelName,
						Model:      model.Model{Version: tc.modelVersion},
						Registrant: model.RegistrantReference{Kind: tc.registrantKind},
					},
				}
				_, _, err := rm.RegisterEntity(connv1beta3.Connection{Kind: tc.registrantKind}, &def)
				require.NoError(t, err)
				ids = append(ids, def.ID)
			}
			count := func(row any, query string, args ...any) int64 {
				t.Helper()
				var n int64
				require.NoError(t, db.Model(row).Where(query, args...).Count(&n).Error)
				return n
			}
			definitions := func() int64 {
				return count(&connv1beta3.ConnectionDefinition{}, "id IN ?", ids)
			}
			registryRows := func() int64 {
				return count(&registry.Registry{}, "entity IN ? AND type = ?", ids, entity.ConnectionDefinition)
			}
			require.EqualValues(t, tc.copies, definitions())
			require.EqualValues(t, tc.copies, registryRows())

			req := httptest.NewRequest(http.MethodDelete, "/api/registry/models/"+modelDef.ID.String(), nil)
			req = mux.SetURLVars(req, map[string]string{"id": modelDef.ID.String()})
			rw := httptest.NewRecorder()
			h.DeleteModel(rw, req, nil, nil, nil)

			require.Equal(t, http.StatusNoContent, rw.Code)
			assert.Zero(t, count(&model.ModelDefinition{}, "id = ?", modelDef.ID), "model")
			assert.Equal(t, tc.wantLeft, definitions(), "connection definitions")
			assert.Equal(t, tc.wantLeft, registryRows(), "registry rows of connection definitions")
		})
	}
}

// TestDeleteModel_ConnectionDefinitionsSharedByHosts verifies that connection
// definitions survive until the last copy of their model is deleted, when two
// hosts of the same kind have each registered that model.
func TestDeleteModel_ConnectionDefinitionsSharedByHosts(t *testing.T) {
	const name, version, registrantKind = "test-model", "v1.0.0", "github"

	rm, db := newTestRegistryDB(t)
	h := &Handler{log: newTestLogger(t), dbHandler: db}

	register := func(host connv1beta3.Connection) uuid.UUID {
		t.Helper()
		modelDef := model.ModelDefinition{
			Name:       name,
			Model:      model.Model{Version: version},
			Registrant: connection.Connection{Kind: registrantKind},
		}
		_, _, err := rm.RegisterEntity(host, &modelDef)
		require.NoError(t, err)
		return modelDef.ID
	}
	first := register(connv1beta3.Connection{Kind: registrantKind})
	second := register(connv1beta3.Connection{Kind: registrantKind, Name: "Test Host"})
	require.NotEqual(t, first, second)

	def := connv1beta3.ConnectionDefinition{
		Name: "Test Connection",
		Kind: "test-connection",
		ModelReference: &model.ModelReference{
			Name:       name,
			Model:      model.Model{Version: version},
			Registrant: model.RegistrantReference{Kind: registrantKind},
		},
	}
	_, _, err := rm.RegisterEntity(connv1beta3.Connection{Kind: registrantKind}, &def)
	require.NoError(t, err)

	steps := []struct {
		name     string
		modelID  uuid.UUID
		wantLeft int64
	}{
		{"first copy", first, 1},
		{"last copy", second, 0},
	}
	for _, step := range steps {
		req := httptest.NewRequest(http.MethodDelete, "/api/registry/models/"+step.modelID.String(), nil)
		req = mux.SetURLVars(req, map[string]string{"id": step.modelID.String()})
		rw := httptest.NewRecorder()
		h.DeleteModel(rw, req, nil, nil, nil)
		require.Equal(t, http.StatusNoContent, rw.Code, step.name)

		var models, definitions, registryRows int64
		require.NoError(t, db.Model(&model.ModelDefinition{}).Where("id = ?", step.modelID).Count(&models).Error)
		require.NoError(t, db.Model(&connv1beta3.ConnectionDefinition{}).Where("id = ?", def.ID).Count(&definitions).Error)
		require.NoError(t, db.Model(&registry.Registry{}).Where("entity = ? AND type = ?", def.ID, entity.ConnectionDefinition).Count(&registryRows).Error)
		assert.Zero(t, models, "%s: model", step.name)
		assert.Equal(t, step.wantLeft, definitions, "%s: connection definition", step.name)
		assert.Equal(t, step.wantLeft, registryRows, "%s: registry row", step.name)
	}
}

func TestParseOptionalBoolQueryParam(t *testing.T) {
	tests := []struct {
		name    string
		query   string
		want    bool
		wantErr bool
	}{
		{name: "omitted uses default", query: "", want: true},
		{name: "true parses as true", query: "components=true", want: true},
		{name: "false parses as false", query: "components=false", want: false},
		{name: "empty value is rejected", query: "components=", wantErr: true},
		{name: "invalid value is rejected", query: "components=flase", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?"+tc.query, nil)
			got, err := parseOptionalBoolQueryParam(req, "components", true)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestExportModelRejectsInvalidBooleanQueryParams(t *testing.T) {
	h := &Handler{}
	for _, query := range []string{
		"name=kubernetes&components=invalid",
		"name=kubernetes&components=",
		"name=kubernetes&relationships=notabool",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/meshmodels/models/export?"+query, nil)
		rw := httptest.NewRecorder()
		h.ExportModel(rw, req)
		assert.Equal(t, http.StatusBadRequest, rw.Code, "query=%s", query)
		assert.Contains(t, rw.Header().Get("Content-Type"), "application/json", "query=%s", query)
		var body map[string]interface{}
		require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &body), "query=%s", query)
		assert.NotEmpty(t, body["error"], "query=%s", query)
	}
}

func TestRegisterMeshmodels_BodySizeLimit(t *testing.T) {
	const maxBytes = 4 << 20 // 4 MiB

	t.Run("over limit returns 413", func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		oversized := `{"uploadType":"` + strings.Repeat("a", maxBytes+1) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/meshmodels/register", strings.NewReader(oversized))
		rec := httptest.NewRecorder()

		h.RegisterMeshmodels(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusRequestEntityTooLarge, rec.Body.String())
		}
	})

	t.Run("at exact limit does not return 413", func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		const prefix = `{"uploadType":"`
		const suffix = `"}`
		atLimit := prefix + strings.Repeat("a", maxBytes-len(prefix)-len(suffix)) + suffix
		req := httptest.NewRequest(http.MethodPost, "/api/meshmodels/register", strings.NewReader(atLimit))
		rec := httptest.NewRecorder()

		h.RegisterMeshmodels(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

		if rec.Code == http.StatusRequestEntityTooLarge {
			t.Fatalf("expected payload at exactly %d bytes to not return 413, got %d", maxBytes, rec.Code)
		}
	})

	t.Run("trailing data over limit returns 413", func(t *testing.T) {
		h, provider := newDeleteConnectionFixture(t)
		base := `{"uploadType":"unknown"}`
		trailing := strings.Repeat(" ", maxBytes+1-len(base))
		req := httptest.NewRequest(http.MethodPost, "/api/meshmodels/register", strings.NewReader(base+trailing))
		rec := httptest.NewRecorder()

		h.RegisterMeshmodels(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusRequestEntityTooLarge, rec.Body.String())
		}
	})
}
