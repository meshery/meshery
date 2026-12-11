package policies

import (
	"path/filepath"
	"strings"
	"testing"
)

// A selector matches a component only when matchName accepts both the
// component's model name and its kind (isRelationshipFeasible). A selector
// whose kind is not a component of the model it names can therefore never
// match. Every selector kind in the seeded relationships must be a component
// kind of the model the selector names (meshery/meshery#23093). Selectors
// naming a model that does not exist are left to
// TestRelationshipSelectorsNameRegisteredModels.
func TestRelationshipSelectorKindsExistInTheirModel(t *testing.T) {
	index, err := NewSelectorKindIndex(filepath.Join(repoRoot(t), "models"))
	if err != nil {
		t.Fatal(err)
	}
	violations, err := index.SeededViolations()
	if err != nil {
		t.Fatal(err)
	}

	unknown := map[string]int{}
	for _, keys := range violations {
		for _, key := range keys {
			unknown[key]++
		}
	}
	if len(unknown) > 0 {
		total, summary := summarizeCounts(unknown)
		t.Errorf("%d selectors use a kind their model does not have: %s", total, summary)
	}
	for key := range knownUnmodelledSelectorKinds {
		model, kind, _ := strings.Cut(key, "/")
		if index.modelHasKind(model, kind) {
			t.Errorf("%s is pinned in knownUnmodelledSelectorKinds but %s now models %s; remove the pin", key, model, kind)
		}
	}
}
