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
		Component: component.Component{
			Kind: "RoleBinding",
		},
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

	// applyActionsToDesign
	updated, errs := applyActionsToDesign(design, []PolicyAction{
		{
			Op:          UpdateComponentConfigurationOp,
			ID:          id.String(),
			UpdatePath:  []string{"configuration", "metadata", "name"},
			UpdateValue: "demo",
		},
		{
			Op: DeleteComponentOp,
			ID: id.String(),
		},
		{
			Op: AddComponentOp,
			Component: &component.ComponentDefinition{
				ID:        uuid.Must(uuid.NewV4()),
				Component: component.Component{Kind: "Role"},
			},
		},
	})
	if len(errs) != 0 {
		t.Fatalf("applyActionsToDesign returned unexpected errors: %v", errs)
	}
	if updated == nil {
		t.Fatal("applyActionsToDesign returned nil design")
	}

	// Binding component filters
	if got := filterComponentsByKindTyped(design.Components, "RoleBinding"); len(got) != 1 || got[0] != comp {
		t.Fatalf("filterComponentsByKindTyped = %v, want only the valid component", got)
	}
	kind := "RoleBinding"
	bindingSelectors := []relationship.SelectorItem{{
		Kind: &kind,
	}}
	if got := filterComponentsBySelectorsTyped(design.Components, bindingSelectors); len(got) != 1 || got[0] != comp {
		t.Fatalf("filterComponentsBySelectorsTyped = %v, want only the valid component", got)
	}

	// EvaluateDesign
	if _, err := NewGoEngine(nilTestLogger{}).EvaluateDesign(context.Background(), *design, nil); err != nil {
		t.Fatalf("EvaluateDesign returned unexpected error: %v", err)
	}
}
