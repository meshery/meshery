package planner

import (
	"context"
	"fmt"
	"strings"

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
func (p *Plan) Execute(ctx context.Context, cb VisitFn, withheld WithheldFn, log logger.Handler) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	feasible, err := p.IsFeasible()
	if err != nil {
		return err
	}
	if !feasible {
		return ErrCyclicDependency(p.Data.Name, false)
	}

	parallelGraph, err := NewParallelProcessGraph(p.Graph)
	if err != nil {
		return err
	}

	return parallelGraph.Traverse(ctx, cb, withheld, log)
}

// DeclaredDependencies reads the names a component declares a dependency on.
//
// A design travels between Meshery Server and its clients as JSON, so the
// entries arrive as []string while the design is held in memory and as
// []interface{} once the design has been round-tripped over the wire.
//
// Every reader of "dependsOn" resolves it through this one helper, so that a
// declaration Meshery cannot read is reported the same way wherever it is met
// rather than being read as one shape in one place and another elsewhere.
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

func componentLabel(c *component.ComponentDefinition, index int) string {
	if c.DisplayName != "" && c.DisplayName != uuid.Nil.String() {
		return fmt.Sprintf("%q", c.DisplayName)
	}
	if c.Component.Kind != "" {
		return fmt.Sprintf("%s (at index %d)", c.Component.Kind, index)
	}
	return fmt.Sprintf("component at index %d", index)
}

func validateComponentIDs(design string, components []*component.ComponentDefinition) error {
	var nilEntries []string
	var missing []string
	firstSeen := make(map[uuid.UUID]string, len(components))
	duplicates := map[uuid.UUID][]string{}
	var duplicateOrder []uuid.UUID

	for i, comp := range components {
		if comp == nil {
			nilEntries = append(nilEntries, fmt.Sprintf("component at index %d", i))
			continue
		}
		label := componentLabel(comp, i)
		if comp.ID == uuid.Nil {
			missing = append(missing, label)
			continue
		}
		if first, exists := firstSeen[comp.ID]; exists {
			if _, recorded := duplicates[comp.ID]; !recorded {
				duplicates[comp.ID] = []string{first}
				duplicateOrder = append(duplicateOrder, comp.ID)
			}
			duplicates[comp.ID] = append(duplicates[comp.ID], label)
			continue
		}
		firstSeen[comp.ID] = label
	}

	var issues []string
	if len(nilEntries) > 0 {
		issues = append(issues, fmt.Sprintf("the following component entry/entries are nil: %s", strings.Join(nilEntries, ", ")))
	}
	if len(missing) > 0 {
		issues = append(issues, fmt.Sprintf("the following component(s) have no id (nil UUID): %s", strings.Join(missing, ", ")))
	}
	for _, id := range duplicateOrder {
		issues = append(issues, fmt.Sprintf("components %s share duplicate id %s", strings.Join(duplicates[id], ", "), id))
	}
	if len(issues) > 0 {
		return ErrInvalidComponentID(design, strings.Join(issues, "; "))
	}

	return nil
}

// CreatePlan takes in the application components and creates a plan of execution for it.
// It returns ErrInvalidComponentID if any entry in design.Components is nil, has a
// nil UUID, or shares a duplicate ID; annotations are not validated for IDs.
//
// A component's "dependsOn" entries name other components of the same design by
// their name, while the plan is keyed by component id, so each declared
// dependency is resolved to the id of the component it names.
//
// annotations carries the components that were set aside before planning: the
// non-semantic ones and, on undeploy, the ignored ones. They are not acted on,
// so a dependency naming one contributes no edge. An ignored component can
// still require a component that this plan would otherwise remove.
func CreatePlan(design pattern.PatternFile, annotations []*component.ComponentDefinition, invert bool) (*Plan, error) {
	if err := validateComponentIDs(design.Name, design.Components); err != nil {
		return nil, err
	}

	g := NewGraph()

	idsByName := map[string][]string{}
	for _, component := range design.Components {
		g.AddNode(component.ID.String(), *component)
		idsByName[component.DisplayName] = append(idsByName[component.DisplayName], component.ID.String())
	}

	annotationNames := map[string]struct{}{}
	for _, annotation := range annotations {
		annotationNames[annotation.DisplayName] = struct{}{}
		// An ignored component may still be running. Even in the reverse
		// plan its prerequisites must stay in place until it is removed.
		if !invert || len(idsByName) == 0 || annotation.Metadata.IsAnnotation || annotation.Status == nil || *annotation.Status != component.Ignored {
			continue
		}
		deps, err := DeclaredDependencies(design.Name, annotation)
		if err != nil {
			return nil, err
		}
		for _, name := range deps {
			if len(idsByName[name]) != 0 {
				return nil, ErrIgnoredDependency(design.Name, annotation.DisplayName, name)
			}
		}
	}

	for _, component := range design.Components {
		dependsOn, err := DeclaredDependencies(design.Name, component)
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

				return nil, ErrUnresolvedDependency(design.Name, component.DisplayName, dep)
			default:
				return nil, ErrAmbiguousDependency(design.Name, component.DisplayName, dep, len(ids))
			}

			from := ids[0]
			to := component.ID.String()

			if invert {
				from, to = to, from
			}

			g.AddEdge(from, to)
		}
	}

	return &Plan{design, g}, nil
}
