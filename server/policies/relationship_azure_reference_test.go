package policies

import (
	"context"
	"fmt"
	"path/filepath"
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
		DisplayName:    name,
		Component:      component.Component{Kind: *item.Kind},
		ModelReference: modelv1beta1.ModelReference{Name: item.Model.Name},
		Configuration:  map[string]interface{}{"metadata": map[string]interface{}{"name": name}},
	}
	resource.ID = uuid.FromStringOrNil(id)
	return resource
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

	files, err := filepath.Glob(filepath.Join(root, "models", "azure-*", "*", "v1.0.0", "relationships", "*.json"))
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
					references := map[string][]string{}
					for _, path := range mutatedPaths(holder) {
						references[path[len(path)-1]] = path
					}
					// Only references to a named resource are in scope. Parent
					// relationships that read displayName are not.
					if references["name"] == nil || references["kind"] == nil {
						continue
					}
					tested++

					links := func(kind, name string) int {
						source := azureResource("00000000-0000-0000-0000-0000000000a1", holder, "source")
						if name != "" {
							setAtPath(source.Configuration, references["kind"][1:], kind)
							setAtPath(source.Configuration, references["name"][1:], name)
						}
						other := azureResource("00000000-0000-0000-0000-0000000000a2", target, "target")
						design := makePatternFile([]*component.ComponentDefinition{source, other}, nil)
						response, err := engine.EvaluateDesign(context.Background(), *design, []*relationship.RelationshipDefinition{definition})
						if err != nil {
							t.Fatalf("%s: %v", relFile, err)
						}
						return len(response.Design.Relationships)
					}

					label := fmt.Sprintf("%s: %s -> %s", filepath.ToSlash(relFile), *holder.Kind, *target.Kind)
					if links(*target.Kind, "target") == 0 {
						t.Errorf("%s: a reference that names the target is not linked", label)
					}
					if links("", "") != 0 {
						t.Errorf("%s: linked although the reference is empty", label)
					}
					if links(*target.Kind, "another") != 0 {
						t.Errorf("%s: linked although the reference names another resource", label)
					}
				}
			}
		}
	}
	if tested == 0 {
		t.Fatal("no Azure reference relationships were tested - the file pattern is stale")
	}
}
