package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	gp "github.com/meshery/meshery/server/policies"
	rp "github.com/meshery/meshkit/models/meshmodel/core/policies"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	rf "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	policyrelationship "github.com/meshery/schemas/models/v1beta2/relationship"
	vc "github.com/meshery/schemas/models/v1beta3/component"
	"github.com/stretchr/testify/require"
)

func TestEvaluateRelationshipPolicy_RelationshipDiffHTTP(t *testing.T) {
	rm, _ := newTestRegistryManager(t)
	seedNamespaceComponent(t, rm)
	raw, e := os.ReadFile("../../models/kubernetes/v1.38.0-rc.1/v1.0.0/relationships/hierarchical-parent-inventory-kmjea.json")
	require.NoError(t, e)
	var rel relationship.RelationshipDefinition
	require.NoError(t, json.Unmarshal(raw, &rel))
	cs, _, _, e := rm.GetEntities(&rf.ComponentFilter{Name: "Namespace"})
	require.NoError(t, e)
	require.NotEmpty(t, cs)
	rel.ModelId = cs[0].(*vc.ComponentDefinition).ModelID
	rel.Model.Model.Version = "v1.25.0"
	rel.ID = uuid.Must(uuid.NewV4())
	_, _, e = rm.RegisterEntity(registry.RegistrantHostToV1beta3(connection.Connection{Name: "test", Kind: "github", Type: "source"}), &rel)
	require.NoError(t, e)
	raw, e = os.ReadFile("../../ui/tests/e2e/fixtures/relationships/namespace-hierarchical-parent-inventory-fixture.json")
	require.NoError(t, e)
	r, e := rp.NewRegoInstance("../../models/meshery-core/0.7.2/v1.0.0/policies", rm)
	require.NoError(t, e)
	for _, enabled := range []bool{true, false} {
		setViperForTest(t, "USE_GO_POLICY_ENGINE", enabled)
		l := newTestLogger(t)
		h := &Handler{log: l, registryManager: rm, evalTracker: newEvaluationTracker(), GoEngine: gp.NewGoEngine(l), Rego: r}
		p := &models.DefaultLocalProvider{}
		p.Initialize()
		mux := http.NewServeMux()
		mux.HandleFunc("POST /api/registry/relationships/evaluate", func(w http.ResponseWriter, r *http.Request) {
			h.EvaluateRelationshipPolicy(w, r, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, p)
		})
		s := httptest.NewServer(mux)
		t.Cleanup(s.Close)
		for _, missing := range []bool{false, true} {
			for _, diff := range []bool{false, true} {
				var req pattern.EvaluationRequest
				require.NoError(t, json.Unmarshal(raw, &req.Design))
				req.Design.Relationships = nil
				for _, c := range req.Design.Components {
					c.ModelReference.Model.Version = "v1.25.0"
					modelRaw, err := json.Marshal(c.ModelReference)
					require.NoError(t, err)
					payload, err := json.Marshal(map[string]json.RawMessage{"model": modelRaw})
					require.NoError(t, err)
					require.NoError(t, json.Unmarshal(payload, c))
				}
				if missing {
					req.Design.Components = req.Design.Components[:1]
				}
				yes := true
				req.Options = &pattern.Options{ReturnDiffOnly: &diff, EnableTrace: &yes}
				b, e := json.Marshal(req)
				require.NoError(t, e)
				res, e := s.Client().Post(s.URL+"/api/registry/relationships/evaluate", "application/json", bytes.NewReader(b))
				require.NoError(t, e)
				var got pattern.EvaluationResponse
				require.NoError(t, json.NewDecoder(res.Body).Decode(&got))
				res.Body.Close()
				require.Equal(t, http.StatusOK, res.StatusCode)
				require.Len(t, got.Design.Relationships, 1, "go=%v missingNamespace=%v diff=%v", enabled, missing, diff)
				group := (*got.Design.Relationships[0].Selectors)[0]
				require.Equal(t, req.Design.Components[0].ID, *group.Allow.From[0].ID)
				if missing {
					require.Len(t, got.Trace.ComponentsAdded, 1)
					require.NotNil(t, got.Trace.ComponentsAdded[0].Styles)
				}
			}
		}
	}
}

func TestProjectEvaluationRelationshipDiff(t *testing.T) {
	unchanged := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4())}
	removed := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4())}
	original := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4()), SubType: "network"}
	updated := *original
	updated.SubType = "mount"
	added := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4())}
	response := pattern.EvaluationResponse{Design: pattern.PatternFile{
		Relationships: []*policyrelationship.RelationshipDefinition{unchanged, &updated, added},
	}}

	projectEvaluationDiff(&response, []*policyrelationship.RelationshipDefinition{unchanged, original, removed})

	require.Len(t, response.Design.Relationships, 3)
	require.Equal(t, &updated, response.Design.Relationships[0])
	require.Equal(t, added, response.Design.Relationships[1])
	require.Equal(t, removed.ID, response.Design.Relationships[2].ID)
	require.NotNil(t, response.Design.Relationships[2].Status)
	require.Equal(t, policyrelationship.Deleted, *response.Design.Relationships[2].Status)
	require.Nil(t, removed.Status)
}
