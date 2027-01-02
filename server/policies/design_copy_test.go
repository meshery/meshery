package policies

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

func TestApplyActionsCopiesOnlyModifiedObjects(t *testing.T) {
	design, ruleID, busID, relID := buildMutationDesign(nil, nil, "original")
	originalBus := componentByID(design, busID)
	originalRel := design.Relationships[0]
	originalStatus := getRelStatus(originalRel)
	actions := []PolicyAction{
		newComponentUpdateAction(UpdateComponentConfigurationOp, busID.String(), []string{"configuration", "spec", "value"}, "updated"),
		newComponentUpdateAction(UpdateComponentOp, busID.String(), []string{"displayName"}, "updated-name"),
		newUpdateRelationshipAction(relID.String(), "/status", "pending"),
	}
	result, errs := applyActionsToDesign(design, actions)
	if len(errs) != 0 {
		t.Fatalf("apply actions: %v", errs)
	}
	bus := componentByID(result, busID)
	if bus == originalBus || result.Relationships[0] == originalRel {
		t.Fatal("modified objects must be copied")
	}
	if componentByID(result, ruleID) != componentByID(design, ruleID) {
		t.Fatal("unchanged component should be shared")
	}
	if got := objectGetNested(bus.Configuration, []string{"spec", "value"}, nil); got != "updated" {
		t.Fatalf("updated configuration = %v", got)
	}
	if string(bus.DisplayName) != "updated-name" || getRelStatus(result.Relationships[0]) != "pending" {
		t.Fatal("updates missing from result")
	}
	if string(originalBus.DisplayName) != "event-bus-original" || objectGetNested(originalBus.Configuration, []string{"spec", "value"}, nil) != nil || getRelStatus(originalRel) != originalStatus {
		t.Fatal("actions changed the original design")
	}
}

func BenchmarkApplyActionsLargeDesign(b *testing.B) {
	design, _, _, _ := buildMutationDesign(nil, nil, "original")
	for len(design.Components) < 500 {
		compCopy := *design.Components[1]
		compCopy.Configuration = map[string]interface{}{"spec": map[string]interface{}{"value": "original", "other": "data"}}
		design.Components = append(design.Components, &compCopy)
	}
	// A delete exercises design copying without requiring a synthetic ID.
	actions := []PolicyAction{{Op: DeleteComponentOp, ID: "not-present"}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = applyActionsToDesign(design, actions)
	}
}

func TestEvaluatePreservesTypedLabelMapsWithoutFullCopy(t *testing.T) {
	relDef := loadTagSetsDefinition(t)
	typedLabels := func() map[string]interface{} {
		return map[string]interface{}{
			"metadata": map[string]interface{}{
				"labels": map[string]string{"app": "web"},
			},
		}
	}
	compA := tagSetComponent("a", typedLabels())
	compB := tagSetComponent("b", typedLabels())

	invalidRelID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000a3")
	invalidRel := &relationship.RelationshipDefinition{
		ID:               invalidRelID,
		Kind:             "edge",
		RelationshipType: "non-binding",
		SubType:          "mount",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
	}
	setRelStatus(invalidRel, StatusApproved)

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("logger.New failed: %v", err)
	}
	resp, err := NewGoEngine(log).EvaluateDesign(
		context.Background(),
		pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "typed-labels",
			Components:    []*component.ComponentDefinition{compA, compB},
			Relationships: []*relationship.RelationshipDefinition{invalidRel},
		},
		[]*relationship.RelationshipDefinition{relDef},
	)
	if err != nil {
		t.Fatalf("EvaluateDesign failed: %v", err)
	}

	found := false
	for _, r := range resp.Design.Relationships {
		if r.RelationshipType == relDef.RelationshipType && getRelStatus(r) != StatusDeleted {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected matchlabels relationship to be identified for map[string]string labels")
	}
}

func TestObjectSubsetPreservesTypedMaps(t *testing.T) {
	superset := map[string]string{"app": "web", "tier": "frontend"}
	subset := map[string]string{"app": "web"}
	if !objectSubset(superset, subset) {
		t.Fatal("expected typed string map subset to match typed string map superset")
	}
	if !objectSubset(map[string]interface{}{"app": "web", "tier": "frontend"}, subset) {
		t.Fatal("expected typed string map subset to match interface map superset")
	}
	if objectSubset(subset, superset) {
		t.Fatal("expected typed string map superset not to match smaller map")
	}
}

func TestBuildInventoryParentCandidateDoesNotMutateSourceConfig(t *testing.T) {
	data := map[string]interface{}{"name": "old"}
	child := &component.ComponentDefinition{
		Component: component.Component{Kind: "Pod"},
		Configuration: map[string]interface{}{
			"data":   data,
			"wanted": "new",
		},
	}
	values, ok := extractValuesAtPaths(child, [][]string{
		{"configuration", "data"},
		{"configuration", "wanted"},
	}, &pattern.PatternFile{})
	if !ok {
		t.Fatal("expected values to be extracted")
	}
	candidate := buildInventoryParentCandidate(
		relationship.SelectorItem{Kind: strPtr("Namespace")},
		[][]string{{"configuration", "spec"}, {"configuration", "spec", "name"}},
		values,
	)
	if candidate == nil {
		t.Fatal("expected non-nil candidate")
	}
	if data["name"] != "old" {
		t.Fatalf("source child configuration mutated: got %v, want old", data["name"])
	}
}

func TestMatchLabelsNormalizesNamedStringValues(t *testing.T) {
	type labelValue string
	relDef := loadTagSetsDefinition(t)
	compA := tagSetComponent("a", map[string]interface{}{
		"metadata": map[string]interface{}{
			"labels": map[string]interface{}{"app": labelValue("web")},
		},
	})
	compB := tagSetComponent("b", map[string]interface{}{
		"metadata": map[string]interface{}{
			"labels": map[string]string{"app": "web"},
		},
	})
	actions := identifyMatchlabelRelationships(relDef, &pattern.PatternFile{
		Components: []*component.ComponentDefinition{compA, compB},
	})
	if len(actions) == 0 {
		t.Fatal("expected named string label value and string label value to share a bucket")
	}
}
