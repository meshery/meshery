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

func findComponentByKind(design *pattern.PatternFile, kind string) *component.ComponentDefinition {
	for _, comp := range design.Components {
		if comp != nil && comp.Component.Kind == kind {
			return comp
		}
	}
	return nil
}
