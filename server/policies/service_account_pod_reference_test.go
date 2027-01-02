package policies

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// TestServiceAccountPodReferenceDoesNotFillUnsetName checks that a same-namespace
// ServiceAccount does not write spec.serviceAccountName onto a Pod whose field is
// unset. Identification matches configured values; drawing the edge is what fills it.
func TestServiceAccountPodReferenceDoesNotFillUnsetName(t *testing.T) {
	def := loadKubernetesServiceAccountPodReference(t)
	saID := uuid.Must(uuid.NewV4())
	podID := uuid.Must(uuid.NewV4())

	sa := kubernetesServiceAccountComponent(saID, "app-sa", "team-a")
	pod := kubernetesPodComponent(podID, "web", "team-a", nil)

	evaluated := evaluateCertManagerDesign(t, pattern.PatternFile{
		Components: []*component.ComponentDefinition{sa, pod},
	}, []*relationship.RelationshipDefinition{def})

	got := componentByID(&evaluated, podID)
	if got == nil {
		t.Fatal("Pod missing after evaluation")
	}
	spec, _ := got.Configuration["spec"].(map[string]interface{})
	if spec != nil {
		if name, present := spec["serviceAccountName"]; present {
			t.Fatalf("expected spec.serviceAccountName to stay unset, got %v", name)
		}
	}
	for _, rel := range evaluated.Relationships {
		if getRelStatus(rel) == StatusDeleted {
			continue
		}
		if fromComponentID(rel) == saID.String() && toComponentID(rel) == podID.String() {
			t.Fatalf("expected no live ServiceAccount/Pod relationship, found %s with status %s", rel.ID, getRelStatus(rel))
		}
	}
}

func loadKubernetesServiceAccountPodReference(t *testing.T) *relationship.RelationshipDefinition {
	t.Helper()
	path := filepath.Join(repoRoot(t), "models", "kubernetes", "v1.38.0", "v1.0.0", "relationships", "edge-non-binding-reference-uhtaf.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var def relationship.RelationshipDefinition
	if err := json.Unmarshal(raw, &def); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return &def
}

func kubernetesServiceAccountComponent(id uuid.UUID, name, namespace string) *component.ComponentDefinition {
	comp := &component.ComponentDefinition{
		DisplayName: name,
		Component:   component.Component{Kind: "ServiceAccount", Version: "v1"},
		ModelReference: modelv1beta1.ModelReference{
			Name:  "kubernetes",
			Model: modelv1beta1.Model{Version: "v1.38.0"},
		},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{
				"name":      name,
				"namespace": namespace,
			},
		},
	}
	comp.ID = id
	return comp
}

func kubernetesPodComponent(id uuid.UUID, name, namespace string, spec map[string]interface{}) *component.ComponentDefinition {
	if spec == nil {
		spec = map[string]interface{}{}
	}
	comp := &component.ComponentDefinition{
		DisplayName: name,
		Component:   component.Component{Kind: "Pod", Version: "v1"},
		ModelReference: modelv1beta1.ModelReference{
			Name:  "kubernetes",
			Model: modelv1beta1.Model{Version: "v1.38.0"},
		},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{
				"name":      name,
				"namespace": namespace,
			},
			"spec": spec,
		},
	}
	comp.ID = id
	return comp
}
