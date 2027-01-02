package policies

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

func loadTestRelationship(t *testing.T, filename string) *relationship.RelationshipDefinition {
	t.Helper()
	path := filepath.Join("..", "..", "models", "kubernetes", "v1.38.0", "v1.0.0", "relationships", filename)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read %s: %v", path, err)
	}
	var rel relationship.RelationshipDefinition
	if err := json.Unmarshal(data, &rel); err != nil {
		t.Fatalf("failed to unmarshal %s: %v", path, err)
	}
	return &rel
}

func TestEventInvolvedObjectKindMustMatchTarget(t *testing.T) {
	deploymentRule := loadTestRelationship(t, "edge-non-binding-reference-ruxea.json")
	serviceRule := loadTestRelationship(t, "edge-non-binding-reference-mzmlr.json")
	podRule := loadTestRelationship(t, "edge-binding-reference-ektiy.json")

	deployment := newTestComponent("web", "Deployment")
	service := newTestComponent("web", "Service")
	pod := newTestComponent("web", "Pod")

	newEvent := func(targetKind, targetName string) *component.ComponentDefinition {
		ev := newTestComponent("ev-web", "Event")
		ev.Configuration = map[string]interface{}{
			"involvedObject": map[string]interface{}{
				"kind":      targetKind,
				"name":      targetName,
				"namespace": "blue",
			},
		}
		return ev
	}

	t.Run("event referencing Pod matches only Pod", func(t *testing.T) {
		ev := newEvent("Pod", "web")
		design := &pattern.PatternFile{
			Components: []*component.ComponentDefinition{ev, deployment, service, pod},
		}

		if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(podRule, design); len(got) != 1 {
			t.Fatalf("expected 1 Event->Pod match for Pod event, got %d", len(got))
		}
		if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(deploymentRule, design); len(got) != 0 {
			t.Fatalf("expected 0 Event->Deployment matches for Pod event, got %d", len(got))
		}
		if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(serviceRule, design); len(got) != 0 {
			t.Fatalf("expected 0 Event->Service matches for Pod event, got %d", len(got))
		}
	})

	t.Run("event referencing Deployment matches only Deployment", func(t *testing.T) {
		ev := newEvent("Deployment", "web")
		design := &pattern.PatternFile{
			Components: []*component.ComponentDefinition{ev, deployment, service, pod},
		}

		if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(deploymentRule, design); len(got) != 1 {
			t.Fatalf("expected 1 Event->Deployment match, got %d", len(got))
		}
		if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(serviceRule, design); len(got) != 0 {
			t.Fatalf("expected 0 Event->Service matches, got %d", len(got))
		}
		if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(podRule, design); len(got) != 0 {
			t.Fatalf("expected 0 Event->Pod matches for Deployment event, got %d", len(got))
		}
	})

	t.Run("event referencing Service matches only Service", func(t *testing.T) {
		ev := newEvent("Service", "web")
		design := &pattern.PatternFile{
			Components: []*component.ComponentDefinition{ev, deployment, service, pod},
		}

		if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(serviceRule, design); len(got) != 1 {
			t.Fatalf("expected 1 Event->Service match, got %d", len(got))
		}
		if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(deploymentRule, design); len(got) != 0 {
			t.Fatalf("expected 0 Event->Deployment matches, got %d", len(got))
		}
		if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(podRule, design); len(got) != 0 {
			t.Fatalf("expected 0 Event->Pod matches for Service event, got %d", len(got))
		}
	})

	t.Run("event with mismatched kind creates no same-name relationship", func(t *testing.T) {
		ev := newEvent("ConfigMap", "web")
		design := &pattern.PatternFile{
			Components: []*component.ComponentDefinition{ev, deployment, service, pod},
		}

		rules := map[string]*relationship.RelationshipDefinition{
			"Pod":        podRule,
			"Deployment": deploymentRule,
			"Service":    serviceRule,
		}
		for name, rule := range rules {
			if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(rule, design); len(got) != 0 {
				t.Errorf("expected 0 Event->%s matches for mismatched kind, got %d", name, len(got))
			}
		}
	})

	t.Run("event with missing kind creates no same-name relationship", func(t *testing.T) {
		ev := newTestComponent("ev-web", "Event")
		ev.Configuration = map[string]interface{}{
			"involvedObject": map[string]interface{}{
				"name":      "web",
				"namespace": "blue",
			},
		}
		design := &pattern.PatternFile{
			Components: []*component.ComponentDefinition{ev, deployment, service, pod},
		}

		rules := map[string]*relationship.RelationshipDefinition{
			"Pod":        podRule,
			"Deployment": deploymentRule,
			"Service":    serviceRule,
		}
		for name, rule := range rules {
			if got := identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(rule, design); len(got) != 0 {
				t.Errorf("expected 0 Event->%s matches for missing kind, got %d", name, len(got))
			}
		}
	})
}
