package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	gopolicies "github.com/meshery/meshery/server/policies"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/stretchr/testify/require"
)

func newRelationshipRegistrationHandler(t *testing.T) (*Handler, *database.Handler) {
	t.Helper()
	setViperForTest(t, "REGISTRY_LOG_FILE", filepath.Join(t.TempDir(), "registry.log"))
	rm, db := newTestRegistryDB(t)
	log := newTestLogger(t)
	return &Handler{registryManager: rm, log: log, GoEngine: gopolicies.NewGoEngine(log)}, db
}

// postRelationship registers a relationship whose `model` is modelRef, as a
// registrant would: hand-written JSON in the RegistrantData envelope.
func postRelationship(t *testing.T, h *Handler, modelRef string) (int, string) {
	t.Helper()
	body, err := json.Marshal(registry.MeshModelRegistrantData{
		Connection: registry.RegistrantHostToV1beta3(connection.Connection{
			Name: "test-registrant", Kind: "kubernetes", Type: "platform", SubType: "orchestration",
			Status: connection.ConnectionStatusConnected,
		}),
		EntityType: entity.RelationshipDefinition,
		Entity: []byte(`{"schemaVersion":"relationships.meshery.io/v1alpha3","version":"v1.0.0",
			"kind":"hierarchical","type":"parent","subType":"inventory","status":"enabled",
			"model":` + modelRef + `,
			"selectors":[{"allow":{
				"from":[{"kind":"Pod","model":{"name":"kubernetes","model":{"version":""}},
					"patch":{"patchStrategy":"replace","mutatedRef":[["configuration","metadata","namespace"]]}}],
				"to":[{"kind":"Namespace","model":{"name":"kubernetes","model":{"version":""}},
					"patch":{"patchStrategy":"replace","mutatorRef":[["displayName"]]}}]
			}}]}`),
	})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	h.RegisterMeshmodelRelationships(rec, httptest.NewRequest(http.MethodPost, "/api/registry/relationships", bytes.NewReader(body)))
	respBody, err := io.ReadAll(rec.Body)
	require.NoError(t, err)
	t.Logf("POST /api/registry/relationships -> %d body=%q", rec.Code, respBody)
	return rec.Code, string(respBody)
}

func listedRelationships(t *testing.T, h *Handler) int64 {
	t.Helper()
	rec := httptest.NewRecorder()
	h.GetAllMeshmodelRelationships(rec, httptest.NewRequest(http.MethodGet, "/api/registry/relationships", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var page struct {
		TotalCount int64 `json:"totalCount"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	t.Logf("GET /api/registry/relationships -> %d totalCount=%d", rec.Code, page.TotalCount)
	return page.TotalCount
}

// evaluatedRelationships returns how many relationships evaluation adds to a
// design holding one Pod in a namespace.
func evaluatedRelationships(t *testing.T, h *Handler) int {
	t.Helper()
	var req pattern.EvaluationRequest
	require.NoError(t, json.Unmarshal([]byte(`{"design":{
		"id":"11111111-1111-1111-1111-111111111111","name":"runtime","version":"0.0.1",
		"components":[{
			"id":"22222222-2222-2222-2222-222222222222","displayName":"web",
			"component":{"kind":"Pod","version":"v1"},
			"modelReference":{"name":"kubernetes","version":"v1.0.0","model":{"version":"v1.0.0"}},
			"configuration":{"metadata":{"namespace":"prod"}}
		}]}}`), &req))
	res, err := h.EvaluateDesign(context.Background(), req, MAX_RE_EVALUATION_DEPTH)
	require.NoError(t, err)
	t.Logf("EvaluateDesign -> relationships=%d", len(res.Design.Relationships))
	return len(res.Design.Relationships)
}

// storedRelationships returns the relationship rows and the number of registries
// rows that point at a relationship.
func storedRelationships(t *testing.T, db *database.Handler) ([]relationship.RelationshipDefinition, int64) {
	t.Helper()
	var rows []relationship.RelationshipDefinition
	require.NoError(t, db.Find(&rows).Error)
	var registries int64
	require.NoError(t, db.Model(&registry.Registry{}).Where("type = ?", entity.RelationshipDefinition).Count(&registries).Error)
	for _, r := range rows {
		t.Logf("stored relationship model_id=%v", r.ModelId)
	}
	t.Logf("relationship rows=%d registries rows=%d", len(rows), registries)
	return rows, registries
}

func TestRegisterMeshmodelRelationships_AttachesRegisteredModel(t *testing.T) {
	// Each reference names the kubernetes model at version v1.0.0; otherID is
	// the ID of the same model at v2.0.0.
	tests := map[string]func(id, otherID uuid.UUID) string{
		"by id": func(id, _ uuid.UUID) string {
			return fmt.Sprintf(`{"id":%q}`, id)
		},
		"by name and version": func(_, _ uuid.UUID) string {
			return `{"name":"kubernetes","model":{"version":"v1.0.0"}}`
		},
		"unknown id falls back to name and version": func(_, _ uuid.UUID) string {
			return `{"id":"11111111-1111-1111-1111-111111111111","name":"kubernetes","model":{"version":"v1.0.0"},"registrant":{"kind":"kubernetes"}}`
		},
		"id of another version yields to name and version": func(_, otherID uuid.UUID) string {
			return fmt.Sprintf(`{"id":%q,"name":"kubernetes","model":{"version":"v1.0.0"}}`, otherID)
		},
	}
	for name, modelRef := range tests {
		t.Run(name, func(t *testing.T) {
			h, db := newRelationshipRegistrationHandler(t)
			seedTestExportModel(t, h.registryManager, "kubernetes")
			seedTestExportModelVersion(t, h.registryManager, "kubernetes", "v1.0.0", "v2.0.0")
			var models []model.ModelDefinition
			require.NoError(t, db.Find(&models).Error)
			ids := map[string]uuid.UUID{}
			for _, m := range models {
				ids[string(m.Model.Version)] = m.ID
			}
			require.Len(t, ids, 2)
			want := ids["v1.0.0"]

			status, _ := postRelationship(t, h, modelRef(want, ids["v2.0.0"]))
			require.Equal(t, http.StatusOK, status)
			rows, registries := storedRelationships(t, db)
			require.EqualValues(t, 1, listedRelationships(t, h), "a registered relationship must be listed")
			require.Len(t, rows, 1)
			require.EqualValues(t, 1, registries)
			require.NotNil(t, rows[0].ModelId)
			require.Equal(t, want, *rows[0].ModelId)
			require.Equal(t, 1, evaluatedRelationships(t, h), "a registered relationship must be evaluated")
			require.Equal(t, want, rows[0].Model.ID)
			require.Equal(t, "kubernetes", rows[0].Model.Name)
			require.EqualValues(t, "v1.0.0", rows[0].Model.Model.Version)
		})
	}
}

func TestRegisterMeshmodelRelationships_RejectsUnregisteredModel(t *testing.T) {
	tests := map[string]string{
		"no model":           `{}`,
		"unknown id":         `{"id":"11111111-1111-1111-1111-111111111111"}`,
		"unknown name":       `{"name":"not-registered","model":{"version":"v1.0.0"}}`,
		"unknown version":    `{"name":"kubernetes","model":{"version":"v9.9.9"}}`,
		"missing version":    `{"name":"kubernetes"}`,
		"unknown registrant": `{"name":"kubernetes","model":{"version":"v1.0.0"},"registrant":{"kind":"artifacthub"}}`,
	}
	for name, modelRef := range tests {
		t.Run(name, func(t *testing.T) {
			h, db := newRelationshipRegistrationHandler(t)
			seedTestExportModel(t, h.registryManager, "kubernetes")

			status, body := postRelationship(t, h, modelRef)
			rows, registries := storedRelationships(t, db)
			require.Equal(t, http.StatusBadRequest, status)
			require.Contains(t, body, "meshery-server-1536")
			require.Empty(t, rows, "a rejected relationship must not be stored")
			require.Zero(t, registries)
		})
	}
}

func TestRegisterMeshmodelRelationships_RejectsIDOfADifferentModel(t *testing.T) {
	h, db := newRelationshipRegistrationHandler(t)
	seedTestExportModel(t, h.registryManager, "kubernetes")
	var registered model.ModelDefinition
	require.NoError(t, db.Take(&registered).Error)

	status, body := postRelationship(t, h, fmt.Sprintf(`{"id":%q,"name":"istio","model":{"version":"v1.0.0"}}`, registered.ID))
	rows, registries := storedRelationships(t, db)
	require.Equal(t, http.StatusBadRequest, status)
	require.Contains(t, body, "meshery-server-1536")
	require.Empty(t, rows)
	require.Zero(t, registries)
}

func TestRegisterMeshmodelRelationships_SkipsIgnoredModels(t *testing.T) {
	h, db := newRelationshipRegistrationHandler(t)
	seedTestExportModel(t, h.registryManager, "kubernetes")
	require.NoError(t, db.Model(&model.ModelDefinition{}).Where("name = ?", "kubernetes").Update("status", model.Ignored).Error)

	status, body := postRelationship(t, h, `{"name":"kubernetes","model":{"version":"v1.0.0"}}`)
	rows, registries := storedRelationships(t, db)
	require.Equal(t, http.StatusBadRequest, status)
	require.Contains(t, body, "meshery-server-1536")
	require.Empty(t, rows, "relationships of an ignored model are never listed, so storing one hides it")
	require.Zero(t, registries)
}

func TestRegisterMeshmodelRelationships_ReportsLookupFailure(t *testing.T) {
	h, db := newRelationshipRegistrationHandler(t)
	require.NoError(t, db.Migrator().DropTable(&model.ModelDefinition{}))

	status, body := postRelationship(t, h, `{"name":"kubernetes","model":{"version":"v1.0.0"}}`)
	require.Equal(t, http.StatusInternalServerError, status)
	require.NotContains(t, body, "model_dbs", "the datastore error must stay in the server log")
}

func TestRegisterMeshmodelRelationships_ReportsInsertFailure(t *testing.T) {
	h, db := newRelationshipRegistrationHandler(t)
	seedTestExportModel(t, h.registryManager, "kubernetes")
	require.NoError(t, db.Exec(`CREATE TRIGGER reject_relationships BEFORE INSERT ON relationship_definition_dbs
		BEGIN SELECT RAISE(ABORT, 'insert rejected'); END`).Error)

	status, body := postRelationship(t, h, `{"name":"kubernetes","model":{"version":"v1.0.0"}}`)
	require.Equal(t, http.StatusInternalServerError, status)
	require.Contains(t, body, "meshery-server-1537")
	require.NotContains(t, body, "insert rejected", "the datastore error must stay in the server log")
}
