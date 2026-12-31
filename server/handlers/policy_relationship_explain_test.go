package handlers

import (
	"context"
	"encoding/json"
	"testing"

	gopolicies "github.com/meshery/meshery/server/policies"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	relationshipv1alpha3 "github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// explainRequest is a design where web names a claim that does not exist, and
// a stored relationship points to a claim that is no longer in the design.
const explainRequest = `{"design":{
	"id":"11111111-1111-1111-1111-111111111111","name":"explain","version":"0.0.1",
	"components":[{
		"id":"22222222-2222-2222-2222-222222222222","displayName":"web",
		"component":{"kind":"Deployment","version":"apps/v1"},
		"modelReference":{"name":"kubernetes","version":"v1.25.0","model":{"version":"v1.25.0"}},
		"configuration":{"spec":{"claimName":"dta"}}
	},{
		"id":"33333333-3333-3333-3333-333333333333","displayName":"data",
		"component":{"kind":"PersistentVolumeClaim","version":"v1"},
		"modelReference":{"name":"kubernetes","version":"v1.25.0","model":{"version":"v1.25.0"}},
		"configuration":{"metadata":{"name":"data"}}
	}],
	"relationships":[{
		"id":"44444444-4444-4444-4444-444444444444",
		"schemaVersion":"relationships.meshery.io/v1beta2","version":"v1.0.0",
		"kind":"edge","type":"non-binding","subType":"reference","status":"approved",
		"model":{"name":"kubernetes","version":"v1.0.0","model":{"version":"v1.0.0"}},
		"selectors":[{"allow":{
			"from":[{"id":"22222222-2222-2222-2222-222222222222","kind":"Deployment"}],
			"to":[{"id":"55555555-5555-5555-5555-555555555555","kind":"PersistentVolumeClaim"}]
		}}]
	}]}}`

func newExplainHandler(t *testing.T) *Handler {
	t.Helper()
	rm, db := newTestRegistryManager(t)
	seedTestExportModel(t, rm, "kubernetes")
	var kubernetes model.ModelDefinition
	require.NoError(t, db.Table("model_dbs").Select("id").Where("name = ?", "kubernetes").Take(&kubernetes).Error)

	var rel relationshipv1alpha3.RelationshipDefinition
	require.NoError(t, json.Unmarshal([]byte(`{
		"schemaVersion":"relationships.meshery.io/v1alpha3","version":"v1.0.0",
		"kind":"edge","type":"non-binding","subType":"reference","status":"enabled",
		"model":{"name":"kubernetes","version":"v1.0.0","model":{"version":"v1.0.0"}},
		"selectors":[{"allow":{
			"from":[{"kind":"Deployment","model":{"name":"kubernetes","model":{"version":""}},
				"patch":{"patchStrategy":"replace","mutatedRef":[["configuration","spec","claimName"]]}}],
			"to":[{"kind":"PersistentVolumeClaim","model":{"name":"kubernetes","model":{"version":""}},
				"patch":{"patchStrategy":"replace","mutatorRef":[["configuration","metadata","name"]]}}]
		}}]}`), &rel))
	rel.ModelId = &kubernetes.ID
	_, _, err := rm.RegisterEntity(registry.RegistrantHostToV1beta3(connection.Connection{
		Name: "test-registrant", Kind: "kubernetes", Type: "platform", SubType: "orchestration",
		Status: connection.ConnectionStatusConnected,
	}), &rel)
	require.NoError(t, err)

	log := newTestLogger(t)
	return &Handler{log: log, registryManager: rm, GoEngine: gopolicies.NewGoEngine(log)}
}

func evaluateExplainRequest(t *testing.T, h *Handler, options *pattern.Options) pattern.EvaluationResponse {
	t.Helper()
	var req pattern.EvaluationRequest
	require.NoError(t, json.Unmarshal([]byte(explainRequest), &req))
	req.Options = options
	resp, err := h.EvaluateDesign(context.Background(), req, MAX_RE_EVALUATION_DEPTH)
	require.NoError(t, err)
	return resp
}

// TestEvaluateDesign_EnableTraceReturnsRelationshipReasons checks that
// options.enableTrace returns the reasons, with and without returnDiffOnly.
func TestEvaluateDesign_EnableTraceReturnsRelationshipReasons(t *testing.T) {
	h := newExplainHandler(t)
	want := []string{
		"removed edge/non-binding/reference from Deployment/web to PersistentVolumeClaim 55555555-5555-5555-5555-555555555555: " +
			"PersistentVolumeClaim 55555555-5555-5555-5555-555555555555 is not in the design",
		"not matched edge/non-binding/reference from Deployment/web to PersistentVolumeClaim/data: " +
			"configuration.metadata.name on PersistentVolumeClaim/data does not match configuration.spec.claimName on Deployment/web",
	}

	for _, diffOnly := range []bool{false, true} {
		enabled := true
		resp := evaluateExplainRequest(t, h, &pattern.Options{EnableTrace: &enabled, ReturnDiffOnly: &diffOnly})
		assert.Equal(t, want, resp.Trace.PolicyActions, "returnDiffOnly=%v", diffOnly)
	}
}

// TestEvaluateDesign_ReasonsAreOptIn checks that a request without enableTrace
// gets the same response as before, apart from its timestamp.
func TestEvaluateDesign_ReasonsAreOptIn(t *testing.T) {
	h := newExplainHandler(t)
	enabled, disabled := true, false

	explained := evaluateExplainRequest(t, h, &pattern.Options{EnableTrace: &enabled})
	require.NotEmpty(t, explained.Trace.PolicyActions)
	explained.Trace.PolicyActions = nil
	explained.Timestamp = nil
	want, err := json.Marshal(explained)
	require.NoError(t, err)

	for name, options := range map[string]*pattern.Options{
		"no options":        nil,
		"empty options":     {},
		"enableTrace false": {EnableTrace: &disabled},
	} {
		resp := evaluateExplainRequest(t, h, options)
		assert.Empty(t, resp.Trace.PolicyActions, name)
		resp.Timestamp = nil
		got, err := json.Marshal(resp)
		require.NoError(t, err)
		assert.JSONEq(t, string(want), string(got), name)
	}
}

func TestMergeTraceUniqueKeepsOneOfEachPolicyAction(t *testing.T) {
	dst := pattern.Trace{PolicyActions: []string{"a"}}
	mergeTraceUnique(&dst, &pattern.Trace{PolicyActions: []string{"b", "a", "b"}})
	mergeTraceUnique(&dst, &pattern.Trace{PolicyActions: []string{"c", "b"}})
	assert.Equal(t, []string{"a", "b", "c"}, dst.PolicyActions)
}
