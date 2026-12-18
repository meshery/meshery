package policies

import (
	"testing"

	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

func modelVersionComponent(kind, version string) *component.ComponentDefinition {
	return &component.ComponentDefinition{
		Component: component.Component{Kind: kind},
		ModelReference: modelv1beta1.ModelReference{
			Name:  "kubernetes",
			Model: modelv1beta1.Model{Version: core.SemverString(version)},
		},
	}
}

func TestIsRelationshipFeasible_ModelVersionConstraints(t *testing.T) {
	comp := modelVersionComponent("Namespace", "v1.26.1")

	tests := []struct {
		name          string
		selectorModel *modelv1beta1.ModelReference
		want          bool
	}{
		{name: "empty selector version", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes"}, want: true},
		{name: "wildcard selector version", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "*"}}, want: true},
		{name: "greater than or equal matches", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: ">=v1.25.0"}}, want: true},
		{name: "greater than equal version matches", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: ">=v1.26.1"}}, want: true},
		{name: "greater than does not match equal", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: ">v1.26.1"}}, want: false},
		{name: "greater than matches newer", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: ">v1.26.0"}}, want: true},
		{name: "less than matches older", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "<v1.27.0"}}, want: true},
		{name: "less than or equal matches", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "<=v1.26.1"}}, want: true},
		{name: "less than does not match equal", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "<v1.26.1"}}, want: false},
		{name: "exact version matches", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "v1.26.1"}}, want: true},
		{name: "exact version without v prefix matches", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "1.26.1"}}, want: true},
		{name: "exact version mismatch", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "v1.25.2"}}, want: false},
		{name: "not equal constraint matches different version", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "!=v1.25.2"}}, want: true},
		{name: "not equal constraint rejects same version", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "!=v1.26.1"}}, want: false},
		{name: "outer model reference version matches", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Version: ">=v1.25.0"}, want: true},
		{name: "invalid constraint falls back to exact comparison", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: ">=not-semver"}}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sel := relationship.SelectorItem{
				Kind:  strPtr("Namespace"),
				Model: tt.selectorModel,
			}
			if got := isRelationshipFeasible(sel, comp); got != tt.want {
				t.Fatalf("isRelationshipFeasible() = %v, want %v", got, tt.want)
			}
			if got := anySelectorMatches(comp, sel); got != tt.want {
				t.Fatalf("anySelectorMatches() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsRelationshipFeasible_ModelVersionFallbacks(t *testing.T) {
	compOuter := &component.ComponentDefinition{
		Component: component.Component{Kind: "Namespace"},
		ModelReference: modelv1beta1.ModelReference{
			Name:    "kubernetes",
			Version: "v1.26.1",
		},
	}
	sel := relationship.SelectorItem{Kind: strPtr("Namespace"), Model: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: ">=v1.25.0"}}}
	if !isRelationshipFeasible(sel, compOuter) {
		t.Fatal("expected outer ModelReference.Version fallback to satisfy constraint")
	}

	compMissing := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Namespace"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
	}
	if isRelationshipFeasible(sel, compMissing) {
		t.Fatal("expected version constraint to reject component with no model version")
	}
	if !isRelationshipFeasible(relationship.SelectorItem{Kind: strPtr("Namespace"), Model: &modelv1beta1.ModelReference{Name: "kubernetes"}}, compMissing) {
		t.Fatal("expected unversioned selector to accept component with no model version")
	}
}
