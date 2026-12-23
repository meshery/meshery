package policies

import (
	"path/filepath"
	"testing"

	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// knownLegacyRefCountMismatches lists seeded relationship files that predate
// this test and still have a selector whose mutatorRef and mutatedRef lists
// differ in length (meshery/meshery#24616). The aws-iam-controller and
// azure-cdn selectors come from the Integrations sheet, so those entries can be
// removed only after the sheet is corrected and the nightly model sync
// regenerates the files.
var knownLegacyRefCountMismatches = map[string]int{
	"aws-iam-controller/edge-binding-permission-vcrwt.json": 1,
	"aws-iam-controller/edge-binding-permission-yqcrn.json": 1,
	"azure-cdn/edge-non-binding-alias-biigg.json":           1,
	"azure-cdn/edge-non-binding-alias-iyjki.json":           1,
	"dapr/hierarchical-parent-inventory-wqfmc.json":         1,
}

// The engine patches mutatedRef[i] with the value at mutatorRef[i] and stops at
// the shorter list (matchingMutators), so when the two lists differ in length
// the extra refs are dropped without an error, and the refs that remain can be
// paired with the wrong field (meshery/meshery#24616). Every seeded selector
// must therefore have the same number of mutatorRef and mutatedRef entries.
func TestRelationshipSelectorsHaveMatchingRefCounts(t *testing.T) {
	root := repoRoot(t)

	violations := map[string]int{}
	legacy := map[string]int{}
	for _, s := range seededModelDefDirs(t, root) {
		files, err := filepath.Glob(filepath.Join(s.dir, "relationships", "*.json"))
		if err != nil {
			t.Fatalf("globbing relationships in %s: %v", s.dir, err)
		}
		for _, file := range files {
			definition, err := loadRelationshipDefinition(file)
			if err != nil {
				t.Fatal(err)
			}
			count := countMismatchedRefPairs(definition)
			if count == 0 {
				continue
			}
			key := s.name + "/" + filepath.Base(file)
			expected := knownLegacyRefCountMismatches[key]
			if count <= expected {
				legacy[key] += count
			} else {
				if expected > 0 {
					legacy[key] += expected
				}
				violations[key] += count - expected
			}
		}
	}

	if len(legacy) > 0 {
		total, summary := summarizeCounts(legacy)
		t.Logf("%d legacy selectors have mismatched mutatorRef/mutatedRef counts (meshery/meshery#24616): %s", total, summary)
	}
	for key, expected := range knownLegacyRefCountMismatches {
		if legacy[key] < expected {
			t.Logf("%s now has %d mismatched mutatorRef/mutatedRef counts (expected %d); update or remove it from knownLegacyRefCountMismatches", key, legacy[key], expected)
		}
	}
	if len(violations) > 0 {
		total, summary := summarizeCounts(violations)
		t.Errorf("%d selectors have a different number of mutatorRef and mutatedRef entries, so the engine drops the extra refs (meshery/meshery#24616): %s", total, summary)
	}
}

// countMismatchedRefPairs counts the From/To item combinations in definition's
// allow selectors whose mutatorRef and mutatedRef lists differ in length. It
// pairs items the way the engine does: every From item is combined with every
// To item, and resolveMutatorMutatedRefs picks which side is the mutator.
func countMismatchedRefPairs(definition *relationship.RelationshipDefinition) int {
	if definition.Selectors == nil {
		return 0
	}
	count := 0
	for _, selector := range *definition.Selectors {
		for _, from := range selector.Allow.From {
			for _, to := range selector.Allow.To {
				if from.RelationshipDefinitionSelectorsPatch == nil || to.RelationshipDefinitionSelectorsPatch == nil {
					continue
				}
				mutators, mutated, _, _ := resolveMutatorMutatedRefs(from.RelationshipDefinitionSelectorsPatch, to.RelationshipDefinitionSelectorsPatch, nil, nil)
				if mutators == nil && mutated == nil {
					continue
				}
				if len(mutators) != len(mutated) {
					count++
				}
			}
		}
	}
	return count
}

func TestCountMismatchedRefPairs(t *testing.T) {
	name := []string{"name"}
	arn := []string{"configuration", "status", "ackResourceMetadata", "arn"}
	role := []string{"configuration", "spec", "role"}
	annotation := []string{"configuration", "metadata", "annotations", "eks.amazonaws.com/role-arn"}

	mutator := func(refs ...[]string) relationship.SelectorItem {
		ref := relationship.MutatorRef(refs)
		return relationship.SelectorItem{RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{MutatorRef: &ref}}
	}
	mutated := func(refs ...[]string) relationship.SelectorItem {
		ref := relationship.MutatedRef(refs)
		return relationship.SelectorItem{RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{MutatedRef: &ref}}
	}
	definition := func(from, to []relationship.SelectorItem) *relationship.RelationshipDefinition {
		selectors := relationship.SelectorSet{{Allow: relationship.Selector{From: from, To: to}}}
		return &relationship.RelationshipDefinition{Selectors: &selectors}
	}

	tests := []struct {
		name       string
		definition *relationship.RelationshipDefinition
		want       int
	}{
		{
			name:       "nil selectors",
			definition: &relationship.RelationshipDefinition{},
			want:       0,
		},
		{
			name:       "equal counts",
			definition: definition([]relationship.SelectorItem{mutator(arn)}, []relationship.SelectorItem{mutated(role)}),
			want:       0,
		},
		{
			name:       "more mutatorRefs than mutatedRefs",
			definition: definition([]relationship.SelectorItem{mutator(name, arn)}, []relationship.SelectorItem{mutated(role)}),
			want:       1,
		},
		{
			name:       "more mutatedRefs than mutatorRefs",
			definition: definition([]relationship.SelectorItem{mutator(arn)}, []relationship.SelectorItem{mutated(role, annotation)}),
			want:       1,
		},
		{
			name:       "mutator on the To side and mutated on the From side",
			definition: definition([]relationship.SelectorItem{mutated(role)}, []relationship.SelectorItem{mutator(name, arn)}),
			want:       1,
		},
		{
			// Each From item is paired with each To item on its own, so one
			// mismatched combination is counted even when another matches.
			name: "several From items are paired with each To item separately",
			definition: definition(
				[]relationship.SelectorItem{mutator(arn), mutator(name, arn)},
				[]relationship.SelectorItem{mutated(role)},
			),
			want: 1,
		},
		{
			name:       "both sides are mutators, so no patch is resolved",
			definition: definition([]relationship.SelectorItem{mutator(name, arn)}, []relationship.SelectorItem{mutator(arn)}),
			want:       0,
		},
		{
			name:       "selector item without a patch",
			definition: definition([]relationship.SelectorItem{{}}, []relationship.SelectorItem{mutated(role)}),
			want:       0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := countMismatchedRefPairs(tt.definition); got != tt.want {
				t.Errorf("countMismatchedRefPairs() = %d, want %d", got, tt.want)
			}
		})
	}
}
