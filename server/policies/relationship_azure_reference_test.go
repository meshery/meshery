package policies

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// setAtPath writes value into config at path, creating the maps on the way. A
// "0" segment creates a one-element array, the shape Azure list references use.
func setAtPath(node interface{}, path []string, value interface{}) interface{} {
	if len(path) == 0 {
		return value
	}
	if path[0] == "0" {
		list, _ := node.([]interface{})
		if len(list) == 0 {
			list = []interface{}{nil}
		}
		list[0] = setAtPath(list[0], path[1:], value)
		return list
	}
	object, _ := node.(map[string]interface{})
	if object == nil {
		object = map[string]interface{}{}
	}
	object[path[0]] = setAtPath(object[path[0]], path[1:], value)
	return object
}

// azureResource builds a component the way the Azure Service Operator models
// register it: its kind is on the component and its Kubernetes name is in
// metadata.name.
func azureResource(id string, item relationship.SelectorItem, name string) *component.ComponentDefinition {
	resource := &component.ComponentDefinition{
		// Deliberately not the resource name: a reference holds metadata.name.
		DisplayName:    name + " (label)",
		Component:      component.Component{Kind: *item.Kind},
		ModelReference: modelv1beta1.ModelReference{Name: item.Model.Name},
		Configuration:  map[string]interface{}{"metadata": map[string]interface{}{"name": name}},
	}
	resource.ID = uuid.FromStringOrNil(id)
	return resource
}

// namedReferences returns the path of every reference an item writes both a kind
// and a name to, without that last segment.
func namedReferences(item relationship.SelectorItem) [][]string {
	fields := map[string]map[string]bool{}
	references := [][]string{}
	for _, path := range mutatedPaths(item) {
		parent, field := path[:len(path)-1], path[len(path)-1]
		key := strings.Join(parent, ".")
		if fields[key] == nil {
			fields[key] = map[string]bool{}
		}
		fields[key][field] = true
		if (field == "kind" || field == "name") && fields[key]["kind"] && fields[key]["name"] {
			references = append(references, parent)
		}
	}
	return references
}

// Azure Service Operator points one resource at another with a reference that
// holds the target's kind and metadata.name. An Azure relationship that fills
// such a reference must therefore link two resources when the reference names
// the target, and must not link them when it is empty or names another resource
// (meshery/meshery#27492).
func TestAzureReferenceRelationshipsLinkOnlyTheNamedResource(t *testing.T) {
	root := repoRoot(t)
	log, err := logger.New("azure-reference-test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	engine := NewGoEngine(log)

	files, err := filepath.Glob(filepath.Join(root, "models", "azure-*", "*", "*", "relationships", "*.json"))
	if err != nil {
		t.Fatal(err)
	}

	tested := 0
	for _, file := range files {
		definition, err := loadRelationshipDefinition(file)
		if err != nil {
			t.Fatal(err)
		}
		if definition.Selectors == nil {
			continue
		}
		relFile, err := filepath.Rel(filepath.Join(root, "models"), file)
		if err != nil {
			t.Fatal(err)
		}

		for _, selector := range *definition.Selectors {
			for _, from := range selector.Allow.From {
				for _, to := range selector.Allow.To {
					holder, target := from, to
					if len(mutatedPaths(holder)) == 0 {
						holder, target = to, from
					}
					// Only references to a named resource are in scope. Parent
					// relationships that read displayName are not.
					for _, reference := range namedReferences(holder) {
						// The holder has no field for this reference, so there is
						// nothing it could link by.
						field := fmt.Sprintf("%s/%s|%s|%s.name", strings.Split(filepath.ToSlash(relFile), "/")[0], filepath.Base(file), *holder.Kind, strings.Join(reference, "."))
						if knownUnresolvedMutationPaths[field] {
							continue
						}
						tested++
						label := fmt.Sprintf("%s: %s %s -> %s", filepath.ToSlash(relFile), *holder.Kind, strings.Join(reference, "."), *target.Kind)

						// evaluate returns the number of links, and fails when
						// evaluating the design again adds components to it.
						evaluate := func(kind, name string) int {
							source := azureResource("00000000-0000-0000-0000-0000000000a1", holder, "source")
							if name != "" {
								setAtPath(source.Configuration, append(slices.Clone(reference[1:]), "kind"), kind)
								setAtPath(source.Configuration, append(slices.Clone(reference[1:]), "name"), name)
							}
							other := azureResource("00000000-0000-0000-0000-0000000000a2", target, "target")
							design := makePatternFile([]*component.ComponentDefinition{source, other}, nil)
							links, components := 0, 0
							for pass := 1; pass <= 2; pass++ {
								response, err := engine.EvaluateDesign(context.Background(), *design, []*relationship.RelationshipDefinition{definition})
								if err != nil {
									t.Fatalf("%s: %v", label, err)
								}
								design = &response.Design
								if pass == 1 {
									links, components = len(design.Relationships), len(design.Components)
								} else if len(design.Components) != components {
									t.Errorf("%s: evaluating the design again changed it from %d to %d components", label, components, len(design.Components))
								}
							}
							if name == "target" && components != 2 {
								t.Errorf("%s: the named resource is in the design, but evaluation added %d components", label, components-2)
							}
							return links
						}

						if evaluate(*target.Kind, "target") == 0 {
							t.Errorf("%s: a reference that names the target is not linked", label)
						}
						if evaluate("", "") != 0 {
							t.Errorf("%s: linked although the reference is empty", label)
						}
						if evaluate(*target.Kind, "another") != 0 {
							t.Errorf("%s: linked although the reference names another resource", label)
						}
					}
				}
			}
		}
	}
	if tested == 0 {
		t.Fatal("no Azure reference relationships were tested - the file pattern is stale")
	}
}

// azure-kubernetes-configuration ships two inventory relationships from
// FluxConfiguration to ManagedCluster (kmjea and lpqmx). A FluxConfiguration
// whose owner names a cluster that is not in the design must add that cluster
// once, from the azure-container-service model that registers ManagedCluster,
// and evaluating the design again must add nothing.
func TestAzureFluxConfigurationOwnerAddsOneManagedCluster(t *testing.T) {
	root := repoRoot(t)
	log, err := logger.New("azure-flux-owner-test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	engine := NewGoEngine(log)

	dir := filepath.Join(root, "models", "azure-kubernetes-configuration", "v2.14.0", "v1.0.0", "relationships")
	definitions := []*relationship.RelationshipDefinition{}
	for _, name := range []string{"hierarchical-parent-inventory-kmjea.json", "hierarchical-parent-inventory-lpqmx.json"} {
		definition, err := loadRelationshipDefinition(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		definitions = append(definitions, definition)
	}

	flux := &component.ComponentDefinition{
		DisplayName:    "flux",
		Component:      component.Component{Kind: "FluxConfiguration"},
		ModelReference: modelv1beta1.ModelReference{Name: "azure-kubernetes-configuration"},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{"name": "flux"},
			"spec": map[string]interface{}{
				"owner": map[string]interface{}{"kind": "ManagedCluster", "name": "x"},
			},
		},
	}
	flux.ID = uuid.FromStringOrNil("00000000-0000-0000-0000-0000000000b1")
	design := makePatternFile([]*component.ComponentDefinition{flux}, nil)

	response, err := engine.EvaluateDesign(context.Background(), *design, definitions)
	if err != nil {
		t.Fatal(err)
	}
	design = &response.Design

	clusters := []*component.ComponentDefinition{}
	for _, c := range design.Components {
		if c.Component.Kind == "ManagedCluster" {
			clusters = append(clusters, c)
		}
	}
	if len(design.Components) != 2 || len(clusters) != 1 {
		t.Fatalf("expected the design to gain exactly one ManagedCluster, got %d components with %d ManagedCluster", len(design.Components), len(clusters))
	}
	if clusters[0].ModelReference.Name != "azure-container-service" {
		t.Errorf("the ManagedCluster was added from model %q, want azure-container-service", clusters[0].ModelReference.Name)
	}

	response, err = engine.EvaluateDesign(context.Background(), *design, definitions)
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Design.Components) != 2 {
		t.Errorf("evaluating the design again changed it from 2 to %d components", len(response.Design.Components))
	}
}
