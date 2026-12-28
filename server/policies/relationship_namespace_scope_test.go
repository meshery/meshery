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

func loadRelationship(t *testing.T, path string) *relationship.RelationshipDefinition {
	t.Helper()
	raw, err := os.ReadFile("../../models/" + path)
	if err != nil {
		t.Fatalf("read relationship %s: %v", path, err)
	}
	var relDef relationship.RelationshipDefinition
	if err := json.Unmarshal(raw, &relDef); err != nil {
		t.Fatalf("unmarshal relationship %s: %v", path, err)
	}
	return &relDef
}

func loadDeploymentToPVCReference(t *testing.T) *relationship.RelationshipDefinition {
	t.Helper()
	return loadRelationship(t, "kubernetes/v1.38.0/v1.0.0/relationships/deployment-to-pvc-reference.json")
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

// Infisical references name the Secret's namespace, so they link to a Secret in
// another namespace, and only to the one in the namespace they name.
func TestExplicitNamespaceReference_LinksAcrossNamespaces(t *testing.T) {
	const relationships = "infisical-operator/v0.11.12/v1.0.0/relationships/"
	secretRef := map[string]any{"secretName": "creds", "secretNamespace": "vault"}

	tests := []struct {
		name       string
		file       string
		spec       map[string]any
		secretFrom bool
	}{
		{
			name: "reference to a managed secret",
			file: "edge-non-binding-reference-infisicalsecret-managed-secret.json",
			spec: map[string]any{"managedKubeSecretReferences": []any{secretRef}},
		},
		{
			name: "reference to a credentials secret",
			file: "edge-non-binding-reference-secret-universal-auth-credentials.json",
			spec: map[string]any{"authentication": map[string]any{
				"universalAuth": map[string]any{"credentialsRef": secretRef},
			}},
			secretFrom: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			newComponent := func(kind, version, model, name, namespace string) *component.ComponentDefinition {
				return &component.ComponentDefinition{
					ID:             uuid.Must(uuid.NewV4()),
					DisplayName:    name,
					Component:      component.Component{Kind: kind, Version: version},
					ModelReference: modelv1beta1.ModelReference{Name: model},
					Configuration: map[string]any{
						"metadata": map[string]any{"name": name, "namespace": namespace},
					},
				}
			}
			consumer := newComponent("InfisicalSecret", "secrets.infisical.com/v1alpha1", "infisical-operator", "app", "apps")
			consumer.Configuration["spec"] = tc.spec
			named := newComponent("Secret", "v1", "kubernetes", "creds", "vault")
			other := newComponent("Secret", "v1", "kubernetes", "creds", "apps")

			design := &pattern.PatternFile{Components: []*component.ComponentDefinition{consumer, named, other}}
			pairs := linkedPairs(identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(loadRelationship(t, relationships+tc.file), design))

			want := [2]string{consumer.ID.String(), named.ID.String()}
			if tc.secretFrom {
				want = [2]string{named.ID.String(), consumer.ID.String()}
			}
			if len(pairs) != 1 || !pairs[want] {
				t.Fatalf("got links %v, want only %v", pairs, want)
			}
		})
	}
}

// Only Kubernetes relationships are kept within one namespace. An InfisicalAuth
// names its connection's namespace in a field the definition does not compare,
// so the name match still links it to a connection in another namespace.
func TestNonKubernetesReference_NotNamespaceScoped(t *testing.T) {
	relDef := loadRelationship(t, "infisical-operator/v0.11.12/v1.0.0/relationships/edge-non-binding-reference-infisicalconnection-infisicalauth.json")

	conn := &component.ComponentDefinition{
		ID:             uuid.Must(uuid.NewV4()),
		DisplayName:    "conn",
		Component:      component.Component{Kind: "InfisicalConnection"},
		ModelReference: modelv1beta1.ModelReference{Name: "infisical-operator"},
		Configuration: map[string]any{
			"metadata": map[string]any{"name": "conn", "namespace": "infra"},
		},
	}
	auth := &component.ComponentDefinition{
		ID:             uuid.Must(uuid.NewV4()),
		DisplayName:    "auth",
		Component:      component.Component{Kind: "InfisicalAuth"},
		ModelReference: modelv1beta1.ModelReference{Name: "infisical-operator"},
		Configuration: map[string]any{
			"metadata": map[string]any{"name": "auth", "namespace": "apps"},
			"spec": map[string]any{
				"infisicalConnectionRef": map[string]any{"name": "conn", "namespace": "infra"},
			},
		},
	}

	design := &pattern.PatternFile{Components: []*component.ComponentDefinition{conn, auth}}
	pairs := linkedPairs(identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(relDef, design))
	if !pairs[[2]string{conn.ID.String(), auth.ID.String()}] {
		t.Fatalf("expected infra/conn to be linked to apps/auth, got %v", pairs)
	}
}

// A Namespace is cluster-scoped, so a metadata.namespace set on it does not
// change which components it contains.
func TestNamespaceInventory_IgnoresNamespaceOwnNamespace(t *testing.T) {
	relDef := loadRelationship(t, "kubernetes/v1.38.0/v1.0.0/relationships/hierarchical-parent-inventory-kmjea.json")

	blue := &component.ComponentDefinition{
		ID:             uuid.Must(uuid.NewV4()),
		DisplayName:    "blue",
		Component:      component.Component{Kind: "Namespace", Version: "v1"},
		ModelReference: modelv1beta1.ModelReference{Name: "kubernetes"},
		Configuration: map[string]any{
			"metadata": map[string]any{"name": "blue", "namespace": "default"},
		},
	}
	inBlue := namespacedPVC("in-blue", "blue")
	inDefault := namespacedPVC("in-default", "default")

	design := &pattern.PatternFile{Components: []*component.ComponentDefinition{blue, inBlue, inDefault}}
	pairs := linkedPairs(identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(relDef, design))
	want := [2]string{inBlue.ID.String(), blue.ID.String()}
	if len(pairs) != 1 || !pairs[want] {
		t.Fatalf("got links %v, want only %v", pairs, want)
	}
}
