package policies

import (
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// The seeded Kubernetes Service-to-Pod network edge selector stores the Pod's
// label path as "metadata.labels" (without the "configuration" prefix) while
// pairing it with the Service selector and port fields. It must identify the
// relationship and copy protocol changes from the Service to the Pod instead
// of dropping the relationship.
func TestEdgeNetworkServiceToPodProtocolMutator(t *testing.T) {
	svc := newTestComponent("svc", "Service")
	svc.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{
			"selector": map[string]interface{}{"app": "web"},
			"ports": []interface{}{map[string]interface{}{
				"port":       float64(80),
				"targetPort": float64(80),
				"protocol":   "TCP",
			}},
		},
	}
	pod := newTestComponent("pod", "Pod")
	pod.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"labels": map[string]interface{}{"app": "web"}},
		"spec": map[string]interface{}{
			"containers": []interface{}{map[string]interface{}{
				"ports": []interface{}{map[string]interface{}{
					"containerPort": float64(80),
					"protocol":      "TCP",
				}},
			}},
		},
	}

	mutatorRef := relationship.MutatorRef{
		{"configuration", "spec", "selector"},
		{"configuration", "spec", "ports", "0", "targetPort"},
		{"configuration", "spec", "ports", "0", "protocol"},
	}
	mutatedRef := relationship.MutatedRef{
		{"metadata", "labels"},
		{"configuration", "spec", "containers", "0", "ports", "0", "containerPort"},
		{"configuration", "spec", "containers", "0", "ports", "0", "protocol"},
	}
	fromSel := relationship.SelectorItem{
		Kind:  strPtr("Service"),
		Model: &modelv1beta1.ModelReference{Name: "kubernetes"},
		RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
			MutatorRef: &mutatorRef,
		},
	}
	toSel := relationship.SelectorItem{
		Kind:  strPtr("Pod"),
		Model: &modelv1beta1.ModelReference{Name: "kubernetes"},
		RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
			MutatedRef: &mutatedRef,
		},
	}
	selectors := relationship.SelectorSet{{
		Allow: relationship.Selector{
			From: []relationship.SelectorItem{fromSel},
			To:   []relationship.SelectorItem{toSel},
		},
	}}
	relDef := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.RelationshipDefinitionKind("edge"),
		RelationshipType: "non-binding",
		SubType:          "network",
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors:        &selectors,
	}

	design := pattern.PatternFile{
		Components: []*component.ComponentDefinition{svc, pod},
	}
	engine := NewGoEngine(bindingPolicyTestLogger{})
	first, err := engine.EvaluateDesign(design, []*relationship.RelationshipDefinition{relDef})
	if err != nil {
		t.Fatalf("initial EvaluateDesign failed: %v", err)
	}
	if len(first.Design.Relationships) != 1 {
		t.Fatalf("initial relationships = %d, want 1", len(first.Design.Relationships))
	}

	// The Pod's protocol should now be copied from the Service. Change only the
	// Service protocol and verify the relationship survives and patches the Pod.
	serviceComp := findComponentByKind(&first.Design, "Service")
	if serviceComp == nil {
		t.Fatal("Service component missing from evaluated design")
	}
	ports := serviceComp.Configuration["spec"].(map[string]interface{})["ports"].([]interface{})
	ports[0].(map[string]interface{})["protocol"] = "UDP"

	second, err := engine.EvaluateDesign(first.Design, []*relationship.RelationshipDefinition{relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign after protocol change failed: %v", err)
	}
	if len(second.Design.Relationships) != 1 {
		t.Fatalf("relationships after protocol change = %d, want 1", len(second.Design.Relationships))
	}
	podComp := findComponentByKind(&second.Design, "Pod")
	if podComp == nil {
		t.Fatal("Pod component missing from evaluated design")
	}
	podPorts := podComp.Configuration["spec"].(map[string]interface{})["containers"].([]interface{})[0].(map[string]interface{})["ports"].([]interface{})
	if got := podPorts[0].(map[string]interface{})["protocol"]; got != "UDP" {
		t.Fatalf("Pod protocol after Service change = %v, want UDP", got)
	}
}

func TestUnprefixedConfigurationMutatedRefUpdatesAndRemovesInConfiguration(t *testing.T) {
	svc := newTestComponent("svc", "Service")
	svc.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{
			"selector": map[string]interface{}{"app": "web"},
		},
	}
	pod := newTestComponent("pod", "Pod")
	pod.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"labels": map[string]interface{}{"app": "web"}},
		"spec":     map[string]interface{}{},
	}

	mutatorRef := relationship.MutatorRef{{"configuration", "spec", "selector"}}
	mutatedRef := relationship.MutatedRef{{"metadata", "labels"}}
	status := relationship.RelationshipDefinitionStatus(StatusApproved)
	selectors := relationship.SelectorSet{{
		Allow: relationship.Selector{
			From: []relationship.SelectorItem{{
				ID:   &svc.ID,
				Kind: strPtr("Service"),
				RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
					MutatorRef: &mutatorRef,
				},
			}},
			To: []relationship.SelectorItem{{
				ID:   &pod.ID,
				Kind: strPtr("Pod"),
				RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
					MutatedRef: &mutatedRef,
				},
			}},
		},
	}}
	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.Edge,
		RelationshipType: "non-binding",
		SubType:          "network",
		Status:           &status,
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors:        &selectors,
	}

	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{svc, pod},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}
	svc.Configuration["spec"].(map[string]interface{})["selector"] = map[string]interface{}{"app": "api"}

	actions := (&EdgeNonBindingPolicy{}).SideEffects(rel, design)
	if len(actions) != 1 || actions[0].Op != UpdateComponentConfigurationOp {
		t.Fatalf("want 1 %q action, got %+v", UpdateComponentConfigurationOp, actions)
	}
	applied, errs := applyActionsToDesign(design, actions)
	if len(errs) != 0 {
		t.Fatalf("applying actions reported errors: %v", errs)
	}
	podApplied := componentByID(applied, pod.ID)
	if got := objectGetNested(podApplied.Configuration, []string{"metadata", "labels"}, nil); !deepEqual(got, map[string]interface{}{"app": "api"}) {
		t.Errorf("pod configuration metadata.labels = %#v, want %v", got, map[string]interface{}{"app": "api"})
	}
	if stray, ok := podApplied.Metadata.AdditionalProperties["labels"]; ok {
		t.Errorf("stray envelope metadata.labels = %#v, want absent", stray)
	}
	if extra := (&EdgeNonBindingPolicy{}).SideEffects(rel, applied); len(extra) != 0 {
		t.Errorf("expected fixed point after mutation, got %+v", extra)
	}

	deleted := deepCopyDesign(applied)
	setRelStatus(deleted.Relationships[0], StatusDeleted)
	cleanup := (&EdgeNonBindingPolicy{}).SideEffects(deleted.Relationships[0], deleted)
	if len(cleanup) != 1 || cleanup[0].Op != RemoveComponentConfigurationOp {
		t.Fatalf("want 1 %q cleanup action, got %+v", RemoveComponentConfigurationOp, cleanup)
	}
	cleaned, errs := applyActionsToDesign(deleted, cleanup)
	if len(errs) != 0 {
		t.Fatalf("applying cleanup reported errors: %v", errs)
	}
	podCleaned := componentByID(cleaned, pod.ID)
	if got := objectGetNested(podCleaned.Configuration, []string{"metadata", "labels"}, nil); got != nil {
		t.Errorf("pod configuration metadata.labels after cleanup = %#v, want nil", got)
	}
	if stray, ok := podCleaned.Metadata.AdditionalProperties["labels"]; ok {
		t.Errorf("stray envelope metadata.labels after cleanup = %#v, want absent", stray)
	}
}

func TestUnprefixedConfigurationWildcardMutatedRefUpdatesAllArrayEntries(t *testing.T) {
	source := newTestComponent("source", "ConfigMap")
	source.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{"protocol": "UDP"},
	}
	pod := newTestComponent("pod", "Pod")
	pod.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{
			"containers": []interface{}{
				map[string]interface{}{
					"name":  "c0",
					"ports": []interface{}{map[string]interface{}{"protocol": "TCP"}},
				},
				map[string]interface{}{
					"name":  "c1",
					"ports": []interface{}{map[string]interface{}{"protocol": "TCP"}},
				},
			},
		},
	}

	mutatorRef := relationship.MutatorRef{{"configuration", "spec", "protocol"}}
	mutatedRef := relationship.MutatedRef{{"spec", "containers", "_", "ports", "_", "protocol"}}
	status := relationship.RelationshipDefinitionStatus(StatusApproved)
	selectors := relationship.SelectorSet{{
		Allow: relationship.Selector{
			From: []relationship.SelectorItem{{
				ID:   &source.ID,
				Kind: strPtr("ConfigMap"),
				RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
					MutatorRef: &mutatorRef,
				},
			}},
			To: []relationship.SelectorItem{{
				ID:   &pod.ID,
				Kind: strPtr("Pod"),
				RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
					MutatedRef: &mutatedRef,
				},
			}},
		},
	}}
	rel := &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.Edge,
		RelationshipType: "non-binding",
		SubType:          "network",
		Status:           &status,
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors:        &selectors,
	}
	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{source, pod},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	actions := patchMutatorsAction(rel, design)
	if len(actions) != 2 {
		t.Fatalf("want 2 actions for both configured array entries, got %d: %+v", len(actions), actions)
	}
	applied, errs := applyActionsToDesign(design, actions)
	if len(errs) != 0 {
		t.Fatalf("applying actions reported errors: %v", errs)
	}
	podApplied := componentByID(applied, pod.ID)
	containers := objectGetNested(podApplied.Configuration, []string{"spec", "containers"}, nil).([]interface{})
	for i, rawContainer := range containers {
		container := rawContainer.(map[string]interface{})
		ports := container["ports"].([]interface{})
		if got := ports[0].(map[string]interface{})["protocol"]; got != "UDP" {
			t.Errorf("container %d protocol = %v, want UDP", i, got)
		}
	}
	if extra := patchMutatorsAction(rel, applied); len(extra) != 0 {
		t.Errorf("expected fixed point after mutation, got %+v", extra)
	}
}

func TestUnprefixedConfigurationMutatedRefCreatesMissingProtocolInConfiguration(t *testing.T) {
	service := newTestComponent("svc", "Service")
	service.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{
			"ports": []interface{}{map[string]interface{}{"protocol": "UDP"}},
		},
	}
	pod := newTestComponent("pod", "Pod")
	pod.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"labels": map[string]interface{}{"app": "web"}},
		"spec": map[string]interface{}{
			"containers": []interface{}{map[string]interface{}{
				"ports": []interface{}{map[string]interface{}{"containerPort": float64(80)}},
			}},
		},
	}

	mutatorRef := relationship.MutatorRef{{"configuration", "spec", "ports", "0", "protocol"}}
	mutatedRef := relationship.MutatedRef{{"spec", "containers", "_", "ports", "_", "protocol"}}
	rel := newApprovedPatchRelationship(service, pod, mutatorRef, mutatedRef)
	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{service, pod},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	actions := patchMutatorsAction(rel, design)
	if len(actions) != 1 || actions[0].Op != UpdateComponentConfigurationOp {
		t.Fatalf("want 1 %q action, got %+v", UpdateComponentConfigurationOp, actions)
	}
	kept, dropErrs := dropUnholdableEnvelopeUpdates(design, actions)
	if len(dropErrs) != 0 || len(kept) != 1 {
		t.Fatalf("creating a configuration leaf must not drop the update: kept=%+v errs=%v", kept, dropErrs)
	}
	applied, errs := applyActionsToDesign(design, kept)
	if len(errs) != 0 {
		t.Fatalf("applying actions reported errors: %v", errs)
	}
	podApplied := componentByID(applied, pod.ID)
	protocolPath := []string{"spec", "containers", "0", "ports", "0", "protocol"}
	if got := objectGetNested(podApplied.Configuration, protocolPath, nil); got != "UDP" {
		t.Errorf("pod configuration protocol = %#v, want UDP", got)
	}
	envelope, err := toGenericMap(podApplied)
	if err != nil {
		t.Fatalf("projecting pod envelope failed: %v", err)
	}
	if stray := objectGetNested(envelope, []string{"spec"}, nil); stray != nil {
		t.Errorf("stray envelope spec = %#v, want absent", stray)
	}
	if extra := patchMutatorsAction(rel, applied); len(extra) != 0 {
		t.Errorf("expected fixed point after creating configuration leaf, got %+v", extra)
	}

	deleted := deepCopyDesign(applied)
	setRelStatus(deleted.Relationships[0], StatusDeleted)
	cleanup := patchMutatorsAction(deleted.Relationships[0], deleted)
	if len(cleanup) != 1 || cleanup[0].Op != RemoveComponentConfigurationOp {
		t.Fatalf("want 1 %q cleanup action, got %+v", RemoveComponentConfigurationOp, cleanup)
	}
	cleaned, errs := applyActionsToDesign(deleted, cleanup)
	if len(errs) != 0 {
		t.Fatalf("applying cleanup reported errors: %v", errs)
	}
	podCleaned := componentByID(cleaned, pod.ID)
	if got := objectGetNested(podCleaned.Configuration, protocolPath, nil); got != nil {
		t.Errorf("pod configuration protocol after cleanup = %#v, want nil", got)
	}
}

func TestUnprefixedConfigurationMutatedRefCreatesMissingMetadataLabelsInConfiguration(t *testing.T) {
	service := newTestComponent("svc", "Service")
	service.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{
			"selector": map[string]interface{}{"app": "web"},
		},
	}
	pod := newTestComponent("pod", "Pod")
	pod.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"name": "pod"},
	}

	mutatorRef := relationship.MutatorRef{{"configuration", "spec", "selector"}}
	mutatedRef := relationship.MutatedRef{{"metadata", "labels"}}
	rel := newApprovedPatchRelationship(service, pod, mutatorRef, mutatedRef)
	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{service, pod},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	actions := patchMutatorsAction(rel, design)
	if len(actions) != 1 || actions[0].Op != UpdateComponentConfigurationOp {
		t.Fatalf("want 1 %q action, got %+v", UpdateComponentConfigurationOp, actions)
	}
	applied, errs := applyActionsToDesign(design, actions)
	if len(errs) != 0 {
		t.Fatalf("applying actions reported errors: %v", errs)
	}
	podApplied := componentByID(applied, pod.ID)
	if got := objectGetNested(podApplied.Configuration, []string{"metadata", "labels"}, nil); !deepEqual(got, map[string]interface{}{"app": "web"}) {
		t.Errorf("pod configuration metadata.labels = %#v, want %v", got, map[string]interface{}{"app": "web"})
	}
	if stray, ok := podApplied.Metadata.AdditionalProperties["labels"]; ok {
		t.Errorf("stray envelope metadata.labels = %#v, want absent", stray)
	}
	if extra := patchMutatorsAction(rel, applied); len(extra) != 0 {
		t.Errorf("expected fixed point after creating metadata.labels, got %+v", extra)
	}

	deleted := deepCopyDesign(applied)
	setRelStatus(deleted.Relationships[0], StatusDeleted)
	cleanup := patchMutatorsAction(deleted.Relationships[0], deleted)
	if len(cleanup) != 1 || cleanup[0].Op != RemoveComponentConfigurationOp {
		t.Fatalf("want 1 %q cleanup action, got %+v", RemoveComponentConfigurationOp, cleanup)
	}
	cleaned, errs := applyActionsToDesign(deleted, cleanup)
	if len(errs) != 0 {
		t.Fatalf("applying cleanup reported errors: %v", errs)
	}
	podCleaned := componentByID(cleaned, pod.ID)
	if got := objectGetNested(podCleaned.Configuration, []string{"metadata", "labels"}, nil); got != nil {
		t.Errorf("pod configuration metadata.labels after cleanup = %#v, want nil", got)
	}
	if stray, ok := podCleaned.Metadata.AdditionalProperties["labels"]; ok {
		t.Errorf("stray envelope metadata.labels after cleanup = %#v, want absent", stray)
	}
}

func TestUnprefixedEnvelopeMutatedRefStillRoutesToEnvelope(t *testing.T) {
	rule := newTestComponent("rule", "Rule")
	rule.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{"published": true},
	}
	bus := newTestComponent("bus", "EventBus")
	bus.Configuration = map[string]interface{}{
		"metadata": map[string]interface{}{"name": "bus"},
	}

	mutatorRef := relationship.MutatorRef{{"configuration", "spec", "published"}}
	mutatedRef := relationship.MutatedRef{{"metadata", "published"}}
	rel := newApprovedPatchRelationship(rule, bus, mutatorRef, mutatedRef)
	design := &pattern.PatternFile{
		Components:    []*component.ComponentDefinition{rule, bus},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}

	actions := patchMutatorsAction(rel, design)
	if len(actions) != 1 || actions[0].Op != UpdateComponentOp {
		t.Fatalf("want 1 %q action, got %+v", UpdateComponentOp, actions)
	}
	applied, errs := applyActionsToDesign(design, actions)
	if len(errs) != 0 {
		t.Fatalf("applying actions reported errors: %v", errs)
	}
	busApplied := componentByID(applied, bus.ID)
	if !busApplied.Metadata.Published {
		t.Error("envelope metadata.published was not updated")
	}
	if stray := objectGetNested(busApplied.Configuration, []string{"metadata", "published"}, nil); stray != nil {
		t.Errorf("configuration metadata.published = %#v, want nil", stray)
	}
}

func newApprovedPatchRelationship(from, to *component.ComponentDefinition, mutatorRef relationship.MutatorRef, mutatedRef relationship.MutatedRef) *relationship.RelationshipDefinition {
	fromID := from.ID
	toID := to.ID
	status := relationship.RelationshipDefinitionStatus(StatusApproved)
	selectors := relationship.SelectorSet{{
		Allow: relationship.Selector{
			From: []relationship.SelectorItem{{
				ID:   &fromID,
				Kind: strPtr(from.Component.Kind),
				RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
					MutatorRef: &mutatorRef,
				},
			}},
			To: []relationship.SelectorItem{{
				ID:   &toID,
				Kind: strPtr(to.Component.Kind),
				RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
					MutatedRef: &mutatedRef,
				},
			}},
		},
	}}
	return &relationship.RelationshipDefinition{
		ID:               uuid.Must(uuid.NewV4()),
		Kind:             relationship.Edge,
		RelationshipType: "non-binding",
		SubType:          "network",
		Status:           &status,
		Model:            modelv1beta1.ModelReference{Name: "kubernetes"},
		Selectors:        &selectors,
	}
}

func findComponentByKind(design *pattern.PatternFile, kind string) *component.ComponentDefinition {
	for _, comp := range design.Components {
		if comp != nil && comp.Component.Kind == kind {
			return comp
		}
	}
	return nil
}
