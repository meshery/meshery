package policies

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

type nilTestLogger struct{}

func (nilTestLogger) Info(_ ...any)            {}
func (nilTestLogger) Warnf(_ string, _ ...any) {}

func TestPoliciesSkipNilDesignComponents(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	comp := &component.ComponentDefinition{
		ID: id,
		ModelReference: model.ModelReference{
			Name: "kubernetes",
		},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{
				"labels": map[string]interface{}{"env": "prod"},
			},
		},
	}
	design := &pattern.PatternFile{
		Components: []*component.ComponentDefinition{nil, comp, nil},
	}

	// componentDeclarationByID
	if got := componentDeclarationByID(design, id.String()); got != comp {
		t.Fatalf("componentDeclarationByID returned %v, want %v", got, comp)
	}

	// getModelsInDesign
	models := getModelsInDesign(design)
	if len(models) != 1 || models[0] != "kubernetes" {
		t.Fatalf("getModelsInDesign = %v, want [kubernetes]", models)
	}

	// isOutdatedTagSet
	status := relationship.Approved
	mutator := [][]string{{"env"}}
	selectors := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{
					{
						ID: &id,
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatorRef: &mutator,
						},
					},
				},
			},
		},
	}
	rel := &relationship.RelationshipDefinition{
		Status:    &status,
		Selectors: &selectors,
	}
	if isOutdatedTagSet(rel, design) {
		t.Fatalf("isOutdatedTagSet returned true for valid TagSet with nil sibling components")
	}

	// applyComponentConfigPatches
	errs := applyComponentConfigPatches(design, []PolicyAction{
		{
			Op:          UpdateComponentConfigurationOp,
			ID:          id.String(),
			UpdatePath:  []string{"configuration", "metadata", "name"},
			UpdateValue: "demo",
		},
	})
	if len(errs) != 0 {
		t.Fatalf("applyComponentConfigPatches returned unexpected errors: %v", errs)
	}

	// EvaluateDesign
	if _, err := NewGoEngine(nilTestLogger{}).EvaluateDesign(context.Background(), *design, nil); err != nil {
		t.Fatalf("EvaluateDesign returned unexpected error: %v", err)
	}
}
