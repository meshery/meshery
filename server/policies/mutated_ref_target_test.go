package policies

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// mutationLifecycleCase describes one forward-mutation / re-evaluation / deletion
// lifecycle over a single edge non-binding relationship whose mutatedRef shape is
// the variable under test.
type mutationLifecycleCase struct {
	name       string
	mutatorRef []string
	mutatedRef []string
	// readBack returns the value the engine is expected to have written, read
	// from the object the mutatedRef addresses.
	readBack func(*component.ComponentDefinition) interface{}
	want     interface{}
}

// buildMutationDesign wires a Rule (mutator) and an EventBus (mutated) together
// with one approved edge/non-binding/network relationship.
func buildMutationDesign(mutatorRef, mutatedRef []string, mutatorValue string) (*pattern.PatternFile, uuid.UUID, uuid.UUID, uuid.UUID) {
	ruleID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000a1")
	busID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000a2")
	relID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000a3")

	rule := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Rule"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		DisplayName:    "rule-1",
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{
				"eventBusName": mutatorValue,
				"published":    true,
				"labels":       map[string]interface{}{"app": mutatorValue},
			},
		},
	}
	rule.ID = ruleID

	bus := &component.ComponentDefinition{
		Component:      component.Component{Kind: "EventBus"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		DisplayName:    "event-bus-original",
		Configuration:  map[string]interface{}{},
	}
	bus.ID = busID

	mRef := relationship.MutatorRef{mutatorRef}
	tRef := relationship.MutatedRef{mutatedRef}
	status := relationship.RelationshipDefinitionStatus(StatusApproved)

	selectorSet := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{
					ID:   &ruleID,
					Kind: strPtr("Rule"),
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatorRef: &mRef,
					},
				}},
				To: []relationship.SelectorItem{{
					ID:   &busID,
					Kind: strPtr("EventBus"),
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatedRef: &tRef,
					},
				}},
			},
		},
	}

	rel := &relationship.RelationshipDefinition{
		Kind:             relationship.Edge,
		RelationshipType: "non-binding",
		SubType:          "network",
		Status:           &status,
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors:        &selectorSet,
	}
	rel.ID = relID

	design := makePatternFile(
		[]*component.ComponentDefinition{rule, bus},
		[]*relationship.RelationshipDefinition{rel},
	)
	return design, ruleID, busID, relID
}

func componentByID(design *pattern.PatternFile, id uuid.UUID) *component.ComponentDefinition {
	for _, c := range design.Components {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func countMutationActions(actions []pattern.Action, id string) int {
	n := 0
	for _, a := range actions {
		if a.Op != UpdateComponentOp && a.Op != UpdateComponentConfigurationOp {
			continue
		}
		if v, ok := a.Value["id"].(string); ok && v == id {
			n++
		}
	}
	return n
}

func countCleanupActions(actions []pattern.Action, id string) int {
	n := 0
	for _, a := range actions {
		if a.Op != RemoveComponentConfigurationOp && a.Op != UpdateComponentOp && a.Op != UpdateComponentConfigurationOp {
			continue
		}
		if v, ok := a.Value["id"].(string); ok && v == id {
			n++
		}
	}
	return n
}

// roundTrip serializes and reloads a design, proving the observed state survives
// persistence rather than living only in an in-memory struct.
func roundTrip(t *testing.T, design pattern.PatternFile) pattern.PatternFile {
	t.Helper()
	raw, err := json.Marshal(design)
	if err != nil {
		t.Fatalf("marshal design: %v", err)
	}
	var reloaded pattern.PatternFile
	if err := json.Unmarshal(raw, &reloaded); err != nil {
		t.Fatalf("unmarshal design: %v", err)
	}
	return reloaded
}

// TestMutatedRefLifecycle drives the full production evaluation pipeline
// (GoEngine.EvaluateDesign -> applyActionsToDesign) over three mutatedRef shapes
// and asserts the same five-part contract for each:
//
//  1. the first evaluation writes the mutator's value to the object the
//     mutatedRef addresses,
//  2. re-evaluating the resulting design is a fixed point (no second action),
//  3. the value survives serialization and reload,
//  4. deleting the relationship detects the previous mutation and emits cleanup,
//  5. applying cleanup removes the mutated value.
func TestMutatedRefLifecycle(t *testing.T) {
	cases := []mutationLifecycleCase{
		{
			name:       "configuration_prefixed_control",
			mutatorRef: []string{"configuration", "spec", "eventBusName"},
			mutatedRef: []string{"configuration", "spec", "busRef"},
			readBack: func(c *component.ComponentDefinition) interface{} {
				return objectGetNested(c.Configuration, []string{"spec", "busRef"}, nil)
			},
			want: "bus-alpha",
		},
		{
			name:       "unprefixed_envelope_displayName",
			mutatorRef: []string{"configuration", "spec", "eventBusName"},
			mutatedRef: []string{"displayName"},
			readBack: func(c *component.ComponentDefinition) interface{} {
				return string(c.DisplayName)
			},
			want: "bus-alpha",
		},
		{
			name:       "unprefixed_nested_envelope_metadata_published",
			mutatorRef: []string{"configuration", "spec", "published"},
			mutatedRef: []string{"metadata", "published"},
			readBack: func(c *component.ComponentDefinition) interface{} {
				return c.Metadata.Published
			},
			want: true,
		},
		{
			// metadata.labels is not a modelled member of
			// ComponentDefinition_Metadata, but its MarshalJSON/UnmarshalJSON
			// inline AdditionalProperties as ordinary keys, so the envelope
			// does carry it and the reference resolves end to end.
			name:       "unprefixed_envelope_metadata_additional_property",
			mutatorRef: []string{"configuration", "spec", "labels"},
			mutatedRef: []string{"metadata", "labels"},
			readBack: func(c *component.ComponentDefinition) interface{} {
				return c.Metadata.AdditionalProperties["labels"]
			},
			want: map[string]interface{}{"app": "bus-alpha"},
		},
		{
			// A Kubernetes label key contains dots. Each path segment is one
			// literal key, so the cleanup on deletion has to remove this exact
			// key rather than splitting it into nested objects.
			name:       "unprefixed_envelope_dotted_label_key",
			mutatorRef: []string{"configuration", "spec", "eventBusName"},
			mutatedRef: []string{"metadata", "labels", "kubernetes.io/service-name"},
			readBack: func(c *component.ComponentDefinition) interface{} {
				labels, ok := c.Metadata.AdditionalProperties["labels"].(map[string]interface{})
				if !ok {
					return nil
				}
				return labels["kubernetes.io/service-name"]
			},
			want: "bus-alpha",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log, _ := logger.New("mutated-ref", logger.Options{Format: logger.SyslogLogFormat})
			engine := NewGoEngine(log)

			design, _, busID, relID := buildMutationDesign(tc.mutatorRef, tc.mutatedRef, "bus-alpha")

			// Step 1-4: first evaluation and applied mutation.
			first, err := engine.EvaluateDesign(context.Background(), *design, nil)
			if err != nil {
				t.Fatalf("first evaluation failed: %v", err)
			}
			if got := countMutationActions(first.Actions, busID.String()); got != 1 {
				t.Fatalf("first evaluation: want exactly 1 mutation action for the mutated component, got %d (actions=%v)", got, first.Actions)
			}
			bus := componentByID(&first.Design, busID)
			if bus == nil {
				t.Fatal("mutated component missing from first evaluation result")
			}
			if got := tc.readBack(bus); !deepEqual(got, tc.want) {
				t.Errorf("after first evaluation: value at mutatedRef %v = %#v, want %#v", tc.mutatedRef, got, tc.want)
			}

			// Step 5-6: the second evaluation must be a fixed point.
			second, err := engine.EvaluateDesign(context.Background(), first.Design, nil)
			if err != nil {
				t.Fatalf("second evaluation failed: %v", err)
			}
			if got := countMutationActions(second.Actions, busID.String()); got != 0 {
				t.Errorf("second evaluation is not a fixed point: got %d redundant mutation action(s), want 0", got)
			}

			// Step: serialization and reload must not change path interpretation.
			reloaded := roundTrip(t, second.Design)
			third, err := engine.EvaluateDesign(context.Background(), reloaded, nil)
			if err != nil {
				t.Fatalf("post-reload evaluation failed: %v", err)
			}
			if got := countMutationActions(third.Actions, busID.String()); got != 0 {
				t.Errorf("evaluation after serialize/reload is not a fixed point: got %d redundant mutation action(s), want 0", got)
			}

			// Step 7-10: delete the relationship and require cleanup.
			deleted := roundTrip(t, third.Design)
			var target *relationship.RelationshipDefinition
			for _, r := range deleted.Relationships {
				if r.ID == relID {
					target = r
				}
			}
			if target == nil {
				t.Fatal("relationship missing before deletion step")
			}
			setRelStatus(target, StatusDeleted)

			final, err := engine.EvaluateDesign(context.Background(), deleted, nil)
			if err != nil {
				t.Fatalf("deletion evaluation failed: %v", err)
			}
			if got := countCleanupActions(final.Actions, busID.String()); got == 0 {
				t.Fatalf("relationship deletion produced no cleanup action for the mutated component (actions=%v)", final.Actions)
			}
			busAfter := componentByID(&final.Design, busID)
			if busAfter == nil {
				t.Fatal("mutated component missing from deletion result")
			}
			if got := tc.readBack(busAfter); deepEqual(got, tc.want) {
				t.Errorf("after cleanup: value at mutatedRef %v is still %#v, want it removed or reset", tc.mutatedRef, got)
			}
		})
	}
}

// TestUnprefixedMutatedRefReadWriteTargets isolates the read/write asymmetry
// itself: the path that patchMutatorsAction reads through and the object that
// applyActionsToDesign writes into must be the same object.
func TestUnprefixedMutatedRefReadWriteTargets(t *testing.T) {
	design, _, busID, _ := buildMutationDesign(
		[]string{"configuration", "spec", "eventBusName"},
		[]string{"displayName"},
		"bus-alpha",
	)

	actions := (&EdgeNonBindingPolicy{}).SideEffects(design.Relationships[0], design)
	if len(actions) != 1 {
		t.Fatalf("want 1 mutation action, got %d", len(actions))
	}
	if actions[0].Op != UpdateComponentOp {
		t.Fatalf("an unprefixed mutatedRef must produce %q, got %q", UpdateComponentOp, actions[0].Op)
	}

	applied, patchErrs := applyActionsToDesign(design, actions)
	if len(patchErrs) != 0 {
		t.Fatalf("applying actions reported errors: %v", patchErrs)
	}
	bus := componentByID(applied, busID)

	if got := string(bus.DisplayName); got != "bus-alpha" {
		t.Errorf("write target: envelope displayName = %q, want %q", got, "bus-alpha")
	}
	if stray := objectGetNested(bus.Configuration, []string{"displayName"}, nil); stray != nil {
		t.Errorf("write target: configuration.displayName = %#v, want nil - an envelope path must not be written into configuration", stray)
	}

	// The read side must observe what the write side produced.
	readBack := configurationForComponentAtPath([]string{"displayName"}, bus, applied)
	if readBack != "bus-alpha" {
		t.Errorf("read target: configurationForComponentAtPath(displayName) = %#v, want %q", readBack, "bus-alpha")
	}
}

// TestConfigurationMutatedRefStaysInConfiguration is the opposite guard: a
// configuration-prefixed reference must not start writing to the envelope now
// that envelope writes are supported.
func TestConfigurationMutatedRefStaysInConfiguration(t *testing.T) {
	design, _, busID, _ := buildMutationDesign(
		[]string{"configuration", "spec", "eventBusName"},
		[]string{"configuration", "spec", "busRef"},
		"bus-alpha",
	)

	actions := (&EdgeNonBindingPolicy{}).SideEffects(design.Relationships[0], design)
	if len(actions) != 1 || actions[0].Op != UpdateComponentConfigurationOp {
		t.Fatalf("want 1 %q action, got %+v", UpdateComponentConfigurationOp, actions)
	}

	applied, patchErrs := applyActionsToDesign(design, actions)
	if len(patchErrs) != 0 {
		t.Fatalf("applying actions reported errors: %v", patchErrs)
	}
	bus := componentByID(applied, busID)

	if got := objectGetNested(bus.Configuration, []string{"spec", "busRef"}, nil); got != "bus-alpha" {
		t.Errorf("configuration.spec.busRef = %#v, want %q", got, "bus-alpha")
	}
	if got := string(bus.DisplayName); got != "event-bus-original" {
		t.Errorf("a configuration-prefixed reference must not touch the envelope: displayName = %q, want %q", got, "event-bus-original")
	}
}

// TestEnvelopeMutatedRefDoesNotLeakIntoConfiguration pins where an unprefixed
// "metadata.labels" reference lands. ComponentDefinition_Metadata does not
// model a "labels" member, but its MarshalJSON/UnmarshalJSON inline
// AdditionalProperties as ordinary keys, so the envelope carries it there. The
// engine must put it there and must not also write it into Configuration, which
// is what previously made the reference look effective while being unreadable
// on the next evaluation.
func TestEnvelopeMutatedRefDoesNotLeakIntoConfiguration(t *testing.T) {
	design, _, busID, _ := buildMutationDesign(
		[]string{"configuration", "spec", "labels"},
		[]string{"metadata", "labels"},
		"bus-alpha",
	)

	actions := (&EdgeNonBindingPolicy{}).SideEffects(design.Relationships[0], design)
	if len(actions) != 1 || actions[0].Op != UpdateComponentOp {
		t.Fatalf("want 1 %q action, got %+v", UpdateComponentOp, actions)
	}

	applied, patchErrs := applyActionsToDesign(design, actions)
	if len(patchErrs) != 0 {
		t.Fatalf("applying actions reported errors: %v", patchErrs)
	}
	bus := componentByID(applied, busID)

	want := map[string]interface{}{"app": "bus-alpha"}
	if got := bus.Metadata.AdditionalProperties["labels"]; !deepEqual(got, want) {
		t.Errorf("envelope metadata.labels = %#v, want %#v", got, want)
	}
	if stray := objectGetNested(bus.Configuration, []string{"metadata"}, nil); stray != nil {
		t.Errorf("configuration.metadata = %#v, want nil - an envelope reference must not also be written into configuration", stray)
	}
}

// TestChainedEnvelopeMutationsConvergeAcrossPasses covers the case that makes
// update_component a re-evaluation trigger. Side effects for every relationship
// are generated against the pre-patch design and applied afterwards, so when
// one relationship mutates a field a second relationship reads, the second sees
// the stale value for that pass. The engine must report an action so the
// handler loop runs again, and the next pass must settle the chain.
func TestChainedEnvelopeMutationsConvergeAcrossPasses(t *testing.T) {
	ruleID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000b1")
	busBID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000b2")
	busCID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000b3")

	rule := &component.ComponentDefinition{
		Component:      component.Component{Kind: "Rule"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		DisplayName:    "rule-1",
		Configuration: map[string]interface{}{
			"spec": map[string]interface{}{"eventBusName": "bus-alpha"},
		},
	}
	rule.ID = ruleID

	busB := &component.ComponentDefinition{
		Component:      component.Component{Kind: "EventBus"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		DisplayName:    "b-original",
		Configuration:  map[string]interface{}{},
	}
	busB.ID = busBID

	busC := &component.ComponentDefinition{
		Component:      component.Component{Kind: "EventBus"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		DisplayName:    "c-original",
		Configuration:  map[string]interface{}{},
	}
	busC.ID = busCID

	// envelopeRel builds an approved edge/non-binding/network relationship that
	// copies the mutator path on from into displayName on to.
	envelopeRel := func(relID, fromID, busToID uuid.UUID, fromKind string, mutator []string) *relationship.RelationshipDefinition {
		mRef := relationship.MutatorRef{mutator}
		tRef := relationship.MutatedRef{[]string{"displayName"}}
		status := relationship.RelationshipDefinitionStatus(StatusApproved)
		from, to := fromID, busToID
		selectors := relationship.SelectorSet{
			relationship.SelectorSetItem{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{{
						ID:   &from,
						Kind: strPtr(fromKind),
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatorRef: &mRef,
						},
					}},
					To: []relationship.SelectorItem{{
						ID:   &to,
						Kind: strPtr("EventBus"),
						RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
							MutatedRef: &tRef,
						},
					}},
				},
			},
		}
		rel := &relationship.RelationshipDefinition{
			Kind:             relationship.Edge,
			RelationshipType: "non-binding",
			SubType:          "network",
			Status:           &status,
			Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
			Selectors:        &selectors,
		}
		rel.ID = relID
		return rel
	}

	rel1ID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000b8")
	rel2ID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000b9")

	design := makePatternFile(
		[]*component.ComponentDefinition{rule, busB, busC},
		[]*relationship.RelationshipDefinition{
			envelopeRel(rel1ID, ruleID, busBID, "Rule", []string{"configuration", "spec", "eventBusName"}),
			envelopeRel(rel2ID, busBID, busCID, "EventBus", []string{"displayName"}),
		},
	)

	log, _ := logger.New("mutated-ref-chain", logger.Options{Format: logger.SyslogLogFormat})
	engine := NewGoEngine(log)

	first, err := engine.EvaluateDesign(context.Background(), *design, nil)
	if err != nil {
		t.Fatalf("first evaluation failed: %v", err)
	}
	if got := string(componentByID(&first.Design, busBID).DisplayName); got != "bus-alpha" {
		t.Fatalf("after first pass: B displayName = %q, want %q", got, "bus-alpha")
	}
	// C read B's pre-patch value during this pass, so it is not settled yet.
	if got := countMutationActions(first.Actions, busCID.String()); got == 0 {
		t.Fatal("first pass produced no action for the dependent component, so the handler loop would stop with a stale value")
	}

	second, err := engine.EvaluateDesign(context.Background(), first.Design, nil)
	if err != nil {
		t.Fatalf("second evaluation failed: %v", err)
	}
	if got := string(componentByID(&second.Design, busCID).DisplayName); got != "bus-alpha" {
		t.Errorf("after second pass: C displayName = %q, want %q", got, "bus-alpha")
	}

	third, err := engine.EvaluateDesign(context.Background(), second.Design, nil)
	if err != nil {
		t.Fatalf("third evaluation failed: %v", err)
	}
	for _, id := range []uuid.UUID{busBID, busCID} {
		if got := countMutationActions(third.Actions, id.String()); got != 0 {
			t.Errorf("chain did not reach a fixed point: %d action(s) still emitted for %s", got, id)
		}
	}
}

// TestUnappliedPatchIsReported covers the diagnostic path for a patch that
// cannot be applied. The mutated field keeps its previous value, so the next
// evaluation re-emits the same action; without a reported error the only
// symptom is an evaluation that never settles, with the cause lost.
func TestUnappliedPatchIsReported(t *testing.T) {
	busID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000d2")
	bus := &component.ComponentDefinition{
		Component:      component.Component{Kind: "EventBus"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		DisplayName:    "event-bus-original",
		Configuration:  map[string]interface{}{},
	}
	bus.ID = busID
	design := makePatternFile([]*component.ComponentDefinition{bus}, nil)

	// A value JSON cannot encode fails the patch rather than being written.
	action := newComponentUpdateAction(UpdateComponentOp, busID.String(), []string{"displayName"}, func() {})

	applied, errs := applyActionsToDesign(design, []PolicyAction{action})
	if len(errs) == 0 {
		t.Fatal("an unapplied patch must be reported, otherwise the evaluation silently never settles")
	}
	if got := string(componentByID(applied, busID).DisplayName); got != "event-bus-original" {
		t.Errorf("a failed patch must leave the field unchanged, got %q", got)
	}
}

type recordingLogger struct{ warnings []string }

func (l *recordingLogger) Info(...any) {}

func (l *recordingLogger) Warnf(format string, args ...any) {
	l.warnings = append(l.warnings, fmt.Sprintf(format, args...))
}

// TestUnholdableEnvelopeMutatedRefIsNotReported covers a mutatedRef naming a
// top-level key ComponentDefinition does not model (shipped
// aws-secretsmanager-controller relationships use ["name"]). The write cannot
// land anywhere, so the engine must not report an update for it: a reported
// update keeps the handler re-evaluating to its depth limit and lists a
// component that never changed. The dropped write must still be logged.
func TestUnholdableEnvelopeMutatedRefIsNotReported(t *testing.T) {
	design, _, busID, _ := buildMutationDesign(
		[]string{"configuration", "spec", "eventBusName"},
		[]string{"name"},
		"bus-alpha",
	)

	log := &recordingLogger{}
	engine := NewGoEngine(log)

	current := *design
	for pass := 1; pass <= 2; pass++ {
		resp, err := engine.EvaluateDesign(context.Background(), current, nil)
		if err != nil {
			t.Fatalf("pass %d: evaluation failed: %v", pass, err)
		}
		if got := countMutationActions(resp.Actions, busID.String()); got != 0 {
			t.Errorf("pass %d: %d update action(s) emitted for a field the component cannot hold", pass, got)
		}
		for _, c := range resp.Trace.ComponentsUpdated {
			if c.ID == busID {
				t.Errorf("pass %d: unchanged component listed in trace.ComponentsUpdated", pass)
			}
		}
		bus := componentByID(&resp.Design, busID)
		if got := string(bus.DisplayName); got != "event-bus-original" {
			t.Errorf("pass %d: displayName = %q, want unchanged", pass, got)
		}
		if len(bus.Configuration) != 0 {
			t.Errorf("pass %d: configuration = %#v, want unchanged (empty)", pass, bus.Configuration)
		}
		current = resp.Design
	}

	if len(log.warnings) == 0 {
		t.Error("the dropped write must be reported as a patch error")
	}
}

// TestDeleteRelationshipPreservesMetadataName verifies that deleting a
// relationship whose mutatedRef targets configuration.metadata.name does not
// remove the referenced component's own name (issue #26818).
func TestDeleteRelationshipPreservesMetadataName(t *testing.T) {
	log, _ := logger.New("metadata-name-cleanup", logger.Options{Format: logger.SyslogLogFormat})
	engine := NewGoEngine(log)

	design, _, targetID, relID := buildMutationDesign(
		[]string{"configuration", "spec", "serviceAccountName"},
		[]string{"configuration", "metadata", "name"},
		"prometheus-sa",
	)

	// Set matching names on both sides, matching how reference/binding
	// relationships link existing components.
	design.Components[0].Configuration = map[string]interface{}{
		"spec": map[string]interface{}{
			"serviceAccountName": "prometheus-sa",
		},
	}
	design.Components[1].Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{
			"name": "prometheus-sa",
		},
	}

	// Evaluate the active link first.
	linked, err := engine.EvaluateDesign(context.Background(), *design, nil)
	if err != nil {
		t.Fatalf("link evaluation failed: %v", err)
	}
	linkedTarget := componentByID(&linked.Design, targetID)
	if linkedTarget == nil {
		t.Fatal("target component missing after link evaluation")
	}
	if got := objectGetNested(linkedTarget.Configuration, []string{"metadata", "name"}, nil); got != "prometheus-sa" {
		t.Fatalf("linked target metadata.name = %#v, want %q", got, "prometheus-sa")
	}

	// Delete the relationship and verify configuration.metadata.name is preserved.
	deleted := roundTrip(t, linked.Design)
	var targetRel *relationship.RelationshipDefinition
	for _, r := range deleted.Relationships {
		if r.ID == relID {
			targetRel = r
		}
	}
	if targetRel == nil {
		t.Fatal("relationship missing before deletion step")
	}
	setRelStatus(targetRel, StatusDeleted)

	final, err := engine.EvaluateDesign(context.Background(), deleted, nil)
	if err != nil {
		t.Fatalf("deletion evaluation failed: %v", err)
	}
	for _, r := range final.Design.Relationships {
		if r.ID == relID {
			t.Fatalf("expected deleted relationship %s to be removed from final.Design.Relationships", relID)
		}
	}
	if got := countCleanupActions(final.Actions, targetID.String()); got != 0 {
		t.Fatalf("expected 0 cleanup actions for configuration.metadata.name, got %d (actions=%v)", got, final.Actions)
	}
	targetAfter := componentByID(&final.Design, targetID)
	if targetAfter == nil {
		t.Fatal("target component missing after deletion evaluation")
	}
	if got := objectGetNested(targetAfter.Configuration, []string{"metadata", "name"}, nil); got != "prometheus-sa" {
		t.Errorf("after deletion: target metadata.name = %#v, want %q", got, "prometheus-sa")
	}
}

// TestDeleteRelationshipPreservesMetadataNameAndCleansOtherFields verifies that
// skipping configuration.metadata.name on delete does not suppress cleanup for
// other mutated fields on the same relationship.
func TestDeleteRelationshipPreservesMetadataNameAndCleansOtherFields(t *testing.T) {
	log, _ := logger.New("metadata-name-mixed-cleanup", logger.Options{Format: logger.SyslogLogFormat})
	engine := NewGoEngine(log)

	design, _, targetID, relID := buildMutationDesign(
		[]string{"configuration", "spec", "serviceAccountName"},
		[]string{"configuration", "metadata", "name"},
		"prometheus-sa",
	)
	// Add a second mutator/mutated ref pair on the same selector.
	rel := design.Relationships[0]
	sel := &(*rel.Selectors)[0]
	fromPatch := sel.Allow.From[0].RelationshipDefinitionSelectorsPatch
	toPatch := sel.Allow.To[0].RelationshipDefinitionSelectorsPatch
	mutatorRefs := append(*fromPatch.MutatorRef, []string{"configuration", "spec", "serviceAccountName"})
	mutatedRefs := append(*toPatch.MutatedRef, []string{"configuration", "spec", "ref"})
	fromPatch.MutatorRef = &mutatorRefs
	toPatch.MutatedRef = &mutatedRefs

	design.Components[0].Configuration = map[string]interface{}{
		"spec": map[string]interface{}{
			"serviceAccountName": "prometheus-sa",
		},
	}
	design.Components[1].Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{
			"name": "prometheus-sa",
		},
	}

	// Active evaluation populates configuration.spec.ref while keeping metadata.name.
	linked, err := engine.EvaluateDesign(context.Background(), *design, nil)
	if err != nil {
		t.Fatalf("link evaluation failed: %v", err)
	}
	linkedTarget := componentByID(&linked.Design, targetID)
	if linkedTarget == nil {
		t.Fatal("target component missing after link evaluation")
	}
	if got := objectGetNested(linkedTarget.Configuration, []string{"spec", "ref"}, nil); got != "prometheus-sa" {
		t.Fatalf("linked target spec.ref = %#v, want %q", got, "prometheus-sa")
	}

	// Delete the relationship: spec.ref must be cleaned up while metadata.name stays intact.
	deleted := roundTrip(t, linked.Design)
	var targetRel *relationship.RelationshipDefinition
	for _, r := range deleted.Relationships {
		if r.ID == relID {
			targetRel = r
		}
	}
	if targetRel == nil {
		t.Fatal("relationship missing before deletion step")
	}
	setRelStatus(targetRel, StatusDeleted)

	final, err := engine.EvaluateDesign(context.Background(), deleted, nil)
	if err != nil {
		t.Fatalf("deletion evaluation failed: %v", err)
	}
	for _, r := range final.Design.Relationships {
		if r.ID == relID {
			t.Fatalf("expected deleted relationship %s to be removed from final.Design.Relationships", relID)
		}
	}
	if got := countCleanupActions(final.Actions, targetID.String()); got != 1 {
		t.Fatalf("expected 1 cleanup action (for spec.ref only), got %d (actions=%v)", got, final.Actions)
	}
	targetAfter := componentByID(&final.Design, targetID)
	if targetAfter == nil {
		t.Fatal("target component missing after deletion evaluation")
	}
	if got := objectGetNested(targetAfter.Configuration, []string{"metadata", "name"}, nil); got != "prometheus-sa" {
		t.Errorf("after deletion: target metadata.name = %#v, want %q", got, "prometheus-sa")
	}
	if got := objectGetNested(targetAfter.Configuration, []string{"spec", "ref"}, nil); got != nil {
		t.Errorf("after deletion: target spec.ref = %#v, want nil (cleaned up)", got)
	}
}

func TestDeleteBindingRelationshipPreservesMetadataName(t *testing.T) {
	log, _ := logger.New("binding-metadata-name-cleanup", logger.Options{Format: logger.SyslogLogFormat})
	engine := NewGoEngine(log)

	roleID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000b1")
	saID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000b2")
	rbID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000b3")
	relID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000b4")

	role := &component.ComponentDefinition{
		Component:      component.Component{Kind: "ClusterRole"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{"name": "admin-role"},
		},
	}
	role.ID = roleID

	sa := &component.ComponentDefinition{
		Component:      component.Component{Kind: "ServiceAccount"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{"name": "my-service-account"},
		},
	}
	sa.ID = saID

	rb := &component.ComponentDefinition{
		Component:      component.Component{Kind: "ClusterRoleBinding"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{"name": "admin-role"},
		},
	}
	rb.ID = rbID

	roleMutatorRef := relationship.MutatorRef{
		[]string{"configuration", "metadata", "name"},
		[]string{"configuration", "metadata", "name"},
	}
	rbMutatedRef := relationship.MutatedRef{
		[]string{"configuration", "metadata", "name"},
		[]string{"configuration", "roleRef", "name"},
	}
	fromMatchFrom := []relationship.MatchSelectorItem{
		{Kind: "ClusterRole", MutatorRef: &roleMutatorRef, ID: &roleID},
	}
	fromMatchTo := []relationship.MatchSelectorItem{
		{Kind: "ClusterRoleBinding", MutatedRef: &rbMutatedRef, ID: &rbID},
	}

	status := relationship.RelationshipDefinitionStatus(StatusApproved)
	selectorSet := relationship.SelectorSet{
		relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{
					{
						ID:   &roleID,
						Kind: strPtr("ClusterRole"),
						Match: &relationship.MatchSelector{
							From: &fromMatchFrom,
							To:   &fromMatchTo,
						},
					},
				},
				To: []relationship.SelectorItem{
					{
						ID:   &saID,
						Kind: strPtr("ServiceAccount"),
					},
				},
			},
		},
	}

	rel := &relationship.RelationshipDefinition{
		Kind:             relationship.Edge,
		RelationshipType: "binding",
		SubType:          "permission",
		Status:           &status,
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors:        &selectorSet,
	}
	rel.ID = relID

	design := makePatternFile([]*component.ComponentDefinition{role, sa, rb}, []*relationship.RelationshipDefinition{rel})

	linked, err := engine.EvaluateDesign(context.Background(), *design, nil)
	if err != nil {
		t.Fatalf("link evaluation failed: %v", err)
	}
	linkedRB := componentByID(&linked.Design, rbID)
	if linkedRB == nil {
		t.Fatal("binding component missing after link evaluation")
	}
	if got := objectGetNested(linkedRB.Configuration, []string{"metadata", "name"}, nil); got != "admin-role" {
		t.Fatalf("linked binding metadata.name = %#v, want %q", got, "admin-role")
	}
	if got := objectGetNested(linkedRB.Configuration, []string{"roleRef", "name"}, nil); got != "admin-role" {
		t.Fatalf("linked binding roleRef.name = %#v, want %q", got, "admin-role")
	}

	deleted := roundTrip(t, linked.Design)
	var targetRel *relationship.RelationshipDefinition
	for _, r := range deleted.Relationships {
		if r.ID == relID {
			targetRel = r
		}
	}
	if targetRel == nil {
		t.Fatal("relationship missing before deletion step")
	}
	setRelStatus(targetRel, StatusDeleted)

	final, err := engine.EvaluateDesign(context.Background(), deleted, nil)
	if err != nil {
		t.Fatalf("deletion evaluation failed: %v", err)
	}
	for _, r := range final.Design.Relationships {
		if r.ID == relID {
			t.Fatalf("expected deleted relationship %s to be removed from final.Design.Relationships", relID)
		}
	}
	if got := countCleanupActions(final.Actions, rbID.String()); got != 1 {
		t.Fatalf("expected 1 cleanup action (for roleRef.name only), got %d (actions=%v)", got, final.Actions)
	}
	rbAfter := componentByID(&final.Design, rbID)
	if rbAfter == nil {
		t.Fatal("binding component missing after deletion evaluation")
	}
	if got := objectGetNested(rbAfter.Configuration, []string{"metadata", "name"}, nil); got != "admin-role" {
		t.Errorf("after deletion: binding metadata.name = %#v, want %q", got, "admin-role")
	}
	if got := objectGetNested(rbAfter.Configuration, []string{"roleRef", "name"}, nil); got != nil {
		t.Errorf("after deletion: binding roleRef.name = %#v, want nil (cleaned up)", got)
	}
}

// TestDeleteHybridBindingSkipsMatchFallbackAfterNameSkip verifies that when a
// hybrid binding relationship's patch path rewrites configuration.metadata.name
// on forward evaluation, skipping cleanup of that name on delete still counts as
// handled by the patch path so EdgeBindingPolicy.SideEffects does not fall back
// to patchBindingMatchFields and delete an unrelated match field (like roleRef.name)
// whose value happens to equal a mutator value.
func TestDeleteHybridBindingSkipsMatchFallbackAfterNameSkip(t *testing.T) {
	buildHybridDesign := func(targetInitialName string) (*pattern.PatternFile, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) {
		roleID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000c1")
		saID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000c2")
		rbID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000c3")
		relID, _ := uuid.FromString("00000000-0000-0000-0000-0000000000c4")

		role := &component.ComponentDefinition{
			Component:      component.Component{Kind: "ClusterRole"},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
			Configuration: map[string]interface{}{
				"metadata": map[string]interface{}{"name": "admin-role"},
			},
		}
		role.ID = roleID

		sa := &component.ComponentDefinition{
			Component:      component.Component{Kind: "ServiceAccount"},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
			Configuration: map[string]interface{}{
				"metadata": map[string]interface{}{"name": targetInitialName},
			},
		}
		sa.ID = saID

		rb := &component.ComponentDefinition{
			Component:      component.Component{Kind: "ClusterRoleBinding"},
			ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
			Configuration: map[string]interface{}{
				"roleRef": map[string]interface{}{"name": "admin-role"},
			},
		}
		rb.ID = rbID

		patchMutatorRef := relationship.MutatorRef{{"configuration", "metadata", "name"}}
		patchMutatedRef := relationship.MutatedRef{{"configuration", "metadata", "name"}}

		matchMutatorRef := relationship.MutatorRef{{"configuration", "metadata", "name"}}
		matchMutatedRef := relationship.MutatedRef{{"configuration", "roleRef", "name"}}
		fromMatchFrom := []relationship.MatchSelectorItem{
			{Kind: "ClusterRole", MutatorRef: &matchMutatorRef, ID: &roleID},
		}
		fromMatchTo := []relationship.MatchSelectorItem{
			{Kind: "ClusterRoleBinding", MutatedRef: &matchMutatedRef, ID: &rbID},
		}

		status := relationship.RelationshipDefinitionStatus(StatusApproved)
		selectorSet := relationship.SelectorSet{
			relationship.SelectorSetItem{
				Allow: relationship.Selector{
					From: []relationship.SelectorItem{
						{
							ID:   &roleID,
							Kind: strPtr("ClusterRole"),
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatorRef: &patchMutatorRef,
							},
							Match: &relationship.MatchSelector{
								From: &fromMatchFrom,
								To:   &fromMatchTo,
							},
						},
					},
					To: []relationship.SelectorItem{
						{
							ID:   &saID,
							Kind: strPtr("ServiceAccount"),
							RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
								MutatedRef: &patchMutatedRef,
							},
						},
					},
				},
			},
		}

		rel := &relationship.RelationshipDefinition{
			Kind:             relationship.Edge,
			RelationshipType: "binding",
			SubType:          "permission",
			Status:           &status,
			Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
			Selectors:        &selectorSet,
		}
		rel.ID = relID

		return makePatternFile([]*component.ComponentDefinition{role, sa, rb}, []*relationship.RelationshipDefinition{rel}), roleID, saID, rbID, relID
	}

	t.Run("rewritten_name_keeps_fallback_skipped", func(t *testing.T) {
		log, _ := logger.New("hybrid-binding-name-skip", logger.Options{Format: logger.SyslogLogFormat})
		engine := NewGoEngine(log)

		design, _, saID, rbID, relID := buildHybridDesign("original-sa")

		// Forward evaluation takes the patch path and rewrites sa.metadata.name to "admin-role".
		linked, err := engine.EvaluateDesign(context.Background(), *design, nil)
		if err != nil {
			t.Fatalf("link evaluation failed: %v", err)
		}
		linkedSA := componentByID(&linked.Design, saID)
		if linkedSA == nil {
			t.Fatal("target component missing after link evaluation")
		}
		if got := objectGetNested(linkedSA.Configuration, []string{"metadata", "name"}, nil); got != "admin-role" {
			t.Fatalf("linked target metadata.name = %#v, want %q", got, "admin-role")
		}
		linkedRB := componentByID(&linked.Design, rbID)
		if linkedRB == nil {
			t.Fatal("binding component missing after link evaluation")
		}
		if got := objectGetNested(linkedRB.Configuration, []string{"roleRef", "name"}, nil); got != "admin-role" {
			t.Fatalf("linked binding roleRef.name = %#v, want %q", got, "admin-role")
		}

		// Deleting the relationship must keep both metadata.name and the match field unchanged.
		deleted := roundTrip(t, linked.Design)
		var targetRel *relationship.RelationshipDefinition
		for _, r := range deleted.Relationships {
			if r.ID == relID {
				targetRel = r
			}
		}
		if targetRel == nil {
			t.Fatal("relationship missing before deletion step")
		}
		setRelStatus(targetRel, StatusDeleted)

		final, err := engine.EvaluateDesign(context.Background(), deleted, nil)
		if err != nil {
			t.Fatalf("deletion evaluation failed: %v", err)
		}
		for _, r := range final.Design.Relationships {
			if r.ID == relID {
				t.Fatalf("expected deleted relationship %s to be removed from final.Design.Relationships", relID)
			}
		}
		if got := countCleanupActions(final.Actions, saID.String()); got != 0 {
			t.Fatalf("expected 0 cleanup actions for target metadata.name, got %d (actions=%v)", got, final.Actions)
		}
		if got := countCleanupActions(final.Actions, rbID.String()); got != 0 {
			t.Fatalf("expected 0 cleanup actions for binding match field roleRef.name, got %d (actions=%v)", got, final.Actions)
		}
		saAfter := componentByID(&final.Design, saID)
		if saAfter == nil {
			t.Fatal("target component missing after deletion evaluation")
		}
		if got := objectGetNested(saAfter.Configuration, []string{"metadata", "name"}, nil); got != "admin-role" {
			t.Errorf("after deletion: target metadata.name = %#v, want %q", got, "admin-role")
		}
		rbAfter := componentByID(&final.Design, rbID)
		if rbAfter == nil {
			t.Fatal("binding component missing after deletion evaluation")
		}
		if got := objectGetNested(rbAfter.Configuration, []string{"roleRef", "name"}, nil); got != "admin-role" {
			t.Errorf("after deletion: binding roleRef.name = %#v, want %q", got, "admin-role")
		}
	})

	t.Run("unmatched_name_still_allows_fallback", func(t *testing.T) {
		design, _, _, rbID, _ := buildHybridDesign("different-sa")
		setRelStatus(design.Relationships[0], StatusDeleted)

		actions, handledByPatch := patchMutatorsActionWithHandled(design.Relationships[0], design)
		if len(actions) != 0 {
			t.Fatalf("expected 0 patch actions, got %d (actions=%v)", len(actions), actions)
		}
		if handledByPatch {
			t.Fatal("expected handledByPatch=false when metadata.name does not match any mutator value")
		}

		sideEffects := (&EdgeBindingPolicy{}).SideEffects(design.Relationships[0], design)
		fallbackCleanups := 0
		for _, a := range sideEffects {
			if a.ID == rbID.String() && a.Op == RemoveComponentConfigurationOp {
				fallbackCleanups++
			}
		}
		if fallbackCleanups != 1 {
			t.Fatalf("expected 1 fallback cleanup action for roleRef.name when name did not match, got %d (actions=%+v)", fallbackCleanups, sideEffects)
		}
	})
}
