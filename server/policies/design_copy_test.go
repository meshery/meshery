package policies

import (
	"testing"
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
