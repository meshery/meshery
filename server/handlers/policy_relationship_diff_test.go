package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	gp "github.com/meshery/meshery/server/policies"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	rf "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	policyrelationship "github.com/meshery/schemas/models/v1beta2/relationship"
	vc "github.com/meshery/schemas/models/v1beta3/component"
	"github.com/stretchr/testify/require"
)

func TestEvaluateRelationshipPolicy_NilComponentsHTTP(t *testing.T) {
	rm, _ := newTestRegistryManager(t)
	seedNamespaceComponent(t, rm)
	raw, err := os.ReadFile("../../models/kubernetes/v1.38.0-rc.1/v1.0.0/relationships/hierarchical-parent-inventory-kmjea.json")
	require.NoError(t, err)
	var registeredRel relationship.RelationshipDefinition
	require.NoError(t, json.Unmarshal(raw, &registeredRel))
	cs, _, _, err := rm.GetEntities(&rf.ComponentFilter{Name: "Namespace"})
	require.NoError(t, err)
	require.NotEmpty(t, cs)
	registeredRel.ModelId = cs[0].(*vc.ComponentDefinition).ModelID
	registeredRel.Model.Model.Version = "v1.25.0"
	registeredRel.ID = uuid.Must(uuid.NewV4())
	_, _, err = rm.RegisterEntity(registry.RegistrantHostToV1beta3(connection.Connection{Name: "test", Kind: "github", Type: "source"}), &registeredRel)
	require.NoError(t, err)

	l := newTestLogger(t)
	h := &Handler{log: l, registryManager: rm, evalTracker: newEvaluationTracker(), GoEngine: gp.NewGoEngine(l)}
	p := &models.DefaultLocalProvider{}
	p.Initialize()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/registry/relationships/evaluate", func(w http.ResponseWriter, r *http.Request) {
		h.EvaluateRelationshipPolicy(w, r, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, p)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)

	raw, err = os.ReadFile("../../ui/tests/e2e/fixtures/relationships/namespace-hierarchical-parent-inventory-fixture.json")
	require.NoError(t, err)
	var req pattern.EvaluationRequest
	require.NoError(t, json.Unmarshal(raw, &req.Design))
	require.NotEmpty(t, req.Design.Components)
	for _, c := range req.Design.Components {
		require.NotNil(t, c)
		c.ModelReference.Model.Version = "v1.25.0"
	}
	validID := req.Design.Components[0].ID
	req.Design.Components = append([]*component.ComponentDefinition{nil}, req.Design.Components...)
	req.Design.Components = append(req.Design.Components, nil)

	direct, err := h.EvaluateDesign(context.Background(), req, MAX_RE_EVALUATION_DEPTH)
	require.NoError(t, err)
	require.Len(t, direct.Design.Components, len(req.Design.Components))

	body, err := json.Marshal(req)
	require.NoError(t, err)
	res, err := s.Client().Post(s.URL+"/api/registry/relationships/evaluate", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	responseBody, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, res.StatusCode, "response: %s", responseBody)

	var got pattern.EvaluationResponse
	require.NoError(t, json.Unmarshal(responseBody, &got))
	require.Len(t, got.Design.Components, len(req.Design.Components))
	require.Nil(t, got.Design.Components[0])
	require.NotNil(t, got.Design.Components[1])
	require.Equal(t, validID, got.Design.Components[1].ID)
	require.Nil(t, got.Design.Components[len(got.Design.Components)-1])

	// Missing-Namespace addition path with sparse nil entries.
	var missingNS pattern.EvaluationRequest
	require.NoError(t, json.Unmarshal(raw, &missingNS.Design))
	require.NotEmpty(t, missingNS.Design.Components)
	cfgMap := missingNS.Design.Components[0]
	cfgMap.ModelReference.Model.Version = "v1.25.0"
	missingNS.Design.Components = []*component.ComponentDefinition{nil, cfgMap, nil}
	missingNSBody, err := json.Marshal(missingNS)
	require.NoError(t, err)
	missingNSRes, err := s.Client().Post(s.URL+"/api/registry/relationships/evaluate", "application/json", bytes.NewReader(missingNSBody))
	require.NoError(t, err)
	defer func() { _ = missingNSRes.Body.Close() }()
	missingNSRespBody, err := io.ReadAll(missingNSRes.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, missingNSRes.StatusCode, "response: %s", missingNSRespBody)
	var missingNSGot pattern.EvaluationResponse
	require.NoError(t, json.Unmarshal(missingNSRespBody, &missingNSGot))
	require.Nil(t, missingNSGot.Design.Components[0])
	require.NotNil(t, missingNSGot.Design.Components[1])
	require.Equal(t, cfgMap.ID, missingNSGot.Design.Components[1].ID)
	require.Nil(t, missingNSGot.Design.Components[2])
}

func TestGetComponentById_SkipsNilComponents(t *testing.T) {
	targetID := uuid.Must(uuid.NewV4())
	target := &component.ComponentDefinition{ID: targetID}
	design := pattern.PatternFile{
		Components: []*component.ComponentDefinition{nil, target, nil},
	}
	got := getComponentById(design, targetID)
	require.Equal(t, target, got)
	require.Nil(t, getComponentById(design, uuid.Must(uuid.NewV4())))
}

func TestEvaluateRelationshipPolicy_RelationshipDiffHTTP(t *testing.T) {
	rm, _ := newTestRegistryManager(t)
	seedNamespaceComponent(t, rm)
	raw, e := os.ReadFile("../../models/kubernetes/v1.38.0-rc.1/v1.0.0/relationships/hierarchical-parent-inventory-kmjea.json")
	require.NoError(t, e)
	var registeredRel relationship.RelationshipDefinition
	require.NoError(t, json.Unmarshal(raw, &registeredRel))
	cs, _, _, e := rm.GetEntities(&rf.ComponentFilter{Name: "Namespace"})
	require.NoError(t, e)
	require.NotEmpty(t, cs)
	registeredRel.ModelId = cs[0].(*vc.ComponentDefinition).ModelID
	registeredRel.Model.Model.Version = "v1.25.0"
	registeredRel.ID = uuid.Must(uuid.NewV4())
	_, _, e = rm.RegisterEntity(registry.RegistrantHostToV1beta3(connection.Connection{Name: "test", Kind: "github", Type: "source"}), &registeredRel)
	require.NoError(t, e)
	raw, e = os.ReadFile("../../ui/tests/e2e/fixtures/relationships/namespace-hierarchical-parent-inventory-fixture.json")
	require.NoError(t, e)
	l := newTestLogger(t)
	h := &Handler{log: l, registryManager: rm, evalTracker: newEvaluationTracker(), GoEngine: gp.NewGoEngine(l)}
	p := &models.DefaultLocalProvider{}
	p.Initialize()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/registry/relationships/evaluate", func(w http.ResponseWriter, r *http.Request) {
		h.EvaluateRelationshipPolicy(w, r, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, p)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	evaluate := func(req pattern.EvaluationRequest) pattern.EvaluationResponse {
		b, e := json.Marshal(req)
		require.NoError(t, e)
		res, e := s.Client().Post(s.URL+"/api/registry/relationships/evaluate", "application/json", bytes.NewReader(b))
		require.NoError(t, e)
		var got pattern.EvaluationResponse
		decodeErr := json.NewDecoder(res.Body).Decode(&got)
		closeErr := res.Body.Close()
		require.NoError(t, errors.Join(decodeErr, closeErr))
		require.Equal(t, http.StatusOK, res.StatusCode)
		return got
	}
	var existing pattern.EvaluationRequest
	for _, missing := range []bool{false, true} {
		for _, diff := range []bool{false, true} {
			var req pattern.EvaluationRequest
			require.NoError(t, json.Unmarshal(raw, &req.Design))
			req.Design.Relationships = nil
			require.NotEmpty(t, req.Design.Components)
			for _, c := range req.Design.Components {
				require.NotNil(t, c)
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
			got := evaluate(req)
			require.Len(t, got.Design.Relationships, 1, "missingNamespace=%v diff=%v", missing, diff)
			require.NotNil(t, got.Design.Relationships[0])
			selectors := got.Design.Relationships[0].Selectors
			require.NotNil(t, selectors)
			require.NotEmpty(t, *selectors)
			group := (*selectors)[0]
			require.NotEmpty(t, group.Allow.From)
			require.NotNil(t, group.Allow.From[0].ID)
			require.Equal(t, req.Design.Components[0].ID, *group.Allow.From[0].ID)
			if missing {
				require.Len(t, got.Trace.ComponentsAdded, 1)
				namespaceID := got.Trace.ComponentsAdded[0].ID
				require.Condition(t, func() bool {
					for _, comp := range got.Design.Components {
						if comp.ID == namespaceID {
							return comp.Styles != nil
						}
					}
					return false
				}, "hydrated namespace %s must appear in the design", namespaceID)
			} else if !diff {
				// Resubmit the evaluated relationship with its original endpoints.
				// A stable relationship must not be reported as a change.
				roundTrip := req
				roundTrip.Design.Relationships = got.Design.Relationships
				diffOnly := true
				roundTrip.Options = &pattern.Options{ReturnDiffOnly: &diffOnly}
				require.Empty(t, evaluate(roundTrip).Design.Relationships, "unchanged relationship")

				existing = req
				require.NoError(t, json.Unmarshal(raw, &existing.Design))
				existing.Design.Components = req.Design.Components
			}
		}
	}
	require.NotEmpty(t, existing.Design.Relationships)
	rel := existing.Design.Relationships[0]
	require.NotNil(t, rel)
	diff := true
	existing.Options.ReturnDiffOnly = &diff
	identified := policyrelationship.RelationshipDefinitionStatus("identified")
	rel.Status = &identified
	rel.RelationshipMetadata.IsAnnotation = new(true)
	updated := evaluate(existing)
	var approved *policyrelationship.RelationshipDefinition
	for _, candidate := range updated.Design.Relationships {
		require.NotNil(t, candidate)
		if approved == nil && candidate.ID == rel.ID {
			approved = candidate
		}
	}
	require.NotNil(t, approved)
	require.NotNil(t, approved.Status)
	require.Equal(t, policyrelationship.Approved, *approved.Status)

	existing.Design.Relationships = []*policyrelationship.RelationshipDefinition{approved}
	existing.Design.Components = existing.Design.Components[1:]
	removed := evaluate(existing)
	require.Len(t, removed.Design.Relationships, 1)
	require.NotNil(t, removed.Design.Relationships[0])
	require.Equal(t, rel.ID, removed.Design.Relationships[0].ID)
	require.NotNil(t, removed.Design.Relationships[0].Status)
	require.Equal(t, policyrelationship.Deleted, *removed.Design.Relationships[0].Status)
}

func TestProjectEvaluationRelationshipDiff(t *testing.T) {
	unchanged := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4())}
	removed := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4())}
	original := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4()), SubType: "network"}
	reloadedJSON, err := json.Marshal(unchanged)
	require.NoError(t, err)
	var reloaded policyrelationship.RelationshipDefinition
	require.NoError(t, json.Unmarshal(reloadedJSON, &reloaded))
	modelID := uuid.Must(uuid.NewV4())
	reloaded.ModelId = &modelID
	added := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4())}
	deleted := policyrelationship.Deleted
	alreadyDeleted := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4()), Status: &deleted}
	newTombstone := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4()), Status: &deleted}
	removedTombstone := *removed
	removedTombstone.Status = &deleted
	snapshot, err := snapshotActiveRelationships([]*policyrelationship.RelationshipDefinition{unchanged, original, removed, alreadyDeleted})
	require.NoError(t, err)
	original.SubType = "mount" // Mutate the same object after taking the snapshot.
	response := pattern.EvaluationResponse{Design: pattern.PatternFile{
		Relationships: []*policyrelationship.RelationshipDefinition{&reloaded, original, added, newTombstone, &removedTombstone},
	}}

	require.NoError(t, projectEvaluationDiff(&response, snapshot, nil))

	require.Len(t, response.Design.Relationships, 3)
	require.NotNil(t, response.Design.Relationships[0])
	require.Equal(t, original.ID, response.Design.Relationships[0].ID)
	require.Equal(t, "mount", response.Design.Relationships[0].SubType)
	require.Equal(t, added, response.Design.Relationships[1])
	require.NotNil(t, response.Design.Relationships[2])
	require.Equal(t, removed.ID, response.Design.Relationships[2].ID)
	require.NotNil(t, response.Design.Relationships[2].Status)
	require.Equal(t, policyrelationship.Deleted, *response.Design.Relationships[2].Status)
	require.Nil(t, removed.Status)
}

func TestProjectEvaluationRelationshipDiff_VisibleMetadata(t *testing.T) {
	for _, tc := range []struct {
		name        string
		patch       string
		description string
		color       string
	}{
		{name: "style", patch: `{"metadata":{"styles":{"primaryColor":"#123456"}}}`, color: "#123456"},
		{name: "description", patch: `{"metadata":{"description":"Connects the workload"}}`, description: "Connects the workload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rel := &policyrelationship.RelationshipDefinition{ID: uuid.Must(uuid.NewV4())}
			snapshot, err := snapshotActiveRelationships([]*policyrelationship.RelationshipDefinition{rel})
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal([]byte(tc.patch), rel))
			response := pattern.EvaluationResponse{Design: pattern.PatternFile{
				Relationships: []*policyrelationship.RelationshipDefinition{rel},
			}}

			require.NoError(t, projectEvaluationDiff(&response, snapshot, nil))

			require.Len(t, response.Design.Relationships, 1)
			got := response.Design.Relationships[0]
			require.NotNil(t, got)
			require.Equal(t, rel.ID, got.ID)
			raw, err := json.Marshal(got)
			require.NoError(t, err)
			var public struct {
				Metadata struct {
					Description string `json:"description"`
					Styles      struct {
						PrimaryColor string `json:"primaryColor"`
					} `json:"styles"`
				} `json:"metadata"`
			}
			require.NoError(t, json.Unmarshal(raw, &public))
			require.Equal(t, tc.description, public.Metadata.Description)
			require.Equal(t, tc.color, public.Metadata.Styles.PrimaryColor)
		})
	}
}

func TestProjectEvaluationRelationshipDiff_RepeatedIDs(t *testing.T) {
	unchangedID := uuid.Must(uuid.NewV4())
	unchangedCopyA := &policyrelationship.RelationshipDefinition{ID: unchangedID, SubType: "mount"}
	unchangedCopyB := &policyrelationship.RelationshipDefinition{ID: unchangedID, SubType: "mount"}

	snapshot, err := snapshotActiveRelationships([]*policyrelationship.RelationshipDefinition{unchangedCopyA})
	require.NoError(t, err)

	unchangedResponse := pattern.EvaluationResponse{Design: pattern.PatternFile{
		Relationships: []*policyrelationship.RelationshipDefinition{unchangedCopyA, unchangedCopyB},
	}}
	require.NoError(t, projectEvaluationDiff(&unchangedResponse, snapshot, nil))
	require.Empty(t, unchangedResponse.Design.Relationships)

	distinctID := uuid.Must(uuid.NewV4())
	distinctFirst := &policyrelationship.RelationshipDefinition{ID: distinctID, SubType: "mount"}
	distinctSecond := &policyrelationship.RelationshipDefinition{ID: distinctID, SubType: "network"}
	distinctSnapshot, err := snapshotActiveRelationships([]*policyrelationship.RelationshipDefinition{distinctFirst, distinctSecond})
	require.NoError(t, err)
	distinctResponse := pattern.EvaluationResponse{Design: pattern.PatternFile{
		Relationships: []*policyrelationship.RelationshipDefinition{distinctFirst, distinctSecond},
	}}
	require.NoError(t, projectEvaluationDiff(&distinctResponse, distinctSnapshot, nil))
	require.Empty(t, distinctResponse.Design.Relationships)

	updatedID := uuid.Must(uuid.NewV4())
	updatedOrig := &policyrelationship.RelationshipDefinition{ID: updatedID, SubType: "network"}
	removedID := uuid.Must(uuid.NewV4())
	removedA := &policyrelationship.RelationshipDefinition{ID: removedID, SubType: "edge"}
	removedB := &policyrelationship.RelationshipDefinition{ID: removedID, SubType: "edge"}
	addedID := uuid.Must(uuid.NewV4())
	addedA := &policyrelationship.RelationshipDefinition{ID: addedID, SubType: "mount"}
	addedB := &policyrelationship.RelationshipDefinition{ID: addedID, SubType: "mount"}

	snapshotMixed, err := snapshotActiveRelationships([]*policyrelationship.RelationshipDefinition{
		unchangedCopyA, updatedOrig, removedA, removedB,
	})
	require.NoError(t, err)

	updatedCopyA := &policyrelationship.RelationshipDefinition{ID: updatedID, SubType: "mount"}
	updatedCopyB := &policyrelationship.RelationshipDefinition{ID: updatedID, SubType: "mount"}
	mixedResponse := pattern.EvaluationResponse{Design: pattern.PatternFile{
		Relationships: []*policyrelationship.RelationshipDefinition{
			unchangedCopyA, unchangedCopyB,
			updatedCopyA, updatedCopyB,
			addedA, addedB,
		},
	}}
	require.NoError(t, projectEvaluationDiff(&mixedResponse, snapshotMixed, nil))
	require.Len(t, mixedResponse.Design.Relationships, 3)
	require.Equal(t, updatedID, mixedResponse.Design.Relationships[0].ID)
	require.Equal(t, "mount", mixedResponse.Design.Relationships[0].SubType)
	require.Equal(t, addedID, mixedResponse.Design.Relationships[1].ID)
	require.Equal(t, removedID, mixedResponse.Design.Relationships[2].ID)
	require.NotNil(t, mixedResponse.Design.Relationships[2].Status)
	require.Equal(t, policyrelationship.Deleted, *mixedResponse.Design.Relationships[2].Status)
}
