package policies

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	connectionv1beta1 "github.com/meshery/schemas/models/v1beta1/connection"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

func newTestComponent(name, kind string) *component.ComponentDefinition {
	id := uuid.Must(uuid.NewV4())
	return &component.ComponentDefinition{
		ID:          id,
		DisplayName: name,
		Component: component.Component{
			Kind: kind,
		},
		ModelReference: modelv1beta1.ModelReference{
			Name: "kubernetes",
		},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{
				"name": name,
			},
		},
	}
}

func TestMatchComponentPairsDoesNotFillAbsentNonAnnotationTarget(t *testing.T) {
	from := newTestComponent("parent", "Deployment")
	from.Configuration["metadata"].(map[string]interface{})["namespace"] = "parent-namespace"
	to := newTestComponent("child", "Service")

	mutatorRef := relationship.MutatorRef{{"configuration", "metadata", "namespace"}}
	mutatedRef := relationship.MutatedRef{{"configuration", "metadata", "namespace"}}
	fromKind, toKind := "Deployment", "Service"
	fromSelector := relationship.SelectorItem{
		Kind: &fromKind,
		RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
			MutatorRef: &mutatorRef,
		},
	}
	toSelector := relationship.SelectorItem{
		Kind: &toKind,
		RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
			MutatedRef: &mutatedRef,
		},
	}
	relDef := &relationship.RelationshipDefinition{
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "non-binding",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{fromSelector},
					To:   []relationship.SelectorItem{toSelector},
				},
			},
		},
	}
	design := &pattern.PatternFile{Components: []*component.ComponentDefinition{from, to}}

	if matches := matchComponentPairs(fromSelector, toSelector, nil, design.Components, relDef, design); len(matches) != 0 {
		t.Fatalf("an absent non-annotation target must not create a relationship, got %d", len(matches))
	}
}

func TestDeletedRelationshipCoversIdentifiedBindingComponent(t *testing.T) {
	fromID := uuid.Must(uuid.NewV4())
	toID := uuid.Must(uuid.NewV4())
	bindingID := uuid.Must(uuid.NewV4())
	otherBindingID := uuid.Must(uuid.NewV4())
	makeBindingRelationship := func(bindingID uuid.UUID) *relationship.RelationshipDefinition {
		bindingKind := "RoleBinding"
		return &relationship.RelationshipDefinition{
			Kind:             relationship.RelationshipDefinitionKind("edge"),
			RelationshipType: "binding",
			SubType:          "permission",
			Selectors: &relationship.SelectorSet{
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{
							{
								ID: &fromID,
								Match: &relationship.MatchSelector{
									To: &[]relationship.MatchSelectorItem{{ID: &bindingID, Kind: bindingKind}},
								},
							},
						},
						To: []relationship.SelectorItem{
							{
								ID: &toID,
								Match: &relationship.MatchSelector{
									From: &[]relationship.MatchSelectorItem{{ID: &bindingID, Kind: bindingKind}},
								},
							},
						},
					},
				},
			},
		}
	}
	deleted := makeBindingRelationship(bindingID)
	setRelStatus(deleted, StatusDeleted)
	design := &pattern.PatternFile{Relationships: []*relationship.RelationshipDefinition{deleted}}

	if !deletedRelationshipCoversIdentified(design, makeBindingRelationship(bindingID)) {
		t.Fatal("expected a deleted binding edge with the same participants to cover identification")
	}
	*deleted.Selectors = append(*deleted.Selectors, (*deleted.Selectors)[0])
	if !deletedRelationshipCoversIdentified(design, makeBindingRelationship(bindingID)) {
		t.Fatal("duplicate selector membership must not change the participant ID sets")
	}
	if deletedRelationshipCoversIdentified(design, makeBindingRelationship(otherBindingID)) {
		t.Fatal("a deleted binding edge must not cover an edge with a different binding component")
	}
}

func TestDeletedRelationshipCoversIdentifiedTagSetLabel(t *testing.T) {
	fromID := uuid.Must(uuid.NewV4())
	toID := uuid.Must(uuid.NewV4())
	makeTagSet := func(field, value string) *relationship.RelationshipDefinition {
		mutatorRef := relationship.MutatorRef{[]string{field}}
		selector := relationship.SelectorItem{
			RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
				MutatorRef: &mutatorRef,
			},
		}
		fromSel := selector
		fromSel.ID = &fromID
		toSel := selector
		toSel.ID = &toID
		return &relationship.RelationshipDefinition{
			ID:               staticUUID(map[string]any{"field": field, "value": value, "from": fromID.String(), "to": toID.String()}),
			Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
			RelationshipType: "sibling",
			SubType:          "matchlabels",
			Selectors: &relationship.SelectorSet{
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{fromSel, toSel},
						To:   []relationship.SelectorItem{fromSel, toSel},
					},
				},
			},
		}
	}
	labeled := func(id uuid.UUID, field, value string) *component.ComponentDefinition {
		comp := newTestComponent("member", "Deployment")
		comp.ID = id
		comp.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{
				"labels": map[string]interface{}{field: value},
			},
		}
		return comp
	}

	deleted := makeTagSet("app", "web")
	setRelStatus(deleted, StatusDeleted)
	design := &pattern.PatternFile{
		Components: []*component.ComponentDefinition{
			labeled(fromID, "app", "web"),
			labeled(toID, "app", "web"),
		},
		Relationships: []*relationship.RelationshipDefinition{deleted},
	}

	if !deletedRelationshipCoversIdentified(design, makeTagSet("app", "web")) {
		t.Fatal("expected a deleted TagSet with the same label and members to cover identification")
	}
	if deletedRelationshipCoversIdentified(design, makeTagSet("tier", "web")) {
		t.Fatal("a deleted TagSet must not cover a TagSet with a different label")
	}

	design.Components = []*component.ComponentDefinition{
		labeled(fromID, "app", "api"),
		labeled(toID, "app", "api"),
	}
	if deletedRelationshipCoversIdentified(design, makeTagSet("app", "api")) {
		t.Fatal("a deleted TagSet must not cover a TagSet with the same key and a different value")
	}
}

func TestMatchComponentPairsRequiresSelectorModels(t *testing.T) {
	fromComp := newTestComponent("pod-a", "Pod")
	fromComp.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team-a"},
	}
	toComp := newTestComponent("pod-b", "Pod")
	toComp.ModelReference.Name = "istio"
	toComp.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team-a"},
	}

	kind := "Pod"
	mutatorRef := [][]string{{"configuration", "metadata", "namespace"}}
	mutatedRef := [][]string{{"configuration", "metadata", "namespace"}}
	fromSel := relationship.SelectorItem{
		Kind:  &kind,
		Model: &modelv1beta1.ModelReference{Name: "kubernetes"},
		RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
			MutatorRef: &mutatorRef,
		},
	}
	toSel := relationship.SelectorItem{
		Kind:  &kind,
		Model: &modelv1beta1.ModelReference{Name: "kubernetes"},
		RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
			MutatedRef: &mutatedRef,
		},
	}
	relDef := &relationship.RelationshipDefinition{}
	design := &pattern.PatternFile{Components: []*component.ComponentDefinition{fromComp, toComp}}

	if got := matchComponentPairs(fromSel, toSel, nil, design.Components, relDef, design); len(got) != 0 {
		t.Fatalf("cross-model Pod pair matched selector models: got %d relationships", len(got))
	}

	toComp.ModelReference.Name = "kubernetes"
	if got := matchComponentPairs(fromSel, toSel, nil, design.Components, relDef, design); len(got) != 2 {
		t.Fatalf("same-model Pod pairs should match in both directions: got %d relationships", len(got))
	}
}

// TestFromAndToComponentsExist_MultiComponentRelationship verifies that
// fromAndToComponentsExist checks all referenced components in a multi-component
// relationship (such as sibling matchLabels with 3+ components), not just index 0.
func TestFromAndToComponentsExist_MultiComponentRelationship(t *testing.T) {
	compA := newTestComponent("pod-a", "Pod")
	compB := newTestComponent("pod-b", "Pod")
	compC := newTestComponent("pod-c", "Pod")

	kind := "Pod"
	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "sibling",
		SubType:          "matchlabels",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{ID: &compA.ID, Kind: &kind},
						{ID: &compB.ID, Kind: &kind},
						{ID: &compC.ID, Kind: &kind},
					},
					To: []relationship.SelectorItem{
						{ID: &compA.ID, Kind: &kind},
						{ID: &compB.ID, Kind: &kind},
						{ID: &compC.ID, Kind: &kind},
					},
				},
			},
		},
	}

	t.Run("all components exist", func(t *testing.T) {
		design := &pattern.PatternFile{
			Components:    []*component.ComponentDefinition{compA, compB, compC},
			Relationships: []*relationship.RelationshipDefinition{rel},
		}
		if !fromAndToComponentsExist(rel, design) {
			t.Fatal("expected fromAndToComponentsExist to be true when all components exist")
		}
		if fromOrToComponentsDontExist(rel, design) {
			t.Fatal("expected fromOrToComponentsDontExist to be false when all components exist")
		}
	})

	t.Run("secondary component compC deleted", func(t *testing.T) {
		// compC is removed from design
		design := &pattern.PatternFile{
			Components:    []*component.ComponentDefinition{compA, compB},
			Relationships: []*relationship.RelationshipDefinition{rel},
		}
		if fromAndToComponentsExist(rel, design) {
			t.Fatal("expected fromAndToComponentsExist to be false when secondary component compC is missing")
		}
		if !fromOrToComponentsDontExist(rel, design) {
			t.Fatal("expected fromOrToComponentsDontExist to be true when secondary component compC is missing")
		}
	})

	t.Run("secondary component compB deleted", func(t *testing.T) {
		// compB is removed from design
		design := &pattern.PatternFile{
			Components:    []*component.ComponentDefinition{compA, compC},
			Relationships: []*relationship.RelationshipDefinition{rel},
		}
		if fromAndToComponentsExist(rel, design) {
			t.Fatal("expected fromAndToComponentsExist to be false when secondary component compB is missing")
		}
		if !fromOrToComponentsDontExist(rel, design) {
			t.Fatal("expected fromOrToComponentsDontExist to be true when secondary component compB is missing")
		}
	})
}

// TestValidateRelationshipsInDesign_OrphanedMultiComponentRelationship verifies
// that validateRelationshipsInDesign marks a multi-component relationship as deleted
// when any of its constituent components are removed from the design.
func TestValidateRelationshipsInDesign_OrphanedMultiComponentRelationship(t *testing.T) {
	compA := newTestComponent("deploy-a", "Deployment")
	compB := newTestComponent("deploy-b", "Deployment")
	compC := newTestComponent("deploy-c", "Deployment")

	kind := "Deployment"
	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "sibling",
		SubType:          "matchlabels",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{ID: &compA.ID, Kind: &kind},
						{ID: &compB.ID, Kind: &kind},
						{ID: &compC.ID, Kind: &kind},
					},
					To: []relationship.SelectorItem{
						{ID: &compA.ID, Kind: &kind},
						{ID: &compB.ID, Kind: &kind},
						{ID: &compC.ID, Kind: &kind},
					},
				},
			},
		},
	}

	// compC was deleted from the canvas/design
	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{compA, compB},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	policy := &MatchLabelsPolicy{}
	actions := validateRelationshipsInDesign(design, policy)

	if len(actions) != 1 {
		t.Fatalf("expected 1 validation action marking orphaned relationship as deleted, got %d", len(actions))
	}
	if actions[0].Op != UpdateRelationshipOp {
		t.Fatalf("expected op %s, got %s", UpdateRelationshipOp, actions[0].Op)
	}
	if actions[0].StringValue != StatusDeleted {
		t.Fatalf("expected status %s, got %v", StatusDeleted, actions[0].StringValue)
	}
}

func TestValidateRelationshipsInDesign_SeveredConfigurationPathWhenComponentsExist(t *testing.T) {
	podComp := newTestComponent("pod-1", "Pod")
	// Port initially exists in containers configuration
	podComp.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{
			"containers": []interface{}{
				map[string]interface{}{
					"name": "nginx",
					"ports": []interface{}{
						map[string]interface{}{
							"containerPort": 80,
						},
					},
				},
			},
		},
	}

	aliasComp := newTestComponent("port-alias", "Container")

	path := []string{"configuration", "spec", "containers", "0", "ports", "0"}
	mutatorRef := relationship.MutatorRef{path}
	mutatedRef := relationship.MutatedRef{path}
	patch := relationship.RelationshipDefinitionSelectorsPatch{
		MutatorRef: &mutatorRef,
		MutatedRef: &mutatedRef,
	}

	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "parent",
		SubType:          "alias",
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{ID: &aliasComp.ID, RelationshipDefinitionSelectorsPatch: &patch}},
					To:   []relationship.SelectorItem{{ID: &podComp.ID, RelationshipDefinitionSelectorsPatch: &patch}},
				},
			},
		},
	}
	setRelStatus(rel, StatusApproved)

	// Both components exist in the design
	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{podComp, aliasComp},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	policy := &AliasPolicy{}

	// Step 1: Intact port is valid and produces no deletion action
	if policy.IsInvalid(rel, design) {
		t.Fatalf("expected policy.IsInvalid to return false when referenced configuration path exists")
	}
	initialActions := validateRelationshipsInDesign(design, policy)
	if len(initialActions) != 0 {
		t.Fatalf("expected 0 deletion actions for intact alias relationship, got %d", len(initialActions))
	}

	// Step 2: Remove the port so configuration path is severed
	podComp.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{
			"containers": []interface{}{
				map[string]interface{}{
					"name": "nginx",
					// ports array removed
				},
			},
		},
	}

	// Step 3: policy.IsInvalid returns true (the relationship is semantically invalid)
	if !policy.IsInvalid(rel, design) {
		t.Fatalf("expected policy.IsInvalid to return true for severed alias configuration path")
	}

	// Step 4: Both components exist (fromOrToComponentsDontExist returns false)
	if fromOrToComponentsDontExist(rel, design) {
		t.Fatalf("expected fromOrToComponentsDontExist to return false because both components are declared in design")
	}

	// Step 5: Run validateRelationshipsInDesign.
	actions := validateRelationshipsInDesign(design, policy)
	if len(actions) != 1 {
		t.Fatalf("expected 1 validation action marking severed alias relationship as deleted, got %d actions", len(actions))
	}
	if actions[0].StringValue != StatusDeleted {
		t.Fatalf("expected status %s, got %v", StatusDeleted, actions[0].StringValue)
	}
}

func TestValidateRelationshipsInDesign_PendingAliasPreservedWhenComponentMissing(t *testing.T) {
	podComp := newTestComponent("pod-1", "Pod")
	podComp.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{
			"containers": []interface{}{
				map[string]interface{}{
					"name": "nginx",
					"ports": []interface{}{
						map[string]interface{}{
							"containerPort": 80,
						},
					},
				},
			},
		},
	}

	aliasCompID := uuid.Must(uuid.NewV4())
	path := []string{"configuration", "spec", "containers", "0", "ports", "0"}
	mutatorRef := relationship.MutatorRef{path}
	mutatedRef := relationship.MutatedRef{path}
	patch := relationship.RelationshipDefinitionSelectorsPatch{
		MutatorRef: &mutatorRef,
		MutatedRef: &mutatedRef,
	}

	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "parent",
		SubType:          "alias",
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{ID: &aliasCompID, RelationshipDefinitionSelectorsPatch: &patch}},
					To:   []relationship.SelectorItem{{ID: &podComp.ID, RelationshipDefinitionSelectorsPatch: &patch}},
				},
			},
		},
	}
	setRelStatus(rel, StatusPending)

	// Design only contains podComp; aliasComp has not been created yet by Phase 3 side effects
	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{podComp},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	policy := &AliasPolicy{}

	// Endpoint absence evaluates to true because aliasComp is not yet in the design
	if !fromOrToComponentsDontExist(rel, design) {
		t.Fatalf("expected fromOrToComponentsDontExist to return true for missing alias component")
	}

	// Pending alias relationships must not be treated as invalid
	if policy.IsInvalid(rel, design) {
		t.Fatalf("expected policy.IsInvalid to return false for pending alias relationship")
	}

	// validateRelationshipsInDesign must NOT mark the pending relationship as deleted
	actions := validateRelationshipsInDesign(design, policy)
	if len(actions) != 0 {
		t.Fatalf("expected 0 actions for pending alias with missing component, got %d", len(actions))
	}
}

func TestValidateRelationshipsInDesign_PendingMatchLabelsPreservedWhenComponentMissing(t *testing.T) {
	compA := newTestComponent("pod-a", "Pod")
	compBID := uuid.Must(uuid.NewV4())
	kind := "Pod"

	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "sibling",
		SubType:          "matchlabels",
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{ID: &compA.ID, Kind: &kind}},
					To:   []relationship.SelectorItem{{ID: &compBID, Kind: &kind}},
				},
			},
		},
	}
	setRelStatus(rel, StatusPending)

	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{compA},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	actions := validateRelationshipsInDesign(design, &MatchLabelsPolicy{})
	if len(actions) != 0 {
		t.Fatalf("expected 0 actions for pending matchLabels with missing component, got %d", len(actions))
	}
}

// TestFromAndToComponentsExist_MultiSelectorSets verifies that fromAndToComponentsExist
// inspects all selector sets in *rel.Selectors, not only the first selector set (*rel.Selectors)[0].
func TestFromAndToComponentsExist_MultiSelectorSets(t *testing.T) {
	compA := newTestComponent("comp-a", "Deployment")
	compB := newTestComponent("comp-b", "Service")
	compX := newTestComponent("comp-x", "ConfigMap")
	compY := newTestComponent("comp-y", "Secret")

	kindDep := "Deployment"
	kindSvc := "Service"
	kindCM := "ConfigMap"
	kindSec := "Secret"

	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "binding",
		SubType:          "permission",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{ID: &compA.ID, Kind: &kindDep}},
					To:   []relationship.SelectorItem{{ID: &compB.ID, Kind: &kindSvc}},
				},
			},
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{ID: &compX.ID, Kind: &kindCM}},
					To:   []relationship.SelectorItem{{ID: &compY.ID, Kind: &kindSec}},
				},
			},
		},
	}

	t.Run("all selector sets exist", func(t *testing.T) {
		design := &pattern.PatternFile{
			Components:    []*component.ComponentDefinition{compA, compB, compX, compY},
			Relationships: []*relationship.RelationshipDefinition{rel},
		}
		if !fromAndToComponentsExist(rel, design) {
			t.Fatal("expected fromAndToComponentsExist to be true when all selector set components exist")
		}
	})

	t.Run("second selector set component missing", func(t *testing.T) {
		// compY is removed from design
		design := &pattern.PatternFile{
			Components:    []*component.ComponentDefinition{compA, compB, compX},
			Relationships: []*relationship.RelationshipDefinition{rel},
		}
		if fromAndToComponentsExist(rel, design) {
			t.Fatal("expected fromAndToComponentsExist to be false when second selector set component compY is missing")
		}
	})
}

// TestRelationshipsAreSame_MultiComponentDistinction verifies that RelationshipsAreSame
// does not falsely treat two distinct relationships as identical when they share index 0
// but differ on subsequent selector items.
func TestRelationshipsAreSame_MultiComponentDistinction(t *testing.T) {
	compA := newTestComponent("comp-a", "Pod")
	compB := newTestComponent("comp-b", "Pod")
	compC := newTestComponent("comp-c", "Pod")

	kind := "Pod"

	// rel1 connects [compA, compB] -> [compA, compB]
	rel1 := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "sibling",
		SubType:          "matchlabels",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{ID: &compA.ID, Kind: &kind},
						{ID: &compB.ID, Kind: &kind},
					},
					To: []relationship.SelectorItem{
						{ID: &compA.ID, Kind: &kind},
						{ID: &compB.ID, Kind: &kind},
					},
				},
			},
		},
	}

	// rel2 connects [compA, compC] -> [compA, compC].
	// Both rel1 and rel2 have equal slice lengths (2 From items and 2 To items) and share
	// the primary component compA at index 0. On master, RelationshipsAreSame only checked
	// index 0 and falsely evaluated them as duplicates.
	// Equal lengths ensure this test exercises multiset content comparison (compB vs compC),
	// rather than passing merely on slice length differences.
	rel2 := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "sibling",
		SubType:          "matchlabels",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{ID: &compA.ID, Kind: &kind},
						{ID: &compC.ID, Kind: &kind},
					},
					To: []relationship.SelectorItem{
						{ID: &compA.ID, Kind: &kind},
						{ID: &compC.ID, Kind: &kind},
					},
				},
			},
		},
	}

	if RelationshipsAreSame(rel1, rel2) {
		t.Fatal("RelationshipsAreSame falsely reported rel1 and rel2 as identical because they share From[0] and To[0]")
	}

	// rel3 connects [compB, compA] -> [compB, compA] (same components as rel1, permuted order).
	// Verifies multiset order independence: same items in different order are recognized as identical.
	rel3 := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "sibling",
		SubType:          "matchlabels",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{ID: &compB.ID, Kind: &kind},
						{ID: &compA.ID, Kind: &kind},
					},
					To: []relationship.SelectorItem{
						{ID: &compB.ID, Kind: &kind},
						{ID: &compA.ID, Kind: &kind},
					},
				},
			},
		},
	}

	if !RelationshipsAreSame(rel1, rel3) {
		t.Fatal("RelationshipsAreSame failed to recognize rel1 and rel3 as identical under permuted selector item order")
	}

	// Selector-less relationships must return false to retain master's deduplication behavior.
	relNil1 := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "sibling",
		SubType:          "matchlabels",
	}
	relNil2 := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "sibling",
		SubType:          "matchlabels",
	}
	if RelationshipsAreSame(relNil1, relNil2) {
		t.Fatal("RelationshipsAreSame should return false for selector-less relationships to preserve master dedup semantics")
	}
}

// TestPatchMutatorsAction_MultiItemPatching verifies that patchMutatorsAction
// processes mutators across all paired selector items in a selector set, not only index 0.
func TestPatchMutatorsAction_MultiItemPatching(t *testing.T) {
	compA := newTestComponent("source-a", "Deployment")
	compA.Configuration = map[string]interface{}{"port": float64(8080)}
	compB := newTestComponent("target-b", "Service")
	compB.Configuration = map[string]interface{}{"port": float64(80)}

	compC := newTestComponent("source-c", "Deployment")
	compC.Configuration = map[string]interface{}{"host": "backend.local"}
	compD := newTestComponent("target-d", "Service")
	compD.Configuration = map[string]interface{}{"host": "default.local"}

	mutatorRefA := relationship.MutatorRef{[]string{"configuration", "port"}}
	mutatedRefB := relationship.MutatedRef{[]string{"configuration", "port"}}
	mutatorRefC := relationship.MutatorRef{[]string{"configuration", "host"}}
	mutatedRefD := relationship.MutatedRef{[]string{"configuration", "host"}}

	kindDep := "Deployment"
	kindSvc := "Service"

	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "non-binding",
		SubType:          "reference",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{
							ID:   &compA.ID,
							Kind: &kindDep,
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatorRef: &mutatorRefA,
							},
						},
						{
							ID:   &compC.ID,
							Kind: &kindDep,
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatorRef: &mutatorRefC,
							},
						},
					},
					To: []relationship.SelectorItem{
						{
							ID:   &compB.ID,
							Kind: &kindSvc,
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatedRef: &mutatedRefB,
							},
						},
						{
							ID:   &compD.ID,
							Kind: &kindSvc,
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatedRef: &mutatedRefD,
							},
						},
					},
				},
			},
		},
	}

	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{compA, compB, compC, compD},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	actions := patchMutatorsAction(rel, design)
	if len(actions) != 2 {
		t.Fatalf("expected 2 mutator patch actions across both paired selector items, got %d", len(actions))
	}

	// 1-to-N fan-out: 1 source component mutates multiple target components
	relFanOut := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "non-binding",
		SubType:          "reference",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{
							ID:   &compA.ID,
							Kind: &kindDep,
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatorRef: &mutatorRefA,
							},
						},
					},
					To: []relationship.SelectorItem{
						{
							ID:   &compB.ID,
							Kind: &kindSvc,
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatedRef: &mutatedRefB,
							},
						},
						{
							ID:   &compD.ID,
							Kind: &kindSvc,
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatedRef: &mutatedRefB,
							},
						},
					},
				},
			},
		},
	}
	actionsFanOut := patchMutatorsAction(relFanOut, design)
	if len(actionsFanOut) != 2 {
		t.Fatalf("expected 2 mutator patch actions in 1-to-N fan-out, got %d", len(actionsFanOut))
	}
}

func TestBindingMatchSelectors_MultiItemMatchResolutionAndIDStamping(t *testing.T) {
	fromID := "11111111-1111-1111-1111-111111111111"
	toID := "22222222-2222-2222-2222-222222222222"

	// MatchSelector with multiple MatchSelectorItems in From and To
	mutatorRef := [][]string{{"name"}}
	mutatedRef := [][]string{{"serviceName"}}

	sel := relationship.SelectorItem{
		Match: &relationship.MatchSelector{
			From: &[]relationship.MatchSelectorItem{
				{Kind: "Service"},                          // index 0 has no mutatorRef
				{Kind: "Service", MutatorRef: &mutatorRef}, // index 1 has mutatorRef
			},
			To: &[]relationship.MatchSelectorItem{
				{Kind: "Pod"},                          // index 0 has no mutatedRef
				{Kind: "Pod", MutatedRef: &mutatedRef}, // index 1 has mutatedRef
			},
		},
	}

	// 1. Verify patchBindingSelectorIDsTyped stamps all items without mutating the source template
	patchedSel := patchBindingSelectorIDsTyped(&sel, fromID, toID)
	for i, item := range *patchedSel.Match.From {
		if item.ID == nil || item.ID.String() != fromID {
			t.Fatalf("expected Match.From[%d].ID to be %s, got %v", i, fromID, item.ID)
		}
	}
	for i, item := range *patchedSel.Match.To {
		if item.ID == nil || item.ID.String() != toID {
			t.Fatalf("expected Match.To[%d].ID to be %s, got %v", i, toID, item.ID)
		}
	}
	sel = patchedSel

	// 2. Verify extractMutatorFromMatch finds mutator even at index 1
	comp1 := &component.ComponentDefinition{ID: uuid.FromStringOrNil(fromID)}
	comp2 := &component.ComponentDefinition{ID: uuid.FromStringOrNil(toID)}
	mComp, mPaths := extractMutatorFromMatch(sel.Match, comp1, comp2)
	if mComp != comp1 || len(mPaths) != 1 || mPaths[0][0] != "name" {
		t.Fatalf("extractMutatorFromMatch failed to resolve mutator at index 1: comp=%v, paths=%v", mComp, mPaths)
	}

	// 3. Verify extractMutatedFromMatch finds mutated even at index 1
	mComp2, mPaths2 := extractMutatedFromMatch(sel.Match, comp1, comp2)
	if mComp2 != comp2 || len(mPaths2) != 1 || mPaths2[0][0] != "serviceName" {
		t.Fatalf("extractMutatedFromMatch failed to resolve mutated at index 1: comp=%v, paths=%v", mComp2, mPaths2)
	}
}

func TestBindingMatchFields_MultiSelectorItemPatching(t *testing.T) {
	fromUUID := uuid.Must(uuid.NewV4())
	toUUID1 := uuid.Must(uuid.NewV4())
	toUUID2 := uuid.Must(uuid.NewV4())

	fromComp := &component.ComponentDefinition{
		ID:            fromUUID,
		Component:     component.Component{Kind: "Service"},
		Configuration: map[string]interface{}{"spec": map[string]interface{}{"serviceName": "api-service"}},
	}
	toComp1 := &component.ComponentDefinition{
		ID:            toUUID1,
		Component:     component.Component{Kind: "Deployment"},
		Configuration: map[string]interface{}{"spec": map[string]interface{}{"targetService": "placeholder"}},
	}
	toComp2 := &component.ComponentDefinition{
		ID:            toUUID2,
		Component:     component.Component{Kind: "Deployment"},
		Configuration: map[string]interface{}{"spec": map[string]interface{}{"targetService": "placeholder"}},
	}

	mutatorRef := [][]string{{"configuration", "spec", "serviceName"}}
	mutatedRef := [][]string{{"configuration", "spec", "targetService"}}

	match := &relationship.MatchSelector{
		From: &[]relationship.MatchSelectorItem{
			{ID: &fromUUID, MutatorRef: &mutatorRef},
		},
		To: &[]relationship.MatchSelectorItem{
			{ID: &toUUID1, MutatedRef: &mutatedRef},
			{ID: &toUUID2, MutatedRef: &mutatedRef},
		},
	}

	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "edge",
		SubType:          "binding",
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{ID: &fromUUID, Match: match},
					},
					To: []relationship.SelectorItem{
						{ID: &toUUID1},
						{ID: &toUUID2},
					},
				},
			},
		},
	}

	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{fromComp, toComp1, toComp2},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	actions := patchBindingMatchFields(rel, design)
	if len(actions) != 2 {
		t.Fatalf("expected 2 patch actions (one for each mutated deployment), got %d", len(actions))
	}

	targets := make(map[string]bool)
	for _, act := range actions {
		targets[act.ID] = true
	}
	if !targets[toUUID1.String()] || !targets[toUUID2.String()] {
		t.Fatalf("expected patch actions targeting both deployments (%s, %s), got targets: %v", toUUID1, toUUID2, targets)
	}
}

func TestAliasPolicy_MultiPathResolution(t *testing.T) {
	podUUID := uuid.Must(uuid.NewV4())
	pod := &component.ComponentDefinition{
		ID:        podUUID,
		Component: component.Component{Kind: "Pod"},
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{
				"containers": []interface{}{
					map[string]interface{}{"name": "app-container"},
				},
				"initContainers": []interface{}{
					map[string]interface{}{"name": "init-container"},
				},
			},
		},
	}

	mutatorRef := [][]string{
		{"configuration", "spec", "containers", "_"},
		{"configuration", "spec", "initContainers", "_"},
	}

	relDef := &relationship.RelationshipDefinition{
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "hierarchical",
		SubType:          "alias",
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{
							Kind: &[]string{"Container"}[0],
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatorRef: &mutatorRef,
							},
						},
					},
					To: []relationship.SelectorItem{
						{
							Kind: &[]string{"Pod"}[0],
						},
					},
				},
			},
		},
	}

	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{pod},
		Relationships: []*relationship.RelationshipDefinition{},
	}

	identified := identifyAliasRelationships(pod, relDef, design)
	if len(identified) != 2 {
		t.Fatalf("expected 2 alias relationships identified (one for containers, one for initContainers), got %d", len(identified))
	}
}

func TestFromAndToComponentID_RangingSelectors(t *testing.T) {
	fromUUID := uuid.Must(uuid.NewV4())
	toUUID := uuid.Must(uuid.NewV4())

	// Selector set 0 has empty Allow.From and Allow.To; Selector set 1 has the IDs
	rel := &relationship.RelationshipDefinition{
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{},
					To:   []relationship.SelectorItem{},
				},
			},
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{ID: &fromUUID},
					},
					To: []relationship.SelectorItem{
						{ID: &toUUID},
					},
				},
			},
		},
	}

	if got := fromComponentID(rel); got != fromUUID.String() {
		t.Fatalf("fromComponentID failed to range selectors: want %s, got %s", fromUUID, got)
	}
	if got := toComponentID(rel); got != toUUID.String() {
		t.Fatalf("toComponentID failed to range selectors: want %s, got %s", toUUID, got)
	}
}

// TestIdentifyBindingRelationships_MatchSelectorIDIsolation verifies that when multiple
// binding relationships are identified in a design (e.g. multiple ClusterRoleBindings or Services),
// ID stamping deep-copies the MatchSelector so that subsequent iterations do not mutate the
// MatchSelector IDs of previously identified relationships in-place.
func TestIdentifyBindingRelationships_MatchSelectorIDIsolation(t *testing.T) {
	relDefID := uuid.Must(uuid.NewV4())
	mutatorRef := [][]string{{"configuration", "spec", "roleName"}}
	mutatedRef := [][]string{{"configuration", "spec", "boundRole"}}

	fromKind := "ClusterRole"
	bindingKind := "ClusterRoleBinding"
	toKind := "ServiceAccount"

	relDef := &relationship.RelationshipDefinition{
		ID:               relDefID,
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "edge",
		SubType:          "binding",
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{
							Kind: &fromKind,
							Match: &relationship.MatchSelector{
								From: &[]relationship.MatchSelectorItem{
									{Kind: "self", MutatorRef: &mutatorRef},
								},
								To: &[]relationship.MatchSelectorItem{
									{Kind: bindingKind, MutatedRef: &mutatedRef},
								},
							},
						},
					},
					To: []relationship.SelectorItem{
						{
							Kind: &toKind,
							Match: &relationship.MatchSelector{
								From: &[]relationship.MatchSelectorItem{
									{Kind: bindingKind, MutatorRef: &mutatorRef},
								},
								To: &[]relationship.MatchSelectorItem{
									{Kind: "self", MutatedRef: &mutatedRef},
								},
							},
						},
					},
				},
			},
		},
	}

	// Pair 1
	cr1 := &component.ComponentDefinition{
		ID:        uuid.Must(uuid.NewV4()),
		Component: component.Component{Kind: fromKind},
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{"roleName": "viewer"},
		},
	}
	crb1 := &component.ComponentDefinition{
		ID:        uuid.Must(uuid.NewV4()),
		Component: component.Component{Kind: bindingKind},
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{"boundRole": "viewer", "roleName": "viewer"},
		},
	}
	sa1 := &component.ComponentDefinition{
		ID:        uuid.Must(uuid.NewV4()),
		Component: component.Component{Kind: toKind},
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{"boundRole": "viewer"},
		},
	}

	// Pair 2
	cr2 := &component.ComponentDefinition{
		ID:        uuid.Must(uuid.NewV4()),
		Component: component.Component{Kind: fromKind},
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{"roleName": "admin"},
		},
	}
	crb2 := &component.ComponentDefinition{
		ID:        uuid.Must(uuid.NewV4()),
		Component: component.Component{Kind: bindingKind},
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{"boundRole": "admin", "roleName": "admin"},
		},
	}
	sa2 := &component.ComponentDefinition{
		ID:        uuid.Must(uuid.NewV4()),
		Component: component.Component{Kind: toKind},
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{"boundRole": "admin"},
		},
	}

	design := &pattern.PatternFile{
		Components: []*component.ComponentDefinition{cr1, crb1, sa1, cr2, crb2, sa2},
	}

	identified := identifyBindingRelationships(relDef, design)
	if len(identified) != 2 {
		t.Fatalf("expected 2 identified binding relationships, got %d", len(identified))
	}

	// Find the relationship corresponding to Pair 1
	var rel1, rel2 *relationship.RelationshipDefinition
	for _, rel := range identified {
		fromID := (*rel.Selectors)[0].Allow.From[0].ID
		if fromID != nil && *fromID == cr1.ID {
			rel1 = rel
		} else if fromID != nil && *fromID == cr2.ID {
			rel2 = rel
		}
	}

	if rel1 == nil || rel2 == nil {
		t.Fatalf("could not isolate both distinct identified relationships: rel1=%v, rel2=%v", rel1, rel2)
	}

	// Assert rel1's Match.From and Match.To retain cr1 and crb1 IDs
	rel1FromMatch := (*rel1.Selectors)[0].Allow.From[0].Match
	if rel1FromMatch == nil || rel1FromMatch.From == nil || (*rel1FromMatch.From)[0].ID == nil {
		t.Fatalf("rel1 Match.From is nil or unstamped")
	}
	if *(*rel1FromMatch.From)[0].ID != cr1.ID {
		t.Errorf("rel1 Match.From[0].ID clobbered: want %s (cr1), got %s", cr1.ID, *(*rel1FromMatch.From)[0].ID)
	}
	if *(*rel1FromMatch.To)[0].ID != crb1.ID {
		t.Errorf("rel1 Match.To[0].ID clobbered: want %s (crb1), got %s", crb1.ID, *(*rel1FromMatch.To)[0].ID)
	}

	// Assert rel2's Match.From and Match.To retain cr2 and crb2 IDs
	rel2FromMatch := (*rel2.Selectors)[0].Allow.From[0].Match
	if *(*rel2FromMatch.From)[0].ID != cr2.ID {
		t.Errorf("rel2 Match.From[0].ID invalid: want %s (cr2), got %s", cr2.ID, *(*rel2FromMatch.From)[0].ID)
	}
	if *(*rel2FromMatch.To)[0].ID != crb2.ID {
		t.Errorf("rel2 Match.To[0].ID invalid: want %s (crb2), got %s", crb2.ID, *(*rel2FromMatch.To)[0].ID)
	}
}

func TestCopyMatchSelector_PreservesRefs(t *testing.T) {
	refs := [][]string{
		{"configuration", "spec", "port"},
		{"configuration", "spec", "targetPort"},
	}
	fromID := uuid.Must(uuid.NewV4())
	toID := uuid.Must(uuid.NewV4())
	orig := &relationship.MatchSelector{
		From: &[]relationship.MatchSelectorItem{
			{Kind: "Service", ID: &fromID},
		},
		To: &[]relationship.MatchSelectorItem{
			{Kind: "Pod", ID: &toID},
		},
		Refs: &refs,
	}

	copied := copyMatchSelector(orig)
	if copied == nil {
		t.Fatal("expected non-nil copy")
	}
	if copied.Refs == nil {
		t.Fatal("expected copied Refs to be non-nil")
	}
	if len(*copied.Refs) != len(refs) {
		t.Fatalf("expected %d refs, got %d", len(refs), len(*copied.Refs))
	}
	// Compare each copied reference path with original before mutation
	for i, refPath := range refs {
		copiedPath := (*copied.Refs)[i]
		if len(copiedPath) != len(refPath) {
			t.Fatalf("expected ref[%d] length %d, got %d", i, len(refPath), len(copiedPath))
		}
		for j, elem := range refPath {
			if copiedPath[j] != elem {
				t.Errorf("expected copied.Refs[%d][%d] to be %q, got %q", i, j, elem, copiedPath[j])
			}
		}
	}

	// Verify deep copy isolation
	(*copied.Refs)[0][0] = "mutated"
	if refs[0][0] == "mutated" {
		t.Error("modifying copied Refs affected original refs slice")
	}
}

func TestRelationshipsAreSame_BindingMatchDistinction(t *testing.T) {
	roleID := uuid.Must(uuid.NewV4())
	saID := uuid.Must(uuid.NewV4())
	rb1ID := uuid.Must(uuid.NewV4())
	rb2ID := uuid.Must(uuid.NewV4())
	roleKind := "Role"
	saKind := "ServiceAccount"

	makeBindingRel := func(matchFrom []relationship.MatchSelectorItem, matchTo []relationship.MatchSelectorItem) *relationship.RelationshipDefinition {
		return &relationship.RelationshipDefinition{
			ID:               uuid.Must(uuid.NewV4()),
			Kind:             relationship.RelationshipDefinitionKind("edge"),
			RelationshipType: "binding",
			SubType:          "permission",
			Selectors: &relationship.SelectorSet{
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{
							{
								ID:   &roleID,
								Kind: &roleKind,
								Match: &relationship.MatchSelector{
									From: &matchFrom,
									To:   &matchTo,
								},
							},
						},
						To: []relationship.SelectorItem{
							{
								ID:   &saID,
								Kind: &saKind,
							},
						},
					},
				},
			},
		}
	}

	rel1 := makeBindingRel(
		[]relationship.MatchSelectorItem{{ID: &roleID, Kind: "self"}},
		[]relationship.MatchSelectorItem{{ID: &rb1ID, Kind: "RoleBinding"}},
	)
	rel2 := makeBindingRel(
		[]relationship.MatchSelectorItem{{ID: &roleID, Kind: "self"}},
		[]relationship.MatchSelectorItem{{ID: &rb2ID, Kind: "RoleBinding"}},
	)
	if RelationshipsAreSame(rel1, rel2) {
		t.Fatal("RelationshipsAreSame treated distinct binding Match selectors as identical")
	}

	rel3 := makeBindingRel(
		[]relationship.MatchSelectorItem{{ID: &roleID, Kind: "self"}},
		[]relationship.MatchSelectorItem{{ID: &rb1ID, Kind: "RoleBinding"}},
	)
	if !RelationshipsAreSame(rel1, rel3) {
		t.Fatal("RelationshipsAreSame failed to match identical binding Match selectors")
	}
}

func TestEdgeBindingPolicy_MultipleBindingsSharingFromAndTo(t *testing.T) {
	raw, err := os.ReadFile("../../models/kubernetes/v1.38.0-rc.1/v1.0.0/relationships/edge-binding-permission-homji.json")
	if err != nil {
		t.Fatalf("read binding relationship fixture: %v", err)
	}
	var relDef relationship.RelationshipDefinition
	if err := json.Unmarshal(raw, &relDef); err != nil {
		t.Fatalf("unmarshal binding relationship fixture: %v", err)
	}

	makeComp := func(kind, name string, cfg map[string]any) *component.ComponentDefinition {
		return &component.ComponentDefinition{
			ID:          uuid.Must(uuid.NewV4()),
			DisplayName: name,
			Component:   component.Component{Kind: kind, Version: "v1"},
			ModelReference: modelv1beta1.ModelReference{
				Name:  "kubernetes",
				Model: modelv1beta1.Model{Version: "v1.38.0-rc.1"},
			},
			Configuration: cfg,
		}
	}
	makeBinding := func(name, roleName, saName string) *component.ComponentDefinition {
		return makeComp("RoleBinding", name, map[string]any{
			"metadata": map[string]any{"namespace": "default"},
			"roleRef":  map[string]any{"kind": "Role", "name": roleName},
			"subjects": []any{
				map[string]any{"kind": "ServiceAccount", "name": saName, "namespace": "default"},
			},
		})
	}

	role := makeComp("Role", "role-a", map[string]any{"metadata": map[string]any{"namespace": "default"}})
	sa := makeComp("ServiceAccount", "sa-1", map[string]any{"metadata": map[string]any{"namespace": "default"}})
	rb1 := makeBinding("rb-1", "role-a", "sa-1")
	rb2 := makeBinding("rb-2", "role-a", "sa-1")

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	engine := NewGoEngine(log)

	design := pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "multi-binding-test",
		Components:    []*component.ComponentDefinition{role, sa, rb1},
	}
	resp1, err := engine.EvaluateDesign(context.Background(), design, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("first EvaluateDesign failed: %v", err)
	}
	if len(resp1.Design.Relationships) != 1 {
		t.Fatalf("expected 1 relationship after first binding, got %d", len(resp1.Design.Relationships))
	}

	resp1.Design.Components = append(resp1.Design.Components, rb2)
	resp2, err := engine.EvaluateDesign(context.Background(), resp1.Design, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("second EvaluateDesign failed: %v", err)
	}
	if len(resp2.Design.Relationships) != 2 {
		t.Fatalf("expected 2 relationships after adding second binding sharing (from, to), got %d", len(resp2.Design.Relationships))
	}
	if resp2.Design.Relationships[0].ID == resp2.Design.Relationships[1].ID {
		t.Fatalf("expected distinct relationship IDs for rb-1 and rb-2, got duplicate %s", resp2.Design.Relationships[0].ID)
	}

	// Re-evaluating the same 2-binding design must remain idempotent.
	resp3, err := engine.EvaluateDesign(context.Background(), resp2.Design, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("third EvaluateDesign failed: %v", err)
	}
	if len(resp3.Design.Relationships) != 2 {
		t.Fatalf("expected idempotent 2 relationships on re-evaluation, got %d", len(resp3.Design.Relationships))
	}
}

func TestEdgeBindingHomji_PatchesTopLevelFieldsAndSubjectKind(t *testing.T) {
	matches, err := filepath.Glob("../../models/kubernetes/*/v1.0.0/relationships/edge-binding-permission-homji.json")
	if err != nil || len(matches) == 0 {
		t.Fatalf("glob edge-binding-permission-homji.json: %v (matches=%d)", err, len(matches))
	}
	sort.Strings(matches)
	wantRoleMutated := [][]string{
		{"configuration", "roleRef", "kind"},
		{"configuration", "roleRef", "name"},
	}
	wantSubMutated := [][]string{
		{"configuration", "subjects", "_", "kind"},
		{"configuration", "subjects", "_", "name"},
		{"configuration", "subjects", "_", "namespace"},
	}
	wantSubMutator := [][]string{
		{"component", "kind"},
		{"displayName"},
		{"configuration", "metadata", "namespace"},
	}
	for _, path := range matches {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var rel relationship.RelationshipDefinition
		if err := json.Unmarshal(raw, &rel); err != nil {
			t.Fatalf("unmarshal %s: %v", path, err)
		}
		sel := (*rel.Selectors)[0].Allow
		gotRoleMutated := *(*sel.From[0].Match.To)[0].MutatedRef
		gotSubMutated := *(*sel.To[0].Match.From)[0].MutatedRef
		gotSubMutator := *(*sel.To[0].Match.To)[0].MutatorRef
		if !reflect.DeepEqual(gotRoleMutated, wantRoleMutated) ||
			!reflect.DeepEqual(gotSubMutated, wantSubMutated) ||
			!reflect.DeepEqual(gotSubMutator, wantSubMutator) {
			t.Fatalf("%s: unexpected refs roleMutated=%v subMutated=%v subMutator=%v", path, gotRoleMutated, gotSubMutated, gotSubMutator)
		}
	}

	latestPath := matches[len(matches)-1]
	raw, err := os.ReadFile(latestPath)
	if err != nil {
		t.Fatalf("read %s: %v", latestPath, err)
	}
	var relDef relationship.RelationshipDefinition
	if err := json.Unmarshal(raw, &relDef); err != nil {
		t.Fatalf("unmarshal %s: %v", latestPath, err)
	}
	modelVer := relDef.Model.Model.Version
	makeComp := func(kind, name string, cfg map[string]any) *component.ComponentDefinition {
		return &component.ComponentDefinition{
			ID:             uuid.Must(uuid.NewV4()),
			DisplayName:    name,
			Component:      component.Component{Kind: kind, Version: "v1"},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: modelVer}},
			Configuration:  cfg,
		}
	}
	role := makeComp("Role", "role-a", map[string]any{"metadata": map[string]any{"namespace": "prod"}})
	sa := makeComp("ServiceAccount", "sa-1", map[string]any{"metadata": map[string]any{"namespace": "prod"}})
	rb := makeComp("RoleBinding", "rb-1", map[string]any{"metadata": map[string]any{"namespace": "prod"}})

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	resp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-toplevel-test",
		Components:    []*component.ComponentDefinition{role, sa, rb},
	}, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign failed: %v", err)
	}

	var got map[string]any
	for _, c := range resp.Design.Components {
		if c.ID == rb.ID {
			got = c.Configuration
		}
	}
	if _, hasSpec := got["spec"]; hasSpec {
		t.Fatalf("expected no spec key on RoleBinding, got %+v", got)
	}
	roleRef, _ := got["roleRef"].(map[string]any)
	if roleRef["kind"] != "Role" || roleRef["name"] != "role-a" {
		t.Fatalf("roleRef = %+v, want kind=Role name=role-a", roleRef)
	}
	subjects, _ := got["subjects"].([]any)
	if len(subjects) != 1 {
		t.Fatalf("subjects = %+v, want 1 entry", subjects)
	}
	sub, _ := subjects[0].(map[string]any)
	if sub["kind"] != "ServiceAccount" || sub["name"] != "sa-1" || sub["namespace"] != "prod" {
		t.Fatalf("subjects[0] = %+v, want kind=ServiceAccount name=sa-1 namespace=prod", sub)
	}
}

func TestEdgeBindingHomji_MixedSubjectsAndMultiSACleanup(t *testing.T) {
	matches, err := filepath.Glob("../../models/kubernetes/*/v1.0.0/relationships/edge-binding-permission-homji.json")
	if err != nil || len(matches) == 0 {
		t.Fatalf("glob edge-binding-permission-homji.json: %v (matches=%d)", err, len(matches))
	}
	sort.Strings(matches)
	raw, err := os.ReadFile(matches[len(matches)-1])
	if err != nil {
		t.Fatalf("read binding relationship fixture: %v", err)
	}
	var relDef relationship.RelationshipDefinition
	if err := json.Unmarshal(raw, &relDef); err != nil {
		t.Fatalf("unmarshal binding relationship fixture: %v", err)
	}
	modelVer := relDef.Model.Model.Version
	makeComp := func(kind, name string, cfg map[string]any) *component.ComponentDefinition {
		return &component.ComponentDefinition{
			ID:             uuid.Must(uuid.NewV4()),
			DisplayName:    name,
			Component:      component.Component{Kind: kind, Version: "v1"},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: modelVer}},
			Configuration:  cfg,
		}
	}
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	// Forward mutation: User/alice must stay untouched when ServiceAccount/sa-1 matches index 1.
	role := makeComp("Role", "role-a", map[string]any{"metadata": map[string]any{"namespace": "prod"}})
	sa1 := makeComp("ServiceAccount", "sa-1", map[string]any{"metadata": map[string]any{"namespace": "prod"}})
	rbMixed := makeComp("RoleBinding", "rb-mixed", map[string]any{
		"metadata": map[string]any{"namespace": "prod"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{"kind": "User", "name": "alice"},
			map[string]any{"kind": "ServiceAccount", "name": "sa-1", "namespace": "prod"},
		},
	})
	resp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-mixed-subjects",
		Components:    []*component.ComponentDefinition{role, sa1, rbMixed},
	}, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign failed: %v", err)
	}
	var gotSubjects []any
	for _, c := range resp.Design.Components {
		if c.ID == rbMixed.ID {
			gotSubjects, _ = c.Configuration["subjects"].([]any)
		}
	}
	if len(gotSubjects) != 2 {
		t.Fatalf("subjects len = %d, want 2: %+v", len(gotSubjects), gotSubjects)
	}
	first, _ := gotSubjects[0].(map[string]any)
	second, _ := gotSubjects[1].(map[string]any)
	if first["kind"] != "User" || first["name"] != "alice" || second["kind"] != "ServiceAccount" || second["name"] != "sa-1" || second["namespace"] != "prod" {
		t.Fatalf("mixed subjects corrupted: %+v", gotSubjects)
	}

	// Cleanup: deleting the sa-1 relationship must leave ServiceAccount/sa-2 completely intact.
	rbTwo := makeComp("RoleBinding", "rb-two", map[string]any{
		"metadata": map[string]any{"namespace": "prod"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": "sa-1", "namespace": "prod"},
			map[string]any{"kind": "ServiceAccount", "name": "sa-2", "namespace": "prod"},
		},
	})
	delRel := deepCopyRelDef(&relDef)
	setRelStatus(delRel, StatusDeleted)
	roleKind, saKind := "Role", "ServiceAccount"
	f0 := &(*delRel.Selectors)[0].Allow.From[0]
	t0 := &(*delRel.Selectors)[0].Allow.To[0]
	f0.ID, f0.Kind, (*f0.Match.From)[0].ID, (*f0.Match.To)[0].ID = &role.ID, &roleKind, &role.ID, &rbTwo.ID
	t0.ID, t0.Kind, (*t0.Match.From)[0].ID, (*t0.Match.To)[0].ID = &sa1.ID, &saKind, &rbTwo.ID, &sa1.ID

	design := &pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-cleanup",
		Components:    []*component.ComponentDefinition{role, sa1, rbTwo},
		Relationships: []*relationship.RelationshipDefinition{delRel},
	}
	actions := patchBindingMatchFields(delRel, design)
	updated, errs := applyActionsToDesign(design, actions)
	if len(errs) > 0 {
		t.Fatalf("applyActionsToDesign errors: %v", errs)
	}
	var after []any
	for _, c := range updated.Components {
		if c.ID == rbTwo.ID {
			after, _ = c.Configuration["subjects"].([]any)
		}
	}
	if len(after) != 2 {
		t.Fatalf("subjects len after cleanup = %d, want 2: %+v", len(after), after)
	}
	sa1After, _ := after[0].(map[string]any)
	sa2After, _ := after[1].(map[string]any)
	if sa2After["kind"] != "ServiceAccount" || sa2After["name"] != "sa-2" || sa2After["namespace"] != "prod" {
		t.Fatalf("unrelated sa-2 corrupted during cleanup: %+v", after)
	}
	if sa1After["name"] == "sa-1" {
		t.Fatalf("deleted sa-1 name was not cleaned up: %+v", after)
	}

	// Same-name ServiceAccounts across namespaces: identification must match kind/name/namespace on the same element.
	roleA := makeComp("Role", "role-a", map[string]any{"metadata": map[string]any{"namespace": "a"}})
	saSameA := makeComp("ServiceAccount", "same", map[string]any{"metadata": map[string]any{"namespace": "a"}})
	rbTwoNS := makeComp("RoleBinding", "rb-two-ns", map[string]any{
		"metadata": map[string]any{"namespace": "a"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": "same", "namespace": "a"},
			map[string]any{"kind": "ServiceAccount", "name": "same", "namespace": "b"},
		},
	})
	nsResp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-same-name-multi-ns",
		Components:    []*component.ComponentDefinition{roleA, saSameA, rbTwoNS},
	}, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign same-name multi-ns failed: %v", err)
	}
	if len(nsResp.Design.Relationships) != 1 {
		t.Fatalf("expected 1 relationship for same/a, got %d", len(nsResp.Design.Relationships))
	}

	// Legacy RoleBinding subject omitting namespace must be completed in place (not duplicated) and cleaned up on delete.
	rbLegacy := makeComp("RoleBinding", "rb-legacy", map[string]any{
		"metadata": map[string]any{"namespace": "prod"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": "sa-1"},
			map[string]any{"kind": "ServiceAccount", "name": "sa-1", "namespace": "dev"},
		},
	})
	legResp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-legacy-subject",
		Components:    []*component.ComponentDefinition{role, sa1, rbLegacy},
	}, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign legacy failed: %v", err)
	}
	var legSubjects []any
	for _, c := range legResp.Design.Components {
		if c.ID == rbLegacy.ID {
			legSubjects, _ = c.Configuration["subjects"].([]any)
		}
	}
	if len(legSubjects) != 2 {
		t.Fatalf("legacy subjects len = %d, want 2 (in-place completion): %+v", len(legSubjects), legSubjects)
	}
	legFirst, _ := legSubjects[0].(map[string]any)
	legSecond, _ := legSubjects[1].(map[string]any)
	if legFirst["namespace"] != "prod" || legSecond["namespace"] != "dev" {
		t.Fatalf("legacy subjects mismatch: %+v", legSubjects)
	}

	// Reverse cleanup on legacy omitted-namespace subject must clean index 0 and leave dev index 1 intact.
	rbLegacyDel := makeComp("RoleBinding", "rb-legacy-del", map[string]any{
		"metadata": map[string]any{"namespace": "prod"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": "sa-1"},
			map[string]any{"kind": "ServiceAccount", "name": "sa-1", "namespace": "dev"},
		},
	})
	delLeg := deepCopyRelDef(&relDef)
	setRelStatus(delLeg, StatusDeleted)
	df0, dt0 := &(*delLeg.Selectors)[0].Allow.From[0], &(*delLeg.Selectors)[0].Allow.To[0]
	df0.ID, df0.Kind, (*df0.Match.From)[0].ID, (*df0.Match.To)[0].ID = &role.ID, &roleKind, &role.ID, &rbLegacyDel.ID
	dt0.ID, dt0.Kind, (*dt0.Match.From)[0].ID, (*dt0.Match.To)[0].ID = &sa1.ID, &saKind, &rbLegacyDel.ID, &sa1.ID
	legDesign := &pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-legacy-del",
		Components:    []*component.ComponentDefinition{role, sa1, rbLegacyDel},
		Relationships: []*relationship.RelationshipDefinition{delLeg},
	}
	legUpd, legErrs := applyActionsToDesign(legDesign, patchBindingMatchFields(delLeg, legDesign))
	if len(legErrs) > 0 {
		t.Fatalf("legacy cleanup errors: %v", legErrs)
	}
	var legAfter []any
	for _, c := range legUpd.Components {
		if c.ID == rbLegacyDel.ID {
			legAfter, _ = c.Configuration["subjects"].([]any)
		}
	}
	l0, _ := legAfter[0].(map[string]any)
	l1, _ := legAfter[1].(map[string]any)
	if l0["name"] == "sa-1" || l1["kind"] != "ServiceAccount" || l1["name"] != "sa-1" || l1["namespace"] != "dev" {
		t.Fatalf("legacy cleanup corrupted subjects: %+v", legAfter)
	}

	// Legacy prod RoleBinding omitting subject namespace must NOT identify sa-1 in dev or append a dev subject.
	sa1Dev := makeComp("ServiceAccount", "sa-1", map[string]any{"metadata": map[string]any{"namespace": "dev"}})
	rbLegacyForeign := makeComp("RoleBinding", "rb-legacy-foreign", map[string]any{
		"metadata": map[string]any{"namespace": "prod"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": "sa-1"},
		},
	})
	forResp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-legacy-foreign-ns",
		Components:    []*component.ComponentDefinition{role, sa1Dev, rbLegacyForeign},
	}, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign legacy foreign ns failed: %v", err)
	}
	if len(forResp.Design.Relationships) != 0 {
		t.Fatalf("legacy prod binding matched dev SA: got %d relationships", len(forResp.Design.Relationships))
	}
	for _, c := range forResp.Design.Components {
		if c.ID == rbLegacyForeign.ID {
			if subs, _ := c.Configuration["subjects"].([]any); len(subs) != 1 {
				t.Fatalf("legacy prod binding grew subjects for dev SA: %+v", subs)
			}
		}
	}

	// Empty-string subject namespace behaves like omission on delete cleanup.
	rbEmptyNSDel := makeComp("RoleBinding", "rb-empty-ns-del", map[string]any{
		"metadata": map[string]any{"namespace": "prod"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": "sa-1", "namespace": ""},
			map[string]any{"kind": "ServiceAccount", "name": "sa-1", "namespace": "dev"},
		},
	})
	delEmpty := deepCopyRelDef(&relDef)
	setRelStatus(delEmpty, StatusDeleted)
	df0, dt0 = &(*delEmpty.Selectors)[0].Allow.From[0], &(*delEmpty.Selectors)[0].Allow.To[0]
	df0.ID, df0.Kind, (*df0.Match.From)[0].ID, (*df0.Match.To)[0].ID = &role.ID, &roleKind, &role.ID, &rbEmptyNSDel.ID
	dt0.ID, dt0.Kind, (*dt0.Match.From)[0].ID, (*dt0.Match.To)[0].ID = &sa1.ID, &saKind, &rbEmptyNSDel.ID, &sa1.ID
	emptyDesign := &pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-empty-ns-del",
		Components:    []*component.ComponentDefinition{role, sa1, rbEmptyNSDel},
		Relationships: []*relationship.RelationshipDefinition{delEmpty},
	}
	emptyUpd, emptyErrs := applyActionsToDesign(emptyDesign, patchBindingMatchFields(delEmpty, emptyDesign))
	if len(emptyErrs) > 0 {
		t.Fatalf("empty-ns cleanup errors: %v", emptyErrs)
	}
	var emptyAfter []any
	for _, c := range emptyUpd.Components {
		if c.ID == rbEmptyNSDel.ID {
			emptyAfter, _ = c.Configuration["subjects"].([]any)
		}
	}
	e0, _ := emptyAfter[0].(map[string]any)
	e1, _ := emptyAfter[1].(map[string]any)
	if e0["name"] == "sa-1" || e1["kind"] != "ServiceAccount" || e1["name"] != "sa-1" || e1["namespace"] != "dev" {
		t.Fatalf("empty-ns cleanup corrupted subjects: %+v", emptyAfter)
	}

	// Empty slot before a non-matching subject must not be treated as a matching binding during discovery.
	rbEmptySlot := makeComp("RoleBinding", "rb-empty-slot", map[string]any{
		"metadata": map[string]any{"namespace": "prod"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{},
			map[string]any{"kind": "User", "name": "alice"},
		},
	})
	slotResp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-empty-slot",
		Components:    []*component.ComponentDefinition{role, sa1, rbEmptySlot},
	}, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign empty slot failed: %v", err)
	}
	if len(slotResp.Design.Relationships) != 0 {
		t.Fatalf("empty slot falsely matched sa-1: got %d relationships", len(slotResp.Design.Relationships))
	}

	// #27325 (1): ServiceAccount omitting metadata.namespace defaults to "default" in discovery, forward match, and reverse cleanup.
	roleDef := makeComp("Role", "role-a", map[string]any{"metadata": map[string]any{"namespace": "default"}})
	saNoNS := makeComp("ServiceAccount", "sa-def", map[string]any{"metadata": map[string]any{}})
	rbDef := makeComp("RoleBinding", "rb-def", map[string]any{
		"metadata": map[string]any{"namespace": "default"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": "sa-def", "namespace": "default"},
			map[string]any{"kind": "ServiceAccount", "name": "sa-def", "namespace": "dev"},
		},
	})
	defResp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-sa-no-ns",
		Components:    []*component.ComponentDefinition{roleDef, saNoNS, rbDef},
	}, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign sa without namespace failed: %v", err)
	}
	if len(defResp.Design.Relationships) != 1 {
		t.Fatalf("sa without namespace relationships = %d, want 1", len(defResp.Design.Relationships))
	}
	for _, c := range defResp.Design.Components {
		if c.ID == rbDef.ID {
			if subs, _ := c.Configuration["subjects"].([]any); len(subs) != 2 {
				t.Fatalf("sa without namespace appended duplicate subject: %+v", subs)
			}
		}
	}
	delDef := deepCopyRelDef(&relDef)
	setRelStatus(delDef, StatusDeleted)
	df0, dt0 = &(*delDef.Selectors)[0].Allow.From[0], &(*delDef.Selectors)[0].Allow.To[0]
	df0.ID, df0.Kind, (*df0.Match.From)[0].ID, (*df0.Match.To)[0].ID = &roleDef.ID, &roleKind, &roleDef.ID, &rbDef.ID
	dt0.ID, dt0.Kind, (*dt0.Match.From)[0].ID, (*dt0.Match.To)[0].ID = &saNoNS.ID, &saKind, &rbDef.ID, &saNoNS.ID
	defDesign := &pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-sa-no-ns-del",
		Components:    []*component.ComponentDefinition{roleDef, saNoNS, rbDef},
		Relationships: []*relationship.RelationshipDefinition{delDef},
	}
	defUpd, defErrs := applyActionsToDesign(defDesign, patchBindingMatchFields(delDef, defDesign))
	if len(defErrs) > 0 {
		t.Fatalf("sa without namespace cleanup errors: %v", defErrs)
	}
	for _, c := range defUpd.Components {
		if c.ID == rbDef.ID {
			subs, _ := c.Configuration["subjects"].([]any)
			s0, _ := subs[0].(map[string]any)
			s1, _ := subs[1].(map[string]any)
			if s0["name"] == "sa-def" || s0["namespace"] == "default" || s1["name"] != "sa-def" || s1["namespace"] != "dev" {
				t.Fatalf("sa without namespace cleanup wrong: %+v", subs)
			}
		}
	}

	// #27325 (2): Forward mutation completes compatible partial subjects in place; reverse cleanup stays strict.
	for _, tc := range []struct {
		name    string
		subject map[string]any
	}{
		{"missing kind", map[string]any{"name": "sa-1", "namespace": "prod"}},
		{"missing name", map[string]any{"kind": "ServiceAccount", "namespace": "prod"}},
	} {
		t.Run("partial/"+tc.name, func(t *testing.T) {
			rbPartial := makeComp("RoleBinding", "rb-partial", map[string]any{
				"metadata": map[string]any{"namespace": "prod"},
				"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
				"subjects": []any{tc.subject},
			})
			pResp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
				SchemaVersion: "designs.meshery.io/v1beta1",
				Name:          "homji-partial",
				Components:    []*component.ComponentDefinition{role, sa1, rbPartial},
			}, []*relationship.RelationshipDefinition{&relDef})
			if err != nil {
				t.Fatalf("EvaluateDesign partial failed: %v", err)
			}
			found := false
			for _, c := range pResp.Design.Components {
				if c.ID == rbPartial.ID {
					found = true
					subs, _ := c.Configuration["subjects"].([]any)
					if len(subs) != 1 {
						t.Fatalf("partial subject len = %d, want 1: %+v", len(subs), subs)
					}
					s0, _ := subs[0].(map[string]any)
					if s0["kind"] != "ServiceAccount" || s0["name"] != "sa-1" || s0["namespace"] != "prod" {
						t.Fatalf("partial subject not completed: %+v", s0)
					}
				}
			}
			if !found {
				t.Fatalf("RoleBinding %s missing from EvaluateDesign response", rbPartial.ID)
			}
			rbPartialDel := makeComp("RoleBinding", "rb-partial-del", map[string]any{
				"metadata": map[string]any{"namespace": "prod"},
				"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
				"subjects": []any{tc.subject},
			})
			delP := deepCopyRelDef(&relDef)
			setRelStatus(delP, StatusDeleted)
			pdf0, pdt0 := &(*delP.Selectors)[0].Allow.From[0], &(*delP.Selectors)[0].Allow.To[0]
			pdf0.ID, pdf0.Kind, (*pdf0.Match.From)[0].ID, (*pdf0.Match.To)[0].ID = &role.ID, &roleKind, &role.ID, &rbPartialDel.ID
			pdt0.ID, pdt0.Kind, (*pdt0.Match.From)[0].ID, (*pdt0.Match.To)[0].ID = &sa1.ID, &saKind, &rbPartialDel.ID, &sa1.ID
			pDelDesign := &pattern.PatternFile{
				SchemaVersion: "designs.meshery.io/v1beta1",
				Name:          "homji-partial-del",
				Components:    []*component.ComponentDefinition{role, sa1, rbPartialDel},
				Relationships: []*relationship.RelationshipDefinition{delP},
			}
			for _, act := range patchBindingMatchFields(delP, pDelDesign) {
				if len(act.UpdatePath) > 1 && act.UpdatePath[1] == "subjects" {
					t.Fatalf("reverse cleanup should stay strict on partial subject, got %+v", act)
				}
			}
		})
	}

	// #27325 (3): Multi-valued wildcard mutators preserve every tuple during reverse cleanup.
	src := makeComp("Source", "src", map[string]any{
		"entries": []any{
			map[string]any{"kind": "A", "name": "a"},
			map[string]any{"kind": "B", "name": "b"},
		},
	})
	dst := makeComp("Dest", "dst", map[string]any{
		"entries": []any{
			map[string]any{"kind": "A", "name": "a"},
			map[string]any{"kind": "B", "name": "b"},
			map[string]any{"kind": "C", "name": "c"},
			map[string]any{"kind": "A", "name": "b"},
		},
	})
	targets := pairedWildcardTargets(
		[][]string{
			{"configuration", "entries", "_", "kind"},
			{"configuration", "entries", "_", "name"},
		},
		[][]string{
			{"configuration", "entries", "_", "kind"},
			{"configuration", "entries", "_", "name"},
		},
		2, src, dst, &pattern.PatternFile{Components: []*component.ComponentDefinition{src, dst}}, true,
	)
	if !reflect.DeepEqual(targets[0], []int{0, 1}) || !reflect.DeepEqual(targets[1], []int{0, 1}) {
		t.Fatalf("multi-valued wildcard reverse targets = %+v, want [0 1] for both fields", targets)
	}

	// #27330 review: defaulted ServiceAccount namespace also cleans up on non-subject destinations (e.g. configuration.metadata.namespace).
	saEmptyNS := makeComp("ServiceAccount", "sa-empty", map[string]any{"metadata": map[string]any{"namespace": ""}})
	dstDefault := makeComp("ConfigMap", "cm-default", map[string]any{"metadata": map[string]any{"namespace": "default"}})
	dstProd := makeComp("ConfigMap", "cm-prod", map[string]any{"metadata": map[string]any{"namespace": "prod"}})
	nsPath := []string{"configuration", "metadata", "namespace"}
	nonSubjDel := func(dstComp *component.ComponentDefinition) []PolicyAction {
		rel := &relationship.RelationshipDefinition{
			Selectors: &relationship.SelectorSet{{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{
						ID:   &saEmptyNS.ID,
						Kind: &saKind,
						Match: &relationship.MatchSelector{
							From: &[]relationship.MatchSelectorItem{{ID: &saEmptyNS.ID, MutatorRef: &[][]string{nsPath}}},
							To:   &[]relationship.MatchSelectorItem{{ID: &dstComp.ID, MutatedRef: &[][]string{nsPath}}},
						},
					}},
					To: []relationship.SelectorItem{{ID: &dstComp.ID}},
				},
			}},
		}
		setRelStatus(rel, StatusDeleted)
		design := &pattern.PatternFile{
			Components:    []*component.ComponentDefinition{saEmptyNS, dstComp},
			Relationships: []*relationship.RelationshipDefinition{rel},
		}
		return patchBindingMatchFields(rel, design)
	}
	if acts := nonSubjDel(dstDefault); len(acts) != 1 || !reflect.DeepEqual(acts[0].UpdatePath, nsPath) {
		t.Fatalf("non-subject defaulted namespace cleanup = %+v, want 1 action on %v", acts, nsPath)
	}
	if acts := nonSubjDel(dstProd); len(acts) != 0 {
		t.Fatalf("non-subject mismatched namespace should not clean up, got %+v", acts)
	}

	// #27330 review (1): Unequal-length mutator paths (blank metadata.namespace len 1 vs tags._.tag len 2)
	// must not reuse vals[0] ("default") to match the second wildcard value ("zzz").
	saUnequal := makeComp("ServiceAccount", "sa-unequal", map[string]any{
		"metadata": map[string]any{"namespace": ""},
		"tags": []any{
			map[string]any{"tag": "aaa"},
			map[string]any{"tag": "zzz"},
		},
	})
	dstUnequal := makeComp("Dest", "dst-unequal", map[string]any{
		"entries": []any{
			map[string]any{"ns": "default", "tag": "zzz"},
		},
	})
	uneqTargets := pairedWildcardTargets(
		[][]string{
			{"configuration", "metadata", "namespace"},
			{"configuration", "tags", "_", "tag"},
		},
		[][]string{
			{"configuration", "entries", "_", "ns"},
			{"configuration", "entries", "_", "tag"},
		},
		2, saUnequal, dstUnequal, &pattern.PatternFile{Components: []*component.ComponentDefinition{saUnequal, dstUnequal}}, true,
	)
	if len(uneqTargets[0]) != 0 || len(uneqTargets[1]) != 0 {
		t.Fatalf("unequal-length mutators synthesized phantom reverse tuple: %+v", uneqTargets)
	}

	// #27330 review (fixed-index): namespace-less ServiceAccount must not match a prod RoleBinding subject with omitted/blank namespace.
	rbFixedIdx := makeComp("RoleBinding", "rb-fixed-idx", map[string]any{
		"metadata": map[string]any{"namespace": "prod"},
		"subjects": []any{map[string]any{"kind": "ServiceAccount", "name": "sa-nil-ns"}},
	})
	saNilNSFixed := makeComp("ServiceAccount", "sa-nil-ns", map[string]any{"metadata": map[string]any{}})
	fixedSel := relationship.SelectorItem{
		ID:   &saNilNSFixed.ID,
		Kind: &saKind,
		Match: &relationship.MatchSelector{
			From: &[]relationship.MatchSelectorItem{{ID: &saNilNSFixed.ID, MutatorRef: &[][]string{nsPath}}},
			To:   &[]relationship.MatchSelectorItem{{ID: &rbFixedIdx.ID, MutatedRef: &[][]string{{"configuration", "subjects", "0", "namespace"}}}},
		},
	}
	if isValidBindingTyped(saNilNSFixed, rbFixedIdx, fixedSel, &pattern.PatternFile{Components: []*component.ComponentDefinition{saNilNSFixed, rbFixedIdx}}) {
		t.Fatal("fixed-index subject comparison should inherit RoleBinding prod namespace and reject namespace-less ServiceAccount")
	}

	// #27330 review (2): Namespace-less ServiceAccount still matches a blank non-subject destination in isValidBinding.
	saNilNS := makeComp("ServiceAccount", "sa-nil-ns", map[string]any{"metadata": map[string]any{}})
	dstBlankNS := makeComp("ConfigMap", "cm-blank", map[string]any{"metadata": map[string]any{"namespace": ""}})
	blankSel := relationship.SelectorItem{
		ID:   &saNilNS.ID,
		Kind: &saKind,
		Match: &relationship.MatchSelector{
			From: &[]relationship.MatchSelectorItem{{ID: &saNilNS.ID, MutatorRef: &[][]string{nsPath}}},
			To:   &[]relationship.MatchSelectorItem{{ID: &dstBlankNS.ID, MutatedRef: &[][]string{nsPath}}},
		},
	}
	if !isValidBindingTyped(saNilNS, dstBlankNS, blankSel, &pattern.PatternFile{Components: []*component.ComponentDefinition{saNilNS, dstBlankNS}}) {
		t.Fatal("namespace-less ServiceAccount should accept blank non-subject destination namespace")
	}

	// #27330 catalog feedback: cleanup leaving subjects[].name == "" must refill index 0 instead of appending.
	rbClearedName := makeComp("RoleBinding", "rb-cleared-name", map[string]any{
		"metadata": map[string]any{"namespace": "prod"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": "", "namespace": "prod"},
		},
	})
	clearedTargets := pairedWildcardTargets(
		[][]string{
			{"component", "kind"},
			{"displayName"},
			{"configuration", "metadata", "namespace"},
		},
		[][]string{
			{"configuration", "subjects", "_", "kind"},
			{"configuration", "subjects", "_", "name"},
			{"configuration", "subjects", "_", "namespace"},
		},
		3, sa1, rbClearedName, &pattern.PatternFile{Components: []*component.ComponentDefinition{sa1, rbClearedName}}, false,
	)
	if !reflect.DeepEqual(clearedTargets[0], []int{0}) || !reflect.DeepEqual(clearedTargets[1], []int{0}) || !reflect.DeepEqual(clearedTargets[2], []int{0}) {
		t.Fatalf("cleared subject name should refill index 0, got %+v", clearedTargets)
	}
	clearedResp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-cleared-name-eval",
		Components:    []*component.ComponentDefinition{role, sa1, rbClearedName},
	}, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign cleared subject name failed: %v", err)
	}
	if len(clearedResp.Design.Relationships) != 1 {
		t.Fatalf("cleared subject name relationships = %d, want 1", len(clearedResp.Design.Relationships))
	}
	foundCleared := false
	for _, c := range clearedResp.Design.Components {
		if c.ID == rbClearedName.ID {
			foundCleared = true
			subs, _ := c.Configuration["subjects"].([]any)
			if len(subs) != 1 {
				t.Fatalf("cleared subject name len = %d, want 1: %+v", len(subs), subs)
			}
			s0, _ := subs[0].(map[string]any)
			if s0["kind"] != "ServiceAccount" || s0["name"] != "sa-1" || s0["namespace"] != "prod" {
				t.Fatalf("cleared subject name not refilled: %+v", s0)
			}
		}
	}
	if !foundCleared {
		t.Fatalf("RoleBinding %s missing from cleared-name EvaluateDesign response", rbClearedName.ID)
	}
	rbClearedWrongNS := makeComp("RoleBinding", "rb-cleared-wrong-ns", map[string]any{
		"metadata": map[string]any{"namespace": "prod"},
		"roleRef":  map[string]any{"kind": "Role", "name": "role-a"},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": "", "namespace": "dev"},
		},
	})
	wrongNSResp, err := NewGoEngine(log).EvaluateDesign(context.Background(), pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "homji-cleared-wrong-ns",
		Components:    []*component.ComponentDefinition{role, sa1, rbClearedWrongNS},
	}, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign cleared wrong ns failed: %v", err)
	}
	if len(wrongNSResp.Design.Relationships) != 0 {
		t.Fatalf("cleared subject name in wrong namespace matched: got %d relationships", len(wrongNSResp.Design.Relationships))
	}
	saExplicitNS := makeComp("ServiceAccount", "sa-exp-ns", map[string]any{"metadata": map[string]any{"namespace": "prod"}})
	expSel := relationship.SelectorItem{
		ID:   &saExplicitNS.ID,
		Kind: &saKind,
		Match: &relationship.MatchSelector{
			From: &[]relationship.MatchSelectorItem{{ID: &saExplicitNS.ID, MutatorRef: &[][]string{nsPath}}},
			To:   &[]relationship.MatchSelectorItem{{ID: &dstBlankNS.ID, MutatedRef: &[][]string{nsPath}}},
		},
	}
	if isValidBindingTyped(saExplicitNS, dstBlankNS, expSel, &pattern.PatternFile{Components: []*component.ComponentDefinition{saExplicitNS, dstBlankNS}}) {
		t.Fatal("explicit ServiceAccount namespace must still reject blank non-subject destination namespace")
	}
}

func TestRelationshipsAreSame_NilVsEmptyMatchSelector(t *testing.T) {
	fromID := uuid.Must(uuid.NewV4())
	toID := uuid.Must(uuid.NewV4())
	fromKind := "PersistentVolumeClaim"
	toKind := "Deployment"

	makeRel := func(match *relationship.MatchSelector) *relationship.RelationshipDefinition {
		return &relationship.RelationshipDefinition{
			ID:               uuid.Must(uuid.NewV4()),
			Kind:             relationship.RelationshipDefinitionKind("edge"),
			RelationshipType: "non-binding",
			SubType:          "reference",
			Selectors: &relationship.SelectorSet{
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{{ID: &fromID, Kind: &fromKind, Match: match}},
						To:   []relationship.SelectorItem{{ID: &toID, Kind: &toKind, Match: match}},
					},
				},
			},
		}
	}

	emptyMatch := &relationship.MatchSelector{}
	emptySlicesMatch := &relationship.MatchSelector{
		From: &[]relationship.MatchSelectorItem{},
		To:   &[]relationship.MatchSelectorItem{},
		Refs: &[][]string{},
	}
	nonEmptyFromMatch := &relationship.MatchSelector{
		From: &[]relationship.MatchSelectorItem{{ID: &fromID, Kind: "self"}},
	}
	nonEmptyRefsMatch := &relationship.MatchSelector{
		Refs: &[][]string{{"configuration", "metadata", "labels"}},
	}

	relNil := makeRel(nil)
	relEmpty := makeRel(emptyMatch)
	relEmptySlices := makeRel(emptySlicesMatch)

	if !RelationshipsAreSame(relNil, relEmpty) || !RelationshipsAreSame(relEmpty, relNil) {
		t.Fatal("RelationshipsAreSame treated nil MatchSelector and empty MatchSelector{} as unequal")
	}
	if !RelationshipsAreSame(relNil, relEmptySlices) || !RelationshipsAreSame(relEmptySlices, relNil) {
		t.Fatal("RelationshipsAreSame treated nil MatchSelector and empty MatchSelector slices as unequal")
	}
	if RelationshipsAreSame(relNil, makeRel(nonEmptyFromMatch)) {
		t.Fatal("RelationshipsAreSame treated nil MatchSelector and non-empty From MatchSelector as equal")
	}
	if RelationshipsAreSame(relNil, makeRel(nonEmptyRefsMatch)) {
		t.Fatal("RelationshipsAreSame treated nil MatchSelector and non-empty Refs MatchSelector as equal")
	}

	itemNilRef := &relationship.MatchSelector{
		From: &[]relationship.MatchSelectorItem{{ID: &fromID, Kind: "self", MutatedRef: nil}},
	}
	itemEmptyRef := &relationship.MatchSelector{
		From: &[]relationship.MatchSelectorItem{{ID: &fromID, Kind: "self", MutatedRef: &relationship.MutatedRef{}}},
	}
	if !RelationshipsAreSame(makeRel(itemNilRef), makeRel(itemEmptyRef)) {
		t.Fatal("RelationshipsAreSame treated nil and empty MatchSelectorItem.MutatedRef as unequal")
	}
}

func TestEdgeNonBindingPolicy_NilMatchAgainstEmptyMatchDefinition(t *testing.T) {
	raw, err := os.ReadFile("../../models/kubernetes/v1.38.0-rc.1/v1.0.0/relationships/deployment-to-pvc-reference.json")
	if err != nil {
		t.Fatalf("read reference relationship fixture: %v", err)
	}
	var relDef relationship.RelationshipDefinition
	if err := json.Unmarshal(raw, &relDef); err != nil {
		t.Fatalf("unmarshal reference relationship fixture: %v", err)
	}

	pvc := &component.ComponentDefinition{
		ID:          uuid.Must(uuid.NewV4()),
		DisplayName: "data-pvc",
		Component:   component.Component{Kind: "PersistentVolumeClaim", Version: "v1"},
		ModelReference: modelv1beta1.ModelReference{
			Name:  "kubernetes",
			Model: modelv1beta1.Model{Version: "v1.38.0-rc.1"},
		},
	}
	deploy := &component.ComponentDefinition{
		ID:          uuid.Must(uuid.NewV4()),
		DisplayName: "web-deploy",
		Component:   component.Component{Kind: "Deployment", Version: "apps/v1"},
		ModelReference: modelv1beta1.ModelReference{
			Name:  "kubernetes",
			Model: modelv1beta1.Model{Version: "v1.38.0-rc.1"},
		},
		Configuration: map[string]any{
			"spec": map[string]any{
				"template": map[string]any{
					"spec": map[string]any{
						"volumes": []any{
							map[string]any{
								"name":                  "vol",
								"persistentVolumeClaim": map[string]any{"claimName": "data-pvc"},
							},
						},
					},
				},
			},
		},
	}

	defSelectors := (*relDef.Selectors)[0]
	existingFrom := defSelectors.Allow.From[0]
	existingFrom.ID = &pvc.ID
	existingFrom.Match = nil
	existingTo := defSelectors.Allow.To[0]
	existingTo.ID = &deploy.ID
	existingTo.Match = nil

	approved := relationship.Approved
	existingRel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relDef.Kind,
		RelationshipType: relDef.RelationshipType,
		SubType:          relDef.SubType,
		Status:           &approved,
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{existingFrom},
					To:   []relationship.SelectorItem{existingTo},
				},
			},
		},
	}

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	engine := NewGoEngine(log)

	design := pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "nil-match-dedup-test",
		Components:    []*component.ComponentDefinition{pvc, deploy},
		Relationships: []*relationship.RelationshipDefinition{existingRel},
	}
	resp, err := engine.EvaluateDesign(context.Background(), design, []*relationship.RelationshipDefinition{&relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign failed: %v", err)
	}
	if len(resp.Design.Relationships) != 1 {
		t.Fatalf("expected existing Match==nil relationship to match definition with match:{}, got %d relationships", len(resp.Design.Relationships))
	}
}

func TestRelationshipsAreSame_MatchStrategyMatrixDistinction(t *testing.T) {
	fromID := uuid.Must(uuid.NewV4())
	toID := uuid.Must(uuid.NewV4())
	fromKind := "ConfigMap"
	toKind := "Deployment"

	makeRel := func(matrix *[][]string) *relationship.RelationshipDefinition {
		return &relationship.RelationshipDefinition{
			ID:               uuid.Must(uuid.NewV4()),
			Kind:             relationship.RelationshipDefinitionKind("edge"),
			RelationshipType: "non-binding",
			SubType:          "mount",
			Selectors: &relationship.SelectorSet{
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{
							{
								ID:                  &fromID,
								Kind:                &fromKind,
								MatchStrategyMatrix: matrix,
							},
						},
						To: []relationship.SelectorItem{
							{
								ID:   &toID,
								Kind: &toKind,
							},
						},
					},
				},
			},
		}
	}

	matrixA := [][]string{{"equals"}}
	matrixB := [][]string{{"not_in"}}
	matrixEmpty := [][]string{}

	relA := makeRel(&matrixA)
	relB := makeRel(&matrixB)
	if RelationshipsAreSame(relA, relB) {
		t.Fatal("RelationshipsAreSame treated distinct MatchStrategyMatrix values as identical")
	}

	relACopy := makeRel(&[][]string{{"equals"}})
	if !RelationshipsAreSame(relA, relACopy) {
		t.Fatal("RelationshipsAreSame failed to match identical MatchStrategyMatrix values")
	}

	relNil := makeRel(nil)
	relEmpty := makeRel(&matrixEmpty)
	if !RelationshipsAreSame(relNil, relEmpty) {
		t.Fatal("RelationshipsAreSame should treat nil and empty MatchStrategyMatrix equally")
	}
}

func makeMatchComp(name, kind, ns, regKind string) *component.ComponentDefinition {
	comp := newTestComponent(name, kind)
	comp.ModelReference.Registrant.Kind = regKind
	comp.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{
			"name":      name,
			"namespace": ns,
		},
	}
	return comp
}

func TestEdgeNonBindingAndWalletPoliciesEnforceSelectorSetDeny(t *testing.T) {
	mutatorRef := [][]string{{"configuration", "metadata", "namespace"}}
	mutatedRef := [][]string{{"configuration", "metadata", "namespace"}}

	svc := makeMatchComp("svc-1", "Service", "default", "github")
	pod := makeMatchComp("pod-1", "Pod", "default", "github")
	cm := makeMatchComp("cm-1", "ConfigMap", "default", "github")
	deploy := makeMatchComp("deploy-1", "Deployment", "default", "github")
	design := &pattern.PatternFile{
		Components: []*component.ComponentDefinition{svc, pod, cm, deploy},
	}

	makeSel := func(kind string, patch *relationship.RelationshipDefinitionSelectorsPatch) relationship.SelectorItem {
		k := kind
		return relationship.SelectorItem{
			Kind: &k,
			Model: &modelv1beta1.ModelReference{
				Name:       "kubernetes",
				Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
			},
			RelationshipDefinitionSelectorsPatch: patch,
		}
	}

	fromPatch := &relationship.RelationshipDefinitionSelectorsPatch{MutatorRef: &mutatorRef}
	toPatch := &relationship.RelationshipDefinitionSelectorsPatch{MutatedRef: &mutatedRef}

	policies := []struct {
		name    string
		policy  RelationshipPolicy
		kind    relationship.RelationshipDefinitionKind
		relType string
		subType string
	}{
		{
			name:    "EdgeNonBindingPolicy",
			policy:  &EdgeNonBindingPolicy{},
			kind:    relationship.RelationshipDefinitionKind("edge"),
			relType: "non-binding",
		},
		{
			name:    "HierarchicalWalletPolicy",
			policy:  &HierarchicalWalletPolicy{},
			kind:    relationship.RelationshipDefinitionKind("hierarchical"),
			relType: "parent",
			subType: "wallet",
		},
	}

	for _, tc := range policies {
		t.Run(tc.name+"/deny_blocks_pod_allows_configmap_and_deployment", func(t *testing.T) {
			relDef := &relationship.RelationshipDefinition{
				ID:               uuid.Must(uuid.NewV4()),
				Kind:             tc.kind,
				RelationshipType: tc.relType,
				SubType:          tc.subType,
				Selectors: &relationship.SelectorSet{
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{makeSel("Service", fromPatch)},
							To:   []relationship.SelectorItem{makeSel("*", toPatch)},
						},
						Deny: &relationship.Selector{
							From: []relationship.SelectorItem{makeSel("Service", nil)},
							To:   []relationship.SelectorItem{makeSel("Pod", nil)},
						},
					},
				},
			}

			got := tc.policy.IdentifyRelationship(relDef, design)
			if len(got) != 2 {
				t.Fatalf("expected 2 relationships (Service->ConfigMap, Service->Deployment), got %d", len(got))
			}
			for _, rel := range got {
				if toComponentID(rel) == pod.ID.String() {
					t.Fatalf("denied Pod target should not be identified")
				}
			}
		})

		t.Run(tc.name+"/deny_scoped_to_owning_selector_set", func(t *testing.T) {
			relDef := &relationship.RelationshipDefinition{
				ID:               uuid.Must(uuid.NewV4()),
				Kind:             tc.kind,
				RelationshipType: tc.relType,
				SubType:          tc.subType,
				Selectors: &relationship.SelectorSet{
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{makeSel("Service", fromPatch)},
							To:   []relationship.SelectorItem{makeSel("*", toPatch)},
						},
						Deny: &relationship.Selector{
							From: []relationship.SelectorItem{makeSel("Service", nil)},
							To:   []relationship.SelectorItem{makeSel("Pod", nil)},
						},
					},
					{
						Allow: relationship.Selector{
							From: []relationship.SelectorItem{makeSel("Service", fromPatch)},
							To:   []relationship.SelectorItem{makeSel("Pod", toPatch)},
						},
					},
				},
			}

			got := tc.policy.IdentifyRelationship(relDef, design)
			hasPod := false
			for _, rel := range got {
				if fromComponentID(rel) == svc.ID.String() && toComponentID(rel) == pod.ID.String() {
					hasPod = true
				}
			}
			if !hasPod {
				t.Fatalf("expected Service->Pod to be identified via selectors[1] despite selectors[0].deny")
			}
		})
	}
}

func TestHierarchicalParentChildPolicy_DenyScopedPerSelectorSet(t *testing.T) {
	mutatorRef := [][]string{{"configuration", "metadata", "namespace"}}
	mutatedRef := [][]string{{"configuration", "metadata", "namespace"}}

	svc := makeMatchComp("svc-1", "Service", "default", "github")
	pod := makeMatchComp("pod-1", "Pod", "default", "github")
	deploy := makeMatchComp("deploy-1", "Deployment", "default", "github")
	design := &pattern.PatternFile{
		Components: []*component.ComponentDefinition{svc, pod, deploy},
	}

	makeSel := func(kind string, patch *relationship.RelationshipDefinitionSelectorsPatch) relationship.SelectorItem {
		k := kind
		return relationship.SelectorItem{
			Kind: &k,
			Model: &modelv1beta1.ModelReference{
				Name:       "kubernetes",
				Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
			},
			RelationshipDefinitionSelectorsPatch: patch,
		}
	}

	fromPatch := &relationship.RelationshipDefinitionSelectorsPatch{MutatorRef: &mutatorRef}
	toPatch := &relationship.RelationshipDefinitionSelectorsPatch{MutatedRef: &mutatedRef}
	policy := &HierarchicalParentChildPolicy{}

	t.Run("later selector set allow is not blocked by earlier selector set deny", func(t *testing.T) {
		relDef := &relationship.RelationshipDefinition{
			ID:               uuid.Must(uuid.NewV4()),
			Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
			RelationshipType: "parent",
			SubType:          "inventory",
			Selectors: &relationship.SelectorSet{
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{makeSel("Service", fromPatch)},
						To:   []relationship.SelectorItem{makeSel("*", toPatch)},
					},
					Deny: &relationship.Selector{
						From: []relationship.SelectorItem{makeSel("Service", nil)},
						To:   []relationship.SelectorItem{makeSel("Pod", nil)},
					},
				},
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{makeSel("Service", fromPatch)},
						To:   []relationship.SelectorItem{makeSel("Pod", toPatch)},
					},
				},
			},
		}

		got := policy.IdentifyRelationship(relDef, design)
		hasPod := false
		hasDeploy := false
		for _, rel := range got {
			if fromComponentID(rel) == svc.ID.String() && toComponentID(rel) == pod.ID.String() {
				hasPod = true
			}
			if fromComponentID(rel) == svc.ID.String() && toComponentID(rel) == deploy.ID.String() {
				hasDeploy = true
			}
		}
		if !hasPod || !hasDeploy {
			t.Fatalf("expected both Service->Pod and Service->Deployment to be approved, got hasPod=%v hasDeploy=%v (len=%d)", hasPod, hasDeploy, len(got))
		}
	})

	t.Run("single selector set deny still blocks matching pair", func(t *testing.T) {
		relDef := &relationship.RelationshipDefinition{
			ID:               uuid.Must(uuid.NewV4()),
			Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
			RelationshipType: "parent",
			SubType:          "inventory",
			Selectors: &relationship.SelectorSet{
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{makeSel("Service", fromPatch)},
						To:   []relationship.SelectorItem{makeSel("*", toPatch)},
					},
					Deny: &relationship.Selector{
						From: []relationship.SelectorItem{makeSel("Service", nil)},
						To:   []relationship.SelectorItem{makeSel("Pod", nil)},
					},
				},
			},
		}

		got := policy.IdentifyRelationship(relDef, design)
		if len(got) != 1 || toComponentID(got[0]) != deploy.ID.String() {
			t.Fatalf("expected only Service->Deployment, got %d relationships", len(got))
		}
	})
}

func TestIsRelationshipDenied_KindAndRegistrant(t *testing.T) {
	svcGithub := makeMatchComp("svc", "Service", "default", "github")
	podGithub := makeMatchComp("pod", "Pod", "default", "github")
	deployGithub := makeMatchComp("deploy", "Deployment", "default", "github")
	podArtifacthub := makeMatchComp("pod-ah", "Pod", "default", "artifacthub")
	podNoReg := makeMatchComp("pod-noreg", "Pod", "default", "")
	podModelFallback := newTestComponent("pod-model", "Pod")
	podModelFallback.ModelReference = modelv1beta1.ModelReference{}
	podModelFallback.Model = &modelv1beta1.ModelDefinition{
		Name:       "kubernetes",
		Registrant: connectionv1beta1.Connection{Kind: "github"},
	}

	makeDeny := func(fromKind, toKind, toRegKind string) *relationship.Selector {
		return &relationship.Selector{
			From: []relationship.SelectorItem{
				{Kind: strPtr(fromKind), Model: &modelv1beta1.ModelReference{Name: "kubernetes"}},
			},
			To: []relationship.SelectorItem{
				{
					Kind: strPtr(toKind),
					Model: &modelv1beta1.ModelReference{
						Name:       "kubernetes",
						Registrant: modelv1beta1.RegistrantReference{Kind: toRegKind},
					},
				},
			},
		}
	}

	omittedKindDeny := &relationship.Selector{
		From: []relationship.SelectorItem{
			{
				Model: &modelv1beta1.ModelReference{
					Name:       "kubernetes",
					Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
				},
			},
		},
		To: []relationship.SelectorItem{
			{
				Model: &modelv1beta1.ModelReference{
					Name:       "kubernetes",
					Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
				},
			},
		},
	}

	tests := []struct {
		name     string
		from     *component.ComponentDefinition
		to       *component.ComponentDefinition
		deny     *relationship.Selector
		expected bool
	}{
		{
			name:     "exact kind and matching registrant denied",
			from:     svcGithub,
			to:       podGithub,
			deny:     makeDeny("Service", "Pod", "github"),
			expected: true,
		},
		{
			name:     "non-matching kind not denied",
			from:     svcGithub,
			to:       deployGithub,
			deny:     makeDeny("Service", "Pod", "github"),
			expected: false,
		},
		{
			name:     "wildcard kind matches Deployment",
			from:     svcGithub,
			to:       deployGithub,
			deny:     makeDeny("Service", "*", "github"),
			expected: true,
		},
		{
			name:     "omitted kind matches on model and registrant",
			from:     svcGithub,
			to:       podGithub,
			deny:     omittedKindDeny,
			expected: true,
		},
		{
			name:     "omitted kind does not deny when registrant differs",
			from:     svcGithub,
			to:       podArtifacthub,
			deny:     omittedKindDeny,
			expected: false,
		},
		{
			name:     "different registrant kind not denied",
			from:     svcGithub,
			to:       podArtifacthub,
			deny:     makeDeny("Service", "Pod", "github"),
			expected: false,
		},
		{
			name:     "missing component registrant not denied when deny specifies registrant",
			from:     svcGithub,
			to:       podNoReg,
			deny:     makeDeny("Service", "Pod", "github"),
			expected: false,
		},
		{
			name:     "model fallback registrant matches",
			from:     svcGithub,
			to:       podModelFallback,
			deny:     makeDeny("Service", "Pod", "github"),
			expected: true,
		},
		{
			name:     "wildcard registrant matches any registrant",
			from:     svcGithub,
			to:       podArtifacthub,
			deny:     makeDeny("Service", "Pod", "*"),
			expected: true,
		},
		{
			name:     "unspecified deny registrant ignores component registrant",
			from:     svcGithub,
			to:       podArtifacthub,
			deny:     makeDeny("Service", "Pod", ""),
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isRelationshipDenied(tt.from, tt.to, tt.deny); got != tt.expected {
				t.Errorf("isRelationshipDenied() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestFeasibleRelationshipSelectorBetween_UsesIsRelationshipDenied(t *testing.T) {
	svcGithub := makeMatchComp("svc", "Service", "default", "github")
	podGithub := makeMatchComp("pod", "Pod", "default", "github")
	deployGithub := makeMatchComp("deploy", "Deployment", "default", "github")
	podArtifacthub := makeMatchComp("pod-ah", "Pod", "default", "artifacthub")

	rel := &relationship.RelationshipDefinition{
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{Kind: strPtr("Service"), Model: &modelv1beta1.ModelReference{Name: "kubernetes"}},
					},
					To: []relationship.SelectorItem{
						{Kind: strPtr("*"), Model: &modelv1beta1.ModelReference{Name: "kubernetes"}},
					},
				},
				Deny: &relationship.Selector{
					From: []relationship.SelectorItem{
						{
							Kind: strPtr("Service"),
							Model: &modelv1beta1.ModelReference{
								Name:       "kubernetes",
								Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
							},
						},
					},
					To: []relationship.SelectorItem{
						{
							Kind: strPtr("Pod"),
							Model: &modelv1beta1.ModelReference{
								Name:       "kubernetes",
								Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
							},
						},
					},
				},
			},
		},
	}

	if ss := feasibleRelationshipSelectorBetween(svcGithub, podGithub, rel); ss != nil {
		t.Errorf("expected Service(github)->Pod(github) to be denied, got %+v", ss)
	}
	if ss := feasibleRelationshipSelectorBetween(svcGithub, deployGithub, rel); ss == nil {
		t.Errorf("expected Service(github)->Deployment(github) to be feasible (not blocked by deny.to.kind=Pod)")
	}
	if ss := feasibleRelationshipSelectorBetween(svcGithub, podArtifacthub, rel); ss == nil {
		t.Errorf("expected Service(github)->Pod(artifacthub) to be feasible (not blocked by deny registrant=github)")
	}

	omittedKindRel := &relationship.RelationshipDefinition{
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{Kind: strPtr("Service"), Model: &modelv1beta1.ModelReference{Name: "kubernetes"}},
					},
					To: []relationship.SelectorItem{
						{Kind: strPtr("*"), Model: &modelv1beta1.ModelReference{Name: "kubernetes"}},
					},
				},
				Deny: &relationship.Selector{
					From: []relationship.SelectorItem{
						{
							Model: &modelv1beta1.ModelReference{
								Name:       "kubernetes",
								Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
							},
						},
					},
					To: []relationship.SelectorItem{
						{
							Model: &modelv1beta1.ModelReference{
								Name:       "kubernetes",
								Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
							},
						},
					},
				},
			},
		},
	}

	if ss := feasibleRelationshipSelectorBetween(svcGithub, podGithub, omittedKindRel); ss != nil {
		t.Errorf("expected Service(github)->Pod(github) to be denied when deny omits kind, got %+v", ss)
	}
	if ss := feasibleRelationshipSelectorBetween(svcGithub, podArtifacthub, omittedKindRel); ss == nil {
		t.Errorf("expected Service(github)->Pod(artifacthub) to be feasible when deny omits kind for registrant=github")
	}
}

func TestGoEngineEvaluateDesign_PopulatesModelReferenceRegistrantAndAppliesDeny(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("logger.New() failed: %v", err)
	}

	makeModelOnlyComp := func(name, kind, regKind string) *component.ComponentDefinition {
		comp := newTestComponent(name, kind)
		comp.ModelReference = modelv1beta1.ModelReference{}
		comp.Model = &modelv1beta1.ModelDefinition{
			Name:       "kubernetes",
			Registrant: connectionv1beta1.Connection{Kind: regKind},
		}
		comp.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{
				"name":      name,
				"namespace": "default",
			},
		}
		return comp
	}

	svcGithub := makeModelOnlyComp("svc-gh", "Service", "github")
	podGithub := makeModelOnlyComp("pod-gh", "Pod", "github")
	podArtifacthub := makeModelOnlyComp("pod-ah", "Pod", "artifacthub")
	podExistingRef := makeModelOnlyComp("pod-existing", "Pod", "github")
	podExistingRef.ModelReference = modelv1beta1.ModelReference{
		Name:       "kubernetes",
		Registrant: modelv1beta1.RegistrantReference{Kind: "artifacthub"},
	}

	mutatorRef := [][]string{{"configuration", "metadata", "namespace"}}
	mutatedRef := [][]string{{"configuration", "metadata", "namespace"}}
	fromPatch := &relationship.RelationshipDefinitionSelectorsPatch{MutatorRef: &mutatorRef}
	toPatch := &relationship.RelationshipDefinitionSelectorsPatch{MutatedRef: &mutatedRef}

	relDef := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "non-binding",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{
							Kind:                                 strPtr("Service"),
							Model:                                &modelv1beta1.ModelReference{Name: "kubernetes"},
							RelationshipDefinitionSelectorsPatch: fromPatch,
						},
					},
					To: []relationship.SelectorItem{
						{
							Kind:                                 strPtr("Pod"),
							Model:                                &modelv1beta1.ModelReference{Name: "kubernetes"},
							RelationshipDefinitionSelectorsPatch: toPatch,
						},
					},
				},
				Deny: &relationship.Selector{
					From: []relationship.SelectorItem{
						{
							Kind: strPtr("Service"),
							Model: &modelv1beta1.ModelReference{
								Name:       "kubernetes",
								Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
							},
						},
					},
					To: []relationship.SelectorItem{
						{
							Kind: strPtr("Pod"),
							Model: &modelv1beta1.ModelReference{
								Name:       "kubernetes",
								Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
							},
						},
					},
				},
			},
		},
	}

	design := pattern.PatternFile{
		Components: []*component.ComponentDefinition{svcGithub, podGithub, podArtifacthub, podExistingRef},
	}

	resp, err := NewGoEngine(log).EvaluateDesign(context.Background(), design, []*relationship.RelationshipDefinition{relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign() failed: %v", err)
	}

	wantRegByID := map[uuid.UUID]string{
		svcGithub.ID:      "github",
		podGithub.ID:      "github",
		podArtifacthub.ID: "artifacthub",
		podExistingRef.ID: "artifacthub",
	}
	if len(resp.Design.Components) != len(wantRegByID) {
		t.Fatalf("expected %d components in response design, got %d", len(wantRegByID), len(resp.Design.Components))
	}
	for _, comp := range resp.Design.Components {
		wantReg, ok := wantRegByID[comp.ID]
		if !ok {
			continue
		}
		if comp.ModelReference.Registrant.Kind != wantReg {
			t.Errorf("component %s ModelReference.Registrant.Kind = %q, want %q", comp.DisplayName, comp.ModelReference.Registrant.Kind, wantReg)
		}
	}

	identifiedTo := make(map[string]bool)
	for _, rel := range resp.Design.Relationships {
		if fromComponentID(rel) == svcGithub.ID.String() {
			identifiedTo[toComponentID(rel)] = true
		}
	}
	if identifiedTo[podGithub.ID.String()] {
		t.Errorf("expected Service(github)->Pod(github) to be denied during EvaluateDesign")
	}
	if !identifiedTo[podArtifacthub.ID.String()] {
		t.Errorf("expected Service(github)->Pod(artifacthub) to be identified during EvaluateDesign")
	}
	if !identifiedTo[podExistingRef.ID.String()] {
		t.Errorf("expected Service(github)->Pod(existing ModelReference=artifacthub) to be identified during EvaluateDesign")
	}
}
func TestCertManagerComponentsMatchIssuerDefaults(t *testing.T) {
	issuer := newTestComponent("issuer", "Issuer")
	issuer.ModelReference.Name = "cert-manager"
	issuer.Metadata.IsNamespaced = true

	certificate := newTestComponent("certificate", "Certificate")
	certificate.ModelReference.Name = "cert-manager"
	certificate.Metadata.IsNamespaced = true
	certificate.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team-a"},
		"spec": map[string]interface{}{
			"issuerRef": map[string]interface{}{
				"name": "issuer",
			},
		},
	}
	issuer.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team-a"},
	}

	relDef := &relationship.RelationshipDefinition{
		Model: modelv1beta1.ModelReference{Name: "cert-manager"},
	}
	design := &pattern.PatternFile{
		Components: []*component.ComponentDefinition{issuer, certificate},
	}

	if !certManagerComponentsMatch(issuer, certificate, relDef, design) {
		t.Fatal("Issuer should match Certificate when group and kind are omitted")
	}
	issuerRef := certificate.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{})

	issuerRef["group"] = ""
	issuerRef["kind"] = ""

	if !certManagerComponentsMatch(issuer, certificate, relDef, design) {
		t.Fatal("Issuer should match when issuerRef group and kind are empty")
	}

	delete(issuerRef, "group")
	delete(issuerRef, "kind")
	certificate.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{})["group"] = "example.com"

	if certManagerComponentsMatch(issuer, certificate, relDef, design) {
		t.Fatal("Issuer must not match when issuerRef.group is not cert-manager.io")
	}

	delete(certificate.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{}), "group")

	clusterIssuer := newTestComponent("cluster-issuer", "ClusterIssuer")
	clusterIssuer.ModelReference.Name = "cert-manager"
	clusterIssuer.Metadata.IsNamespaced = false
	if certManagerComponentsMatch(clusterIssuer, certificate, relDef, design) {
		t.Fatal("ClusterIssuer must not match when issuerRef.kind defaults to Issuer")
	}
	certificate.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{})["kind"] = "ClusterIssuer"

	if !certManagerComponentsMatch(clusterIssuer, certificate, relDef, design) {
		t.Fatal("ClusterIssuer should match when explicitly referenced")
	}
}

func TestCertManagerComponentsMatchNamespace(t *testing.T) {
	issuer := newTestComponent("issuer", "Issuer")
	issuer.Metadata.IsNamespaced = true
	issuer.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team-a"},
	}

	certificate := newTestComponent("certificate", "Certificate")
	certificate.Metadata.IsNamespaced = true
	certificate.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team-b"},
		"spec": map[string]interface{}{
			"issuerRef": map[string]interface{}{
				"kind": "Issuer",
			},
		},
	}

	relDef := &relationship.RelationshipDefinition{
		Model: modelv1beta1.ModelReference{Name: "cert-manager"},
	}
	design := &pattern.PatternFile{
		Components: []*component.ComponentDefinition{issuer, certificate},
	}
	if certManagerComponentsMatch(issuer, certificate, relDef, design) {
		t.Fatal("namespaced components in different namespaces must not match")
	}

	// Verify the namespace check fails independently even when issuerRef.kind is omitted.
	delete(certificate.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{}), "kind")
	if certManagerComponentsMatch(issuer, certificate, relDef, design) {
		t.Fatal("namespaced components in different namespaces must not match when issuerRef.kind is omitted")
	}

	clusterIssuer := newTestComponent("cluster-issuer", "ClusterIssuer")
	clusterIssuer.Metadata.IsNamespaced = false

	certificate.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{})["kind"] = "ClusterIssuer"

	if !certManagerComponentsMatch(clusterIssuer, certificate, relDef, design) {
		t.Fatal("ClusterIssuer should not be restricted by Certificate namespace")
	}
}
func TestCertManagerComponentsMatchDefaultNamespace(t *testing.T) {
	testCases := []struct {
		name          string
		fromNamespace interface{}
		toNamespace   interface{}
	}{
		{
			name:          "missing and default namespace",
			fromNamespace: nil,
			toNamespace:   "default",
		},
		{
			name:          "both namespaces missing",
			fromNamespace: nil,
			toNamespace:   nil,
		},
		{
			name:          "empty and default namespace",
			fromNamespace: "",
			toNamespace:   "default",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			issuer := newTestComponent("issuer", "Issuer")
			issuer.Metadata.IsNamespaced = true
			issuer.Configuration = map[string]interface{}{
				"metadata": map[string]interface{}{"namespace": tc.fromNamespace},
			}

			certificate := newTestComponent("certificate", "Certificate")
			certificate.Metadata.IsNamespaced = true
			certificate.Configuration = map[string]interface{}{
				"metadata": map[string]interface{}{"namespace": tc.toNamespace},
				"spec": map[string]interface{}{
					"issuerRef": map[string]interface{}{"kind": "Issuer"},
				},
			}

			relDef := &relationship.RelationshipDefinition{
				Model: modelv1beta1.ModelReference{Name: "cert-manager"},
			}
			design := &pattern.PatternFile{
				Components: []*component.ComponentDefinition{issuer, certificate},
			}

			if !certManagerComponentsMatch(issuer, certificate, relDef, design) {
				t.Fatal("missing or empty namespace should be treated as default")
			}
		})
	}
}
func TestCertManagerComponentsMatchMalformedNamespace(t *testing.T) {
	testCases := []struct {
		name          string
		fromNamespace interface{}
		toNamespace   interface{}
	}{
		{
			name:          "object namespaces",
			fromNamespace: map[string]interface{}{"name": "team-a"},
			toNamespace:   map[string]interface{}{"name": "team-a"},
		},
		{
			name:          "array namespaces",
			fromNamespace: []interface{}{"team-a"},
			toNamespace:   []interface{}{"team-a"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			issuer := newTestComponent("issuer", "Issuer")
			issuer.Metadata.IsNamespaced = true
			issuer.Configuration = map[string]interface{}{
				"metadata": map[string]interface{}{"namespace": tc.fromNamespace},
			}

			certificate := newTestComponent("certificate", "Certificate")
			certificate.Metadata.IsNamespaced = true
			certificate.Configuration = map[string]interface{}{
				"metadata": map[string]interface{}{"namespace": tc.toNamespace},
			}

			relDef := &relationship.RelationshipDefinition{
				Model: modelv1beta1.ModelReference{Name: "cert-manager"},
			}

			design := &pattern.PatternFile{
				Components: []*component.ComponentDefinition{issuer, certificate},
			}

			if certManagerComponentsMatch(issuer, certificate, relDef, design) {
				t.Fatal("components with malformed namespace values must not match")
			}
		})
	}
}
func TestCertManagerCertificateIngressNamespaceMatch(t *testing.T) {
	certificate := newTestComponent("certificate", "Certificate")
	certificate.Metadata.IsNamespaced = true
	certificate.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team-a"},
	}

	ingress := newTestComponent("ingress", "Ingress")
	ingress.Metadata.IsNamespaced = true
	ingress.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team-b"},
	}

	relDef := &relationship.RelationshipDefinition{
		Model: modelv1beta1.ModelReference{Name: "cert-manager"},
	}
	design := &pattern.PatternFile{
		Components: []*component.ComponentDefinition{certificate, ingress},
	}

	if certManagerComponentsMatch(certificate, ingress, relDef, design) {
		t.Fatal("Certificate and Ingress in different namespaces must not match")
	}

	ingress.Configuration["metadata"].(map[string]interface{})["namespace"] = "team-a"

	if !certManagerComponentsMatch(certificate, ingress, relDef, design) {
		t.Fatal("Certificate and Ingress in the same namespace should match")
	}
}

func TestCertManagerComponentsMatchReverseDirectionAndMalformedIssuerRef(t *testing.T) {
	issuer := newTestComponent("issuer", "Issuer")
	issuer.ModelReference.Name = "cert-manager"
	issuer.Metadata.IsNamespaced = true
	issuer.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team-a"},
	}

	certificate := newTestComponent("certificate", "Certificate")
	certificate.ModelReference.Name = "cert-manager"
	certificate.Metadata.IsNamespaced = true
	certificate.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"namespace": "team-a"},
		"spec": map[string]interface{}{
			"issuerRef": map[string]interface{}{
				"name":  "issuer",
				"group": "example.com",
			},
		},
	}

	relDef := &relationship.RelationshipDefinition{
		Model: modelv1beta1.ModelReference{Name: "cert-manager"},
	}
	design := &pattern.PatternFile{
		Components: []*component.ComponentDefinition{issuer, certificate},
	}

	if certManagerComponentsMatch(certificate, issuer, relDef, design) {
		t.Fatal("reverse-direction Certificate->Issuer must still reject non-cert-manager group")
	}

	issuerRef := certificate.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{})
	issuerRef["group"] = map[string]interface{}{"bad": true}
	if certManagerComponentsMatch(issuer, certificate, relDef, design) {
		t.Fatal("malformed issuerRef.group must not match or panic")
	}

	delete(issuerRef, "group")
	issuerRef["kind"] = []interface{}{"Issuer"}
	if certManagerComponentsMatch(issuer, certificate, relDef, design) {
		t.Fatal("malformed issuerRef.kind must not match or panic")
	}
}

func loadShippedCertManagerRelationship(t *testing.T, filename string) *relationship.RelationshipDefinition {
	t.Helper()
	path := filepath.Join(
		repoRoot(t),
		"models",
		"cert-manager",
		"v1.21.1",
		"v1.0.0",
		"relationships",
		filename,
	)
	relDef, err := loadRelationshipDefinition(path)
	if err != nil {
		t.Fatalf("load %s: %v", filename, err)
	}
	return relDef
}

func TestCertManagerEvaluateDesignIssuerDiscoveryAndEditPreservation(t *testing.T) {
	issuerRelDef := loadShippedCertManagerRelationship(t, "edge-non-binding-reference-certificate-issuerref.json")
	ingressRelDef := loadShippedCertManagerRelationship(t, "edge-non-binding-reference-certificate-ingress-tls.json")

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	engine := NewGoEngine(log)

	makeCert := func(ns string, issuerRef map[string]interface{}) *component.ComponentDefinition {
		cert := newTestComponent("cert", "Certificate")
		cert.ModelReference.Name = "cert-manager"
		cert.Metadata.IsNamespaced = true
		cert.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": ns},
			"spec": map[string]interface{}{
				"issuerRef":  issuerRef,
				"secretName": "tls-secret",
			},
		}
		return cert
	}

	t.Run("omitted and empty issuerRef kind match Issuer but not ClusterIssuer", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			issuerRef map[string]interface{}
		}{
			{
				name:      "omitted group and kind",
				issuerRef: map[string]interface{}{"name": "shared-name"},
			},
			{
				name:      "empty group and kind",
				issuerRef: map[string]interface{}{"name": "shared-name", "group": "", "kind": ""},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				issuer := newTestComponent("shared-name", "Issuer")
				issuer.ModelReference.Name = "cert-manager"
				issuer.Metadata.IsNamespaced = true
				issuer.Configuration = map[string]interface{}{
					"metadata": map[string]interface{}{"namespace": "team-a"},
				}

				clusterIssuer := newTestComponent("shared-name", "ClusterIssuer")
				clusterIssuer.ModelReference.Name = "cert-manager"
				clusterIssuer.Metadata.IsNamespaced = false

				cert := makeCert("team-a", tc.issuerRef)

				resp, err := engine.EvaluateDesign(
					context.Background(),
					pattern.PatternFile{Components: []*component.ComponentDefinition{issuer, clusterIssuer, cert}},
					[]*relationship.RelationshipDefinition{issuerRelDef},
				)
				if err != nil {
					t.Fatalf("EvaluateDesign failed: %v", err)
				}
				if len(resp.Design.Relationships) != 1 {
					t.Fatalf("expected 1 relationship (Issuer->Certificate), got %d", len(resp.Design.Relationships))
				}
				if got := fromComponentID(resp.Design.Relationships[0]); got != issuer.ID.String() {
					t.Fatalf("matched from ID = %s, want Issuer %s", got, issuer.ID.String())
				}
			})
		}
	})

	t.Run("non-cert-manager issuerRef.group is rejected", func(t *testing.T) {
		issuer := newTestComponent("my-issuer", "Issuer")
		issuer.ModelReference.Name = "cert-manager"
		issuer.Metadata.IsNamespaced = true
		issuer.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": "team-a"},
		}
		cert := makeCert("team-a", map[string]interface{}{
			"name":  "my-issuer",
			"group": "custom.example.com",
		})

		resp, err := engine.EvaluateDesign(
			context.Background(),
			pattern.PatternFile{Components: []*component.ComponentDefinition{issuer, cert}},
			[]*relationship.RelationshipDefinition{issuerRelDef},
		)
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 0 {
			t.Fatalf("expected 0 relationships for custom issuerRef.group, got %d", len(resp.Design.Relationships))
		}
	})

	t.Run("editing explicit issuerRef.kind to ClusterIssuer removes stale relationship and preserves edit", func(t *testing.T) {
		issuer := newTestComponent("shared-issuer", "Issuer")
		issuer.ModelReference.Name = "cert-manager"
		issuer.Metadata.IsNamespaced = true
		issuer.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": "team-a"},
		}
		clusterIssuer := newTestComponent("shared-issuer", "ClusterIssuer")
		clusterIssuer.ModelReference.Name = "cert-manager"
		clusterIssuer.Metadata.IsNamespaced = false

		cert := makeCert("team-a", map[string]interface{}{
			"name": "shared-issuer",
		})

		initialResp, err := engine.EvaluateDesign(
			context.Background(),
			pattern.PatternFile{Components: []*component.ComponentDefinition{issuer, cert}},
			[]*relationship.RelationshipDefinition{issuerRelDef},
		)
		if err != nil {
			t.Fatalf("initial EvaluateDesign failed: %v", err)
		}
		if len(initialResp.Design.Relationships) != 1 {
			t.Fatalf("expected 1 initial relationship, got %d", len(initialResp.Design.Relationships))
		}

		// User edits Certificate to reference a ClusterIssuer explicitly (with ClusterIssuer absent, then present).
		editedDesign := initialResp.Design
		editedCert := componentByID(&editedDesign, cert.ID)
		editedCert.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{})["kind"] = "ClusterIssuer"

		afterEditNoCluster, err := engine.EvaluateDesign(
			context.Background(),
			editedDesign,
			[]*relationship.RelationshipDefinition{issuerRelDef},
		)
		if err != nil {
			t.Fatalf("EvaluateDesign after edit failed: %v", err)
		}
		if len(afterEditNoCluster.Design.Relationships) != 0 {
			t.Fatalf("expected stale Issuer relationship to be removed, got %d", len(afterEditNoCluster.Design.Relationships))
		}
		finalCertNoCluster := componentByID(&afterEditNoCluster.Design, cert.ID)
		refNoCluster := finalCertNoCluster.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{})
		if refNoCluster["kind"] != "ClusterIssuer" {
			t.Fatalf("issuerRef.kind = %v, want ClusterIssuer preserved", refNoCluster["kind"])
		}
		if refNoCluster["name"] != "shared-issuer" {
			t.Fatalf("issuerRef.name = %v, want shared-issuer preserved", refNoCluster["name"])
		}

		// Re-evaluating with ClusterIssuer present binds the Certificate to ClusterIssuer cleanly.
		editedDesign.Components = append(editedDesign.Components, clusterIssuer)
		afterEditWithCluster, err := engine.EvaluateDesign(
			context.Background(),
			editedDesign,
			[]*relationship.RelationshipDefinition{issuerRelDef},
		)
		if err != nil {
			t.Fatalf("EvaluateDesign with ClusterIssuer failed: %v", err)
		}
		if len(afterEditWithCluster.Design.Relationships) != 1 {
			for i, r := range afterEditWithCluster.Design.Relationships {
				t.Logf("rel[%d]: id=%s status=%s from=%s to=%s", i, r.ID, getRelStatus(r), fromComponentID(r), toComponentID(r))
			}
			t.Fatalf("expected 1 ClusterIssuer relationship, got %d", len(afterEditWithCluster.Design.Relationships))
		}
		if got := fromComponentID(afterEditWithCluster.Design.Relationships[0]); got != clusterIssuer.ID.String() {
			t.Fatalf("matched from ID = %s, want ClusterIssuer %s", got, clusterIssuer.ID.String())
		}
		finalCertWithCluster := componentByID(&afterEditWithCluster.Design, cert.ID)
		refWithCluster := finalCertWithCluster.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{})
		if refWithCluster["kind"] != "ClusterIssuer" || refWithCluster["name"] != "shared-issuer" {
			t.Fatalf("unexpected issuerRef after ClusterIssuer bind: %v", refWithCluster)
		}
	})

	t.Run("Certificate and Ingress match only in the same effective namespace", func(t *testing.T) {
		cert := makeCert("", map[string]interface{}{"name": "issuer"})
		delete(cert.Configuration["metadata"].(map[string]interface{}), "namespace")

		ingressSame := newTestComponent("ing-default", "Ingress")
		ingressSame.ModelReference.Name = "kubernetes"
		ingressSame.Metadata.IsNamespaced = true
		ingressSame.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": "default"},
			"spec": map[string]interface{}{
				"tls": []interface{}{
					map[string]interface{}{"secretName": "tls-secret"},
				},
			},
		}

		ingressOther := newTestComponent("ing-other", "Ingress")
		ingressOther.ModelReference.Name = "kubernetes"
		ingressOther.Metadata.IsNamespaced = true
		ingressOther.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": "other"},
			"spec": map[string]interface{}{
				"tls": []interface{}{
					map[string]interface{}{"secretName": "tls-secret"},
				},
			},
		}

		resp, err := engine.EvaluateDesign(
			context.Background(),
			pattern.PatternFile{Components: []*component.ComponentDefinition{cert, ingressSame, ingressOther}},
			[]*relationship.RelationshipDefinition{ingressRelDef},
		)
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 1 {
			t.Fatalf("expected 1 Certificate->Ingress relationship, got %d", len(resp.Design.Relationships))
		}
		if got := toComponentID(resp.Design.Relationships[0]); got != ingressSame.ID.String() {
			t.Fatalf("matched Ingress ID = %s, want %s", got, ingressSame.ID.String())
		}
	})

	t.Run("stale Issuer selector pointing to ClusterIssuer is removed without erasing issuerRef", func(t *testing.T) {
		clusterIssuer := newTestComponent("shared-cluster-issuer", "ClusterIssuer")
		clusterIssuer.ModelReference.Name = "cert-manager"
		clusterIssuer.Metadata.IsNamespaced = false

		cert := makeCert("team-a", map[string]interface{}{
			"name": "shared-cluster-issuer",
			"kind": "ClusterIssuer",
		})

		// Build a stale approved relationship using the Issuer selector (second selector set)
		// pointing to the ClusterIssuer component, as older unanchored matching could produce.
		staleSelSet := (*issuerRelDef.Selectors)[1]
		staleFrom := staleSelSet.Allow.From[0]
		staleTo := staleSelSet.Allow.To[0]
		staleRel := buildIdentifiedRelationship(staleFrom, staleTo, clusterIssuer.ID.String(), cert.ID.String(), issuerRelDef)
		setRelStatus(staleRel, StatusApproved)

		resp, err := engine.EvaluateDesign(
			context.Background(),
			pattern.PatternFile{
				Components:    []*component.ComponentDefinition{clusterIssuer, cert},
				Relationships: []*relationship.RelationshipDefinition{staleRel},
			},
			[]*relationship.RelationshipDefinition{issuerRelDef},
		)
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 0 {
			t.Fatalf("expected stale Issuer relationship to be removed on first pass, got %d", len(resp.Design.Relationships))
		}
		finalCert := componentByID(&resp.Design, cert.ID)
		ref := finalCert.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{})
		if ref["name"] != "shared-cluster-issuer" || ref["kind"] != "ClusterIssuer" {
			t.Fatalf("issuerRef was modified by stale cleanup: %v", ref)
		}
		// Subsequent evaluation after tombstone cleanup rediscovers the valid ClusterIssuer relationship.
		rediscovered, err := engine.EvaluateDesign(
			context.Background(),
			resp.Design,
			[]*relationship.RelationshipDefinition{issuerRelDef},
		)
		if err != nil {
			t.Fatalf("re-evaluation EvaluateDesign failed: %v", err)
		}
		if len(rediscovered.Design.Relationships) != 1 {
			t.Fatalf("expected 1 valid ClusterIssuer relationship, got %d", len(rediscovered.Design.Relationships))
		}
		if gotKind := selectorItemKind((*rediscovered.Design.Relationships[0].Selectors)[0].Allow.From[0]); gotKind != "ClusterIssuer" {
			t.Fatalf("remaining relationship from selector kind = %q, want ClusterIssuer", gotKind)
		}
	})

	t.Run("certManagerRelationshipMatches pairs multi-item selectors positionally", func(t *testing.T) {
		issuerA := newTestComponent("issuer-a", "Issuer")
		issuerA.Metadata.IsNamespaced = true
		issuerA.Configuration = map[string]interface{}{"metadata": map[string]interface{}{"namespace": "ns-a"}}
		issuerB := newTestComponent("issuer-b", "Issuer")
		issuerB.Metadata.IsNamespaced = true
		issuerB.Configuration = map[string]interface{}{"metadata": map[string]interface{}{"namespace": "ns-b"}}

		certA := makeCert("ns-a", map[string]interface{}{"name": "issuer-a", "kind": "Issuer"})
		certB := makeCert("ns-b", map[string]interface{}{"name": "issuer-b", "kind": "Issuer"})

		multiRel := &relationship.RelationshipDefinition{
			Model: modelv1beta1.ModelReference{Name: "cert-manager"},
			Selectors: &relationship.SelectorSet{{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{ID: &issuerA.ID, Kind: strPtr("Issuer")},
						{ID: &issuerB.ID, Kind: strPtr("Issuer")},
					},
					To: []relationship.SelectorItem{
						{ID: &certA.ID, Kind: strPtr("Certificate")},
						{ID: &certB.ID, Kind: strPtr("Certificate")},
					},
				},
			}},
		}
		design := &pattern.PatternFile{Components: []*component.ComponentDefinition{issuerA, issuerB, certA, certB}}
		if !certManagerRelationshipMatches(multiRel, design) {
			t.Fatal("valid positional pairs (A->A, B->B) should match without cross-pair rejection")
		}
	})

	t.Run("CertificateRequest does not match unanchored Certificate selectors", func(t *testing.T) {
		clusterIssuer := newTestComponent("my-ca", "ClusterIssuer")
		clusterIssuer.ModelReference.Name = "cert-manager"
		clusterIssuer.Metadata.IsNamespaced = false

		certReq := newTestComponent("my-req", "CertificateRequest")
		certReq.ModelReference.Name = "cert-manager"
		certReq.Metadata.IsNamespaced = true
		certReq.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": "team-a"},
			"spec": map[string]interface{}{
				"issuerRef": map[string]interface{}{
					"name":  "my-ca",
					"kind":  "ClusterIssuer",
					"group": "example.com",
				},
				"secretName": "tls-secret",
			},
		}

		ingress := newTestComponent("ing", "Ingress")
		ingress.ModelReference.Name = "kubernetes"
		ingress.Metadata.IsNamespaced = true
		ingress.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": "team-a"},
			"spec": map[string]interface{}{
				"tls": []interface{}{
					map[string]interface{}{"secretName": "tls-secret"},
				},
			},
		}

		resp, err := engine.EvaluateDesign(
			context.Background(),
			pattern.PatternFile{Components: []*component.ComponentDefinition{clusterIssuer, certReq, ingress}},
			[]*relationship.RelationshipDefinition{issuerRelDef, ingressRelDef},
		)
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 0 {
			t.Fatalf("expected 0 relationships for CertificateRequest, got %d", len(resp.Design.Relationships))
		}
	})

	t.Run("IngressClass and Ingress list kinds do not match unanchored Ingress selectors", func(t *testing.T) {
		issuerIngressRelDef := loadShippedCertManagerRelationship(t, "edge-non-binding-reference-issuer-ingress-annotation.json")

		certUnset := newTestComponent("cert-unset", "Certificate")
		certUnset.ModelReference.Name = "cert-manager"
		certUnset.Metadata.IsNamespaced = true
		certUnset.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": "team-a"},
		}

		siblings := make([]*component.ComponentDefinition, 0, 3)
		for _, kind := range []string{"IngressClass", "IngressList", "IngressClassList"} {
			c := newTestComponent("k8s-"+kind, kind)
			c.ModelReference.Name = "kubernetes"
			c.Metadata.IsNamespaced = false
			siblings = append(siblings, c)
		}

		comps := append([]*component.ComponentDefinition{certUnset}, siblings...)
		resp, err := engine.EvaluateDesign(
			context.Background(),
			pattern.PatternFile{Components: comps},
			[]*relationship.RelationshipDefinition{ingressRelDef},
		)
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 0 {
			t.Fatalf("expected 0 relationships for Ingress siblings, got %d", len(resp.Design.Relationships))
		}

		certTLS := newTestComponent("cert-tls", "Certificate")
		certTLS.ModelReference.Name = "cert-manager"
		certTLS.Metadata.IsNamespaced = true
		certTLS.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": "team-a"},
			"spec":     map[string]interface{}{"secretName": "tls-secret"},
		}
		siblingsWithTLS := make([]*component.ComponentDefinition, 0, 3)
		for _, kind := range []string{"IngressClass", "IngressList", "IngressClassList"} {
			c := newTestComponent("k8s-tls-"+kind, kind)
			c.ModelReference.Name = "kubernetes"
			c.Metadata.IsNamespaced = false
			c.Configuration = map[string]interface{}{
				"spec": map[string]interface{}{
					"tls": []interface{}{map[string]interface{}{"secretName": "tls-secret"}},
				},
			}
			siblingsWithTLS = append(siblingsWithTLS, c)
		}
		realIngress := newTestComponent("ing", "Ingress")
		realIngress.ModelReference.Name = "kubernetes"
		realIngress.Metadata.IsNamespaced = true
		realIngress.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": "team-a"},
			"spec": map[string]interface{}{
				"tls": []interface{}{map[string]interface{}{"secretName": "tls-secret"}},
			},
		}
		compsWithIngress := append([]*component.ComponentDefinition{certTLS}, siblingsWithTLS...)
		compsWithIngress = append(compsWithIngress, realIngress)
		respWithIngress, err := engine.EvaluateDesign(
			context.Background(),
			pattern.PatternFile{Components: compsWithIngress},
			[]*relationship.RelationshipDefinition{ingressRelDef},
		)
		if err != nil {
			t.Fatalf("EvaluateDesign with real Ingress failed: %v", err)
		}
		if len(respWithIngress.Design.Relationships) != 1 {
			t.Fatalf("expected 1 Certificate->Ingress relationship, got %d", len(respWithIngress.Design.Relationships))
		}
		if got := toComponentID(respWithIngress.Design.Relationships[0]); got != realIngress.ID.String() {
			t.Fatalf("matched target ID = %s, want Ingress %s", got, realIngress.ID.String())
		}

		// Stale/manual approved relationships using shipped unanchored Ingress selectors
		// must be invalidated and must not emit patch actions against sibling kinds.
		certWithSecret := makeCert("team-a", map[string]interface{}{"name": "issuer"})
		issuer := newTestComponent("issuer", "Issuer")
		issuer.ModelReference.Name = "cert-manager"
		issuer.Metadata.IsNamespaced = true
		issuer.Configuration = map[string]interface{}{
			"metadata": map[string]interface{}{"namespace": "team-a"},
		}

		tlsSel := (*ingressRelDef.Selectors)[0]
		annotSel := (*issuerIngressRelDef.Selectors)[1]
		for _, sibling := range siblings {
			staleTLSRel := buildIdentifiedRelationship(tlsSel.Allow.From[0], tlsSel.Allow.To[0], certWithSecret.ID.String(), sibling.ID.String(), ingressRelDef)
			setRelStatus(staleTLSRel, StatusApproved)

			staleAnnotRel := buildIdentifiedRelationship(annotSel.Allow.From[0], annotSel.Allow.To[0], issuer.ID.String(), sibling.ID.String(), issuerIngressRelDef)
			setRelStatus(staleAnnotRel, StatusApproved)

			staleDesign := pattern.PatternFile{
				Components:    []*component.ComponentDefinition{certWithSecret, issuer, sibling},
				Relationships: []*relationship.RelationshipDefinition{staleTLSRel, staleAnnotRel},
			}
			if actions, _ := patchMutatorsActionWithHandled(staleTLSRel, &staleDesign); len(actions) != 0 {
				t.Fatalf("expected no patch actions for stale Certificate->%s relationship, got %d", sibling.Component.Kind, len(actions))
			}

			afterStale, err := engine.EvaluateDesign(
				context.Background(),
				staleDesign,
				[]*relationship.RelationshipDefinition{ingressRelDef, issuerIngressRelDef},
			)
			if err != nil {
				t.Fatalf("EvaluateDesign on stale %s relationships failed: %v", sibling.Component.Kind, err)
			}
			if len(afterStale.Design.Relationships) != 0 {
				t.Fatalf("expected stale %s relationships to be removed, got %d", sibling.Component.Kind, len(afterStale.Design.Relationships))
			}
			finalSibling := componentByID(&afterStale.Design, sibling.ID)
			if finalSibling.Configuration != nil && finalSibling.Configuration["spec"] != nil {
				t.Fatalf("%s configuration was unexpectedly mutated: %v", sibling.Component.Kind, finalSibling.Configuration)
			}
		}
	})

	t.Run("pending ClusterIssuer edge forward-patches unset or empty issuerRef while rejecting mismatches", func(t *testing.T) {
		clusterSelSet := (*issuerRelDef.Selectors)[0]
		makePendingClusterRel := func(clusterIssuer, cert *component.ComponentDefinition) *relationship.RelationshipDefinition {
			rel := buildIdentifiedRelationship(clusterSelSet.Allow.From[0], clusterSelSet.Allow.To[0], clusterIssuer.ID.String(), cert.ID.String(), issuerRelDef)
			setRelStatus(rel, StatusPending)
			return rel
		}

		for _, tc := range []struct {
			name      string
			issuerRef map[string]interface{}
		}{
			{
				name:      "issuerRef omitted",
				issuerRef: nil,
			},
			{
				name:      "issuerRef kind and group empty",
				issuerRef: map[string]interface{}{"group": "", "kind": ""},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				clusterIssuer := newTestComponent("my-cluster-issuer", "ClusterIssuer")
				clusterIssuer.ModelReference.Name = "cert-manager"
				clusterIssuer.Metadata.IsNamespaced = false

				cert := newTestComponent("cert", "Certificate")
				cert.ModelReference.Name = "cert-manager"
				cert.Metadata.IsNamespaced = true
				spec := map[string]interface{}{"secretName": "tls-secret"}
				if tc.issuerRef != nil {
					spec["issuerRef"] = tc.issuerRef
				}
				cert.Configuration = map[string]interface{}{
					"metadata": map[string]interface{}{"namespace": "team-a"},
					"spec":     spec,
				}

				pendingRel := makePendingClusterRel(clusterIssuer, cert)
				resp, err := engine.EvaluateDesign(
					context.Background(),
					pattern.PatternFile{
						Components:    []*component.ComponentDefinition{clusterIssuer, cert},
						Relationships: []*relationship.RelationshipDefinition{pendingRel},
					},
					[]*relationship.RelationshipDefinition{issuerRelDef},
				)
				if err != nil {
					t.Fatalf("EvaluateDesign failed: %v", err)
				}
				if len(resp.Design.Relationships) != 1 {
					t.Fatalf("expected 1 pending relationship, got %d", len(resp.Design.Relationships))
				}
				finalCert := componentByID(&resp.Design, cert.ID)
				specMap, _ := finalCert.Configuration["spec"].(map[string]interface{})
				ref, _ := specMap["issuerRef"].(map[string]interface{})
				if ref["name"] != "my-cluster-issuer" || ref["kind"] != "ClusterIssuer" {
					t.Fatalf("expected issuerRef to be populated with ClusterIssuer, got %v", ref)
				}

				// Once approved after patching, subsequent evaluation must keep the relationship valid.
				approvedDesign := resp.Design
				setRelStatus(approvedDesign.Relationships[0], StatusApproved)
				afterApprove, err := engine.EvaluateDesign(
					context.Background(),
					approvedDesign,
					[]*relationship.RelationshipDefinition{issuerRelDef},
				)
				if err != nil {
					t.Fatalf("EvaluateDesign after approval failed: %v", err)
				}
				if len(afterApprove.Design.Relationships) != 1 {
					t.Fatalf("expected approved ClusterIssuer relationship to remain valid, got %d", len(afterApprove.Design.Relationships))
				}
			})
		}

		for _, tc := range []struct {
			name      string
			issuerRef map[string]interface{}
		}{
			{
				name:      "explicit kind Issuer",
				issuerRef: map[string]interface{}{"name": "existing", "kind": "Issuer"},
			},
			{
				name:      "existing issuer name with omitted kind",
				issuerRef: map[string]interface{}{"name": "existing"},
			},
			{
				name:      "existing issuer name with empty kind",
				issuerRef: map[string]interface{}{"name": "existing", "kind": ""},
			},
			{
				name:      "explicit non-cert-manager group",
				issuerRef: map[string]interface{}{"name": "existing", "group": "custom.example.com"},
			},
			{
				name:      "malformed group",
				issuerRef: map[string]interface{}{"name": "existing", "group": map[string]interface{}{"bad": true}},
			},
			{
				name:      "malformed kind",
				issuerRef: map[string]interface{}{"name": "existing", "kind": []interface{}{"ClusterIssuer"}},
			},
		} {
			t.Run("rejects "+tc.name, func(t *testing.T) {
				clusterIssuer := newTestComponent("my-cluster-issuer", "ClusterIssuer")
				clusterIssuer.ModelReference.Name = "cert-manager"
				clusterIssuer.Metadata.IsNamespaced = false

				cert := makeCert("team-a", tc.issuerRef)
				pendingRel := makePendingClusterRel(clusterIssuer, cert)
				design := pattern.PatternFile{
					Components:    []*component.ComponentDefinition{clusterIssuer, cert},
					Relationships: []*relationship.RelationshipDefinition{pendingRel},
				}

				if actions, _ := patchMutatorsActionWithHandled(pendingRel, &design); len(actions) != 0 {
					t.Fatalf("expected no forward patch actions for %s, got %d", tc.name, len(actions))
				}
				resp, err := engine.EvaluateDesign(
					context.Background(),
					design,
					[]*relationship.RelationshipDefinition{issuerRelDef},
				)
				if err != nil {
					t.Fatalf("EvaluateDesign failed: %v", err)
				}
				finalCert := componentByID(&resp.Design, cert.ID)
				ref := finalCert.Configuration["spec"].(map[string]interface{})["issuerRef"].(map[string]interface{})
				if ref["name"] != "existing" {
					t.Fatalf("existing issuerRef.name was overwritten: %v", ref)
				}
			})
		}

		t.Run("reverse cleanup does not match unset issuerRef kind as ClusterIssuer", func(t *testing.T) {
			clusterIssuer := newTestComponent("my-cluster-issuer", "ClusterIssuer")
			clusterIssuer.ModelReference.Name = "cert-manager"
			clusterIssuer.Metadata.IsNamespaced = false

			cert := makeCert("team-a", map[string]interface{}{"name": "my-cluster-issuer"})
			deletedRel := buildIdentifiedRelationship(clusterSelSet.Allow.From[0], clusterSelSet.Allow.To[0], clusterIssuer.ID.String(), cert.ID.String(), issuerRelDef)
			setRelStatus(deletedRel, StatusDeleted)
			design := pattern.PatternFile{
				Components:    []*component.ComponentDefinition{clusterIssuer, cert},
				Relationships: []*relationship.RelationshipDefinition{deletedRel},
			}
			if actions, _ := patchMutatorsActionWithHandled(deletedRel, &design); len(actions) != 0 {
				t.Fatalf("expected no reverse cleanup actions for unset issuerRef.kind, got %d", len(actions))
			}
		})

		t.Run("pending Issuer edge in different namespace is still rejected", func(t *testing.T) {
			issuer := newTestComponent("my-issuer", "Issuer")
			issuer.ModelReference.Name = "cert-manager"
			issuer.Metadata.IsNamespaced = true
			issuer.Configuration = map[string]interface{}{
				"metadata": map[string]interface{}{"namespace": "ns-a"},
			}
			cert := newTestComponent("cert", "Certificate")
			cert.ModelReference.Name = "cert-manager"
			cert.Metadata.IsNamespaced = true
			cert.Configuration = map[string]interface{}{
				"metadata": map[string]interface{}{"namespace": "ns-b"},
			}
			issuerSelSet := (*issuerRelDef.Selectors)[1]
			pendingRel := buildIdentifiedRelationship(issuerSelSet.Allow.From[0], issuerSelSet.Allow.To[0], issuer.ID.String(), cert.ID.String(), issuerRelDef)
			setRelStatus(pendingRel, StatusPending)
			design := pattern.PatternFile{
				Components:    []*component.ComponentDefinition{issuer, cert},
				Relationships: []*relationship.RelationshipDefinition{pendingRel},
			}
			if actions, _ := patchMutatorsActionWithHandled(pendingRel, &design); len(actions) != 0 {
				t.Fatalf("expected no patch actions across namespaces, got %d", len(actions))
			}
		})

		t.Run("discovery still rejects ClusterIssuer when issuerRef kind is unset", func(t *testing.T) {
			clusterIssuer := newTestComponent("my-cluster-issuer", "ClusterIssuer")
			clusterIssuer.ModelReference.Name = "cert-manager"
			clusterIssuer.Metadata.IsNamespaced = false

			cert := newTestComponent("cert", "Certificate")
			cert.ModelReference.Name = "cert-manager"
			cert.Metadata.IsNamespaced = true
			cert.Configuration = map[string]interface{}{
				"metadata": map[string]interface{}{"namespace": "team-a"},
			}
			resp, err := engine.EvaluateDesign(
				context.Background(),
				pattern.PatternFile{Components: []*component.ComponentDefinition{clusterIssuer, cert}},
				[]*relationship.RelationshipDefinition{issuerRelDef},
			)
			if err != nil {
				t.Fatalf("EvaluateDesign failed: %v", err)
			}
			if len(resp.Design.Relationships) != 0 {
				t.Fatalf("expected 0 discovered relationships for unset issuerRef against ClusterIssuer, got %d", len(resp.Design.Relationships))
			}
		})
	})

	t.Run("Identify and Validate agree on omitted or empty namespace defaulting to default", func(t *testing.T) {
		annotRelDef := loadCertManagerIssuerIngressAnnotation(t, "v1.22.0")
		for _, tc := range []struct {
			name     string
			issuerNS interface{}
			targetNS interface{}
			wantLive bool
		}{
			{name: "omitted Issuer and default Certificate/Ingress", issuerNS: nil, targetNS: "default", wantLive: true},
			{name: "empty Issuer and omitted Certificate/Ingress", issuerNS: "", targetNS: nil, wantLive: true},
			{name: "explicit mismatch team-a vs omitted", issuerNS: "team-a", targetNS: nil, wantLive: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				issuer := newTestComponent("my-issuer", "Issuer")
				issuer.ModelReference.Name = "cert-manager"
				issuer.Metadata.IsNamespaced = true
				meta := map[string]interface{}{"name": "my-issuer"}
				if tc.issuerNS != nil {
					meta["namespace"] = tc.issuerNS
				}
				issuer.Configuration = map[string]interface{}{"metadata": meta}

				cert := newTestComponent("my-cert", "Certificate")
				cert.ModelReference.Name = "cert-manager"
				cert.Metadata.IsNamespaced = true
				certMeta := map[string]interface{}{"name": "my-cert"}
				if tc.targetNS != nil {
					certMeta["namespace"] = tc.targetNS
				}
				cert.Configuration = map[string]interface{}{
					"metadata": certMeta,
					"spec": map[string]interface{}{
						"issuerRef": map[string]interface{}{"name": "my-issuer"},
					},
				}

				ingress := newTestComponent("web", "Ingress")
				ingress.ModelReference.Name = "kubernetes"
				ingress.Metadata.IsNamespaced = true
				ingressMeta := map[string]interface{}{
					"name": "web",
					"annotations": map[string]interface{}{
						certManagerIssuerAnnotation: "my-issuer",
					},
				}
				if tc.targetNS != nil {
					ingressMeta["namespace"] = tc.targetNS
				}
				ingress.Configuration = map[string]interface{}{"metadata": ingressMeta}

				resp, err := engine.EvaluateDesign(
					context.Background(),
					pattern.PatternFile{Components: []*component.ComponentDefinition{issuer, cert, ingress}},
					[]*relationship.RelationshipDefinition{issuerRelDef, annotRelDef},
				)
				if err != nil {
					t.Fatalf("EvaluateDesign failed: %v", err)
				}
				wantCount := 0
				if tc.wantLive {
					wantCount = 2
				}
				if len(resp.Design.Relationships) != wantCount {
					t.Fatalf("expected %d relationships, got %d", wantCount, len(resp.Design.Relationships))
				}
				if tc.wantLive {
					for _, rel := range resp.Design.Relationships {
						setRelStatus(rel, StatusApproved)
					}
					revalidated, err := engine.EvaluateDesign(
						context.Background(),
						resp.Design,
						[]*relationship.RelationshipDefinition{issuerRelDef, annotRelDef},
					)
					if err != nil {
						t.Fatalf("revalidation EvaluateDesign failed: %v", err)
					}
					if len(revalidated.Design.Relationships) != wantCount {
						t.Fatalf("expected %d validated relationships, got %d", wantCount, len(revalidated.Design.Relationships))
					}
				}
			})
		}
	})
}
