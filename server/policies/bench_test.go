package policies

import (
	"context"
	"testing"

	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// benchTypedDesign returns a realistic design with components and an approved relationship.
func benchTypedDesign() *pattern.PatternFile {
	ns, deploy, svc := benchTypedComponents()
	rel := benchTypedRelationship(ns, deploy)
	return &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{ns, deploy, svc},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}
}

// benchTypedComponents returns the three components used by benchTypedDesign.
func benchTypedComponents() (ns, deploy, svc *component.ComponentDefinition) {
	ns = &component.ComponentDefinition{
		Component:      component.Component{Kind: "Namespace"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration:  map[string]interface{}{"name": "default"},
	}
	ns.ID = staticUUID("ns-1")

	deploy = &component.ComponentDefinition{
		Component:      component.Component{Kind: "Deployment"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration:  map[string]interface{}{"namespace": "default", "replicas": float64(3)},
	}
	deploy.ID = staticUUID("deploy-1")

	svc = &component.ComponentDefinition{
		Component:      component.Component{Kind: "Service"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration:  map[string]interface{}{"namespace": "default", "port": float64(80)},
	}
	svc.ID = staticUUID("svc-1")

	return ns, deploy, svc
}

// benchTypedRelationship builds the approved hierarchical relationship between ns and deploy.
func benchTypedRelationship(ns, deploy *component.ComponentDefinition) *relationship.RelationshipDefinition {
	mutatorRef := relationship.MutatorRef{[]string{"configuration", "name"}}
	mutatedRef := relationship.MutatedRef{[]string{"configuration", "namespace"}}
	relStatus := relationship.RelationshipDefinitionStatus("approved")
	selectorSet := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{
					{
						ID:   &ns.ID,
						Kind: strPtr("Namespace"),
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatorRef: &mutatorRef,
						},
					},
				},
				To: []relationship.SelectorItem{
					{
						ID:   &deploy.ID,
						Kind: strPtr("Deployment"),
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
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors:        &selectorSet,
	}
	rel.ID, _ = uuidFromString("rel-1")
	return rel
}

// benchTypedRelDefs returns the registered relationship definitions to evaluate against.
func benchTypedRelDefs() []*relationship.RelationshipDefinition {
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
	relDef.ID, _ = uuidFromString("rel-def-1")
	return []*relationship.RelationshipDefinition{relDef}
}

// benchOrphanDesign returns a design whose relationship references a Deployment
// that is absent from the design.
func benchOrphanDesign() *pattern.PatternFile {
	ns, deploy, _ := benchTypedComponents()
	return &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{ns},
		Relationships: []*relationship.RelationshipDefinition{benchTypedRelationship(ns, deploy)},
	}
}

// TestHierarchicalEvaluationSteps covers the validate and identify steps on the
// same designs the benchmarks below measure.
func TestHierarchicalEvaluationSteps(t *testing.T) {
	t.Run("match_values", func(t *testing.T) {
		if !matchValues("default", "default", "equal") {
			t.Fatal("matchValues should return true for equal values")
		}
	})

	t.Run("from_and_to_components_exist", func(t *testing.T) {
		design := benchTypedDesign()
		if !fromAndToComponentsExist(design.Relationships[0], design) {
			t.Fatal("fromAndToComponentsExist should return true")
		}
	})

	t.Run("from_and_to_missing_component", func(t *testing.T) {
		design := benchOrphanDesign()
		if fromAndToComponentsExist(design.Relationships[0], design) {
			t.Fatal("fromAndToComponentsExist should return false when deploy-1 is missing")
		}
	})

	t.Run("validation_invalidates_orphaned_relationship", func(t *testing.T) {
		actions := validateRelationshipsInDesign(benchOrphanDesign(), &HierarchicalParentChildPolicy{})
		if len(actions) != 1 {
			t.Fatalf("expected 1 validation action, got %d", len(actions))
		}
		if actions[0].Op != UpdateRelationshipOp {
			t.Fatalf("expected %s, got %s", UpdateRelationshipOp, actions[0].Op)
		}
		if actions[0].StringValue != "deleted" {
			t.Fatalf("expected status deleted, got %v", actions[0].StringValue)
		}
	})

	t.Run("identify_skips_existing_relationship", func(t *testing.T) {
		actions := identifyRelationshipsInDesign(benchTypedDesign(), benchTypedRelDefs(), &HierarchicalParentChildPolicy{})
		if len(actions) != 0 {
			t.Errorf("expected no new relationships because rel-1 already exists, got %d", len(actions))
		}
	})
}

func BenchmarkValidation(b *testing.B) {
	design := benchOrphanDesign()
	policy := &HierarchicalParentChildPolicy{}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		validateRelationshipsInDesign(design, policy)
	}
}

func BenchmarkIdentify(b *testing.B) {
	design := benchTypedDesign()
	relDefs := benchTypedRelDefs()
	policy := &HierarchicalParentChildPolicy{}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		identifyRelationshipsInDesign(design, relDefs, policy)
	}
}

func BenchmarkActions(b *testing.B) {
	design := benchTypedDesign()
	policy := &HierarchicalParentChildPolicy{}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		generateActionsToApplyOnDesign(design, policy)
	}
}

// BenchmarkFullPipeline benchmarks the full evaluation pipeline.
func BenchmarkFullPipeline(b *testing.B) {
	relDefs := benchTypedRelDefs()
	log, _ := logger.New("bench", logger.Options{Format: logger.SyslogLogFormat})
	engine := NewGoEngine(log)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _ = engine.evaluate(context.Background(), deepCopyDesign(benchTypedDesign()), relDefs)
	}
}

// BenchmarkMatchValues measures a single rule evaluation.
func BenchmarkMatchValues(b *testing.B) {
	for i := 0; i < b.N; i++ {
		matchValues("default", "default", "equal")
	}
}
