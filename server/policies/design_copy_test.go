package policies

import (
	"context"
	"encoding/json"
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

	typedNested := map[string][]string{"labels": {"app", "web"}}
	decodedNested := map[string]interface{}{"labels": []interface{}{"app", "web"}}
	if !objectSubset(typedNested, decodedNested) || !objectSubset(decodedNested, typedNested) {
		t.Fatal("expected nested typed maps and slices to match their JSON-decoded representation")
	}

	type labels struct {
		App string `json:"app"`
	}
	if !objectSubset(map[string]interface{}{"app": "web", "tier": "frontend"}, labels{App: "web"}) {
		t.Fatal("expected a JSON-shaped typed struct to match a map subset")
	}

	var nilLabels map[string]string
	if !objectSubset(map[string]interface{}{"app": "web"}, nilLabels) {
		t.Fatal("expected a typed nil map source to preserve wildcard subset behavior")
	}
	var nilValues []string
	if !objectSubset([]interface{}{"web"}, nilValues) {
		t.Fatal("expected a typed nil slice source to preserve wildcard subset behavior")
	}
}

func TestObjectSubsetComparesSliceElementsByJSONEquality(t *testing.T) {
	source := []interface{}{map[string]interface{}{"name": "web"}}
	targetWithExtra := []interface{}{map[string]interface{}{"name": "web", "extra": true}}
	if objectSubset(targetWithExtra, source) {
		t.Fatal("expected array elements to require exact JSON equality")
	}

	sourceTyped := []map[string]string{{"name": "web"}}
	targetTyped := []interface{}{map[string]interface{}{"name": "web"}}
	if !objectSubset(targetTyped, sourceTyped) {
		t.Fatal("expected typed slice elements to match JSON-decoded elements")
	}
}

func TestToContainsFromMatchesEquivalentTypedSlices(t *testing.T) {
	typed := []string{"a", "b"}
	decoded := []interface{}{"a", "b"}

	if !matchValues(typed, decoded, "to_contains_from") {
		t.Fatal("expected typed string slice to match its JSON-decoded representation")
	}
	if !matchValues(decoded, typed, "to_contains_from") {
		t.Fatal("expected JSON-decoded slice to match its typed string representation")
	}
	if matchValues(typed, []interface{}{"a"}, "to_contains_from") {
		t.Fatal("expected slices with different lengths not to match")
	}
	if matchValues(typed, []interface{}{"a", "c"}, "to_contains_from") {
		t.Fatal("expected slices with different values not to match")
	}
	if !matchValues(
		map[string]interface{}{"labels": typed},
		map[string]interface{}{"labels": decoded},
		"to_contains_from",
	) {
		t.Fatal("expected nested typed and JSON-decoded slices to match")
	}
}

func TestMatchValuesTreatsJSONEquivalentValuesAsEqual(t *testing.T) {
	type typedConfiguration struct {
		Values []string `json:"values"`
	}

	typed := typedConfiguration{Values: []string{"a", "b"}}
	encoded, err := json.Marshal(typed)
	if err != nil {
		t.Fatalf("marshal typed configuration: %v", err)
	}
	var decoded interface{}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal typed configuration: %v", err)
	}

	if !matchValues(typed, decoded, "equal") {
		t.Fatal("expected equal strategy to match identical JSON representations")
	}
	if !matchValues(typed, decoded, "unknown-strategy") {
		t.Fatal("expected default strategy to match identical JSON representations")
	}
	if !objectSubset(
		map[string]interface{}{"settings": decoded},
		map[string]interface{}{"settings": typed},
	) {
		t.Fatal("expected subset matching to accept a nested typed struct with its JSON representation")
	}
}

func TestDeepEqualTreatsJSONEquivalentValuesAsEqual(t *testing.T) {
	type typedConfiguration struct {
		Values []string `json:"values"`
	}
	type reorderedFields struct {
		Z string `json:"z"`
		A string `json:"a"`
	}

	typed := typedConfiguration{Values: []string{"a", "b"}}
	decoded := map[string]interface{}{"values": []interface{}{"a", "b"}}
	if !deepEqual(typed, decoded) {
		t.Fatal("expected typed configuration and JSON-decoded map to compare equal")
	}
	reordered := reorderedFields{Z: "last", A: "first"}
	if !matchValues(reordered, map[string]interface{}{"a": "first", "z": "last"}, "equal") {
		t.Fatal("expected equal strategy to ignore JSON object member order")
	}
	if deepEqual(typed, map[string]interface{}{"values": []interface{}{"a", "c"}}) {
		t.Fatal("expected configurations with different values not to compare equal")
	}
	if !deepEqual([]string{"a", "b"}, []interface{}{"a", "b"}) {
		t.Fatal("expected typed and JSON-decoded slices to compare equal")
	}
	if deepEqual(int64(9007199254740992), int64(9007199254740993)) {
		t.Fatal("expected distinct integers beyond float64 precision to remain different")
	}
	if !deepEqual(int64(1), float64(1)) {
		t.Fatal("expected numerically equivalent JSON numbers to compare equal")
	}
}

func TestTypedStructPathTraversal(t *testing.T) {
	type labels struct {
		App string `json:"app"`
	}
	type spec struct {
		Labels labels `json:"labels"`
	}
	type configuration struct {
		Spec spec `json:"spec"`
	}

	config := configuration{Spec: spec{Labels: labels{App: "web"}}}
	if got := objectGetNested(config, []string{"spec", "labels", "app"}, nil); got != "web" {
		t.Fatalf("objectGetNested returned %v, want web", got)
	}
}

func TestTypedStructSubsetPreservesIntegerPrecision(t *testing.T) {
	type precise struct {
		Value int64 `json:"value"`
	}

	target := map[string]interface{}{"value": int64(9007199254740992)}
	source := precise{Value: 9007199254740993}
	if objectSubset(target, source) {
		t.Fatal("expected distinct integers beyond float64 precision not to match")
	}
}

func TestByteSliceDoesNotBehaveAsArray(t *testing.T) {
	if objectSubset([]interface{}{uint8('A')}, []byte{'A'}) {
		t.Fatal("expected []byte JSON string semantics not to match a JSON array")
	}
	if got := objectGetNested(map[string]interface{}{"value": []byte{'A'}}, []string{"value", "0"}, nil); got != nil {
		t.Fatalf("expected []byte wildcard/array index to remain unavailable, got %v", got)
	}
}
