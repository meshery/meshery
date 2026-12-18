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

func TestIsRelationshipFeasible_ModelVersionWildcardsAndRanges(t *testing.T) {
	tests := []struct {
		name          string
		componentVer  string
		selectorModel *modelv1beta1.ModelReference
		want          bool
	}{
		{name: "x matches all", componentVer: "v1.26.1", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "x"}}, want: true},
		{name: "X matches all", componentVer: "v1.26.1", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "X"}}, want: true},
		{name: "x wildcard matches unparseable component", componentVer: "legacy", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "x"}}, want: true},
		{name: "patch wildcard matches", componentVer: "v1.26.1", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "v1.26.*"}}, want: true},
		{name: "minor wildcard matches", componentVer: "v1.26.1", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "1.x"}}, want: true},
		{name: "major wildcard matches other major", componentVer: "v2.1.1", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "2.*"}}, want: true},
		{name: "major wildcard rejects other major", componentVer: "v1.26.1", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "2.*"}}, want: false},
		{name: "or constraint matches second branch", componentVer: "v1.27.0", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "v1.25.0||v1.27.0"}}, want: true},
		{name: "or constraint rejects between branches", componentVer: "v1.26.1", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "v1.25.0||v1.27.0"}}, want: false},
		{name: "caret constraint matches", componentVer: "v1.26.1", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "^v1.25.0"}}, want: true},
		{name: "non-semver legacy values match exact string", componentVer: "legacy-build", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "legacy-build"}}, want: true},
		{name: "non-semver legacy values mismatch", componentVer: "legacy-build", selectorModel: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: "other-build"}}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			comp := modelVersionComponent("Namespace", tt.componentVer)
			sel := relationship.SelectorItem{Kind: strPtr("Namespace"), Model: tt.selectorModel}
			if got := isRelationshipFeasible(sel, comp); got != tt.want {
				t.Fatalf("isRelationshipFeasible() = %v, want %v", got, tt.want)
			}
			if got := anySelectorMatches(comp, sel); got != tt.want {
				t.Fatalf("anySelectorMatches() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsRelationshipFeasible_ModelVersionPrereleases(t *testing.T) {
	tests := []struct {
		name         string
		componentVer string
		constraint   string
		want         bool
	}{
		{name: "rc satisfies lower bound", componentVer: "v1.38.0-rc.1", constraint: ">=v1.25.0", want: true},
		{name: "alpha satisfies lower bound", componentVer: "v1.35.0-alpha.2", constraint: ">=v1.25.0", want: true},
		{name: "prerelease below lower bound rejected", componentVer: "v1.24.0-rc.1", constraint: ">=v1.25.0", want: false},
		{name: "exact prerelease matches", componentVer: "v1.35.0-alpha.2", constraint: "v1.35.0-alpha.2", want: true},
		{name: "release does not match prerelease", componentVer: "v1.35.0", constraint: "v1.35.0-alpha.2", want: false},
		{name: "prerelease does not match release", componentVer: "v1.35.0-alpha.2", constraint: "v1.35.0", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			comp := modelVersionComponent("Namespace", tt.componentVer)
			sel := relationship.SelectorItem{
				Kind:  strPtr("Namespace"),
				Model: &modelv1beta1.ModelReference{Name: "kubernetes", Model: modelv1beta1.Model{Version: core.SemverString(tt.constraint)}},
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

func TestIdentifyBindingRelationships_SelectorModelVersionConstraints(t *testing.T) {
	tests := []struct {
		name           string
		bindingVersion string
		want           int
	}{
		{name: "binding satisfies constraint", bindingVersion: "v1.26.1", want: 1},
		{name: "binding below constraint rejected", bindingVersion: "v1.24.0", want: 0},
		{name: "binding missing version rejected", bindingVersion: "", want: 0},
		{name: "binding prerelease satisfies constraint", bindingVersion: "v1.38.0-rc.1", want: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			design, relDef := buildWildcardBindingFixture(1, map[string]int{})
			versions := map[string]string{
				"Role":           "v1.26.1",
				"RoleBinding":    tt.bindingVersion,
				"ServiceAccount": "v1.26.1",
			}
			for _, comp := range design.Components {
				comp.ModelReference = modelv1beta1.ModelReference{
					Name:  "kubernetes",
					Model: modelv1beta1.Model{Version: core.SemverString(versions[comp.Component.Kind])},
				}
			}
			selectorSet := (*relDef.Selectors)[0]
			selectorSet.Allow.From[0].Model = &modelv1beta1.ModelReference{
				Name:  "kubernetes",
				Model: modelv1beta1.Model{Version: ">=v1.25.0"},
			}
			selectorSet.Allow.To[0].Model = &modelv1beta1.ModelReference{
				Name:  "kubernetes",
				Model: modelv1beta1.Model{Version: ">=v1.25.0"},
			}
			(*relDef.Selectors)[0] = selectorSet

			if got := identifyBindingRelationships(relDef, design); len(got) != tt.want {
				t.Fatalf("identified %d relationships, want %d", len(got), tt.want)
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
