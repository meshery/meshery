package policies

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// marshalProbe counts how many times the component holding it is JSON
// encoded. toGenericMap is a JSON round-trip, so placing a probe in a
// component's configuration turns every conversion of that component into a
// visible increment without touching the code under test.
type marshalProbe struct {
	owner  string
	counts map[string]int
}

func (p marshalProbe) MarshalJSON() ([]byte, error) {
	p.counts[p.owner]++
	return []byte(`"probe"`), nil
}

// buildWildcardBindingFixture returns n Role/RoleBinding/ServiceAccount
// triples wired through a binding relationship whose RoleBinding -> SA side
// uses the "_" array wildcard (subjects/_/name), the shape real Kubernetes
// RBAC relationships use. Every RoleBinding has two subjects; only the last
// one (which "_" resolves to) names the ServiceAccount of the same index.
func buildWildcardBindingFixture(n int, counts map[string]int) (*pattern.PatternFile, *relationship.RelationshipDefinition) {
	probe := func(owner string) marshalProbe { return marshalProbe{owner: owner, counts: counts} }

	comps := make([]*component.ComponentDefinition, 0, 3*n)
	for i := 0; i < n; i++ {
		roleName, rbName, saName := fmt.Sprintf("role-%d", i), fmt.Sprintf("rb-%d", i), fmt.Sprintf("sa-%d", i)

		role := &component.ComponentDefinition{
			Component:     component.Component{Kind: "Role"},
			Configuration: map[string]interface{}{"name": roleName, "probe": probe(roleName)},
		}
		role.ID = staticUUID(roleName)

		rb := &component.ComponentDefinition{
			Component: component.Component{Kind: "RoleBinding"},
			Configuration: map[string]interface{}{
				"roleRef": map[string]interface{}{"name": roleName},
				"subjects": []interface{}{
					map[string]interface{}{"name": "not-the-last-subject"},
					map[string]interface{}{"name": saName},
				},
				"probe": probe(rbName),
			},
		}
		rb.ID = staticUUID(rbName)

		sa := &component.ComponentDefinition{
			Component:     component.Component{Kind: "ServiceAccount"},
			Configuration: map[string]interface{}{"name": saName, "probe": probe(saName)},
		}
		sa.ID = staticUUID(saName)

		comps = append(comps, role, rb, sa)
	}

	roleMutatorRef := relationship.MutatorRef{[]string{"configuration", "name"}}
	rbMutatedRef := relationship.MutatedRef{[]string{"configuration", "roleRef", "name"}}
	rbMutatorRef := relationship.MutatorRef{[]string{"configuration", "subjects", "_", "name"}}
	saMutatedRef := relationship.MutatedRef{[]string{"configuration", "name"}}

	fromMatchFrom := []relationship.MatchSelectorItem{{Kind: "self", MutatorRef: &roleMutatorRef}}
	fromMatchTo := []relationship.MatchSelectorItem{{Kind: "RoleBinding", MutatedRef: &rbMutatedRef}}
	toMatchFrom := []relationship.MatchSelectorItem{{Kind: "RoleBinding", MutatorRef: &rbMutatorRef}}
	toMatchTo := []relationship.MatchSelectorItem{{Kind: "self", MutatedRef: &saMutatedRef}}

	relDef := &relationship.RelationshipDefinition{
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "binding",
		Selectors: &relationship.SelectorSet{
			relationship.SelectorSetItem{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{Kind: strPtr("Role"), Match: &relationship.MatchSelector{From: &fromMatchFrom, To: &fromMatchTo}},
					},
					To: []relationship.SelectorItem{
						{Kind: strPtr("ServiceAccount"), Match: &relationship.MatchSelector{From: &toMatchFrom, To: &toMatchTo}},
					},
				},
			},
		},
	}
	relDef.ID = staticUUID("rel-binding-wildcard")

	return &pattern.PatternFile{Components: comps}, relDef
}

// identifiedTriples returns "from->binding->to" component names for each
// identified relationship, sorted, so tests can compare results exactly.
func identifiedTriples(t *testing.T, rels []*relationship.RelationshipDefinition, design *pattern.PatternFile) []string {
	t.Helper()
	nameOf := func(id string) string {
		c := componentDeclarationByID(design, id)
		if c == nil {
			t.Fatalf("identified relationship references unknown component %s", id)
		}
		name, _ := c.Configuration["name"].(string)
		if name == "" {
			// RoleBindings carry no top-level name; use the role they reference.
			if ref, ok := c.Configuration["roleRef"].(map[string]interface{}); ok {
				name = "rb(" + ref["name"].(string) + ")"
			}
		}
		return name
	}

	out := make([]string, 0, len(rels))
	for _, rel := range rels {
		ss := (*rel.Selectors)[0]
		from := ss.Allow.From[0]
		to := ss.Allow.To[0]
		bindingID := (*from.Match.To)[0].ID.String()
		out = append(out, fmt.Sprintf("%s->%s->%s", nameOf(from.ID.String()), nameOf(bindingID), nameOf(to.ID.String())))
	}
	sort.Strings(out)
	return out
}

// TestIdentifyBindingRelationshipsConvertsEachComponentOnce guards against
// identification re-encoding a component for every candidate pair it is
// part of. Each component may be converted to a generic map at most once per
// identification pass.
func TestIdentifyBindingRelationshipsConvertsEachComponentOnce(t *testing.T) {
	const n = 8
	counts := map[string]int{}
	design, relDef := buildWildcardBindingFixture(n, counts)

	rels := identifyBindingRelationships(relDef, design)
	if len(rels) != n {
		t.Fatalf("expected %d identified relationships, got %d", n, len(rels))
	}

	for owner, c := range counts {
		if c > 1 {
			t.Errorf("component %s was converted %d times during one identification pass, want at most 1", owner, c)
		}
	}
}

// TestIdentifyBindingRelationshipsWildcardResolution checks that "_" paths
// keep resolving against the right component's own array once conversions
// are shared across candidate pairs: each RoleBinding must link only to the
// ServiceAccount named by its last subject.
func TestIdentifyBindingRelationshipsWildcardResolution(t *testing.T) {
	const n = 4
	design, relDef := buildWildcardBindingFixture(n, map[string]int{})

	got := identifiedTriples(t, identifyBindingRelationships(relDef, design), design)

	want := make([]string, 0, n)
	for i := 0; i < n; i++ {
		want = append(want, fmt.Sprintf("role-%d->rb(role-%d)->sa-%d", i, i, i))
	}
	sort.Strings(want)

	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("identified relationships mismatch\n got: %v\nwant: %v", got, want)
	}
}

// TestIdentifyBindingRelationshipsWildcardPerComponentArrayLength makes sure
// a shared conversion is keyed by component: RoleBindings whose subjects
// arrays have different lengths must each resolve "_" to their own last index.
func TestIdentifyBindingRelationshipsWildcardPerComponentArrayLength(t *testing.T) {
	design, relDef := buildWildcardBindingFixture(2, map[string]int{})

	// rb-1 gets a third subject naming sa-0. "_" must now resolve to index 2
	// for rb-1 (-> sa-0) while rb-0 keeps resolving to index 1 (-> sa-0).
	for _, c := range design.Components {
		if c.ID == staticUUID("rb-1") {
			subjects := c.Configuration["subjects"].([]interface{})
			c.Configuration["subjects"] = append(subjects, map[string]interface{}{"name": "sa-0"})
		}
	}

	got := identifiedTriples(t, identifyBindingRelationships(relDef, design), design)
	want := []string{
		"role-0->rb(role-0)->sa-0",
		"role-1->rb(role-1)->sa-0",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("identified relationships mismatch\n got: %v\nwant: %v", got, want)
	}
}

// TestIsValidBindingTypedSkipsConversionWithoutWildcard checks that a pair
// whose ref paths contain no "_" wildcard is validated without converting
// either component: the generic map is only needed to resolve wildcards.
func TestIsValidBindingTypedSkipsConversionWithoutWildcard(t *testing.T) {
	counts := map[string]int{}
	design, relDef := buildWildcardBindingFixture(1, counts)

	var role, rb *component.ComponentDefinition
	for _, c := range design.Components {
		switch c.Component.Kind {
		case "Role":
			role = c
		case "RoleBinding":
			rb = c
		}
	}

	// Role -> RoleBinding uses configuration/name and configuration/roleRef/name.
	fromSel := (*relDef.Selectors)[0].Allow.From[0]
	if !isValidBindingTyped(role, rb, fromSel, design) {
		t.Fatal("expected role-0 and its RoleBinding to be a valid binding")
	}
	if total := counts["role-0"] + counts["rb-0"]; total != 0 {
		t.Errorf("components were converted %d times for a pair with no wildcard paths, want 0", total)
	}
}

// TestIsValidBindingCachesNonConfigurationLookups checks that a pair whose
// ref paths do not start with "configuration" is validated without
// converting either component more than once per pass: those lookups go
// through the same per-pass cache as wildcard resolution.
func TestIsValidBindingCachesNonConfigurationLookups(t *testing.T) {
	counts := map[string]int{}
	design, _ := buildWildcardBindingFixture(1, counts)

	var role, rb *component.ComponentDefinition
	for _, c := range design.Components {
		switch c.Component.Kind {
		case "Role":
			role = c
		case "RoleBinding":
			rb = c
		}
	}

	// Both components share a display name, so a ["displayName"] ref pair
	// matches. DisplayName lives outside "configuration", so without the
	// cache it would be converted once per candidate check.
	role.DisplayName = "shared-name"
	rb.DisplayName = "shared-name"

	sel := relationship.SelectorItem{
		Kind: strPtr("RoleBinding"),
		Match: &relationship.MatchSelector{
			From: &[]relationship.MatchSelectorItem{{Kind: "self", MutatorRef: &relationship.MutatorRef{[]string{"displayName"}}}},
			To:   &[]relationship.MatchSelectorItem{{Kind: "RoleBinding", MutatedRef: &relationship.MutatedRef{[]string{"displayName"}}}},
		},
	}

	maps := componentMapCache{}
	for i := 0; i < 4; i++ {
		if !isValidBinding(role, rb, sel, design, maps) {
			t.Fatal("expected role-0 and rb-0 to be a valid binding on displayName")
		}
	}
	for owner, c := range counts {
		if c > 1 {
			t.Errorf("component %s was converted %d times for non-configuration lookups, want at most 1", owner, c)
		}
	}
}

// TestIsValidBindingCachesAliasParentLookups checks that a configuration
// lookup on an aliased component converts the alias parent at most once per
// pass: the parent's map comes from the same per-pass cache, not from a
// fresh conversion on every candidate check.
func TestIsValidBindingCachesAliasParentLookups(t *testing.T) {
	counts := map[string]int{}
	design, relDef := buildWildcardBindingFixture(1, counts)

	var role, rb *component.ComponentDefinition
	for _, c := range design.Components {
		switch c.Component.Kind {
		case "Role":
			role = c
		case "RoleBinding":
			rb = c
		}
	}

	// Alias role-0 to a parent component whose configuration names the role
	// the RoleBinding references, so the ["configuration", "name"] lookup on
	// role-0 reads the parent's configuration through the alias.
	parent := &component.ComponentDefinition{
		Component:     component.Component{Kind: "Role"},
		Configuration: map[string]interface{}{"name": "role-0", "probe": marshalProbe{owner: "parent-0", counts: counts}},
	}
	parent.ID = staticUUID("parent-0")
	design.Components = append(design.Components, parent)

	aliases := map[string]core.ResolvedAlias{
		role.ID.String(): {
			AliasComponentId:     role.ID,
			ResolvedParentId:     parent.ID,
			ResolvedRefFieldPath: []string{"configuration"},
		},
	}
	design.Metadata = &pattern.PatternFile_Metadata{ResolvedAliases: &aliases}

	// Role -> RoleBinding uses configuration/name and configuration/roleRef/name.
	fromSel := (*relDef.Selectors)[0].Allow.From[0]

	maps := componentMapCache{}
	for i := 0; i < 4; i++ {
		if !isValidBinding(role, rb, fromSel, design, maps) {
			t.Fatal("expected role-0 and rb-0 to be a valid binding through the alias")
		}
	}
	for owner, c := range counts {
		if c > 1 {
			t.Errorf("component %s was converted %d times for alias-parent lookups, want at most 1", owner, c)
		}
	}
	if counts["parent-0"] != 1 {
		t.Errorf("alias parent was converted %d times, want exactly 1", counts["parent-0"])
	}
}

// TestIdentifyBindingRelationships_SelectorModelIsolation checks that a
// binding is only identified when every component belongs to the model the
// selectors name. The selectors say kubernetes, so a foreign model Role,
// RoleBinding or ServiceAccount must not be bound as if it were kubernetes,
// while the all kubernetes control still identifies one relationship.
func TestIdentifyBindingRelationships_SelectorModelIsolation(t *testing.T) {
	setup := func(roleModel, bindingModel, saModel string) (*pattern.PatternFile, *relationship.RelationshipDefinition) {
		design, relDef := buildWildcardBindingFixture(1, map[string]int{})

		models := map[string]string{
			"Role":           roleModel,
			"RoleBinding":    bindingModel,
			"ServiceAccount": saModel,
		}
		for _, comp := range design.Components {
			comp.ModelReference = modelv1beta1.ModelReference{Name: models[comp.Component.Kind]}
		}

		selectorSet := (*relDef.Selectors)[0]
		selectorSet.Allow.From[0].Model = &modelv1beta1.ModelReference{Name: "kubernetes"}
		selectorSet.Allow.To[0].Model = &modelv1beta1.ModelReference{Name: "kubernetes"}
		(*relDef.Selectors)[0] = selectorSet

		return design, relDef
	}

	tests := []struct {
		name         string
		roleModel    string
		bindingModel string
		saModel      string
		want         int
	}{
		{"all kubernetes control", "kubernetes", "kubernetes", "kubernetes", 1},
		{"foreign ServiceAccount", "kubernetes", "kubernetes", "istio", 0},
		{"foreign Role", "aws-iam-controller", "kubernetes", "kubernetes", 0},
		{"foreign RoleBinding", "kubernetes", "istio", "kubernetes", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			design, relDef := setup(tt.roleModel, tt.bindingModel, tt.saModel)
			got := identifyBindingRelationships(relDef, design)
			if len(got) != tt.want {
				t.Errorf("identified %d relationships, want %d", len(got), tt.want)
			}
		})
	}
}

// TestIdentifyBindingRelationshipsAbsentOrEmptySelectorModel checks that an
// absent, empty or wildcard selector model does not reject an otherwise
// valid binding, while both selectors naming kubernetes still reject a
// foreign model binding in the isolation test above.
func TestIdentifyBindingRelationshipsAbsentOrEmptySelectorModel(t *testing.T) {
	tests := []struct {
		name  string
		clear func(*relationship.SelectorSetItem)
	}{
		{
			name: "absent from selector model",
			clear: func(selectorSet *relationship.SelectorSetItem) {
				selectorSet.Allow.From[0].Model = nil
			},
		},
		{
			name: "empty from selector model",
			clear: func(selectorSet *relationship.SelectorSetItem) {
				selectorSet.Allow.From[0].Model = &modelv1beta1.ModelReference{Name: ""}
			},
		},
		{
			name: "wildcard to selector model",
			clear: func(selectorSet *relationship.SelectorSetItem) {
				selectorSet.Allow.To[0].Model = &modelv1beta1.ModelReference{Name: "*"}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			design, relDef := buildWildcardBindingFixture(1, map[string]int{})
			models := map[string]string{
				"Role":           "kubernetes",
				"RoleBinding":    "istio",
				"ServiceAccount": "kubernetes",
			}
			for _, comp := range design.Components {
				comp.ModelReference = modelv1beta1.ModelReference{Name: models[comp.Component.Kind]}
			}
			selectorSet := (*relDef.Selectors)[0]
			selectorSet.Allow.From[0].Model = &modelv1beta1.ModelReference{Name: "kubernetes"}
			selectorSet.Allow.To[0].Model = &modelv1beta1.ModelReference{Name: "kubernetes"}
			tt.clear(&selectorSet)
			(*relDef.Selectors)[0] = selectorSet

			got := identifyBindingRelationships(relDef, design)
			if len(got) != 1 {
				t.Fatalf("identified %d relationships, want 1", len(got))
			}
		})
	}
}

func TestIdentifyBindingRelationshipsFallsBackToModelName(t *testing.T) {
	tests := []struct {
		name           string
		modelReference string
		modelName      string
		want           int
	}{
		{"empty reference uses model name", "", "kubernetes", 1},
		{"reference name takes precedence over model name", "istio", "kubernetes", 0},
		{"foreign fallback model is rejected", "", "istio", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			design, relDef := buildWildcardBindingFixture(1, map[string]int{})
			selectorSet := (*relDef.Selectors)[0]
			selectorSet.Allow.From[0].Model = &modelv1beta1.ModelReference{Name: "kubernetes"}
			selectorSet.Allow.To[0].Model = &modelv1beta1.ModelReference{Name: "kubernetes"}
			(*relDef.Selectors)[0] = selectorSet

			for _, comp := range design.Components {
				comp.ModelReference = modelv1beta1.ModelReference{Name: "kubernetes"}
				if comp.Component.Kind == "RoleBinding" {
					comp.ModelReference = modelv1beta1.ModelReference{Name: tt.modelReference}
					comp.Model = &modelv1beta1.ModelDefinition{Name: tt.modelName}
				}
			}

			got := identifyBindingRelationships(relDef, design)
			if len(got) != tt.want {
				t.Fatalf("identified %d relationships, want %d", len(got), tt.want)
			}
		})
	}
}

func TestIdentifyBindingRelationshipsIgnoresWildcardMatchKinds(t *testing.T) {
	t.Run("wildcards on both sides identify nothing", func(t *testing.T) {
		design, relDef := buildWildcardBindingFixture(1, map[string]int{})
		selectorSet := (*relDef.Selectors)[0]
		(*selectorSet.Allow.From[0].Match.To)[0].Kind = "*"
		(*selectorSet.Allow.To[0].Match.From)[0].Kind = "*"
		(*relDef.Selectors)[0] = selectorSet

		if got := evaluateBindingFixture(t, relDef, design); len(got) != 0 {
			t.Fatalf("identified %d relationships with wildcard match kinds, want 0", len(got))
		}
	})

	t.Run("dot-star patterns on both sides identify nothing", func(t *testing.T) {
		design, relDef := buildWildcardBindingFixture(1, map[string]int{})
		selectorSet := (*relDef.Selectors)[0]
		(*selectorSet.Allow.From[0].Match.To)[0].Kind = ".*"
		(*selectorSet.Allow.To[0].Match.From)[0].Kind = ".*"
		(*relDef.Selectors)[0] = selectorSet

		if got := evaluateBindingFixture(t, relDef, design); len(got) != 0 {
			t.Fatalf("identified %d relationships with dot-star match kinds, want 0", len(got))
		}
	})

	t.Run("dot-plus patterns on both sides identify nothing", func(t *testing.T) {
		design, relDef := buildWildcardBindingFixture(1, map[string]int{})
		selectorSet := (*relDef.Selectors)[0]
		(*selectorSet.Allow.From[0].Match.To)[0].Kind = ".+"
		(*selectorSet.Allow.To[0].Match.From)[0].Kind = ".+"
		(*relDef.Selectors)[0] = selectorSet

		if got := evaluateBindingFixture(t, relDef, design); len(got) != 0 {
			t.Fatalf("identified %d relationships with dot-plus match kinds, want 0", len(got))
		}
	})

	t.Run("catch-all alternations on both sides identify nothing", func(t *testing.T) {
		design, relDef := buildWildcardBindingFixture(1, map[string]int{})
		selectorSet := (*relDef.Selectors)[0]
		(*selectorSet.Allow.From[0].Match.To)[0].Kind = ".*|.+"
		(*selectorSet.Allow.To[0].Match.From)[0].Kind = ".*|.+"
		(*relDef.Selectors)[0] = selectorSet

		if got := evaluateBindingFixture(t, relDef, design); len(got) != 0 {
			t.Fatalf("identified %d relationships with catch-all alternation match kinds, want 0", len(got))
		}
	})

	t.Run("catch-all character classes on both sides identify nothing", func(t *testing.T) {
		design, relDef := buildWildcardBindingFixture(1, map[string]int{})
		selectorSet := (*relDef.Selectors)[0]
		(*selectorSet.Allow.From[0].Match.To)[0].Kind = "[\\s\\S]*"
		(*selectorSet.Allow.To[0].Match.From)[0].Kind = "[\\s\\S]*"
		(*relDef.Selectors)[0] = selectorSet

		if got := evaluateBindingFixture(t, relDef, design); len(got) != 0 {
			t.Fatalf("identified %d relationships with catch-all character class match kinds, want 0", len(got))
		}
	})

	t.Run("nested catch-all patterns on both sides identify nothing", func(t *testing.T) {
		for _, pattern := range []string{
			"([\\s\\S]*|[\\s\\S]+)*",
			"(.*)|(.*)",
			"(?:.*)",
			"(?s:.*)",
			"(.*)*",
			"(.+)*",
			"(.*)+",
			"(.+)+",
			"^$",
		} {
			t.Run(pattern, func(t *testing.T) {
				design, relDef := buildWildcardBindingFixture(1, map[string]int{})
				selectorSet := (*relDef.Selectors)[0]
				(*selectorSet.Allow.From[0].Match.To)[0].Kind = pattern
				(*selectorSet.Allow.To[0].Match.From)[0].Kind = pattern
				(*relDef.Selectors)[0] = selectorSet

				if got := evaluateBindingFixture(t, relDef, design); len(got) != 0 {
					t.Fatalf("identified %d relationships with catch-all match kind %q, want 0", len(got), pattern)
				}
			})
		}
	})

	t.Run("empty-branch alternation remains concrete", func(t *testing.T) {
		for _, pattern := range []string{"RoleBinding|", "RoleBinding|^$"} {
			t.Run(pattern, func(t *testing.T) {
				design, relDef := buildWildcardBindingFixture(1, map[string]int{})
				selectorSet := (*relDef.Selectors)[0]
				(*selectorSet.Allow.From[0].Match.To)[0].Kind = pattern
				(*selectorSet.Allow.To[0].Match.From)[0].Kind = pattern
				(*relDef.Selectors)[0] = selectorSet

				if got := evaluateBindingFixture(t, relDef, design); len(got) != 1 {
					t.Fatalf("identified %d relationships with match kind %q, want 1", len(got), pattern)
				}
			})
		}
	})

	t.Run("bounded repeat remains concrete", func(t *testing.T) {
		design, relDef := buildWildcardBindingFixture(1, map[string]int{})
		selectorSet := (*relDef.Selectors)[0]
		(*selectorSet.Allow.From[0].Match.To)[0].Kind = "Role.{4,11}"
		(*selectorSet.Allow.To[0].Match.From)[0].Kind = "Role.{4,11}"
		(*relDef.Selectors)[0] = selectorSet

		if got := evaluateBindingFixture(t, relDef, design); len(got) != 1 {
			t.Fatalf("identified %d relationships with bounded-repeat match kinds, want 1", len(got))
		}
	})

	t.Run("short bounded repeat remains concrete", func(t *testing.T) {
		design, relDef := buildWildcardBindingFixture(1, map[string]int{})
		selectorSet := (*relDef.Selectors)[0]
		(*selectorSet.Allow.From[0].Match.To)[0].Kind = ".{0,2}"
		(*selectorSet.Allow.To[0].Match.From)[0].Kind = ".{0,2}"
		(*relDef.Selectors)[0] = selectorSet

		if got := evaluateBindingFixture(t, relDef, design); len(got) != 0 {
			t.Fatalf("identified %d relationships with short bounded-repeat match kinds, want 0", len(got))
		}
	})

	t.Run("concrete kind remains effective with wildcard sibling", func(t *testing.T) {
		design, relDef := buildWildcardBindingFixture(1, map[string]int{})
		selectorSet := (*relDef.Selectors)[0]
		(*selectorSet.Allow.From[0].Match.To)[0].Kind = "*"
		(*relDef.Selectors)[0] = selectorSet

		if got := evaluateBindingFixture(t, relDef, design); len(got) != 1 {
			t.Fatalf("identified %d relationships, want 1 from the concrete to-side match kind", len(got))
		}
	})

	for _, side := range []struct {
		name string
		set  func(*relationship.SelectorSetItem)
	}{
		{
			name: "dot-star from",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.From[0].Match.To)[0].Kind = ".*"
			},
		},
		{
			name: "dot-star to",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.To[0].Match.From)[0].Kind = ".*"
			},
		},
		{
			name: "dot-plus from",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.From[0].Match.To)[0].Kind = ".+"
			},
		},
		{
			name: "dot-plus to",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.To[0].Match.From)[0].Kind = ".+"
			},
		},
		{
			name: "catch-all alternation from",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.From[0].Match.To)[0].Kind = ".*|.+"
			},
		},
		{
			name: "catch-all alternation to",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.To[0].Match.From)[0].Kind = ".*|.+"
			},
		},
		{
			name: "catch-all character class from",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.From[0].Match.To)[0].Kind = "[\\s\\S]*"
			},
		},
		{
			name: "catch-all character class to",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.To[0].Match.From)[0].Kind = "[\\s\\S]*"
			},
		},
		{
			name: "nested catch-all from",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.From[0].Match.To)[0].Kind = "([\\s\\S]*|[\\s\\S]+)*"
			},
		},
		{
			name: "nested catch-all to",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.To[0].Match.From)[0].Kind = "([\\s\\S]*|[\\s\\S]+)*"
			},
		},
		{
			name: "bounded repeat from",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.From[0].Match.To)[0].Kind = "Role.{4,11}"
			},
		},
		{
			name: "bounded repeat to",
			set: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.To[0].Match.From)[0].Kind = "Role.{4,11}"
			},
		},
	} {
		t.Run("concrete kind remains effective with "+side.name+" sibling", func(t *testing.T) {
			design, relDef := buildWildcardBindingFixture(1, map[string]int{})
			selectorSet := (*relDef.Selectors)[0]
			side.set(&selectorSet)
			(*relDef.Selectors)[0] = selectorSet

			if got := identifyBindingRelationships(relDef, design); len(got) != 1 {
				t.Fatalf("identified %d relationships, want 1 from the concrete sibling match kind", len(got))
			}
		})
	}
}

type bindingPolicyTestLogger struct{}

func (bindingPolicyTestLogger) Info(...any)          {}
func (bindingPolicyTestLogger) Warnf(string, ...any) {}

func evaluateBindingFixture(
	t *testing.T,
	relDef *relationship.RelationshipDefinition,
	design *pattern.PatternFile,
) []*relationship.RelationshipDefinition {
	t.Helper()
	for _, comp := range design.Components {
		comp.ModelReference.Name = "kubernetes"
	}
	relDef.Model.Name = "kubernetes"

	resp, err := NewGoEngine(bindingPolicyTestLogger{}).EvaluateDesign(
		context.Background(),
		*design,
		[]*relationship.RelationshipDefinition{relDef},
	)
	if err != nil {
		t.Fatalf("evaluate binding fixture: %v", err)
	}
	return resp.Design.Relationships
}

func TestIdentifyBindingRelationshipsCollectsKindAcrossAllowSides(t *testing.T) {
	tests := []struct {
		name  string
		clear func(*relationship.SelectorSetItem)
	}{
		{
			name: "binding kind only in to selector",
			clear: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.From[0].Match.To)[0].Kind = ""
			},
		},
		{
			name: "binding kind only in from selector",
			clear: func(selectorSet *relationship.SelectorSetItem) {
				(*selectorSet.Allow.To[0].Match.From)[0].Kind = ""
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			design, relDef := buildWildcardBindingFixture(1, map[string]int{})
			selectorSet := (*relDef.Selectors)[0]
			tt.clear(&selectorSet)
			(*relDef.Selectors)[0] = selectorSet

			got := identifyBindingRelationships(relDef, design)
			if len(got) != 1 {
				t.Fatalf("identified %d relationships, want 1", len(got))
			}
		})
	}
}

func TestIdentifyBindingRelationshipsSelectorKindPatterns(t *testing.T) {
	tests := []struct {
		name string
		set  func(*relationship.SelectorSetItem)
	}{
		{
			name: "from selector wildcard",
			set: func(ss *relationship.SelectorSetItem) {
				ss.Allow.From[0].Kind = strPtr("*")
			},
		},
		{
			name: "from selector regex",
			set: func(ss *relationship.SelectorSetItem) {
				ss.Allow.From[0].Kind = strPtr("Role$")
			},
		},
		{
			name: "to selector wildcard",
			set: func(ss *relationship.SelectorSetItem) {
				ss.Allow.To[0].Kind = strPtr("*")
			},
		},
		{
			name: "to selector regex",
			set: func(ss *relationship.SelectorSetItem) {
				ss.Allow.To[0].Kind = strPtr("ServiceAccount$")
			},
		},
		{
			name: "from binding match regex",
			set: func(ss *relationship.SelectorSetItem) {
				(*ss.Allow.From[0].Match.To)[0].Kind = "RoleBind.*"
			},
		},
		{
			name: "mixed exact and pattern binding kinds",
			set: func(ss *relationship.SelectorSetItem) {
				exact := ss.Allow.From[0]
				matchFrom := append([]relationship.MatchSelectorItem(nil), (*exact.Match.From)...)
				matchTo := append([]relationship.MatchSelectorItem(nil), (*exact.Match.To)...)
				matchTo[0].Kind = "RoleBind.*"
				pattern := exact
				pattern.Match = &relationship.MatchSelector{From: &matchFrom, To: &matchTo}
				ss.Allow.From = append(ss.Allow.From, pattern)
			},
		},
		{
			name: "to binding match regex",
			set: func(ss *relationship.SelectorSetItem) {
				(*ss.Allow.To[0].Match.From)[0].Kind = "RoleBind.*"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			design, relDef := buildWildcardBindingFixture(1, map[string]int{})
			selectorSet := (*relDef.Selectors)[0]
			tt.set(&selectorSet)
			(*relDef.Selectors)[0] = selectorSet

			got := identifyBindingRelationships(relDef, design)
			if len(got) != 1 {
				t.Fatalf("identified %d relationships, want 1", len(got))
			}
		})
	}
}

func TestIdentifyBindingRelationshipsDoesNotLeakAcrossSiblingSelectors(t *testing.T) {
	roleMutatorRef := relationship.MutatorRef{[]string{"configuration", "name"}}
	rbMutatedRef := relationship.MutatedRef{[]string{"configuration", "roleRef", "name"}}
	rbMutatorRef := relationship.MutatorRef{[]string{"configuration", "subjects", "_", "name"}}
	saMutatedRef := relationship.MutatedRef{[]string{"configuration", "name"}}

	makeFromSel := func(fromKind, bindingKind string) relationship.SelectorItem {
		from := []relationship.MatchSelectorItem{{Kind: "self", MutatorRef: &roleMutatorRef}}
		to := []relationship.MatchSelectorItem{{Kind: bindingKind, MutatedRef: &rbMutatedRef}}
		return relationship.SelectorItem{
			Kind:  strPtr(fromKind),
			Model: &modelv1beta1.ModelReference{Name: "kubernetes"},
			Match: &relationship.MatchSelector{From: &from, To: &to},
		}
	}
	makeToSel := func(toKind, bindingKind string) relationship.SelectorItem {
		from := []relationship.MatchSelectorItem{{Kind: bindingKind, MutatorRef: &rbMutatorRef}}
		to := []relationship.MatchSelectorItem{{Kind: "self", MutatedRef: &saMutatedRef}}
		return relationship.SelectorItem{
			Kind:  strPtr(toKind),
			Model: &modelv1beta1.ModelReference{Name: "kubernetes"},
			Match: &relationship.MatchSelector{From: &from, To: &to},
		}
	}
	makeComp := func(kind, name string, cfg map[string]interface{}) *component.ComponentDefinition {
		c := &component.ComponentDefinition{
			Component:      component.Component{Kind: kind},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
			Configuration:  cfg,
		}
		c.ID = staticUUID(kind + ":" + name)
		return c
	}

	t.Run("multi-pair allow sides do not cross-pair binding kinds", func(t *testing.T) {
		role := makeComp("Role", "admin", map[string]interface{}{"name": "admin"})
		crb := makeComp("ClusterRoleBinding", "crb-admin", map[string]interface{}{
			"roleRef":  map[string]interface{}{"name": "admin"},
			"subjects": []interface{}{map[string]interface{}{"name": "sa"}},
		})
		sa := makeComp("ServiceAccount", "sa", map[string]interface{}{"name": "sa"})

		relDef := &relationship.RelationshipDefinition{
			Kind:             relationship.RelationshipDefinitionKind("edge"),
			RelationshipType: "binding",
			Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
			Selectors: &relationship.SelectorSet{
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{
							makeFromSel("Role", "RoleBinding"),
							makeFromSel("ClusterRole", "ClusterRoleBinding"),
						},
						To: []relationship.SelectorItem{
							makeToSel("ServiceAccount", "RoleBinding"),
							makeToSel("ServiceAccount", "ClusterRoleBinding"),
						},
					},
				},
			},
		}
		relDef.ID = staticUUID("rel-multi-pair")

		design := &pattern.PatternFile{Components: []*component.ComponentDefinition{role, crb, sa}}
		if got := evaluateBindingFixture(t, relDef, design); len(got) != 0 {
			t.Fatalf("identified %d relationships across mismatched sibling binding kinds, want 0", len(got))
		}

		clusterRole := makeComp("ClusterRole", "admin", map[string]interface{}{"name": "admin"})
		design.Components = append(design.Components, clusterRole)
		got := evaluateBindingFixture(t, relDef, design)
		if len(got) != 1 {
			t.Fatalf("identified %d relationships with ClusterRole present, want 1", len(got))
		}
		if (*got[0].Selectors)[0].Allow.From[0].ID.String() != clusterRole.ID.String() {
			t.Fatalf("expected ClusterRole to bind through ClusterRoleBinding, got %s", (*got[0].Selectors)[0].Allow.From[0].ID.String())
		}
	})

	t.Run("contradictory 1-to-1 binding kinds identify nothing", func(t *testing.T) {
		role := makeComp("Role", "admin", map[string]interface{}{"name": "admin"})
		rb := makeComp("RoleBinding", "rb-admin", map[string]interface{}{
			"roleRef":  map[string]interface{}{"name": "admin"},
			"subjects": []interface{}{map[string]interface{}{"name": "sa"}},
		})
		crb := makeComp("ClusterRoleBinding", "crb-admin", map[string]interface{}{
			"roleRef":  map[string]interface{}{"name": "admin"},
			"subjects": []interface{}{map[string]interface{}{"name": "sa"}},
		})
		sa := makeComp("ServiceAccount", "sa", map[string]interface{}{"name": "sa"})

		relDef := &relationship.RelationshipDefinition{
			Kind:             relationship.RelationshipDefinitionKind("edge"),
			RelationshipType: "binding",
			Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
			Selectors: &relationship.SelectorSet{
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{makeFromSel("Role", "RoleBinding")},
						To:   []relationship.SelectorItem{makeToSel("ServiceAccount", "ClusterRoleBinding")},
					},
				},
			},
		}
		relDef.ID = staticUUID("rel-contradictory-pair")

		design := &pattern.PatternFile{Components: []*component.ComponentDefinition{role, rb, crb, sa}}
		if got := evaluateBindingFixture(t, relDef, design); len(got) != 0 {
			t.Fatalf("identified %d relationships with contradictory binding kinds, want 0", len(got))
		}
	})

	t.Run("concrete RoleBinding kind does not substring-match ClusterRoleBinding", func(t *testing.T) {
		role := makeComp("Role", "admin", map[string]interface{}{"name": "admin"})
		crb := makeComp("ClusterRoleBinding", "crb-admin", map[string]interface{}{
			"roleRef":  map[string]interface{}{"name": "admin"},
			"subjects": []interface{}{map[string]interface{}{"name": "sa"}},
		})
		sa := makeComp("ServiceAccount", "sa", map[string]interface{}{"name": "sa"})

		relDef := &relationship.RelationshipDefinition{
			Kind:             relationship.RelationshipDefinitionKind("edge"),
			RelationshipType: "binding",
			Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
			Selectors: &relationship.SelectorSet{
				{
					Allow: relationship.Selector{
						From: []relationship.SelectorItem{makeFromSel("Role", "RoleBinding")},
						To:   []relationship.SelectorItem{makeToSel("ServiceAccount", "RoleBinding")},
					},
				},
			},
		}
		relDef.ID = staticUUID("rel-anchored-binding-kind")

		design := &pattern.PatternFile{Components: []*component.ComponentDefinition{role, crb, sa}}
		if got := evaluateBindingFixture(t, relDef, design); len(got) != 0 {
			t.Fatalf("identified %d relationships where RoleBinding matched ClusterRoleBinding, want 0", len(got))
		}
	})
}

// BenchmarkIdentifyBindingWildcard is BenchmarkIdentifyBinding with a "_"
// wildcard in the RoleBinding -> ServiceAccount refs, so the generic-map
// conversion that wildcard resolution needs is part of the measured work.
func BenchmarkIdentifyBindingWildcard(b *testing.B) {
	for _, n := range []int{10, 50, 200} {
		design, relDef := buildWildcardBindingFixture(n, map[string]int{})
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = identifyBindingRelationships(relDef, design)
			}
		})
	}
}

func TestMatchBindingKindUsesRegexCache(t *testing.T) {
	regexCacheMu.Lock()
	regexCache = make(map[string]compiledRegexEntry, regexCacheMaxEntries)
	regexCacheMu.Unlock()

	t.Cleanup(func() {
		regexCacheMu.Lock()
		regexCache = make(map[string]compiledRegexEntry, regexCacheMaxEntries)
		regexCacheMu.Unlock()
	})

	if !matchBindingKind("RoleBinding", "*") {
		t.Fatal("expected wildcard pattern to match")
	}
	if !matchBindingKind("RoleBinding", "RoleBinding") {
		t.Fatal("expected exact kind to match")
	}
	if !matchBindingKind("RoleBinding", "Role(Binding)?") {
		t.Fatal("expected anchored regex pattern to match RoleBinding")
	}
	if matchBindingKind("ClusterRoleBinding", "Role(Binding)?") {
		t.Fatal("expected anchored regex pattern not to substring-match ClusterRoleBinding")
	}
	if matchBindingKind("RoleBinding", "[invalid") {
		t.Fatal("expected invalid regex pattern not to match")
	}

	regexCacheMu.Lock()
	validEntry, hasValid := regexCache["^(Role(Binding)?)$"]
	invalidEntry, hasInvalid := regexCache["^([invalid)$"]
	_, hasWildcard := regexCache["^(*)$"]
	_, hasExact := regexCache["^(RoleBinding)$"]
	regexCacheMu.Unlock()

	if !hasValid || validEntry.err != nil || validEntry.re == nil {
		t.Fatalf("expected valid anchored regex to be cached, got has=%v entry=%+v", hasValid, validEntry)
	}
	if !hasInvalid || invalidEntry.err == nil || invalidEntry.re != nil {
		t.Fatalf("expected invalid anchored regex error to be cached, got has=%v entry=%+v", hasInvalid, invalidEntry)
	}
	if hasWildcard || hasExact {
		t.Fatalf("expected early-return patterns not to be cached, got hasWildcard=%v hasExact=%v", hasWildcard, hasExact)
	}

	firstRe := validEntry.re
	if !matchBindingKind("RoleBinding", "Role(Binding)?") {
		t.Fatal("expected repeated anchored regex pattern to match RoleBinding")
	}

	regexCacheMu.Lock()
	reusedEntry, hasReused := regexCache["^(Role(Binding)?)$"]
	regexCacheMu.Unlock()

	if !hasReused || reusedEntry.re != firstRe {
		t.Fatalf("expected second matchBindingKind call to reuse cached *regexp.Regexp pointer %p, got has=%v ptr=%p", firstRe, hasReused, reusedEntry.re)
	}
}

func resetConcreteKindCache() {
	concreteKindCache.Clear()
	concreteKindCacheSize.Store(0)
}

func TestIsConcreteBindingKindCachedResultMatches(t *testing.T) {
	resetConcreteKindCache()
	t.Cleanup(resetConcreteKindCache)

	for kind, want := range map[string]bool{"ConcreteCachedKind": true, ".*": false} {
		if got := isConcreteBindingKind(kind); got != want {
			t.Fatalf("isConcreteBindingKind(%q) = %v, want %v", kind, got, want)
		}
		if cached, ok := concreteKindCache.Load(kind); !ok || cached != want {
			t.Fatalf("cache entry for %q = %v, %v, want %v, true", kind, cached, ok, want)
		}
		if got := isConcreteBindingKind(kind); got != want {
			t.Fatalf("cached isConcreteBindingKind(%q) = %v, want %v", kind, got, want)
		}
	}
}

func TestIsConcreteBindingKindSkipsCachingLongKinds(t *testing.T) {
	resetConcreteKindCache()
	t.Cleanup(resetConcreteKindCache)

	longKind := strings.Repeat("K", concreteKindCacheMaxKeyLen+1)
	if !isConcreteBindingKind(longKind) {
		t.Fatal("expected a long literal kind to be concrete")
	}
	if _, ok := concreteKindCache.Load(longKind); ok {
		t.Fatal("kind longer than the limit was cached")
	}
}

func TestIdentifyBindingRelationshipsKeepsInputSelectors(t *testing.T) {
	design, relDef := buildBindingBenchFixture(10)
	before, err := json.Marshal(relDef)
	if err != nil {
		t.Fatal(err)
	}

	identified := identifyBindingRelationships(relDef, design)
	if len(identified) == 0 {
		t.Fatal("expected identified relationships")
	}

	after, err := json.Marshal(relDef)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("input definition changed:\nbefore %s\nafter  %s", before, after)
	}
}

func TestIsConcreteBindingKindCacheCapUnderConcurrency(t *testing.T) {
	resetConcreteKindCache()
	t.Cleanup(resetConcreteKindCache)

	const (
		goroutines = 64
		rounds     = 10
	)
	for round := 0; round < rounds; round++ {
		resetConcreteKindCache()
		for i := 0; i < concreteKindCacheMaxEntries-1; i++ {
			if !isConcreteBindingKind(fmt.Sprintf("PrefillKind%d", i)) {
				t.Fatalf("expected PrefillKind%d to be concrete", i)
			}
		}

		start := make(chan struct{})
		results := make([]bool, goroutines)
		var wg sync.WaitGroup
		wg.Add(goroutines)
		for i := 0; i < goroutines; i++ {
			i := i
			go func() {
				defer wg.Done()
				kind := fmt.Sprintf("RaceKind%d_%d", round, i)
				<-start
				results[i] = isConcreteBindingKind(kind)
			}()
		}
		close(start)
		wg.Wait()

		for i, got := range results {
			if !got {
				t.Fatalf("round %d goroutine %d: expected RaceKind%d_%d to be concrete", round, i, round, i)
			}
		}

		var count int
		concreteKindCache.Range(func(_, _ any) bool {
			count++
			return true
		})
		if count != concreteKindCacheMaxEntries {
			t.Fatalf("round %d: cache holds %d entries, want %d", round, count, concreteKindCacheMaxEntries)
		}
		if size := int(concreteKindCacheSize.Load()); size != count {
			t.Fatalf("round %d: concreteKindCacheSize = %d, want %d", round, size, count)
		}
	}
}
