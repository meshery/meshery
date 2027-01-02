package policies

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

func repointTestComponent(kind, name string, id byte, configuration map[string]interface{}) *component.ComponentDefinition {
	comp := &component.ComponentDefinition{
		Component:     component.Component{Kind: kind},
		DisplayName:   name,
		Configuration: configuration,
	}
	comp.ID = uuid.UUID{15: id}
	comp.ModelReference.Name = "cert-manager"
	return comp
}

// TestDeletedIssuerEdgeKeepsRepointedIssuerRef deletes the edge between a
// Certificate and issuer-a, using the shipped definition.
func TestDeletedIssuerEdgeKeepsRepointedIssuerRef(t *testing.T) {
	path := filepath.Join("..", "..", "models", "cert-manager", "v1.22.0", "v1.0.0", "relationships",
		"edge-non-binding-reference-certificate-issuerref.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read relationship definition: %v", err)
	}

	tests := []struct {
		name          string
		selectorIndex int
		issuerKind    string
		issuerRef     map[string]interface{}
		want          map[string]interface{}
	}{
		{
			name:          "points to another issuer",
			selectorIndex: 0,
			issuerKind:    "ClusterIssuer",
			issuerRef:     map[string]interface{}{"kind": "ClusterIssuer", "name": "issuer-b"},
			want:          map[string]interface{}{"kind": "ClusterIssuer", "name": "issuer-b"},
		},
		{
			name:          "still points to the deleted issuer",
			selectorIndex: 0,
			issuerKind:    "ClusterIssuer",
			issuerRef:     map[string]interface{}{"kind": "ClusterIssuer", "name": "issuer-a"},
			want:          map[string]interface{}{},
		},
		{
			// In cert-manager an omitted issuerRef.kind defaults to Issuer, so
			// exercise the omitted-kind case with an Issuer selector.
			name:          "only the name is set",
			selectorIndex: 1,
			issuerKind:    "Issuer",
			issuerRef:     map[string]interface{}{"name": "issuer-a"},
			want:          map[string]interface{}{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issuerA := repointTestComponent(tt.issuerKind, "issuer-a", 1, map[string]interface{}{})
			issuerB := repointTestComponent(tt.issuerKind, "issuer-b", 2, map[string]interface{}{})
			cert := repointTestComponent("Certificate", "web", 3, map[string]interface{}{
				"spec": map[string]interface{}{"issuerRef": tt.issuerRef},
			})

			var registered, edge relationship.RelationshipDefinition
			for _, rel := range []*relationship.RelationshipDefinition{&registered, &edge} {
				if err := json.Unmarshal(raw, rel); err != nil {
					t.Fatalf("parse relationship definition: %v", err)
				}
			}
			selector := (*edge.Selectors)[tt.selectorIndex]
			if *selector.Allow.From[0].Kind != tt.issuerKind {
				t.Fatalf("selector %d starts from %s, want %s", tt.selectorIndex, *selector.Allow.From[0].Kind, tt.issuerKind)
			}
			selector.Allow.From[0].ID = &issuerA.ID
			selector.Allow.To[0].ID = &cert.ID
			edge.Selectors = &relationship.SelectorSet{selector}
			edge.ID = uuid.UUID{15: 9}
			setRelStatus(&edge, StatusDeleted)

			design := makePatternFile(
				[]*component.ComponentDefinition{issuerA, issuerB, cert},
				[]*relationship.RelationshipDefinition{&edge},
			)
			result := evaluateCertManagerDesign(t, *design, []*relationship.RelationshipDefinition{&registered})

			got := objectGetNested(componentByID(&result, cert.ID).Configuration, []string{"spec", "issuerRef"}, nil)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("issuerRef = %v, want %v", got, tt.want)
			}
		})
	}
}

// deletedEdge returns a deleted edge that copies mutatorRef fields of source to
// mutatedRef fields of target.
func deletedEdge(source, target *component.ComponentDefinition, mutatorRef relationship.MutatorRef, mutatedRef relationship.MutatedRef) *relationship.RelationshipDefinition {
	rel := &relationship.RelationshipDefinition{
		Kind: relationship.Edge,
		Selectors: &relationship.SelectorSet{{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{
					ID:   &source.ID,
					Kind: &source.Component.Kind,
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatorRef: &mutatorRef,
					},
				}},
				To: []relationship.SelectorItem{{
					ID:   &target.ID,
					Kind: &target.Component.Kind,
					RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
						MutatedRef: &mutatedRef,
					},
				}},
			},
		}},
	}
	setRelStatus(rel, StatusDeleted)
	return rel
}

func removedPaths(actions []PolicyAction) []string {
	paths := []string{}
	for _, action := range actions {
		if action.Op == RemoveComponentConfigurationOp {
			paths = append(paths, strings.Join(action.UpdatePath, "."))
		}
	}
	return paths
}

func TestDeletedEdgeClearsOnlyItsOwnFields(t *testing.T) {
	tests := []struct {
		name       string
		source     map[string]interface{}
		target     map[string]interface{}
		mutatorRef relationship.MutatorRef
		mutatedRef relationship.MutatedRef
		want       []string
	}{
		{
			// The two roles are separate settings, not one reference.
			name:   "fields directly under spec",
			source: map[string]interface{}{"arn": "arn:role-a"},
			target: map[string]interface{}{"spec": map[string]interface{}{
				"executionRoleARN": "arn:role-a", "taskRoleARN": "arn:role-b",
			}},
			mutatorRef: relationship.MutatorRef{{"configuration", "arn"}, {"configuration", "arn"}},
			mutatedRef: relationship.MutatedRef{
				{"configuration", "spec", "executionRoleARN"}, {"configuration", "spec", "taskRoleARN"},
			},
			want: []string{"configuration.spec.executionRoleARN"},
		},
		{
			name:       "entries of a list",
			source:     map[string]interface{}{"id": "sg-a"},
			target:     map[string]interface{}{"spec": map[string]interface{}{"groupIDs": []interface{}{"sg-a", "sg-b"}}},
			mutatorRef: relationship.MutatorRef{{"configuration", "id"}},
			mutatedRef: relationship.MutatedRef{{"configuration", "spec", "groupIDs", "_"}},
			want:       []string{"configuration.spec.groupIDs.0"},
		},
		{
			name:   "references in a list",
			source: map[string]interface{}{"kind": "User", "name": "a"},
			target: map[string]interface{}{"subjects": []interface{}{
				map[string]interface{}{"kind": "User", "name": "a"},
				map[string]interface{}{"kind": "User", "name": "b"},
			}},
			mutatorRef: relationship.MutatorRef{{"configuration", "kind"}, {"configuration", "name"}},
			mutatedRef: relationship.MutatedRef{
				{"configuration", "subjects", "_", "kind"}, {"configuration", "subjects", "_", "name"},
			},
			want: []string{"configuration.subjects.0.kind", "configuration.subjects.0.name"},
		},
		{
			name:   "field the source doesn't have",
			source: map[string]interface{}{"name": "a"},
			target: map[string]interface{}{"roleRef": map[string]interface{}{
				"apiGroup": "rbac.authorization.k8s.io", "name": "a",
			}},
			mutatorRef: relationship.MutatorRef{{"configuration", "apiGroup"}, {"configuration", "name"}},
			mutatedRef: relationship.MutatedRef{
				{"configuration", "roleRef", "apiGroup"}, {"configuration", "roleRef", "name"},
			},
			want: []string{"configuration.roleRef.name"},
		},
		{
			name:   "blank field in the target reference",
			source: map[string]interface{}{"kind": "ClusterIssuer", "name": "a"},
			target: map[string]interface{}{"issuerRef": map[string]interface{}{
				"kind": "ClusterIssuer", "name": "",
			}},
			mutatorRef: relationship.MutatorRef{{"configuration", "kind"}, {"configuration", "name"}},
			mutatedRef: relationship.MutatedRef{
				{"configuration", "issuerRef", "kind"}, {"configuration", "issuerRef", "name"},
			},
			want: []string{"configuration.issuerRef.kind"},
		},
		{
			name:   "blank field in the source",
			source: map[string]interface{}{"namespace": "", "name": "a"},
			target: map[string]interface{}{"secretRef": map[string]interface{}{
				"namespace": "default", "name": "a",
			}},
			mutatorRef: relationship.MutatorRef{{"configuration", "namespace"}, {"configuration", "name"}},
			mutatedRef: relationship.MutatedRef{
				{"configuration", "secretRef", "namespace"}, {"configuration", "secretRef", "name"},
			},
			want: []string{"configuration.secretRef.name"},
		},
		{
			// A Pod copied into a ReplicaSet template, whose image was changed later.
			name: "edited template",
			source: map[string]interface{}{
				"metadata": map[string]interface{}{"labels": map[string]interface{}{"app": "web"}},
				"spec":     map[string]interface{}{"containers": []interface{}{map[string]interface{}{"image": "nginx:1"}}},
			},
			target: map[string]interface{}{"spec": map[string]interface{}{"template": map[string]interface{}{
				"metadata": map[string]interface{}{"labels": map[string]interface{}{"app": "web"}},
				"spec":     map[string]interface{}{"containers": []interface{}{map[string]interface{}{"image": "nginx:2"}}},
			}}},
			mutatorRef: relationship.MutatorRef{{"configuration", "metadata"}, {"configuration", "spec"}},
			mutatedRef: relationship.MutatedRef{
				{"configuration", "spec", "template", "metadata"}, {"configuration", "spec", "template", "spec"},
			},
			want: []string{"configuration.spec.template.metadata"},
		},
		{
			name:   "changed list next to a name",
			source: map[string]interface{}{"name": "a", "keys": []interface{}{"x"}},
			target: map[string]interface{}{"secretRef": map[string]interface{}{
				"name": "a", "keys": []interface{}{"y"},
			}},
			mutatorRef: relationship.MutatorRef{{"configuration", "name"}, {"configuration", "keys"}},
			mutatedRef: relationship.MutatedRef{
				{"configuration", "secretRef", "name"}, {"configuration", "secretRef", "keys"},
			},
			want: []string{"configuration.secretRef.name"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := repointTestComponent("Source", "source", 1, tt.source)
			target := repointTestComponent("Target", "target", 2, tt.target)
			rel := deletedEdge(source, target, tt.mutatorRef, tt.mutatedRef)
			design := makePatternFile(
				[]*component.ComponentDefinition{source, target},
				[]*relationship.RelationshipDefinition{rel},
			)

			if got := removedPaths(patchMutatorsAction(rel, design)); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("removed %v, want %v", got, tt.want)
			}
		})
	}
}

// TestDeletedBindingKeepsRepointedReference checks that the match-field fallback
// doesn't run when a binding keeps a reference that points elsewhere.
func TestDeletedBindingKeepsRepointedReference(t *testing.T) {
	build := func(name string) (*relationship.RelationshipDefinition, *pattern.PatternFile) {
		source := repointTestComponent("Source", "source", 1, map[string]interface{}{"kind": "Role", "name": "a"})
		target := repointTestComponent("Target", "target", 2, map[string]interface{}{
			"roleRef": map[string]interface{}{"kind": "Role", "name": name},
		})
		mutatorRef := relationship.MutatorRef{{"configuration", "kind"}, {"configuration", "name"}}
		mutatedRef := relationship.MutatedRef{{"configuration", "roleRef", "kind"}, {"configuration", "roleRef", "name"}}
		rel := deletedEdge(source, target, mutatorRef, mutatedRef)
		(*rel.Selectors)[0].Allow.From[0].Match = &relationship.MatchSelector{
			From: &[]relationship.MatchSelectorItem{{Kind: "Source", ID: &source.ID, MutatorRef: &mutatorRef}},
			To:   &[]relationship.MatchSelectorItem{{Kind: "Target", ID: &target.ID, MutatedRef: &mutatedRef}},
		}
		return rel, makePatternFile(
			[]*component.ComponentDefinition{source, target},
			[]*relationship.RelationshipDefinition{rel},
		)
	}

	for name, want := range map[string][]string{
		"a": {"configuration.roleRef.kind", "configuration.roleRef.name"},
		"b": {},
	} {
		rel, design := build(name)
		if got := removedPaths((&EdgeBindingPolicy{}).SideEffects(rel, design)); !reflect.DeepEqual(got, want) {
			t.Errorf("roleRef to %s: removed %v, want %v", name, got, want)
		}
	}
}
