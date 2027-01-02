package handlers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/stretchr/testify/require"
)

const caseTestModel = `{"schemaVersion":"models.meshery.io/v1beta1","version":"v1.0.0","name":"kubernetes",
	"displayName":"Kubernetes","status":"enabled","model":{"version":"v1.0.0"},
	"category":{"name":"Orchestration"},
	"registrant":{"name":"kubernetes","kind":"kubernetes","type":"platform","subType":"orchestration","status":"connected"}}`

func caseTestRelationship(kind, typ, subType string) string {
	return `{"schemaVersion":"relationships.meshery.io/v1alpha3","version":"v1.0.0","status":"enabled",
		"kind":"` + kind + `","type":"` + typ + `","subType":"` + subType + `",
		"model":{"name":"kubernetes","model":{"version":"v1.0.0"}},"selectors":[]}`
}

// The registry listed "edge" and "Edge" as two relationship kinds, because each
// registration path stored the casing its definition used (meshery/meshery#11589).
func TestRelationshipClassificationIsCaseInsensitive(t *testing.T) {
	files := map[string]string{
		"model.json":               caseTestModel,
		"relationships/lower.json": caseTestRelationship("edge", "non-binding", "network"),
		"relationships/mixed.json": caseTestRelationship("Edge", "Non-Binding", "Network"),
	}

	register := map[string]func(t *testing.T, h *Handler, provider models.Provider){
		"package import": func(t *testing.T, h *Handler, provider models.Provider) {
			var archive bytes.Buffer
			gz := gzip.NewWriter(&archive)
			tw := tar.NewWriter(gz)
			for name, content := range files {
				require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(content))}))
				_, err := tw.Write([]byte(content))
				require.NoError(t, err)
			}
			require.NoError(t, tw.Close())
			require.NoError(t, gz.Close())
			body, err := json.Marshal(map[string]any{
				"uploadType": "file", "register": true,
				"importBody": map[string]any{"file_name": "kubernetes-*.tar.gz", "model_file": archive.Bytes()},
			})
			require.NoError(t, err)
			rec := httptest.NewRecorder()
			h.RegisterMeshmodels(rec, httptest.NewRequest(http.MethodPost, "/api/meshmodels/register", bytes.NewReader(body)),
				nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		},
		"seeding": func(t *testing.T, h *Handler, _ models.Provider) {
			originalModelsPath := models.ModelsPath
			t.Cleanup(func() { models.ModelsPath = originalModelsPath })
			models.ModelsPath = t.TempDir()
			for name, content := range files {
				path := filepath.Join(models.ModelsPath, "kubernetes", "v1.0.0", "v1.0.0", name)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
				require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			}
			models.SeedComponents(h.log, h.config, h.registryManager, h.dbHandler)
		},
		"relationship POST": func(t *testing.T, h *Handler, _ models.Provider) {
			seedTestExportModel(t, h.registryManager, "kubernetes")
			for _, name := range []string{"relationships/lower.json", "relationships/mixed.json"} {
				body, err := json.Marshal(registry.MeshModelRegistrantData{
					Connection: registry.RegistrantHostToV1beta3(connection.Connection{Kind: "kubernetes"}),
					EntityType: entity.RelationshipDefinition,
					Entity:     []byte(files[name]),
				})
				require.NoError(t, err)
				rec := httptest.NewRecorder()
				h.RegisterMeshmodelRelationships(rec, httptest.NewRequest(http.MethodPost, "/api/registry/relationships", bytes.NewReader(body)))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			}
		},
	}

	for name, registerBoth := range register {
		t.Run(name, func(t *testing.T) {
			setViperForTest(t, "REGISTRY_LOG_FILE", filepath.Join(t.TempDir(), "registry.log"))
			h, provider := newDeleteConnectionFixture(t)
			h.registryManager, h.dbHandler = newTestRegistryDB(t)
			registerBoth(t, h, provider)

			byName := func(rw http.ResponseWriter, r *http.Request) {
				h.GetMeshmodelRelationshipByName(rw, mux.SetURLVars(r, map[string]string{"model": "kubernetes", "name": "EDGE"}))
			}
			for query, get := range map[string]http.HandlerFunc{
				"": h.GetAllMeshmodelRelationships,
				"?kind=edge&type=non-binding&subType=network": h.GetAllMeshmodelRelationships,
				"?kind=Edge&type=Non-Binding&subType=Network": h.GetAllMeshmodelRelationships,
				"?name=EDGE": byName,
			} {
				rec := httptest.NewRecorder()
				get(rec, httptest.NewRequest(http.MethodGet, "/api/registry/relationships"+query, nil))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				var page struct {
					Relationships []struct{ Kind, Type, SubType string }
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
				require.Len(t, page.Relationships, 2, "query %q", query)
				for _, r := range page.Relationships {
					require.Equal(t, "edge/non-binding/network", r.Kind+"/"+r.Type+"/"+r.SubType, "query %q", query)
				}
			}
		})
	}
}
