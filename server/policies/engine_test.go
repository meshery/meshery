package policies

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	relationshipv1alpha3 "github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// strPtr returns a pointer to the given string.
func strPtr(s string) *string { return &s }

// makePatternFile builds a PatternFile from typed components and relationships.
func makePatternFile(comps []*component.ComponentDefinition, rels []*relationship.RelationshipDefinition) *pattern.PatternFile {
	return &pattern.PatternFile{
		Components:    comps,
		Relationships: rels,
	}
}

func TestIsRelationshipFeasible(t *testing.T) {
	comp := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Namespace"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
	}

	tests := []struct {
		name     string
		selector relationship.SelectorItem
		expected bool
	}{
		{
			"wildcard",
			relationship.SelectorItem{Kind: strPtr("*"), Model: &modelv1beta1.ModelReference{Name: "*"}},
			true,
		},
		{
			"exact match",
			relationship.SelectorItem{Kind: strPtr("Namespace"), Model: &modelv1beta1.ModelReference{Name: "kubernetes"}},
			true,
		},
		{
			"kind mismatch",
			relationship.SelectorItem{Kind: strPtr("Service"), Model: &modelv1beta1.ModelReference{Name: "kubernetes"}},
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isRelationshipFeasible(tt.selector, comp)
			if result != tt.expected {
				t.Errorf("isRelationshipFeasible() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestIsRelationshipDenied(t *testing.T) {
	fromDecl := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Namespace"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
	}
	toDecl := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Namespace"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
	}

	denySelectors := &relationship.Selector{
		From: []relationship.SelectorItem{
			{Kind: strPtr("Namespace"), Model: &modelv1beta1.ModelReference{Name: "kubernetes"}},
		},
		To: []relationship.SelectorItem{
			{Kind: strPtr("Namespace"), Model: &modelv1beta1.ModelReference{Name: "kubernetes"}},
		},
	}

	result := isRelationshipDenied(fromDecl, toDecl, denySelectors)
	if !result {
		t.Error("Expected Namespace->Namespace to be denied, but it was not")
	}
}

// Wallet and edge non-binding definitions may allow a broad set of kinds and
// deny some pairs. A denied pair must not be identified, and the other matching
// pairs must still be.
func TestIdentifyRelationship_SkipsDeniedPairs(t *testing.T) {
	newComp := func(id, kind string, config map[string]interface{}) *component.ComponentDefinition {
		c := &component.ComponentDefinition{
			Component:      component.Component{Kind: kind},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
			Configuration:  config,
		}
		c.ID = staticUUID(id)
		return c
	}
	owner := newComp("owner", "Namespace", map[string]interface{}{"name": "prod"})
	denied := newComp("denied", "Pod", map[string]interface{}{"owner": "prod"})
	allowed := newComp("allowed", "Deployment", map[string]interface{}{"owner": "prod"})
	design := &pattern.PatternFile{Components: []*component.ComponentDefinition{owner, denied, allowed}}

	kubernetes := &modelv1beta1.ModelReference{Name: "kubernetes"}
	mutatorRef := relationship.MutatorRef{{"configuration", "name"}}
	mutatedRef := relationship.MutatedRef{{"configuration", "owner"}}
	selectors := relationship.SelectorSet{{
		Allow: relationship.Selector{
			From: []relationship.SelectorItem{{Kind: strPtr("Namespace"), Model: kubernetes,
				RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{MutatorRef: &mutatorRef}}},
			To: []relationship.SelectorItem{{Kind: strPtr("*"), Model: kubernetes,
				RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{MutatedRef: &mutatedRef}}},
		},
		Deny: &relationship.Selector{
			From: []relationship.SelectorItem{{Kind: strPtr("Namespace"), Model: kubernetes}},
			To:   []relationship.SelectorItem{{Kind: strPtr("Pod"), Model: kubernetes}},
		},
	}}

	for _, policy := range []RelationshipPolicy{&HierarchicalWalletPolicy{}, &EdgeNonBindingPolicy{}} {
		t.Run(policy.Identifier(), func(t *testing.T) {
			rels := policy.IdentifyRelationship(&relationship.RelationshipDefinition{Selectors: &selectors}, design)
			if len(rels) != 1 {
				t.Fatalf("expected only the allowed pair, got %d relationships", len(rels))
			}
			if got := toComponentID(rels[0]); got != allowed.ID.String() {
				t.Errorf("expected the relationship to target the Deployment, got component %s", got)
			}
		})
	}
}

func TestIsAliasRelationship(t *testing.T) {
	tests := []struct {
		name     string
		rel      *relationship.RelationshipDefinition
		expected bool
	}{
		{
			"alias",
			&relationship.RelationshipDefinition{
				Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
				RelationshipType: "parent",
				SubType:          "alias",
			},
			true,
		},
		{
			"alias uppercase",
			&relationship.RelationshipDefinition{
				Kind:             relationship.RelationshipDefinitionKind("Hierarchical"),
				RelationshipType: "Parent",
				SubType:          "Alias",
			},
			true,
		},
		{
			"inventory",
			&relationship.RelationshipDefinition{
				Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
				RelationshipType: "parent",
				SubType:          "inventory",
			},
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isAliasRelationship(tt.rel)
			if result != tt.expected {
				t.Errorf("isAliasRelationship() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestPolicyImplication(t *testing.T) {
	policies := []RelationshipPolicy{
		&HierarchicalParentChildPolicy{},
		&EdgeNonBindingPolicy{},
		&AliasPolicy{},
		&MatchLabelsPolicy{},
	}

	tests := []struct {
		name           string
		rel            *relationship.RelationshipDefinition
		expectedPolicy string
	}{
		{
			"hierarchical inventory",
			&relationship.RelationshipDefinition{
				Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
				RelationshipType: "parent",
				SubType:          "inventory",
			},
			"hierarchical_parent_child",
		},
		{
			"edge non-binding",
			&relationship.RelationshipDefinition{
				Kind:             relationship.RelationshipDefinitionKind("edge"),
				RelationshipType: "non-binding",
			},
			"edge-non-binding",
		},
		{
			"alias",
			&relationship.RelationshipDefinition{
				Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
				RelationshipType: "parent",
				SubType:          "alias",
			},
			"alias_relationships_policy",
		},
		{
			"sibling",
			&relationship.RelationshipDefinition{
				RelationshipType: "sibling",
			},
			"sibling_match_labels_policy",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			found := false
			for _, p := range policies {
				if p.IsImplicatedBy(tt.rel) {
					if p.Identifier() != tt.expectedPolicy {
						t.Errorf("Expected policy %q, got %q", tt.expectedPolicy, p.Identifier())
					}
					found = true
					break
				}
			}
			if !found {
				t.Errorf("No policy matched for rel %v", tt.rel)
			}
		})
	}
}

func TestFromAndToComponentsExist(t *testing.T) {
	compA := &component.ComponentDefinition{}
	compA.ID, _ = uuid.FromString("00000000-0000-0000-0000-000000000001")

	compB := &component.ComponentDefinition{}
	compB.ID, _ = uuid.FromString("00000000-0000-0000-0000-000000000002")

	design := makePatternFile([]*component.ComponentDefinition{compA, compB}, nil)

	selectorSet := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{ID: &compA.ID}},
				To:   []relationship.SelectorItem{{ID: &compB.ID}},
			},
		},
	}
	rel := &relationship.RelationshipDefinition{Selectors: &selectorSet}

	if !fromAndToComponentsExist(rel, design) {
		t.Error("Expected both components to exist")
	}

	missingID, _ := uuid.FromString("00000000-0000-0000-0000-000000000099")
	selectorSetMissing := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{ID: &compA.ID}},
				To:   []relationship.SelectorItem{{ID: &missingID}},
			},
		},
	}
	relMissing := &relationship.RelationshipDefinition{Selectors: &selectorSetMissing}

	if fromAndToComponentsExist(relMissing, design) {
		t.Error("Expected missing component to be detected")
	}
}

func TestConvertRelationships(t *testing.T) {
	t.Run("keeps v1beta2 pointers untouched", func(t *testing.T) {
		src := &relationship.RelationshipDefinition{RelationshipType: "non-binding"}

		got := ConvertRelationships([]interface{}{src})

		if len(got) != 1 {
			t.Fatalf("expected 1 relationship, got %d", len(got))
		}
		if got[0] != src {
			t.Fatal("v1beta2 relationship pointer should be returned unchanged")
		}
	})

	t.Run("bridges v1alpha3 without json tag loss", func(t *testing.T) {
		sourceLabel := "mounted-by"
		matchStrategyMatrix := [][]string{{"from.kind", "to.kind"}}
		kind := "Deployment"

		src := relationshipv1alpha3.RelationshipDefinition{
			Kind:             relationshipv1alpha3.RelationshipDefinitionKind("edge"),
			RelationshipType: "non-binding",
			Metadata: &relationshipv1alpha3.RelationshipMetadata{
				Styles: &relationshipv1alpha3.RelationshipDefinitionMetadataStyles{
					SourceLabel:  &sourceLabel,
					PrimaryColor: "#00B39F",
					SvgColor:     "#111111",
					SvgWhite:     "#FFFFFF",
				},
			},
			Selectors: &relationshipv1alpha3.SelectorSet{
				{
					Allow: relationshipv1alpha3.Selector{
						From: []relationshipv1alpha3.SelectorItem{
							{
								Kind:                &kind,
								MatchStrategyMatrix: &matchStrategyMatrix,
								Model:               &modelv1beta1.ModelReference{Name: "kubernetes"},
							},
						},
					},
				},
			},
		}

		got := ConvertRelationships([]interface{}{src})

		if len(got) != 1 {
			t.Fatalf("expected 1 relationship, got %d", len(got))
		}
		if got[0].RelationshipMetadata == nil || got[0].RelationshipMetadata.Styles == nil || got[0].RelationshipMetadata.Styles.SourceLabel == nil {
			t.Fatal("converted relationship lost SourceLabel")
		}
		if *got[0].RelationshipMetadata.Styles.SourceLabel != sourceLabel {
			t.Fatalf("SourceLabel = %q, want %q", *got[0].RelationshipMetadata.Styles.SourceLabel, sourceLabel)
		}
		if got[0].Selectors == nil || (*got[0].Selectors)[0].Allow.From[0].MatchStrategyMatrix == nil {
			t.Fatal("converted relationship lost MatchStrategyMatrix")
		}
	})

	t.Run("skips unsupported relationship shapes", func(t *testing.T) {
		got := ConvertRelationships([]interface{}{"not-a-relationship"})
		if len(got) != 0 {
			t.Fatalf("expected unsupported value to be skipped, got %d relationships", len(got))
		}
	})
}

func TestValidateRelationshipsInDesign(t *testing.T) {
	compA := &component.ComponentDefinition{}
	compA.ID, _ = uuid.FromString("00000000-0000-0000-0000-0000000000aa")

	compDeleted := &component.ComponentDefinition{}
	compDeleted.ID, _ = uuid.FromString("00000000-0000-0000-0000-00000000dead")

	relStatus := relationship.RelationshipDefinitionStatus("approved")
	selectorSet := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{ID: &compA.ID}},
				To:   []relationship.SelectorItem{{ID: &compDeleted.ID}},
			},
		},
	}
	rel := &relationship.RelationshipDefinition{
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "non-binding",
		Status:           &relStatus,
		Selectors:        &selectorSet,
	}
	rel.ID, _ = uuid.FromString("00000000-0000-0000-0000-000000000001")

	design := makePatternFile([]*component.ComponentDefinition{compA}, []*relationship.RelationshipDefinition{rel})

	policy := &EdgeNonBindingPolicy{}
	actions := validateRelationshipsInDesign(design, policy)

	if len(actions) != 1 {
		t.Fatalf("Expected 1 validation action, got %d", len(actions))
	}
	if actions[0].Op != UpdateRelationshipOp {
		t.Error("Expected update_relationship action")
	}
	if actions[0].StringValue != "deleted" {
		t.Error("Expected status to be set to 'deleted'")
	}
}

func TestEdgeBindingPolicyImplication(t *testing.T) {
	p := &EdgeBindingPolicy{}

	binding := &relationship.RelationshipDefinition{
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "binding",
	}
	if !p.IsImplicatedBy(binding) {
		t.Error("Expected edge binding to be implicated")
	}

	nonBinding := &relationship.RelationshipDefinition{
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "non-binding",
	}
	if p.IsImplicatedBy(nonBinding) {
		t.Error("Expected edge non-binding to not be implicated")
	}
}

func TestIsValidBinding(t *testing.T) {
	roleID, _ := uuid.FromString("00000000-0000-0000-0000-000000000001")
	rbID, _ := uuid.FromString("00000000-0000-0000-0000-000000000002")

	role := &component.ComponentDefinition{
		Component:     component.Component{Kind: "Role"},
		Configuration: map[string]interface{}{"name": "my-role"},
	}
	role.ID = roleID

	roleBinding := &component.ComponentDefinition{
		Component:     component.Component{Kind: "RoleBinding"},
		Configuration: map[string]interface{}{"roleRef": map[string]interface{}{"name": "my-role"}},
	}
	roleBinding.ID = rbID

	mutatorRef := relationship.MutatorRef{[]string{"configuration", "name"}}
	mutatedRef := relationship.MutatedRef{[]string{"configuration", "roleRef", "name"}}
	selector := relationship.SelectorItem{
		Kind: strPtr("Role"),
		Match: &relationship.MatchSelector{
			From: &[]relationship.MatchSelectorItem{
				{Kind: "self", MutatorRef: &mutatorRef},
			},
			To: &[]relationship.MatchSelectorItem{
				{Kind: "RoleBinding", MutatedRef: &mutatedRef},
			},
		},
	}

	design := makePatternFile([]*component.ComponentDefinition{role, roleBinding}, nil)

	if !isValidBindingTyped(role, roleBinding, selector, design) {
		t.Error("Expected valid binding")
	}

	badRbID, _ := uuid.FromString("00000000-0000-0000-0000-000000000003")
	badBinding := &component.ComponentDefinition{
		Component:     component.Component{Kind: "RoleBinding"},
		Configuration: map[string]interface{}{"roleRef": map[string]interface{}{"name": "other-role"}},
	}
	badBinding.ID = badRbID

	design2 := makePatternFile([]*component.ComponentDefinition{role, badBinding}, nil)
	if isValidBindingTyped(role, badBinding, selector, design2) {
		t.Error("Expected invalid binding")
	}
}

func TestHierarchicalIdentifyRelationship(t *testing.T) {
	p := &HierarchicalParentChildPolicy{}

	nsID, _ := uuid.FromString("00000000-0000-0000-0000-000000000001")
	deployID, _ := uuid.FromString("00000000-0000-0000-0000-000000000002")

	ns := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Namespace"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration:  map[string]interface{}{"name": "default"},
	}
	ns.ID = nsID

	deploy := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Deployment"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration:  map[string]interface{}{"namespace": "default"},
	}
	deploy.ID = deployID

	design := makePatternFile(
		[]*component.ComponentDefinition{ns, deploy},
		[]*relationship.RelationshipDefinition{},
	)

	mutatorRef := relationship.MutatorRef{[]string{"configuration", "name"}}
	mutatedRef := relationship.MutatedRef{[]string{"configuration", "namespace"}}
	selectorSet := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{
					{
						Kind:  strPtr("Namespace"),
						Model: &modelv1beta1.ModelReference{Name: "kubernetes"},
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatorRef: &mutatorRef,
						},
					},
				},
				To: []relationship.SelectorItem{
					{
						Kind:  strPtr("Deployment"),
						Model: &modelv1beta1.ModelReference{Name: "kubernetes"},
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatedRef: &mutatedRef,
						},
					},
				},
			},
		},
	}
	relDef := &relationship.RelationshipDefinition{
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "parent",
		SubType:          "inventory",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors:        &selectorSet,
	}
	relDef.ID, _ = uuid.FromString("00000000-0000-0000-0000-000000000010")

	identified := p.IdentifyRelationship(relDef, design)
	if len(identified) != 1 {
		t.Fatalf("Expected 1 identified relationship, got %d", len(identified))
	}
	if getRelStatus(identified[0]) != "approved" {
		t.Error("Expected status to be 'approved'")
	}
}

func TestHierarchicalSideEffects(t *testing.T) {
	p := &HierarchicalParentChildPolicy{}

	nsID, _ := uuid.FromString("00000000-0000-0000-0000-000000000001")
	deployID, _ := uuid.FromString("00000000-0000-0000-0000-000000000002")

	ns := &component.ComponentDefinition{
		Component:     component.Component{Kind: "Namespace"},
		Configuration: map[string]interface{}{"name": "production"},
	}
	ns.ID = nsID

	deploy := &component.ComponentDefinition{
		Component:     component.Component{Kind: "Deployment"},
		Configuration: map[string]interface{}{"namespace": "default"},
	}
	deploy.ID = deployID

	design := makePatternFile([]*component.ComponentDefinition{ns, deploy}, nil)

	mutatorRef := relationship.MutatorRef{[]string{"configuration", "name"}}
	mutatedRef := relationship.MutatedRef{[]string{"configuration", "namespace"}}
	relStatus := relationship.RelationshipDefinitionStatus("approved")
	selectorSet := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{
					{
						ID: &nsID,
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatorRef: &mutatorRef,
						},
					},
				},
				To: []relationship.SelectorItem{
					{
						ID: &deployID,
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatedRef: &mutatedRef,
						},
					},
				},
			},
		},
	}
	rel := &relationship.RelationshipDefinition{
		Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
		RelationshipType: "parent",
		SubType:          "inventory",
		Status:           &relStatus,
		Selectors:        &selectorSet,
	}
	rel.ID, _ = uuid.FromString("00000000-0000-0000-0000-000000000001")

	actions := p.SideEffects(rel, design)
	if len(actions) == 0 {
		t.Fatal("Expected side effect actions")
	}
	if actions[0].UpdateValue != "production" {
		t.Errorf("Expected namespace to be updated to 'production', got %v", actions[0].UpdateValue)
	}
}

func TestGoEngineCreation(t *testing.T) {
	log, _ := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	engine := NewGoEngine(log)
	if engine == nil {
		t.Fatal("Expected non-nil engine")
	}
	if len(engine.policies) != 6 {
		t.Errorf("Expected 6 policies, got %d", len(engine.policies))
	}
}

func TestAliasIsInvalidStatusMatrix(t *testing.T) {
	p := &AliasPolicy{}

	fromID, _ := uuid.FromString("00000000-0000-0000-0000-000000000001")
	toID, _ := uuid.FromString("00000000-0000-0000-0000-000000000002")

	fromComp := &component.ComponentDefinition{
		Component: component.Component{Kind: "Container"},
		Configuration: map[string]interface{}{
			"ports": []interface{}{map[string]interface{}{"containerPort": 80}},
		},
	}
	fromComp.ID = fromID

	toComp := &component.ComponentDefinition{
		Component: component.Component{Kind: "Deployment"},
		Configuration: map[string]interface{}{
			"ports": []interface{}{map[string]interface{}{"containerPort": 80}},
		},
	}
	toComp.ID = toID

	makeRel := func(status string) *relationship.RelationshipDefinition {
		mutatorRef := relationship.MutatorRef{[]string{"configuration", "ports"}}
		relStatus := relationship.RelationshipDefinitionStatus(status)
		selectorSet := relationship.SelectorSet{
			relationship.SelectorSetItem{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{
							ID: &fromID,
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatorRef: &mutatorRef,
							},
						},
					},
					To: []relationship.SelectorItem{
						{ID: &toID},
					},
				},
			},
		}
		rel := &relationship.RelationshipDefinition{
			Kind:             relationship.RelationshipDefinitionKind("hierarchical"),
			RelationshipType: "parent",
			SubType:          "alias",
			Status:           &relStatus,
			Selectors:        &selectorSet,
		}
		rel.ID = staticUUID(fmt.Sprintf("test-alias-%s", status))
		return rel
	}

	tests := []struct {
		status   string
		expected bool
	}{
		{"pending", false},
		{"approved", false},
		{"deleted", true},
		{"malformed", true},
	}

	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			rel := makeRel(tt.status)
			design := makePatternFile([]*component.ComponentDefinition{fromComp, toComp}, []*relationship.RelationshipDefinition{rel})
			result := p.IsInvalid(rel, design)
			if result != tt.expected {
				t.Errorf("IsInvalid(status=%q) = %v, want %v", tt.status, result, tt.expected)
			}
		})
	}
}

// MatchLabelsPolicy must produce identical relationship UUIDs across runs for
// the same input. Pre-fix, sibling identification leaked Go map iteration order
// (groupMap range) and pointer addresses (fmt.Sprintf("%v", selectorSetItem))
// into the generated IDs.
func TestMatchLabelsPolicyIdentificationIsDeterministic(t *testing.T) {
	pod := func(idHex string) *component.ComponentDefinition {
		c := &component.ComponentDefinition{
			Component: component.Component{Kind: "Pod"},
			Configuration: map[string]interface{}{
				"metadata": map[string]interface{}{
					"labels": map[string]interface{}{"app": "meshery", "tier": "api"},
				},
			},
		}
		c.ID, _ = uuid.FromString("00000000-0000-0000-0000-" + idHex)
		return c
	}
	podA, podB, podC := pod("00000000aaa1"), pod("00000000bbb2"), pod("00000000ccc3")

	makeRel := func() *relationship.RelationshipDefinition {
		kind := "Pod"
		refs := [][]string{{"configuration", "metadata", "labels"}}
		ss := relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{Kind: &kind, Match: &relationship.MatchSelector{Refs: &refs}}},
				To:   []relationship.SelectorItem{{Kind: &kind, Match: &relationship.MatchSelector{Refs: &refs}}},
			},
		}
		return &relationship.RelationshipDefinition{
			Kind:             relationship.RelationshipDefinitionKind("edge"),
			RelationshipType: "sibling",
			Selectors:        &relationship.SelectorSet{ss},
		}
	}

	design := makePatternFile([]*component.ComponentDefinition{podA, podB, podC}, nil)
	p := &MatchLabelsPolicy{}

	first := p.IdentifyRelationship(makeRel(), design)
	if len(first) == 0 {
		t.Fatal("expected at least one matchlabels relationship")
	}
	for i := 0; i < 5; i++ {
		again := p.IdentifyRelationship(makeRel(), design)
		if len(again) != len(first) {
			t.Fatalf("identification count drift: run %d got %d, first run %d", i, len(again), len(first))
		}
		for j := range first {
			if first[j].ID != again[j].ID {
				t.Fatalf("UUID drift run=%d index=%d: %v vs %v", i, j, first[j].ID, again[j].ID)
			}
		}
	}
}

// TestClusterRoleAndRoleBindingNoCrossScopeOrGhostRelationships tests issue #21988:
// Kind matching must be anchored so "Role" does not match "ClusterRole", and
// "RoleBinding" or "Binding" does not match "ClusterRoleBinding", including when
// Role and ClusterRole share the same metadata.name across scopes.
func TestClusterRoleAndRoleBindingNoCrossScopeOrGhostRelationships(t *testing.T) {
	crID, _ := uuid.FromString("00000000-0000-0000-0000-000000000001")
	crbID, _ := uuid.FromString("00000000-0000-0000-0000-000000000002")
	roleID, _ := uuid.FromString("00000000-0000-0000-0000-000000000003")
	rbID, _ := uuid.FromString("00000000-0000-0000-0000-000000000004")

	clusterRole := &component.ComponentDefinition{
		Component:      component.Component{Kind: "ClusterRole"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{"name": "admin"},
		},
	}
	clusterRole.ID = crID

	clusterRoleBinding := &component.ComponentDefinition{
		Component:      component.Component{Kind: "ClusterRoleBinding"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{
				"roleRef": map[string]interface{}{"name": "admin"},
			},
		},
	}
	clusterRoleBinding.ID = crbID

	role := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Role"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{"name": "admin"},
		},
	}
	role.ID = roleID

	roleBinding := &component.ComponentDefinition{
		Component:      component.Component{Kind: "RoleBinding"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{
				"roleRef": map[string]interface{}{"name": "admin"},
			},
		},
	}
	roleBinding.ID = rbID

	// gbkch: ClusterRoleBinding -> ClusterRole
	crbMutator := [][]string{{"configuration", "spec", "roleRef", "name"}}
	crMutated := [][]string{{"configuration", "metadata", "name"}}
	gbkchRel := &relationship.RelationshipDefinition{
		Kind:             relationship.Edge,
		RelationshipType: "non-binding",
		SubType:          "reference",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{
							Kind: strPtr("ClusterRoleBinding"),
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatorRef: &crbMutator,
							},
						},
					},
					To: []relationship.SelectorItem{
						{
							Kind: strPtr("ClusterRole"),
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatedRef: &crMutated,
							},
						},
					},
				},
			},
		},
	}
	gbkchRel.ID, _ = uuid.FromString("00000000-0000-0000-0000-000000000010")

	// keceb: RoleBinding -> Role
	rbMutator := [][]string{{"configuration", "spec", "roleRef", "name"}}
	roleMutated := [][]string{{"configuration", "metadata", "name"}}
	kecebRel := &relationship.RelationshipDefinition{
		Kind:             relationship.Edge,
		RelationshipType: "non-binding",
		SubType:          "reference",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors: &relationship.SelectorSet{
			{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{
							Kind: strPtr("RoleBinding"),
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatorRef: &rbMutator,
							},
						},
					},
					To: []relationship.SelectorItem{
						{
							Kind: strPtr("Role"),
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatedRef: &roleMutated,
							},
						},
					},
				},
			},
		},
	}
	kecebRel.ID, _ = uuid.FromString("00000000-0000-0000-0000-000000000020")

	policy := &EdgeNonBindingPolicy{}

	// Test 1: Design with only ClusterRole and ClusterRoleBinding
	// Expected: Exactly 1 edge from gbkch, 0 edges from keceb.
	designClusterOnly := makePatternFile([]*component.ComponentDefinition{clusterRole, clusterRoleBinding}, nil)
	gbkchMatches := policy.IdentifyRelationship(gbkchRel, designClusterOnly)
	if len(gbkchMatches) != 1 {
		t.Fatalf("Expected exactly 1 ClusterRoleBinding->ClusterRole relationship, got %d", len(gbkchMatches))
	}
	if fromComponentID(gbkchMatches[0]) != crbID.String() || toComponentID(gbkchMatches[0]) != crID.String() {
		t.Fatalf("Expected ClusterRoleBinding->ClusterRole relationship, got %s->%s", fromComponentID(gbkchMatches[0]), toComponentID(gbkchMatches[0]))
	}
	kecebGhostMatches := policy.IdentifyRelationship(kecebRel, designClusterOnly)
	if len(kecebGhostMatches) != 0 {
		t.Fatalf("Expected 0 relationships from RoleBinding->Role on ClusterRole/ClusterRoleBinding, got %d ghost relationship(s)", len(kecebGhostMatches))
	}

	// Test 2: Design with all 4 components sharing colliding name "admin" across scopes.
	// Expected: gbkch produces only ClusterRoleBinding->ClusterRole, keceb produces only RoleBinding->Role,
	// with zero duplicate ghost edges or cross-scope pairings (RoleBinding->ClusterRole or ClusterRoleBinding->Role).
	designAll := makePatternFile([]*component.ComponentDefinition{clusterRole, clusterRoleBinding, role, roleBinding}, nil)
	gbkchAll := policy.IdentifyRelationship(gbkchRel, designAll)
	if len(gbkchAll) != 1 {
		t.Fatalf("Expected exactly 1 gbkch relationship on full design, got %d", len(gbkchAll))
	}
	if fromComponentID(gbkchAll[0]) != crbID.String() || toComponentID(gbkchAll[0]) != crID.String() {
		t.Fatalf("Expected ClusterRoleBinding->ClusterRole relationship, got %s->%s", fromComponentID(gbkchAll[0]), toComponentID(gbkchAll[0]))
	}
	kecebAll := policy.IdentifyRelationship(kecebRel, designAll)
	if len(kecebAll) != 1 {
		t.Fatalf("Expected exactly 1 keceb relationship on full design, got %d", len(kecebAll))
	}
	if fromComponentID(kecebAll[0]) != rbID.String() || toComponentID(kecebAll[0]) != roleID.String() {
		t.Fatalf("Expected RoleBinding->Role relationship, got %s->%s", fromComponentID(kecebAll[0]), toComponentID(kecebAll[0]))
	}
}

type cancellingPolicy struct {
	cancel context.CancelFunc
	calls  *int
}

type cancelOnErrContext struct {
	context.Context
	cancel   context.CancelFunc
	errCalls int
	cancelAt int
}

func (c *cancelOnErrContext) Err() error {
	c.errCalls++
	if c.errCalls == c.cancelAt {
		c.cancel()
	}
	return c.Context.Err()
}

func (p *cancellingPolicy) Identifier() string { return "cancelling-test-policy" }

func (p *cancellingPolicy) IsImplicatedBy(*relationship.RelationshipDefinition) bool {
	*p.calls++
	if p.cancel != nil {
		p.cancel()
	}
	return false
}

func (p *cancellingPolicy) IsInvalid(*relationship.RelationshipDefinition, *pattern.PatternFile) bool {
	return false
}

func (p *cancellingPolicy) AlreadyExists(*relationship.RelationshipDefinition, *pattern.PatternFile) bool {
	return false
}

func (p *cancellingPolicy) IdentifyRelationship(*relationship.RelationshipDefinition, *pattern.PatternFile) []*relationship.RelationshipDefinition {
	return nil
}

func (p *cancellingPolicy) SideEffects(*relationship.RelationshipDefinition, *pattern.PatternFile) []PolicyAction {
	return nil
}

func TestGoEngineEvaluateDesignContextCancelledBeforeStart(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("logger.New failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	calls := 0
	engine := &GoEngine{
		log: log,
		policies: []RelationshipPolicy{
			&cancellingPolicy{calls: &calls},
		},
	}

	_, evalErr := engine.EvaluateDesign(ctx, pattern.PatternFile{}, nil)
	if !errors.Is(evalErr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", evalErr)
	}
	if calls != 0 {
		t.Fatalf("expected 0 policy calls when context is already cancelled, got %d", calls)
	}
}

func TestGoEngineEvaluateDesignContextCancelledMidPass(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("logger.New failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	firstCalls := 0
	secondCalls := 0

	engine := &GoEngine{
		log: log,
		policies: []RelationshipPolicy{
			&cancellingPolicy{cancel: cancel, calls: &firstCalls},
			&cancellingPolicy{calls: &secondCalls},
		},
	}

	design := pattern.PatternFile{
		Relationships: []*relationship.RelationshipDefinition{{}},
	}
	_, evalErr := engine.EvaluateDesign(ctx, design, nil)
	if !errors.Is(evalErr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", evalErr)
	}
	if firstCalls != 1 {
		t.Fatalf("expected first policy to run once before cancellation, got %d", firstCalls)
	}
	if secondCalls != 0 {
		t.Fatalf("expected second policy not to run after cancellation, got %d", secondCalls)
	}
}

func TestGoEngineEvaluateDesignContextCancelledDuringResponseAssembly(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("logger.New failed: %v", err)
	}

	baseCtx, cancel := context.WithCancel(context.Background())
	ctx := &cancelOnErrContext{
		Context:  baseCtx,
		cancel:   cancel,
		cancelAt: 5,
	}
	engine := &GoEngine{log: log}

	_, evalErr := engine.EvaluateDesign(ctx, pattern.PatternFile{}, nil)
	if !errors.Is(evalErr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", evalErr)
	}
}
