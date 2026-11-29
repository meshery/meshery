package planner

import (
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

// Plan struct represents a node of an execution plan
type Plan struct {
	Data pattern.PatternFile
	*Graph
}

// IsFeasible returns true if the plan execution is feasible
func (p *Plan) IsFeasible() (bool, error) {
	hasCycle, err := p.DetectCycle()
	if err != nil {
		return false, err
	}

	return !hasCycle, nil
}

// Execute traverses the plan and calls the callback function
// on each of the node.
//
// A component that is never dispatched, because a component it declared a
// dependency on did not succeed, is reported to withheld instead.
func (p *Plan) Execute(cb VisitFn, withheld WithheldFn, log logger.Handler) error {
	parallelGraph, err := NewParallelProcessGraph(p.Graph)
	if err != nil {
		return err
	}

	parallelGraph.Traverse(cb, withheld, log)

	return nil
}

// DeclaredDependencies reads the names a component declares a dependency on.
func DeclaredDependencies(design string, c *component.ComponentDefinition) ([]string, error) {
	raw, ok := c.Metadata.AdditionalProperties["dependsOn"]
	if !ok || raw == nil {
		return nil, nil
	}

	switch dependsOn := raw.(type) {
	case []string:
		return dependsOn, nil
	case []interface{}:
		names := make([]string, 0, len(dependsOn))
		for _, dep := range dependsOn {
			name, isName := dep.(string)
			if !isName {
				return nil, ErrInvalidDependency(design, c.DisplayName, fmt.Sprintf("one of its entries is a %T", dep))
			}

			names = append(names, name)
		}

		return names, nil
	default:
		return nil, ErrInvalidDependency(design, c.DisplayName, fmt.Sprintf("found a %T", raw))
	}
}

// CreatePlan takes in the application components and creates a plan of execution for it.
func CreatePlan(design pattern.PatternFile, annotations []*component.ComponentDefinition, invert bool) (*Plan, error) {
	g := NewGraph()

	idsByName := map[string][]string{}
	componentNamesByID := map[string]string{}

	// Validate component IDs before adding nodes to the graph.
	for _, comp := range design.Components {
		if comp.ID == uuid.Nil {
			return nil, ErrInvalidComponentID(
				design.Name,
				comp.DisplayName,
				"the ID is missing",
			)
		}

		id := comp.ID.String()

		if existingName, exists := componentNamesByID[id]; exists {
			return nil, ErrInvalidComponentID(
				design.Name,
				comp.DisplayName,
				fmt.Sprintf("ID %q is also used by component %q", id, existingName),
			)
		}

		componentNamesByID[id] = comp.DisplayName
		g.AddNode(id, *comp)
		idsByName[comp.DisplayName] = append(idsByName[comp.DisplayName], id)
	}

	annotationNames := map[string]struct{}{}
	for _, annotation := range annotations {
		annotationNames[annotation.DisplayName] = struct{}{}
	}

	for _, comp := range design.Components {
		dependsOn, err := DeclaredDependencies(design.Name, comp)
		if err != nil {
			return nil, err
		}

		for _, dep := range dependsOn {
			ids := idsByName[dep]

			switch len(ids) {
			case 1:
			case 0:
				if _, isAnnotation := annotationNames[dep]; isAnnotation {
					continue
				}

				return nil, ErrUnresolvedDependency(design.Name, comp.DisplayName, dep)
			default:
				return nil, ErrAmbiguousDependency(design.Name, comp.DisplayName, dep, len(ids))
			}

			from := ids[0]
			to := comp.ID.String()

			if invert {
				from, to = to, from
			}

			g.AddEdge(from, to)
		}
	}

	return &Plan{design, g}, nil
}
