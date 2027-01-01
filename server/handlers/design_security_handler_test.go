package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	gopolicies "github.com/meshery/meshery/server/policies"
	"github.com/meshery/meshery/server/policies/security"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	relationshipv1alpha3 "github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/component"
	design "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/require"
)

func TestAnalyzeDesignSecurityHandler_Guards(t *testing.T) {
	log := newTestLogger(t)
	h := &Handler{log: log, GoEngine: gopolicies.NewGoEngine(log)}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	prov := &models.DefaultLocalProvider{}

	cases := []struct {
		name     string
		body     string
		user     *models.User
		provider models.Provider
		wantCode int
	}{
		{"nil user returns 401", `{"designFile":{}}`, nil, prov, http.StatusUnauthorized},
		{"nil provider returns 500", `{"designFile":{}}`, user, nil, http.StatusInternalServerError},
		{"malformed JSON returns 400", `{bad`, user, prov, http.StatusBadRequest},
		{"missing designFile returns 400", `{}`, user, prov, http.StatusBadRequest},
		{"null component returns 400", `{"designFile":{"components":[null]}}`, user, prov, http.StatusBadRequest},
		{"null relationship returns 400", `{"designFile":{"components":[],"relationships":[null]}}`, user, prov, http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/pattern/security", strings.NewReader(tc.body))
			h.AnalyzeDesignSecurityHandler(rec, req, nil, tc.user, tc.provider)
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
}

func TestAnalyzeDesignSecurityHandler_UnsavedAndCleanDesign(t *testing.T) {
	log := newTestLogger(t)
	h := &Handler{log: log, GoEngine: gopolicies.NewGoEngine(log)}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	prov := &models.DefaultLocalProvider{}

	body, err := json.Marshal(design.DesignSecurityAnalysisPayload{
		DesignFile: design.PatternFile{
			Components: []*component.ComponentDefinition{},
		},
	})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/security", bytes.NewReader(body))
	h.AnalyzeDesignSecurityHandler(rec, req, nil, user, prov)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"findings":[]`)

	var got design.DesignSecurityReport
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, uuid.Nil, got.DesignId)
	require.Empty(t, got.DesignName)
	require.Empty(t, got.Findings)
}

func TestAnalyzeDesignSecurityHandler_EvaluatesRelationshipsBeforeAnalysis(t *testing.T) {
	matches, err := filepath.Glob("../../models/kubernetes/*/*/relationships/edge-non-binding-network-jccsr.json")
	require.NoError(t, err)
	require.NotEmpty(t, matches)
	sort.Strings(matches)
	relBytes, err := os.ReadFile(matches[len(matches)-1])
	require.NoError(t, err)

	rm, db := newTestRegistryManager(t)
	var rel relationshipv1alpha3.RelationshipDefinition
	require.NoError(t, json.Unmarshal(relBytes, &rel))
	modelVer := rel.Model.Model.Version

	seedTestExportModelWithVersion(t, rm, "kubernetes", "Kubernetes", modelVer)
	var k8sModel model.ModelDefinition
	require.NoError(t, db.Table("model_dbs").Select("id").Where("name = ?", "kubernetes").Take(&k8sModel).Error)

	rel.ModelId = &k8sModel.ID
	_, _, err = rm.RegisterEntity(registry.RegistrantHostToV1beta3(connection.Connection{
		Name: "test-registrant", Kind: "github", Type: "platform", SubType: "orchestration",
		Status: connection.ConnectionStatusConnected,
	}), &rel)
	require.NoError(t, err)

	log := newTestLogger(t)
	h := &Handler{log: log, registryManager: rm, GoEngine: gopolicies.NewGoEngine(log)}

	body := `{
		"designFile": {
			"name": "rel-only-net",
			"components": [
				{
					"id": "00000000-0000-4000-8000-000000000301",
					"displayName": "web-ing",
					"component": {"kind": "Ingress", "version": "networking.k8s.io/v1"},
					"modelReference": {"name": "kubernetes", "model": {"version": "` + modelVer + `"}, "registrant": {"kind": "github"}},
					"configuration": {"metadata": {"name": "web-ing", "namespace": "prod"}, "spec": {}}
				},
				{
					"id": "00000000-0000-4000-8000-000000000302",
					"displayName": "web-svc",
					"component": {"kind": "Service", "version": "v1"},
					"modelReference": {"name": "kubernetes", "model": {"version": "` + modelVer + `"}, "registrant": {"kind": "github"}},
					"configuration": {"metadata": {"name": "web-svc", "namespace": "prod"}, "spec": {"type": "ClusterIP", "selector": {"app": "web"}, "ports": [{"port": 80, "targetPort": 8080, "protocol": "TCP"}]}}
				},
				{
					"id": "00000000-0000-4000-8000-000000000303",
					"displayName": "web",
					"component": {"kind": "Deployment", "version": "apps/v1"},
					"modelReference": {"name": "kubernetes", "model": {"version": "` + modelVer + `"}, "registrant": {"kind": "github"}},
					"configuration": {"metadata": {"name": "web", "namespace": "prod"}, "spec": {"template": {"metadata": {"labels": {"app": "web"}}}}}
				}
			],
			"relationships": [{
				"id": "66666666-6666-4666-8666-666666666666",
				"schemaVersion": "relationships.meshery.io/v1beta2",
				"version": "v1.0.0",
				"kind": "edge",
				"type": "non-binding",
				"subType": "network",
				"status": "approved",
				"model": {"name": "kubernetes", "model": {"version": "` + modelVer + `"}, "registrant": {"kind": "github"}},
				"selectors": [{"allow": {
					"from": [{"id": "00000000-0000-4000-8000-000000000301", "kind": "Ingress", "model": {"name": "kubernetes", "model": {"version": "` + modelVer + `"}, "registrant": {"kind": "github"}}, "patch": {"patchStrategy": "replace", "mutatedRef": [["configuration", "spec", "rules", "0", "http", "paths", "0", "backend", "service", "name"], ["configuration", "spec", "rules", "0", "http", "paths", "0", "backend", "service", "port", "number"]]}}],
					"to": [{"id": "00000000-0000-4000-8000-000000000302", "kind": "Service", "model": {"name": "kubernetes", "model": {"version": "` + modelVer + `"}, "registrant": {"kind": "github"}}, "patch": {"patchStrategy": "replace", "mutatorRef": [["displayName"], ["configuration", "spec", "ports", "0", "port"]]}}]
				}}]
			}]
		}
	}`

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/security", strings.NewReader(body))
	h.AnalyzeDesignSecurityHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, &models.DefaultLocalProvider{})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var got design.DesignSecurityReport
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	wantPath := []string{"Ingress/web-ing", "Service/web-svc", "Deployment/web"}
	require.Len(t, got.Findings, 1)
	require.Equal(t, security.RuleNetUnrestrictedIngress, got.Findings[0].RuleId)
	require.NotNil(t, got.Findings[0].Path)
	require.True(t, reflect.DeepEqual(*got.Findings[0].Path, wantPath), "got path %v, want %v", *got.Findings[0].Path, wantPath)
	require.Len(t, got.Findings[0].ComponentIds, 3)
}

func TestAnalyzeDesignSecurityHandler_MeshkitErrorsAndInvalidIDs(t *testing.T) {
	log := newTestLogger(t)
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	prov := &models.DefaultLocalProvider{}

	t.Run("nil GoEngine returns MeshKit ErrPolicyEval", func(t *testing.T) {
		h := &Handler{log: log}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/security", strings.NewReader(`{"designFile":{"components":[]}}`))
		h.AnalyzeDesignSecurityHandler(rec, req, nil, user, prov)
		require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
		require.Equal(t, ErrPolicyEvalCode, decodeErrorBody(t, rec.Body.Bytes()).Code)
	})

	t.Run("expired deadline returns 504 ErrPolicyEvalTimeout", func(t *testing.T) {
		h := &Handler{log: log, GoEngine: gopolicies.NewGoEngine(log), evalTracker: newEvaluationTracker()}
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/security", strings.NewReader(`{"designFile":{"components":[]}}`)).WithContext(ctx)
		h.AnalyzeDesignSecurityHandler(rec, req, nil, user, prov)
		require.Equal(t, http.StatusGatewayTimeout, rec.Code, rec.Body.String())
		require.Equal(t, ErrPolicyEvalTimeoutCode, decodeErrorBody(t, rec.Body.Bytes()).Code)
	})

	t.Run("malformed component IDs are omitted instead of emitted as nil UUID", func(t *testing.T) {
		validID := uuid.Must(uuid.NewV4())
		h := &Handler{log: log}
		got := h.toDesignSecurityReport(security.Report{
			DesignID: "not-a-uuid",
			Findings: []security.Finding{{
				RuleID:       security.RuleNetUnrestrictedIngress,
				Severity:     security.SeverityHigh,
				ComponentIDs: []string{"bad-id", validID.String()},
			}},
		})
		require.Equal(t, uuid.Nil, got.DesignId)
		require.Len(t, got.Findings, 1)
		require.Equal(t, []uuid.UUID{validID}, got.Findings[0].ComponentIds)
	})
}

func TestAnalyzeDesignSecurityHandler_AliasCycleTerminates(t *testing.T) {
	log := newTestLogger(t)
	h := &Handler{log: log, GoEngine: gopolicies.NewGoEngine(log), evalTracker: newEvaluationTracker()}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	prov := &models.DefaultLocalProvider{}

	// Self-referencing alias (A -> A) and 2-node alias cycle (A -> B -> A) must
	// terminate instead of overflowing the stack during ResolveAliasesInDesign.
	cases := []struct {
		name string
		body string
	}{
		{
			name: "self-referencing alias",
			body: `{
				"designFile": {
					"name": "self-alias",
					"components": [
						{
							"id": "00000000-0000-4000-8000-000000000401",
							"displayName": "a",
							"component": {"kind": "Pod", "version": "v1"},
							"modelReference": {"name": "kubernetes", "model": {"version": "v1.30.0"}, "registrant": {"kind": "github"}},
							"configuration": {"metadata": {"name": "a"}}
						}
					],
					"relationships": [{
						"id": "77777777-7777-4777-8777-777777777777",
						"schemaVersion": "relationships.meshery.io/v1beta2",
						"version": "v1.0.0",
						"kind": "hierarchical",
						"type": "parent",
						"subType": "alias",
						"status": "approved",
						"model": {"name": "kubernetes", "model": {"version": "v1.30.0"}, "registrant": {"kind": "github"}},
						"selectors": [{"allow": {
							"from": [{"id": "00000000-0000-4000-8000-000000000401", "kind": "Pod", "patch": {"patchStrategy": "replace", "mutatedRef": [["configuration", "spec", "containers", "0"]], "mutatorRef": [["configuration", "metadata", "name"]]}}],
							"to": [{"id": "00000000-0000-4000-8000-000000000401", "kind": "Pod"}]
						}}]
					}]
				}
			}`,
		},
		{
			name: "two-node alias cycle",
			body: `{
				"designFile": {
					"name": "two-node-alias-cycle",
					"components": [
						{
							"id": "00000000-0000-4000-8000-000000000401",
							"displayName": "a",
							"component": {"kind": "Pod", "version": "v1"},
							"modelReference": {"name": "kubernetes", "model": {"version": "v1.30.0"}, "registrant": {"kind": "github"}},
							"configuration": {"metadata": {"name": "a"}}
						},
						{
							"id": "00000000-0000-4000-8000-000000000402",
							"displayName": "b",
							"component": {"kind": "Pod", "version": "v1"},
							"modelReference": {"name": "kubernetes", "model": {"version": "v1.30.0"}, "registrant": {"kind": "github"}},
							"configuration": {"metadata": {"name": "b"}}
						}
					],
					"relationships": [
						{
							"id": "77777777-7777-4777-8777-777777777778",
							"schemaVersion": "relationships.meshery.io/v1beta2",
							"version": "v1.0.0",
							"kind": "hierarchical",
							"type": "parent",
							"subType": "alias",
							"status": "approved",
							"model": {"name": "kubernetes", "model": {"version": "v1.30.0"}, "registrant": {"kind": "github"}},
							"selectors": [{"allow": {
								"from": [{"id": "00000000-0000-4000-8000-000000000401", "kind": "Pod", "patch": {"patchStrategy": "replace", "mutatedRef": [["configuration", "spec", "a"]], "mutatorRef": [["configuration", "metadata", "name"]]}}],
								"to": [{"id": "00000000-0000-4000-8000-000000000402", "kind": "Pod"}]
							}}]
						},
						{
							"id": "77777777-7777-4777-8777-777777777779",
							"schemaVersion": "relationships.meshery.io/v1beta2",
							"version": "v1.0.0",
							"kind": "hierarchical",
							"type": "parent",
							"subType": "alias",
							"status": "approved",
							"model": {"name": "kubernetes", "model": {"version": "v1.30.0"}, "registrant": {"kind": "github"}},
							"selectors": [{"allow": {
								"from": [{"id": "00000000-0000-4000-8000-000000000402", "kind": "Pod", "patch": {"patchStrategy": "replace", "mutatedRef": [["configuration", "spec", "b"]], "mutatorRef": [["configuration", "metadata", "name"]]}}],
								"to": [{"id": "00000000-0000-4000-8000-000000000401", "kind": "Pod"}]
							}}]
						}
					]
				}
			}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/pattern/security", strings.NewReader(tc.body))
			h.AnalyzeDesignSecurityHandler(rec, req, nil, user, prov)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			// Also confirm the cyclic alias survived evaluation and reached ResolveAliasesInDesign.
			var payload struct {
				DesignFile design.PatternFile `json:"designFile"`
			}
			require.NoError(t, json.Unmarshal([]byte(tc.body), &payload))
			v1beta1Design, err := patternutils.PatternV1beta3ToV1beta1(&payload.DesignFile)
			require.NoError(t, err)
			evalResp, err := h.EvaluateDesign(context.Background(), pattern.EvaluationRequest{Design: *v1beta1Design}, MAX_RE_EVALUATION_DEPTH)
			require.NoError(t, err)
			require.NotEmpty(t, evalResp.Design.Relationships, "cyclic alias relationship should survive evaluation")
			require.NotNil(t, evalResp.Design.Metadata)
			require.NotEmpty(t, evalResp.Design.Metadata.ResolvedAliases, "cyclic alias should reach ResolveAliasesInDesign")
		})
	}
}
