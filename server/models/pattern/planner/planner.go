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
	return p.ExecuteWithSemaphore(ctx, nil, cb, withheld, log)
}

// ExecuteWithSemaphore traverses the plan like Execute, bounding concurrent
// visitor calls with sem instead of allocating a per-plan semaphore. Callers
// executing the same plan independently across multiple contexts pass one
// shared semaphore so concurrency stays bounded across all contexts.
// When sem is nil, Execute's default per-plan semaphore is used.
func (p *Plan) ExecuteWithSemaphore(ctx context.Context, sem chan struct{}, cb VisitFn, withheld WithheldFn, log logger.Handler) error {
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
		return ErrCyclicDependency(p.Data.Name, false, p.FindCycleLabels())
	}

	parallelGraph, err := NewParallelProcessGraph(p.Graph)
	if err != nil {
		return err
	}
	parallelGraph.Semaphore = sem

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

// customResourceDefinition is the kind that adds a kind of its own to a cluster.
const customResourceDefinition = "CustomResourceDefinition"

// definedKind returns the group and kind a custom resource definition adds to
// the cluster, and false for any other component.
func definedKind(c *component.ComponentDefinition) (string, bool) {
	if c.Component.Kind != customResourceDefinition {
		return "", false
	}

	spec, _ := c.Configuration["spec"].(map[string]interface{})
	names, _ := spec["names"].(map[string]interface{})
	group, _ := spec["group"].(string)
	kind, _ := names["kind"].(string)

	return group + "/" + kind, group != "" && kind != ""
}

// groupKind returns the group and kind of a component, in the form of definedKind.
func groupKind(c *component.ComponentDefinition) string {
	group, _, _ := strings.Cut(c.Component.Version, "/")

	return group + "/" + c.Component.Kind
}

// resourceKey names a component the way another component refers to it. The name
// is always DisplayName: Meshery deploys a resource of any kind under that name
// and does not read metadata.name from the configuration.
func resourceKey(kind, namespace, name string) string {
	return kind + "/" + namespace + "/" + name
}

// admissionPrerequisites returns the keys of the resources the cluster looks up
// before it accepts a Pod, and nil for any other component. A workload such as
// a Deployment needs none: its controller creates the Pods, and tries again.
func admissionPrerequisites(c *component.ComponentDefinition) []string {
	if groupKind(c) != "v1/Pod" {
		return nil
	}

	spec, _ := c.Configuration["spec"].(map[string]interface{})
	var keys []string
	if name, _ := spec["serviceAccountName"].(string); name != "" {
		keys = append(keys, resourceKey("v1/ServiceAccount", componentNamespace(c), name))
	} else if name, _ := spec["serviceAccount"].(string); name != "" {
		// The deprecated alias of serviceAccountName.
		keys = append(keys, resourceKey("v1/ServiceAccount", componentNamespace(c), name))
	}
	if name, _ := spec["priorityClassName"].(string); name != "" {
		keys = append(keys, resourceKey("scheduling.k8s.io/PriorityClass", "", name))
	}
	if name, _ := spec["runtimeClassName"].(string); name != "" {
		keys = append(keys, resourceKey("node.k8s.io/RuntimeClass", "", name))
	}

	return keys
}

// admissionPrerequisiteKey returns the key of a component that a Pod can need
// at admission, and false for any other component.
func admissionPrerequisiteKey(c *component.ComponentDefinition) (string, bool) {
	switch kind := groupKind(c); kind {
	case "v1/ServiceAccount":
		return resourceKey(kind, componentNamespace(c), c.DisplayName), true
	case "scheduling.k8s.io/PriorityClass", "node.k8s.io/RuntimeClass":
		return resourceKey(kind, "", c.DisplayName), true
	default:
		return "", false
	}
}

// componentNamespace returns the namespace a namespaced component is deployed
// to. A deployment has no target namespace of its own: without one in the
// configuration, Meshery sends the resource to "default".
func componentNamespace(c *component.ComponentDefinition) string {
	metadata, _ := c.Configuration["metadata"].(map[string]interface{})
	if namespace, _ := metadata["namespace"].(string); namespace != "" {
		return namespace
	}

	return "default"
}

// CreatePlan takes in the application components and creates a plan of execution for it.
// It returns ErrInvalidComponentID if any entry in design.Components is nil, has a
// nil UUID, or shares a duplicate ID; annotations are not validated for IDs.
//
// A component's "dependsOn" entries name other components of the same design by
// their name, while the plan is keyed by component id, so each declared
// dependency is resolved to the id of the component it names.
//
// A custom resource also depends on the definition of its kind when the design
// carries it, whether or not it declares so: the cluster refuses a kind it does
// not know. In the same way a Pod depends on the ServiceAccount, PriorityClass
// and RuntimeClass it names, because the cluster refuses a Pod without them. A
// declared dependency that asks for the opposite order wins over this one.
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
	definitions := map[string][]*component.ComponentDefinition{}
	prerequisites := map[string][]*component.ComponentDefinition{}
	for _, component := range design.Components {
		g.AddNode(component.ID.String(), *component)
		idsByName[component.DisplayName] = append(idsByName[component.DisplayName], component.ID.String())
		if kind, ok := definedKind(component); ok {
			definitions[kind] = append(definitions[kind], component)
		}
		if key, ok := admissionPrerequisiteKey(component); ok {
			prerequisites[key] = append(prerequisites[key], component)
		}
	}

	addDependency := func(from, to string) {
		if invert {
			from, to = to, from
		}

		g.AddEdge(from, to)
	}

	dependsOn := func(id, on string) bool {
		if invert {
			return g.reaches(id, on)
		}

		return g.reaches(on, id)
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
		// Removing a definition removes every custom resource of its kind, so
		// an ignored one needs it as if it had declared the dependency.
		for _, definition := range definitions[groupKind(annotation)] {
			return nil, ErrIgnoredDependency(design.Name, annotation.DisplayName, definition.DisplayName)
		}
	}

	for _, component := range design.Components {
		declared, err := DeclaredDependencies(design.Name, component)
		if err != nil {
			return nil, err
		}

		for _, dep := range declared {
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

			addDependency(ids[0], component.ID.String())
		}

		for _, definition := range definitions[groupKind(component)] {
			addDependency(definition.ID.String(), component.ID.String())
		}
	}

	// These come last because the design has the final say. If it declares the
	// opposite order, an edge against it would only make the design undeployable.
	for _, component := range design.Components {
		for _, key := range admissionPrerequisites(component) {
			for _, prerequisite := range prerequisites[key] {
				if !dependsOn(prerequisite.ID.String(), component.ID.String()) {
					addDependency(prerequisite.ID.String(), component.ID.String())
				}
			}
		}
	}

	return &Plan{design, g}, nil
}
