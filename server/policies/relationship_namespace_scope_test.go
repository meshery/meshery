package policies

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

func namespacedPVC(name, namespace string) *component.ComponentDefinition {
	return &component.ComponentDefinition{
		ID:          uuid.Must(uuid.NewV4()),
		DisplayName: name,
		Component:   component.Component{Kind: "PersistentVolumeClaim", Version: "v1"},
		ModelReference: modelv1beta1.ModelReference{
			Name:  "kubernetes",
			Model: modelv1beta1.Model{Version: "v1.38.0"},
		},
		Configuration: map[string]any{
			"metadata": map[string]any{"name": name, "namespace": namespace},
		},
	}
}

func deploymentClaiming(name, namespace, claimName string) *component.ComponentDefinition {
	return &component.ComponentDefinition{
		ID:          uuid.Must(uuid.NewV4()),
		DisplayName: name,
		Component:   component.Component{Kind: "Deployment", Version: "apps/v1"},
		ModelReference: modelv1beta1.ModelReference{
			Name:  "kubernetes",
			Model: modelv1beta1.Model{Version: "v1.38.0"},
		},
		Configuration: map[string]any{
			"metadata": map[string]any{"name": name, "namespace": namespace},
			"spec": map[string]any{
				"template": map[string]any{
					"spec": map[string]any{
						"volumes": []any{
							map[string]any{
								"name":                  "files",
								"persistentVolumeClaim": map[string]any{"claimName": claimName},
							},
						},
					},
				},
			},
		},
	}
}

func loadDeploymentToPVCReference(t *testing.T) *relationship.RelationshipDefinition {
	t.Helper()
	raw, err := os.ReadFile("../../models/kubernetes/v1.38.0/v1.0.0/relationships/deployment-to-pvc-reference.json")
	if err != nil {
		t.Fatalf("read deployment-to-pvc relationship: %v", err)
	}
	var relDef relationship.RelationshipDefinition
	if err := json.Unmarshal(raw, &relDef); err != nil {
		t.Fatalf("unmarshal deployment-to-pvc relationship: %v", err)
	}
	return &relDef
}

func linkedPairs(rels []*relationship.RelationshipDefinition) map[[2]string]bool {
	pairs := map[[2]string]bool{}
	for _, rel := range rels {
		pairs[[2]string{fromComponentID(rel), toComponentID(rel)}] = true
	}
	return pairs
}

func claimNameOf(t *testing.T, design pattern.PatternFile, deployID uuid.UUID) any {
	t.Helper()
	comp := componentDeclarationByID(&design, deployID.String())
	if comp == nil {
		t.Fatalf("deployment %s missing from evaluated design", deployID)
	}
	return objectGetNested(comp.Configuration, []string{"spec", "template", "spec", "volumes", "0", "persistentVolumeClaim", "claimName"}, nil)
}

// A Deployment only references claims in its own namespace, so a claim with the
// same name in another namespace must not be linked to it or rename it.
func TestDeploymentToPVCReference_StaysInDeploymentNamespace(t *testing.T) {
	relDef := loadDeploymentToPVCReference(t)
	blueData := namespacedPVC("data", "blue")
	redData := namespacedPVC("data", "red")
	db := deploymentClaiming("db", "blue", "data")

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	engine := NewGoEngine(log)
	rels := []*relationship.RelationshipDefinition{relDef}

	design := pattern.PatternFile{
		SchemaVersion: "designs.meshery.io/v1beta1",
		Name:          "pvc-namespace-scope",
		Components:    []*component.ComponentDefinition{blueData, redData, db},
	}
	resp, err := engine.EvaluateDesign(context.Background(), design, rels)
	if err != nil {
		t.Fatalf("first evaluation failed: %v", err)
	}

	pairs := linkedPairs(resp.Design.Relationships)
	if !pairs[[2]string{blueData.ID.String(), db.ID.String()}] {
		t.Fatalf("expected blue/db to be linked to blue/data, got %d relationships", len(resp.Design.Relationships))
	}
	if pairs[[2]string{redData.ID.String(), db.ID.String()}] {
		t.Fatal("blue/db was linked to red/data across namespaces")
	}
	if len(resp.Design.Relationships) != 1 {
		t.Fatalf("expected exactly one relationship, got %d", len(resp.Design.Relationships))
	}

	renamed := resp.Design
	red := componentDeclarationByID(&renamed, redData.ID.String())
	if red == nil {
		t.Fatal("red/data missing from evaluated design")
	}
	red.DisplayName = "renamed-in-red"
	red.Configuration["metadata"].(map[string]any)["name"] = "renamed-in-red"

	resp, err = engine.EvaluateDesign(context.Background(), renamed, rels)
	if err != nil {
		t.Fatalf("second evaluation failed: %v", err)
	}
	if got := claimNameOf(t, resp.Design, db.ID); got != "data" {
		t.Fatalf("renaming red/data changed blue/db claimName to %v, want data", got)
	}
}

func TestMatchComponentPairs_NamespaceScope(t *testing.T) {
	relDef := loadDeploymentToPVCReference(t)
	ss := (*relDef.Selectors)[0]
	fromSel, toSel := ss.Allow.From[0], ss.Allow.To[0]

	tests := []struct {
		name        string
		pvcNS       string
		deployNS    string
		wantMatches int
	}{
		{name: "same namespace", pvcNS: "blue", deployNS: "blue", wantMatches: 1},
		{name: "different namespaces", pvcNS: "red", deployNS: "blue", wantMatches: 0},
		{name: "claim without namespace", pvcNS: "", deployNS: "blue", wantMatches: 1},
		{name: "deployment without namespace", pvcNS: "blue", deployNS: "", wantMatches: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pvc := namespacedPVC("data", tc.pvcNS)
			if tc.pvcNS == "" {
				delete(pvc.Configuration["metadata"].(map[string]any), "namespace")
			}
			deploy := deploymentClaiming("db", tc.deployNS, "data")
			if tc.deployNS == "" {
				delete(deploy.Configuration["metadata"].(map[string]any), "namespace")
			}
			design := &pattern.PatternFile{Components: []*component.ComponentDefinition{pvc, deploy}}

			got := matchComponentPairs(fromSel, toSel, ss.Deny, design.Components, relDef, design)
			if len(got) != tc.wantMatches {
				t.Fatalf("got %d matches, want %d", len(got), tc.wantMatches)
			}
		})
	}
}
