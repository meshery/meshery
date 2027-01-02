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

// Kubernetes ignores metadata.namespace on cluster-scoped resources, so a stray
// value there must not stop a non-binding reference to a namespaced component.
func TestNonBindingReference_ClusterScopedStrayNamespace(t *testing.T) {
	tests := []struct {
		name   string
		relDef string
		from   *component.ComponentDefinition
		to     *component.ComponentDefinition
	}{
		{
			name:   "PersistentVolume to PersistentVolumeClaim",
			relDef: "kubernetes/v1.38.0/v1.0.0/relationships/pv-to-pvc-reference.json",
			from:   makeNamespacedK8sComponent("PersistentVolume", "v1", "v1.38.0", "pv-1", "default", nil),
			to: makeNamespacedK8sComponent("PersistentVolumeClaim", "v1", "v1.38.0", "data", "dev", map[string]any{
				"spec": map[string]any{"volumeName": "pv-1"},
			}),
		},
		{
			name:   "StorageClass to PersistentVolumeClaim",
			relDef: "kubernetes/v1.38.0/v1.0.0/relationships/edge-non-binding-reference-ehodr.json",
			from:   makeNamespacedK8sComponent("StorageClass", "storage.k8s.io/v1", "v1.38.0", "fast", "default", nil),
			to: makeNamespacedK8sComponent("PersistentVolumeClaim", "v1", "v1.38.0", "data", "dev", map[string]any{
				"spec": map[string]any{"storageClassName": "fast"},
			}),
		},
		{
			name:   "PriorityClass to Pod",
			relDef: "kubernetes/v1.38.0/v1.0.0/relationships/edge-non-binding-reference-jisdh.json",
			from:   makeNamespacedK8sComponent("PriorityClass", "scheduling.k8s.io/v1", "v1.38.0", "high", "default", nil),
			to: makeNamespacedK8sComponent("Pod", "v1", "v1.38.0", "app", "dev", map[string]any{
				"spec": map[string]any{"priorityClassName": "high"},
			}),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			relDef := loadRelationship(t, tc.relDef)
			design := &pattern.PatternFile{Components: []*component.ComponentDefinition{tc.from, tc.to}}
			pairs := linkedPairs(identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(relDef, design))
			if !pairs[[2]string{tc.from.ID.String(), tc.to.ID.String()}] {
				t.Fatalf("expected %s (namespace default) to be linked to %s in dev, got %v", tc.from.Component.Kind, tc.to.Component.Kind, pairs)
			}
		})
	}
}

func makeNamespacedK8sComponent(kind, version, modelVersion, name, namespace string, cfg map[string]any) *component.ComponentDefinition {
	if cfg == nil {
		cfg = map[string]any{}
	}
	meta := map[string]any{"name": name}
	if namespace != "" {
		meta["namespace"] = namespace
	}
	cfg["metadata"] = meta
	return &component.ComponentDefinition{
		ID:          uuid.Must(uuid.NewV4()),
		DisplayName: name,
		Component:   component.Component{Kind: kind, Version: version},
		ModelReference: modelv1beta1.ModelReference{
			Name:       "kubernetes",
			Registrant: modelv1beta1.RegistrantReference{Kind: "github"},
			Model:      modelv1beta1.Model{Version: modelVersion},
		},
		Configuration: cfg,
	}
}

// EdgeBindingPolicy must enforce namespace boundaries on each namespaced pair
// of a 3-party Kubernetes binding while preserving legal cross-namespace
// RoleBinding -> ServiceAccount subjects and cluster-scoped resources.
func TestEdgeBinding_NamespaceScope(t *testing.T) {
	newEngine := func(t *testing.T) *GoEngine {
		t.Helper()
		log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
		if err != nil {
			t.Fatalf("create logger: %v", err)
		}
		return NewGoEngine(log)
	}

	t.Run("homji rejects Role in different namespace from RoleBinding", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.38.0/v1.0.0/relationships/edge-binding-permission-homji.json")
		roleProd := makeNamespacedK8sComponent("Role", "rbac.authorization.k8s.io/v1", "v1.38.0", "admin", "prod", nil)
		rbDev := makeNamespacedK8sComponent("RoleBinding", "rbac.authorization.k8s.io/v1", "v1.38.0", "bind", "dev", map[string]any{
			"roleRef": map[string]any{"kind": "Role", "name": "admin"},
			"subjects": []any{
				map[string]any{"kind": "ServiceAccount", "name": "app", "namespace": "dev"},
			},
		})
		saDev := makeNamespacedK8sComponent("ServiceAccount", "v1", "v1.38.0", "app", "dev", nil)

		resp, err := newEngine(t).EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "cross-ns-rbac",
			Components:    []*component.ComponentDefinition{roleProd, rbDev, saDev},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 0 {
			t.Fatalf("expected 0 relationships for cross-namespace Role/RoleBinding, got %d", len(resp.Design.Relationships))
		}
	})

	t.Run("homji renaming Role in prod does not mutate RoleBinding in dev", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.38.0/v1.0.0/relationships/edge-binding-permission-homji.json")
		roleProd := makeNamespacedK8sComponent("Role", "rbac.authorization.k8s.io/v1", "v1.38.0", "admin", "prod", nil)
		roleDev := makeNamespacedK8sComponent("Role", "rbac.authorization.k8s.io/v1", "v1.38.0", "admin", "dev", nil)
		rbDev := makeNamespacedK8sComponent("RoleBinding", "rbac.authorization.k8s.io/v1", "v1.38.0", "bind", "dev", map[string]any{
			"roleRef": map[string]any{"kind": "Role", "name": "admin"},
			"subjects": []any{
				map[string]any{"kind": "ServiceAccount", "name": "app", "namespace": "dev"},
			},
		})
		saDev := makeNamespacedK8sComponent("ServiceAccount", "v1", "v1.38.0", "app", "dev", nil)

		engine := newEngine(t)
		resp, err := engine.EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "cross-ns-rbac-rename",
			Components:    []*component.ComponentDefinition{roleProd, roleDev, rbDev, saDev},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("first EvaluateDesign failed: %v", err)
		}
		pairs := linkedPairs(resp.Design.Relationships)
		if len(pairs) != 1 || !pairs[[2]string{roleDev.ID.String(), saDev.ID.String()}] {
			t.Fatalf("expected only dev/admin -> dev/app, got %v", pairs)
		}

		renamed := resp.Design
		prodComp := componentDeclarationByID(&renamed, roleProd.ID.String())
		if prodComp == nil {
			t.Fatal("prod/admin missing from evaluated design")
		}
		prodComp.DisplayName = "renamed-in-prod"
		prodComp.Configuration["metadata"].(map[string]any)["name"] = "renamed-in-prod"

		resp2, err := engine.EvaluateDesign(context.Background(), renamed, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("second EvaluateDesign failed: %v", err)
		}
		rbAfter := componentDeclarationByID(&resp2.Design, rbDev.ID.String())
		if got := objectGetNested(rbAfter.Configuration, []string{"roleRef", "name"}, nil); got != "admin" {
			t.Fatalf("renaming prod/admin changed dev/bind roleRef.name to %v, want admin", got)
		}
	})

	t.Run("homji allows valid cross-namespace ServiceAccount subject", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.38.0/v1.0.0/relationships/edge-binding-permission-homji.json")
		roleDev := makeNamespacedK8sComponent("Role", "rbac.authorization.k8s.io/v1", "v1.38.0", "admin", "dev", nil)
		rbDev := makeNamespacedK8sComponent("RoleBinding", "rbac.authorization.k8s.io/v1", "v1.38.0", "bind", "dev", map[string]any{
			"roleRef": map[string]any{"kind": "Role", "name": "admin"},
			"subjects": []any{
				map[string]any{"kind": "ServiceAccount", "name": "app", "namespace": "prod"},
			},
		})
		saProd := makeNamespacedK8sComponent("ServiceAccount", "v1", "v1.38.0", "app", "prod", nil)

		resp, err := newEngine(t).EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "valid-cross-ns-subject",
			Components:    []*component.ComponentDefinition{roleDev, rbDev, saProd},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 1 {
			t.Fatalf("expected 1 relationship for valid cross-namespace ServiceAccount subject, got %d", len(resp.Design.Relationships))
		}
	})

	t.Run("homji allows binding when Role or RoleBinding omits namespace", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.38.0/v1.0.0/relationships/edge-binding-permission-homji.json")
		for _, tc := range []struct {
			name   string
			roleNS string
			rbNS   string
		}{
			{name: "role without namespace", roleNS: "", rbNS: "dev"},
			{name: "rolebinding without namespace", roleNS: "prod", rbNS: ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				role := makeNamespacedK8sComponent("Role", "rbac.authorization.k8s.io/v1", "v1.38.0", "admin", tc.roleNS, nil)
				rb := makeNamespacedK8sComponent("RoleBinding", "rbac.authorization.k8s.io/v1", "v1.38.0", "bind", tc.rbNS, map[string]any{
					"roleRef": map[string]any{"kind": "Role", "name": "admin"},
					"subjects": []any{
						map[string]any{"kind": "ServiceAccount", "name": "app", "namespace": "dev"},
					},
				})
				sa := makeNamespacedK8sComponent("ServiceAccount", "v1", "v1.38.0", "app", "dev", nil)

				resp, err := newEngine(t).EvaluateDesign(context.Background(), pattern.PatternFile{
					SchemaVersion: "designs.meshery.io/v1beta1",
					Name:          tc.name,
					Components:    []*component.ComponentDefinition{role, rb, sa},
				}, []*relationship.RelationshipDefinition{relDef})
				if err != nil {
					t.Fatalf("EvaluateDesign failed: %v", err)
				}
				if len(resp.Design.Relationships) != 1 {
					t.Fatalf("expected 1 relationship when namespace is omitted, got %d", len(resp.Design.Relationships))
				}
			})
		}
	})

	t.Run("szvls rejects Pod in different namespace from PVC", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.35.0-beta.0/v1.0.0/relationships/edge-binding-mount-szvls.json")
		podDev := makeNamespacedK8sComponent("Pod", "v1", "v1.35.0-beta.0", "pod", "dev", map[string]any{
			"spec": map[string]any{
				"volumes": []any{
					map[string]any{
						"name":                  "files",
						"persistentVolumeClaim": map[string]any{"claimName": "data"},
					},
				},
			},
		})
		pvcProd := makeNamespacedK8sComponent("PersistentVolumeClaim", "v1", "v1.35.0-beta.0", "data", "prod", map[string]any{
			"spec": map[string]any{"volumeName": "pv-1"},
		})
		pv := makeNamespacedK8sComponent("PersistentVolume", "v1", "v1.35.0-beta.0", "pv-1", "", nil)

		resp, err := newEngine(t).EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "cross-ns-pvc-binding",
			Components:    []*component.ComponentDefinition{podDev, pvcProd, pv},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 0 {
			t.Fatalf("expected 0 relationships for cross-namespace Pod/PVC, got %d", len(resp.Design.Relationships))
		}
	})

	t.Run("szvls allows Pod and PVC in same namespace with cluster-scoped PV", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.35.0-beta.0/v1.0.0/relationships/edge-binding-mount-szvls.json")
		podDev := makeNamespacedK8sComponent("Pod", "v1", "v1.35.0-beta.0", "pod", "dev", map[string]any{
			"spec": map[string]any{
				"volumes": []any{
					map[string]any{
						"name":                  "files",
						"persistentVolumeClaim": map[string]any{"claimName": "data"},
					},
				},
			},
		})
		pvcDev := makeNamespacedK8sComponent("PersistentVolumeClaim", "v1", "v1.35.0-beta.0", "data", "dev", map[string]any{
			"spec": map[string]any{"volumeName": "pv-1"},
		})
		pv := makeNamespacedK8sComponent("PersistentVolume", "v1", "v1.35.0-beta.0", "pv-1", "", nil)

		resp, err := newEngine(t).EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "same-ns-pvc-binding",
			Components:    []*component.ComponentDefinition{podDev, pvcDev, pv},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 1 {
			t.Fatalf("expected 1 relationship for same-namespace Pod/PVC with PV, got %d", len(resp.Design.Relationships))
		}
	})

	t.Run("hilyz rejects cross-namespace Role/RoleBinding and allows ClusterRoleBinding", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.35.0-beta.0/v1.0.0/relationships/edge-binding-permission-hilyz.json")
		roleProd := makeNamespacedK8sComponent("Role", "rbac.authorization.k8s.io/v1", "v1.35.0-beta.0", "admin", "prod", nil)
		rbDev := makeNamespacedK8sComponent("RoleBinding", "rbac.authorization.k8s.io/v1", "v1.35.0-beta.0", "bind", "dev", map[string]any{
			"roleRef": map[string]any{"kind": "Role", "name": "admin"},
			"subjects": []any{
				map[string]any{"kind": "ServiceAccount", "name": "app"},
			},
		})
		saDev := makeNamespacedK8sComponent("ServiceAccount", "v1", "v1.35.0-beta.0", "app", "dev", nil)

		resp, err := newEngine(t).EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "cross-ns-hilyz",
			Components:    []*component.ComponentDefinition{roleProd, rbDev, saDev},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 0 {
			t.Fatalf("expected 0 relationships for cross-namespace hilyz Role/RoleBinding, got %d", len(resp.Design.Relationships))
		}

		cr := makeNamespacedK8sComponent("ClusterRole", "rbac.authorization.k8s.io/v1", "v1.35.0-beta.0", "cluster-admin", "", nil)
		crb := makeNamespacedK8sComponent("ClusterRoleBinding", "rbac.authorization.k8s.io/v1", "v1.35.0-beta.0", "bind-admin", "", map[string]any{
			"roleRef": map[string]any{"kind": "ClusterRole", "name": "cluster-admin"},
			"subjects": []any{
				map[string]any{"kind": "ServiceAccount", "name": "app", "namespace": "dev"},
			},
		})
		resp2, err := newEngine(t).EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "cluster-role-binding",
			Components:    []*component.ComponentDefinition{cr, crb, saDev},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp2.Design.Relationships) != 1 {
			t.Fatalf("expected 1 relationship for ClusterRole/ClusterRoleBinding, got %d", len(resp2.Design.Relationships))
		}
	})

	t.Run("to-side namespace scoping rejects mismatched binding and target", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.35.0-beta.0/v1.0.0/relationships/edge-binding-permission-hilyz.json")
		roleDev := makeNamespacedK8sComponent("Role", "rbac.authorization.k8s.io/v1", "v1.35.0-beta.0", "admin", "dev", nil)
		rbDev := makeNamespacedK8sComponent("RoleBinding", "rbac.authorization.k8s.io/v1", "v1.35.0-beta.0", "bind", "dev", map[string]any{
			"roleRef": map[string]any{"kind": "Role", "name": "admin"},
			"subjects": []any{
				map[string]any{"kind": "ServiceAccount", "name": "app"},
			},
		})
		saProd := makeNamespacedK8sComponent("ServiceAccount", "v1", "v1.35.0-beta.0", "app", "prod", nil)

		resp, err := newEngine(t).EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "cross-ns-hilyz-to-side",
			Components:    []*component.ComponentDefinition{roleDev, rbDev, saProd},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 0 {
			t.Fatalf("expected 0 relationships when hilyz to-side has no namespace matcher and RoleBinding/SA differ, got %d", len(resp.Design.Relationships))
		}
	})

	t.Run("stored cross-namespace binding edge is retired without rewriting or clearing RoleBinding", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.38.0/v1.0.0/relationships/edge-binding-permission-homji.json")
		// Step 1: form an approved edge while Role omits metadata.namespace.
		role := makeNamespacedK8sComponent("Role", "rbac.authorization.k8s.io/v1", "v1.38.0", "admin", "", nil)
		rbDev := makeNamespacedK8sComponent("RoleBinding", "rbac.authorization.k8s.io/v1", "v1.38.0", "bind", "dev", map[string]any{
			"roleRef": map[string]any{"kind": "Role", "name": "admin"},
			"subjects": []any{
				map[string]any{"kind": "ServiceAccount", "name": "app", "namespace": "dev"},
			},
		})
		saDev := makeNamespacedK8sComponent("ServiceAccount", "v1", "v1.38.0", "app", "dev", nil)

		engine := newEngine(t)
		resp, err := engine.EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "stored-cross-ns-edge",
			Components:    []*component.ComponentDefinition{role, rbDev, saDev},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("first EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 1 {
			t.Fatalf("expected 1 stored edge when Role omits namespace, got %d", len(resp.Design.Relationships))
		}

		// Step 2: move Role into prod and rename it.
		diverged := resp.Design
		roleComp := componentDeclarationByID(&diverged, role.ID.String())
		if roleComp == nil {
			t.Fatal("Role missing from evaluated design")
		}
		roleComp.DisplayName = "renamed-in-prod"
		roleComp.Configuration["metadata"].(map[string]any)["name"] = "renamed-in-prod"
		roleComp.Configuration["metadata"].(map[string]any)["namespace"] = "prod"

		// SideEffects must produce no actions even if called directly before validation.
		if acts := (&EdgeBindingPolicy{}).SideEffects(diverged.Relationships[0], &diverged); len(acts) != 0 {
			t.Fatalf("expected no SideEffects for stored cross-namespace edge, got %+v", acts)
		}

		// Full evaluation must retire the stale edge without rewriting or clearing dev/bind.
		resp2, err := engine.EvaluateDesign(context.Background(), diverged, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("second EvaluateDesign failed: %v", err)
		}
		if len(resp2.Design.Relationships) != 0 {
			t.Fatalf("expected stored cross-namespace edge to be retired, got %d relationships", len(resp2.Design.Relationships))
		}
		rbAfter := componentDeclarationByID(&resp2.Design, rbDev.ID.String())
		if rbAfter == nil {
			t.Fatal("RoleBinding missing from evaluated design")
		}
		if got := objectGetNested(rbAfter.Configuration, []string{"roleRef", "name"}, nil); got != "admin" {
			t.Fatalf("dev/bind roleRef.name = %v, want admin (must neither be rewritten nor cleared)", got)
		}
		subs, _ := rbAfter.Configuration["subjects"].([]any)
		if len(subs) != 1 {
			t.Fatalf("dev/bind subjects len = %d, want 1: %+v", len(subs), subs)
		}
		sub0, _ := subs[0].(map[string]any)
		if sub0["kind"] != "ServiceAccount" || sub0["name"] != "app" || sub0["namespace"] != "dev" {
			t.Fatalf("dev/bind subject altered when retiring stale cross-namespace edge: %+v", sub0)
		}
	})

	t.Run("stored valid cross-namespace ServiceAccount subject edge stays approved", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.38.0/v1.0.0/relationships/edge-binding-permission-homji.json")
		roleDev := makeNamespacedK8sComponent("Role", "rbac.authorization.k8s.io/v1", "v1.38.0", "admin", "dev", nil)
		rbDev := makeNamespacedK8sComponent("RoleBinding", "rbac.authorization.k8s.io/v1", "v1.38.0", "bind", "dev", map[string]any{
			"roleRef": map[string]any{"kind": "Role", "name": "admin"},
			"subjects": []any{
				map[string]any{"kind": "ServiceAccount", "name": "app", "namespace": "prod"},
			},
		})
		saProd := makeNamespacedK8sComponent("ServiceAccount", "v1", "v1.38.0", "app", "prod", nil)

		engine := newEngine(t)
		resp, err := engine.EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "stored-valid-cross-ns-subject",
			Components:    []*component.ComponentDefinition{roleDev, rbDev, saProd},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("first EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 1 {
			t.Fatalf("expected 1 relationship, got %d", len(resp.Design.Relationships))
		}
		resp2, err := engine.EvaluateDesign(context.Background(), resp.Design, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("second EvaluateDesign failed: %v", err)
		}
		if len(resp2.Design.Relationships) != 1 {
			t.Fatalf("expected valid cross-namespace ServiceAccount subject edge to stay approved, got %d", len(resp2.Design.Relationships))
		}
	})

	t.Run("szvls allows PersistentVolume with stray default namespace for PVC in dev", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.35.0-beta.0/v1.0.0/relationships/edge-binding-mount-szvls.json")
		for _, tc := range []struct {
			name        string
			pvExtraMeta map[string]any
		}{
			{name: "without scope metadata", pvExtraMeta: nil},
			{name: "with isNamespaced false", pvExtraMeta: map[string]any{"isNamespaced": false}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				podDev := makeNamespacedK8sComponent("Pod", "v1", "v1.35.0-beta.0", "pod", "dev", map[string]any{
					"spec": map[string]any{
						"volumes": []any{
							map[string]any{
								"name":                  "files",
								"persistentVolumeClaim": map[string]any{"claimName": "data"},
							},
						},
					},
				})
				pvcDev := makeNamespacedK8sComponent("PersistentVolumeClaim", "v1", "v1.35.0-beta.0", "data", "dev", map[string]any{
					"spec": map[string]any{"volumeName": "pv-1"},
				})
				pv := makeNamespacedK8sComponent("PersistentVolume", "v1", "v1.35.0-beta.0", "pv-1", "default", nil)
				pv.Metadata.AdditionalProperties = tc.pvExtraMeta

				engine := newEngine(t)
				resp, err := engine.EvaluateDesign(context.Background(), pattern.PatternFile{
					SchemaVersion: "designs.meshery.io/v1beta1",
					Name:          "pv-stray-ns-" + tc.name,
					Components:    []*component.ComponentDefinition{podDev, pvcDev, pv},
				}, []*relationship.RelationshipDefinition{relDef})
				if err != nil {
					t.Fatalf("first EvaluateDesign failed: %v", err)
				}
				if len(resp.Design.Relationships) != 1 {
					t.Fatalf("expected 1 relationship for PVC(dev) with PV(namespace=default), got %d", len(resp.Design.Relationships))
				}

				// Re-evaluating the stored edge must not retire it because of the stray PV namespace.
				resp2, err := engine.EvaluateDesign(context.Background(), resp.Design, []*relationship.RelationshipDefinition{relDef})
				if err != nil {
					t.Fatalf("second EvaluateDesign failed: %v", err)
				}
				if len(resp2.Design.Relationships) != 1 {
					t.Fatalf("expected stored PV binding edge to remain approved, got %d", len(resp2.Design.Relationships))
				}
			})
		}
	})

	t.Run("explicit Metadata.IsNamespaced true still rejects differing namespaces", func(t *testing.T) {
		relDef := loadRelationship(t, "kubernetes/v1.38.0/v1.0.0/relationships/edge-binding-permission-homji.json")
		roleProd := makeNamespacedK8sComponent("Role", "rbac.authorization.k8s.io/v1", "v1.38.0", "admin", "prod", nil)
		roleProd.Metadata.IsNamespaced = true
		roleProd.Metadata.AdditionalProperties = map[string]any{"isNamespaced": false}
		rbDev := makeNamespacedK8sComponent("RoleBinding", "rbac.authorization.k8s.io/v1", "v1.38.0", "bind", "dev", map[string]any{
			"roleRef": map[string]any{"kind": "Role", "name": "admin"},
			"subjects": []any{
				map[string]any{"kind": "ServiceAccount", "name": "app", "namespace": "dev"},
			},
		})
		saDev := makeNamespacedK8sComponent("ServiceAccount", "v1", "v1.38.0", "app", "dev", nil)

		resp, err := newEngine(t).EvaluateDesign(context.Background(), pattern.PatternFile{
			SchemaVersion: "designs.meshery.io/v1beta1",
			Name:          "explicit-namespaced-role",
			Components:    []*component.ComponentDefinition{roleProd, rbDev, saDev},
		}, []*relationship.RelationshipDefinition{relDef})
		if err != nil {
			t.Fatalf("EvaluateDesign failed: %v", err)
		}
		if len(resp.Design.Relationships) != 0 {
			t.Fatalf("expected 0 relationships when Metadata.IsNamespaced is true, got %d", len(resp.Design.Relationships))
		}
	})
}
