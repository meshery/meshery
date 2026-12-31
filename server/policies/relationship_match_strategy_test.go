package policies

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

func TestEvaluateDesign_MissingFieldsDoNotFabricateRelationships(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root := repoRoot(t)
	relPath := filepath.Join(root, "models/kube-prometheus-stack/80.9.1/v1.0.0/relationships/edge-binding-reference-pqadd.json")
	relDef, err := loadRelationshipDefinition(relPath)
	if err != nil {
		t.Fatal(err)
	}

	makeComp := func(kind, modelName, name string, cfg map[string]interface{}) *component.ComponentDefinition {
		return &component.ComponentDefinition{
			ID:            uuid.Must(uuid.NewV4()),
			DisplayName:   name,
			Component:     component.Component{Kind: kind, Version: "v1"},
			Model:         &model.ModelDefinition{Name: modelName},
			Configuration: cfg,
		}
	}

	unconfiguredDesign := pattern.PatternFile{
		Components: []*component.ComponentDefinition{
			makeComp("Alertmanager", "kube-prometheus-stack", "am-1", map[string]interface{}{}),
			makeComp("Alertmanager", "kube-prometheus-stack", "am-2", map[string]interface{}{}),
			makeComp("ServiceAccount", "kubernetes", "sa-1", map[string]interface{}{}),
			makeComp("ServiceAccount", "kubernetes", "sa-2", map[string]interface{}{}),
		},
	}

	resp, err := NewGoEngine(log).EvaluateDesign(context.Background(), unconfiguredDesign, []*relationship.RelationshipDefinition{relDef})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Design.Relationships) != 0 {
		t.Fatalf("got %d relationships between unconfigured components, want 0", len(resp.Design.Relationships))
	}

	// Only the configured pair should match when mixed with unconfigured components.
	configuredAM := makeComp("Alertmanager", "kube-prometheus-stack", "am-cfg", map[string]interface{}{
		"spec": map[string]interface{}{"serviceAccountName": "metrics"},
	})
	configuredSA := makeComp("ServiceAccount", "kubernetes", "sa-cfg", map[string]interface{}{
		"metadata": map[string]interface{}{"name": "metrics"},
	})
	mixedDesign := pattern.PatternFile{
		Components: []*component.ComponentDefinition{
			configuredAM,
			makeComp("Alertmanager", "kube-prometheus-stack", "am-empty", map[string]interface{}{}),
			configuredSA,
			makeComp("ServiceAccount", "kubernetes", "sa-empty", map[string]interface{}{}),
		},
	}

	resp, err = NewGoEngine(log).EvaluateDesign(context.Background(), mixedDesign, []*relationship.RelationshipDefinition{relDef})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Design.Relationships) != 1 {
		t.Fatalf("got %d relationships for mixed design, want 1 (configured pair only)", len(resp.Design.Relationships))
	}
	rel := resp.Design.Relationships[0]
	if rel.Selectors == nil || len(*rel.Selectors) == 0 ||
		len((*rel.Selectors)[0].Allow.From) == 0 || len((*rel.Selectors)[0].Allow.To) == 0 {
		t.Fatalf("expected populated selector IDs on matched relationship, got %+v", rel.Selectors)
	}
	fromID := (*rel.Selectors)[0].Allow.From[0].ID
	toID := (*rel.Selectors)[0].Allow.To[0].ID
	if fromID == nil || *fromID != configuredAM.ID || toID == nil || *toID != configuredSA.ID {
		t.Fatalf("matched wrong component pair: from=%v to=%v, want from=%v to=%v", fromID, toID, configuredAM.ID, configuredSA.ID)
	}
}

func TestMatchValuesWithStrategies_RejectsNilAndEmpty(t *testing.T) {
	if matchValuesWithStrategies("a", "a", []string{}) {
		t.Fatal("expected empty strategy list to return false")
	}
	if matchValuesWithStrategies(nil, nil, []string{"equal"}) {
		t.Fatal("expected nil values to return false")
	}
	if !matchValuesWithStrategies("a", "a", []string{"equal", "not_null"}) {
		t.Fatal("expected matching non-nil values to satisfy equal and not_null")
	}
}

func TestObjectSubset_NilHandling(t *testing.T) {
	if objectSubset("existing", nil) {
		t.Fatal("expected nil fromValue not to match populated toValue")
	}
	if objectSubset(map[string]interface{}{"a": "foo"}, map[string]interface{}{"a": nil}) {
		t.Fatal("expected nested nil fromValue not to match populated toValue")
	}
	if !objectSubset(map[string]interface{}{"a": nil}, map[string]interface{}{"a": nil}) {
		t.Fatal("expected matching explicit nil map values to remain equal")
	}
}

func TestRelationshipSelectorsUseKnownMatchStrategies(t *testing.T) {
	known := map[string]bool{
		"equal":            true,
		"equal_as_strings": true,
		"to_contains_from": true,
		"not_null":         true,
	}

	root := repoRoot(t)
	files, err := filepath.Glob(filepath.Join(root, "models", "*", "*", "*", "relationships", "*.json"))
	if err != nil {
		t.Fatalf("globbing shipped relationships: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("expected shipped relationship files under models/")
	}

	for _, file := range files {
		def, err := loadRelationshipDefinition(file)
		if err != nil {
			t.Fatalf("loading %s: %v", file, err)
		}
		if def.Selectors == nil {
			continue
		}
		for _, sel := range *def.Selectors {
			for _, side := range [][]relationship.SelectorItem{sel.Allow.From, sel.Allow.To} {
				for _, item := range side {
					if item.MatchStrategyMatrix == nil {
						continue
					}
					for _, row := range *item.MatchStrategyMatrix {
						for _, strategy := range row {
							if !known[strategy] {
								t.Errorf("%s uses unknown match_strategy_matrix strategy %q", file, strategy)
							}
						}
					}
				}
			}
		}
	}
}
