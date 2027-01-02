package planner

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

func testLogger(t *testing.T) logger.Handler {
	t.Helper()

	log, err := logger.New("planner-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build a logger: %v", err)
	}

	return log
}

// newComponent builds a design component named displayName that declares a
// dependency on each of dependsOn. dependsOn is passed in the []interface{}
// shape a design carries once it has been round-tripped over the wire.
func newComponent(displayName string, dependsOn ...string) *component.ComponentDefinition {
	comp := &component.ComponentDefinition{
		ID:          uuid.Must(uuid.NewV4()),
		DisplayName: displayName,
	}

	if len(dependsOn) > 0 {
		deps := make([]interface{}, 0, len(dependsOn))
		for _, dep := range dependsOn {
			deps = append(deps, dep)
		}

		comp.Metadata.AdditionalProperties = map[string]interface{}{"dependsOn": deps}
	}

	return comp
}

func newDesign(name string, components ...*component.ComponentDefinition) pattern.PatternFile {
	return pattern.PatternFile{
		ID:         uuid.Must(uuid.NewV4()),
		Name:       name,
		Components: components,
	}
}

// execution records the order in which components were dispatched and which
// ones were withheld, as the provision stage observes them.
type execution struct {
	mx         sync.Mutex
	dispatched []string
	withheld   map[string]string
}

func newExecution() *execution {
	return &execution{withheld: map[string]string{}}
}

// run executes the plan, failing the components named in fails.
func (e *execution) run(t *testing.T, plan *Plan, fails map[string]bool) {
	t.Helper()

	names := map[string]string{}
	for _, comp := range plan.Data.Components {
		names[comp.ID.String()] = comp.DisplayName
	}

	done := make(chan error, 1)

	go func() {
		done <- plan.Execute(
			context.Background(),
			func(_ context.Context, id string, _ component.ComponentDefinition) bool {
				e.mx.Lock()
				e.dispatched = append(e.dispatched, names[id])
				e.mx.Unlock()

				return !fails[names[id]]
			},
			func(id string, _ component.ComponentDefinition, failedDependency string) {
				e.mx.Lock()
				e.withheld[names[id]] = names[failedDependency]
				e.mx.Unlock()
			},
			testLogger(t),
		)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Plan.Execute() returned an unexpected error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Plan.Execute() did not return; the traversal is stuck waiting on a dependency signal")
	}
}

func (e *execution) order() []string {
	e.mx.Lock()
	defer e.mx.Unlock()

	return append([]string(nil), e.dispatched...)
}

func indexOf(names []string, name string) int {
	for i, n := range names {
		if n == name {
			return i
		}
	}

	return -1
}

func errorCode(t *testing.T, err error) string {
	t.Helper()

	if err == nil {
		t.Fatal("expected an error, got none")
	}

	return errors.GetCode(err)
}

func TestCreatePlanOrdersDeclaredDependencies(t *testing.T) {
	a := newComponent("a")
	b := newComponent("b", "a")
	design := newDesign("ordered", a, b)

	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	feasible, err := plan.IsFeasible()
	if err != nil {
		t.Fatalf("Plan.IsFeasible() returned an unexpected error: %v", err)
	}

	if !feasible {
		t.Fatal("Plan.IsFeasible() = false, want true")
	}

	run := newExecution()
	run.run(t, plan, nil)

	order := run.order()
	if len(order) != 2 {
		t.Fatalf("dispatched %v, want both components dispatched", order)
	}

	if indexOf(order, "a") > indexOf(order, "b") {
		t.Errorf("dispatched %v, want \"a\" before \"b\"", order)
	}
}

func TestCreatePlanInvertsOrderForUndeploy(t *testing.T) {
	a := newComponent("a")
	b := newComponent("b", "a")
	design := newDesign("inverted", a, b)

	plan, err := CreatePlan(design, nil, true)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	run := newExecution()
	run.run(t, plan, nil)

	order := run.order()
	if indexOf(order, "b") > indexOf(order, "a") {
		t.Errorf("dispatched %v, want \"b\" before \"a\" when the plan is inverted", order)
	}
}

func TestCreatePlanRejectsUnresolvableDependency(t *testing.T) {
	design := newDesign("unresolvable", newComponent("a"), newComponent("b", "nowhere"))

	plan, err := CreatePlan(design, nil, false)
	if plan != nil {
		t.Error("CreatePlan() returned a plan for an unresolvable dependency, want none")
	}

	if got := errorCode(t, err); got != ErrUnresolvedDependencyCode {
		t.Errorf("CreatePlan() error code = %s, want %s", got, ErrUnresolvedDependencyCode)
	}
}

func TestCreatePlanRejectsAmbiguousDependency(t *testing.T) {
	design := newDesign("ambiguous", newComponent("a"), newComponent("a"), newComponent("b", "a"))

	plan, err := CreatePlan(design, nil, false)
	if plan != nil {
		t.Error("CreatePlan() returned a plan for an ambiguous dependency, want none")
	}

	if got := errorCode(t, err); got != ErrAmbiguousDependencyCode {
		t.Errorf("CreatePlan() error code = %s, want %s", got, ErrAmbiguousDependencyCode)
	}
}

func TestCreatePlanTreatsDependencyOnAnnotationAsSatisfied(t *testing.T) {
	note := newComponent("a note")
	note.Metadata.IsAnnotation = true

	b := newComponent("b", "a note")
	design := newDesign("annotated", b)

	plan, err := CreatePlan(design, []*component.ComponentDefinition{note}, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	if edges := len(plan.Edges); edges != 0 {
		t.Errorf("plan carries %d dependency edges, want 0 for a dependency on an annotation", edges)
	}

	run := newExecution()
	run.run(t, plan, nil)

	if order := run.order(); len(order) != 1 || order[0] != "b" {
		t.Errorf("dispatched %v, want [b]", order)
	}
}

func TestCreatePlanRejectsMalformedDependencyDeclaration(t *testing.T) {
	b := newComponent("b")
	b.Metadata.AdditionalProperties = map[string]interface{}{"dependsOn": "a"}

	design := newDesign("malformed", newComponent("a"), b)

	if _, err := CreatePlan(design, nil, false); errorCode(t, err) != ErrInvalidDependencyCode {
		t.Errorf("CreatePlan() error code = %s, want %s", errorCode(t, err), ErrInvalidDependencyCode)
	}
}

func TestCreatePlanAcceptsAbsentDependencyDeclaration(t *testing.T) {
	a := newComponent("a")
	a.Metadata.AdditionalProperties = map[string]interface{}{"dependsOn": nil}

	design := newDesign("no-dependencies", a)

	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error for an empty \"dependsOn\": %v", err)
	}

	run := newExecution()
	run.run(t, plan, nil)

	if order := run.order(); len(order) != 1 || order[0] != "a" {
		t.Errorf("dispatched %v, want [a]", order)
	}
}

func TestExecuteWithholdsDependentsOfAFailedComponent(t *testing.T) {
	a := newComponent("a")
	b := newComponent("b", "a")
	c := newComponent("c")
	design := newDesign("failing", a, b, c)

	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	run := newExecution()
	run.run(t, plan, map[string]bool{"a": true})

	order := run.order()
	if indexOf(order, "b") != -1 {
		t.Errorf("dispatched %v, want \"b\" withheld because \"a\" failed", order)
	}

	if indexOf(order, "a") == -1 {
		t.Errorf("dispatched %v, want \"a\" dispatched", order)
	}

	// A component that declared no dependency on the failed one is unaffected.
	if indexOf(order, "c") == -1 {
		t.Errorf("dispatched %v, want \"c\" dispatched regardless of \"a\" failing", order)
	}

	if got := run.withheld["b"]; got != "a" {
		t.Errorf("withheld[\"b\"] = %q, want \"a\"", got)
	}

	if _, reported := run.withheld["c"]; reported {
		t.Error("\"c\" was reported as withheld, want it deployed")
	}
}

func TestExecutePropagatesWithholdingAlongTheChain(t *testing.T) {
	a := newComponent("a")
	b := newComponent("b", "a")
	c := newComponent("c", "b")
	design := newDesign("chain", a, b, c)

	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	run := newExecution()
	run.run(t, plan, map[string]bool{"a": true})

	if order := run.order(); len(order) != 1 || order[0] != "a" {
		t.Errorf("dispatched %v, want only [a]", order)
	}

	if got := run.withheld["c"]; got != "b" {
		t.Errorf("withheld[\"c\"] = %q, want \"b\"", got)
	}
}

// A node with one failed and one successful dependency settles on the failure
// rather than waiting for a signal that never arrives.
func TestExecuteSettlesOnMixedDependencyOutcomes(t *testing.T) {
	a := newComponent("a")
	b := newComponent("b")
	c := newComponent("c", "a", "b")
	design := newDesign("mixed", a, b, c)

	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	run := newExecution()
	run.run(t, plan, map[string]bool{"a": true})

	if indexOf(run.order(), "c") != -1 {
		t.Errorf("dispatched %v, want \"c\" withheld", run.order())
	}

	if got := run.withheld["c"]; got != "a" {
		t.Errorf("withheld[\"c\"] = %q, want \"a\"", got)
	}
}

func TestNewParallelProcessGraphRejectsAnEdgeToAnUnknownNode(t *testing.T) {
	g := NewGraph()
	g.AddNode("known", component.ComponentDefinition{})
	g.AddEdge("known", "missing")

	pg, err := NewParallelProcessGraph(g)
	if pg != nil {
		t.Error("NewParallelProcessGraph() returned a graph for a dangling edge, want none")
	}

	if got := errorCode(t, err); got != ErrUnknownPlanNodeCode {
		t.Errorf("NewParallelProcessGraph() error code = %s, want %s", got, ErrUnknownPlanNodeCode)
	}
}

func TestNewParallelProcessGraphRejectsAnEdgeFromAnUnknownNode(t *testing.T) {
	g := NewGraph()
	g.AddNode("known", component.ComponentDefinition{})
	g.AddEdge("missing", "known")

	if _, err := NewParallelProcessGraph(g); errorCode(t, err) != ErrUnknownPlanNodeCode {
		t.Errorf("NewParallelProcessGraph() error code = %s, want %s", errorCode(t, err), ErrUnknownPlanNodeCode)
	}
}

func TestDetectCycleRejectsAnEdgeToAnUnknownNode(t *testing.T) {
	g := NewGraph()
	g.AddNode("known", component.ComponentDefinition{})
	g.AddEdge("known", "missing")

	if _, err := g.DetectCycle(); errorCode(t, err) != ErrUnknownPlanNodeCode {
		t.Errorf("Graph.DetectCycle() error code = %s, want %s", errorCode(t, err), ErrUnknownPlanNodeCode)
	}
}

func TestCreatePlanRejectsCyclicDependencies(t *testing.T) {
	a := newComponent("a", "b")
	b := newComponent("b", "a")
	design := newDesign("cyclic", a, b)

	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	feasible, err := plan.IsFeasible()
	if err != nil {
		t.Fatalf("Plan.IsFeasible() returned an unexpected error: %v", err)
	}

	if feasible {
		t.Error("Plan.IsFeasible() = true, want false for a dependency cycle")
	}
}

func TestCreatePlanRejectsMissingComponentIDs(t *testing.T) {
	for _, invert := range []bool{false, true} {
		a := newComponent("web-a")
		b := newComponent("web-b")
		c := newComponent("web-c")
		a.ID = uuid.Nil
		b.ID = uuid.Nil
		c.ID = uuid.Nil

		design := newDesign("missing-ids", a, b, c)
		plan, err := CreatePlan(design, nil, invert)
		if plan != nil {
			t.Errorf("CreatePlan(invert=%v) returned a plan for components with nil IDs, want none", invert)
		}

		if got := errorCode(t, err); got != ErrInvalidComponentIDCode {
			t.Errorf("CreatePlan(invert=%v) error code = %s, want %s", invert, got, ErrInvalidComponentIDCode)
		}

		desc := errors.GetLDescription(err)
		for _, name := range []string{"web-a", "web-b", "web-c"} {
			if !strings.Contains(desc, name) {
				t.Errorf("CreatePlan(invert=%v) error description %q does not name component %q", invert, desc, name)
			}
		}
	}
}

// newDefinition builds the custom resource definition of kind in group.
func newDefinition(displayName, group, kind string) *component.ComponentDefinition {
	comp := newComponent(displayName)
	comp.Component = component.Component{Kind: "CustomResourceDefinition", Version: "apiextensions.k8s.io/v1"}
	comp.Configuration = map[string]interface{}{
		"spec": map[string]interface{}{"group": group, "names": map[string]interface{}{"kind": kind}},
	}

	return comp
}

func newResource(displayName, apiVersion, kind string) *component.ComponentDefinition {
	comp := newComponent(displayName)
	comp.Component = component.Component{Kind: kind, Version: apiVersion}

	return comp
}

// The cluster refuses a custom resource until it knows its kind, so the order
// holds without a declared dependency. An undeploy needs the reverse: removing
// a definition removes its custom resources with it.
func TestCreatePlanOrdersCustomResourcesBehindTheirDefinition(t *testing.T) {
	for _, invert := range []bool{false, true} {
		design := newDesign(
			"custom-resources",
			newResource("widget", "example.com/v1", "Widget"),
			newDefinition("widgets.example.com", "example.com", "Widget"),
			newResource("old widget", "example.com/v1beta1", "Widget"),
		)

		plan, err := CreatePlan(design, nil, invert)
		if err != nil {
			t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
		}

		run := newExecution()
		run.run(t, plan, nil)

		order := run.order()
		want := 0
		if invert {
			want = 2
		}
		if len(order) != 3 || order[want] != "widgets.example.com" {
			t.Errorf("invert=%v: dispatched %v, want the definition at position %d", invert, order, want)
		}
	}
}

func TestCreatePlanRejectsDuplicateComponentIDs(t *testing.T) {
	sharedID := uuid.Must(uuid.NewV4())

	for _, invert := range []bool{false, true} {
		frontend := newComponent("frontend")
		backend := newComponent("backend")
		db := newComponent("db")
		frontend.ID = sharedID
		backend.ID = sharedID

		design := newDesign("duplicate-ids", frontend, backend, db)
		plan, err := CreatePlan(design, nil, invert)
		if plan != nil {
			t.Errorf("CreatePlan(invert=%v) returned a plan for components sharing an ID, want none", invert)
		}

		if got := errorCode(t, err); got != ErrInvalidComponentIDCode {
			t.Errorf("CreatePlan(invert=%v) error code = %s, want %s", invert, got, ErrInvalidComponentIDCode)
		}

		desc := errors.GetLDescription(err)
		for _, want := range []string{"frontend", "backend", sharedID.String()} {
			if !strings.Contains(desc, want) {
				t.Errorf("CreatePlan(invert=%v) error description %q does not contain %q", invert, desc, want)
			}
		}
		if strings.Contains(desc, `"db"`) {
			t.Errorf("CreatePlan(invert=%v) error description %q unexpectedly names unaffected component \"db\"", invert, desc)
		}
	}
}

func TestCreatePlanRejectsMissingComponentIDWithoutDisplayName(t *testing.T) {
	a := &component.ComponentDefinition{
		ID:          uuid.Nil,
		DisplayName: uuid.Nil.String(),
		Component:   component.Component{Kind: "Namespace"},
	}
	b := &component.ComponentDefinition{
		ID:        uuid.Nil,
		Component: component.Component{Kind: "Deployment"},
	}

	design := newDesign("unnamed-missing-ids", a, b)
	plan, err := CreatePlan(design, nil, false)
	if plan != nil {
		t.Error("CreatePlan() returned a plan for unnamed components with nil IDs, want none")
	}

	if got := errorCode(t, err); got != ErrInvalidComponentIDCode {
		t.Errorf("CreatePlan() error code = %s, want %s", got, ErrInvalidComponentIDCode)
	}

	desc := errors.GetLDescription(err)
	for _, want := range []string{"Namespace (at index 0)", "Deployment (at index 1)"} {
		if !strings.Contains(desc, want) {
			t.Errorf("CreatePlan() error description %q does not contain %q", desc, want)
		}
	}
}

func TestCreatePlanRejectsNilComponentEntry(t *testing.T) {
	valid := newComponent("web-a")
	design := newDesign("nil-entry", valid, nil)

	for _, invert := range []bool{false, true} {
		plan, err := CreatePlan(design, nil, invert)
		if plan != nil {
			t.Errorf("CreatePlan(invert=%v) returned a plan when design contains a nil component entry, want none", invert)
		}

		if got := errorCode(t, err); got != ErrInvalidComponentIDCode {
			t.Errorf("CreatePlan(invert=%v) error code = %s, want %s", invert, got, ErrInvalidComponentIDCode)
		}

		desc := errors.GetLDescription(err)
		if !strings.Contains(desc, "the following component entry/entries are nil: component at index 1") {
			t.Errorf("CreatePlan(invert=%v) error description %q does not report nil component entry \"component at index 1\"", invert, desc)
		}
		if strings.Contains(desc, "have no id (nil UUID)") {
			t.Errorf("CreatePlan(invert=%v) error description %q misreports a nil component entry as a missing id", invert, desc)
		}
		if strings.Contains(desc, `"web-a"`) {
			t.Errorf("CreatePlan(invert=%v) error description %q unexpectedly names valid component \"web-a\"", invert, desc)
		}
	}
}

// Only the custom resources of a definition wait for it. The rest of the design
// does not, or one refused definition would withhold all of it.
func TestCreatePlanLeavesOtherComponentsIndependentOfADefinition(t *testing.T) {
	design := newDesign(
		"unrelated",
		newDefinition("widgets.example.com", "example.com", "Widget"),
		newResource("widget", "example.com/v1", "Widget"),
		newResource("widget of another group", "example.org/v1", "Widget"),
		newResource("gadget", "example.com/v1", "Gadget"),
		newResource("web", "apps/v1", "Deployment"),
		newResource("config", "v1", "ConfigMap"),
	)

	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	run := newExecution()
	run.run(t, plan, map[string]bool{"widgets.example.com": true})

	if len(run.withheld) != 1 || run.withheld["widget"] == "" {
		t.Errorf("withheld %v, want only \"widget\"", run.withheld)
	}
}

// A design may name a definition like another component. A declared dependency
// on that name is ambiguous, but this one is not declared by name.
func TestCreatePlanResolvesADefinitionThatSharesItsName(t *testing.T) {
	design := newDesign(
		"shared-name",
		newDefinition("widget", "example.com", "Widget"),
		newResource("widget", "example.com/v1", "Widget"),
	)

	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	if from, to := design.Components[0].ID.String(), design.Components[1].ID.String(); len(plan.Edges[from]) != 1 || plan.Edges[from][0] != to {
		t.Errorf("edges %v, want the resource behind its definition", plan.Edges)
	}
}

// Removing a definition also removes the custom resources that the undeploy was
// told to leave alone.
func TestCreatePlanKeepsTheDefinitionOfAnIgnoredCustomResource(t *testing.T) {
	ignored := component.Ignored
	definition := newDefinition("widgets.example.com", "example.com", "Widget")

	for _, tc := range []struct {
		name     string
		resource *component.ComponentDefinition
		note     bool
		invert   bool
		rejected bool
	}{
		{name: "undeploy", resource: newResource("widget", "example.com/v1", "Widget"), invert: true, rejected: true},
		{name: "deploy", resource: newResource("widget", "example.com/v1", "Widget")},
		{name: "undeploy, resource of another kind", resource: newResource("gadget", "example.com/v1", "Gadget"), invert: true},
		{name: "undeploy, annotation", resource: newResource("widget", "example.com/v1", "Widget"), note: true, invert: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.resource.Status = &ignored
			tc.resource.Metadata.IsAnnotation = tc.note

			_, err := CreatePlan(newDesign("ignored", definition), []*component.ComponentDefinition{tc.resource}, tc.invert)
			if !tc.rejected {
				if err != nil {
					t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
				}
				return
			}
			if got := errorCode(t, err); got != ErrIgnoredDependencyCode {
				t.Errorf("CreatePlan() error code = %s, want %s", got, ErrIgnoredDependencyCode)
			}
		})
	}

	// With the definition ignored as well, nothing removes it.
	definition.Status = &ignored
	set := []*component.ComponentDefinition{newResource("widget", "example.com/v1", "Widget"), definition}
	set[0].Status = &ignored
	if _, err := CreatePlan(newDesign("both ignored", newComponent("web")), set, true); err != nil {
		t.Errorf("CreatePlan() returned an unexpected error: %v", err)
	}
}

// A definition that is not filled in yet defines no kind to wait for.
func TestCreatePlanAcceptsAnIncompleteDefinition(t *testing.T) {
	empty := newComponent("empty")
	empty.Component = component.Component{Kind: "CustomResourceDefinition"}
	design := newDesign("incomplete", empty, newDefinition("no kind", "example.com", ""), newResource("nothing", "", ""))

	plan, err := CreatePlan(design, nil, false)
	if err != nil {
		t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
	}

	if len(plan.Edges) != 0 {
		t.Errorf("edges %v, want none", plan.Edges)
	}
}

func newPod(displayName, namespace string, spec map[string]interface{}) *component.ComponentDefinition {
	comp := newResource(displayName, "v1", "Pod")
	comp.Configuration = map[string]interface{}{"spec": spec}
	if namespace != "" {
		comp.Configuration["metadata"] = map[string]interface{}{"namespace": namespace}
	}

	return comp
}

func ofKind(comp *component.ComponentDefinition, apiVersion, kind string) *component.ComponentDefinition {
	comp.Component = component.Component{Kind: kind, Version: apiVersion}

	return comp
}

func inNamespace(comp *component.ComponentDefinition, namespace string) *component.ComponentDefinition {
	comp.Configuration = map[string]interface{}{"metadata": map[string]interface{}{"namespace": namespace}}

	return comp
}

func withMetadataName(comp *component.ComponentDefinition, name string) *component.ComponentDefinition {
	comp.Configuration = map[string]interface{}{"metadata": map[string]interface{}{"name": name}}

	return comp
}

// The cluster refuses a Pod until the resources it names exist, so the order
// holds without a declared dependency. An undeploy runs in reverse.
func TestCreatePlanOrdersPodsBehindWhatTheirAdmissionNeeds(t *testing.T) {
	for _, tc := range []struct {
		name         string
		prerequisite *component.ComponentDefinition
		pod          *component.ComponentDefinition
		ordered      bool
	}{
		{"service account", newResource("web", "v1", "ServiceAccount"), newPod("web", "", map[string]interface{}{"serviceAccountName": "web"}), true},
		{"deprecated service account field", newResource("web", "v1", "ServiceAccount"), newPod("app", "", map[string]interface{}{"serviceAccount": "web"}), true},
		{"no namespace is the default one", newResource("web", "v1", "ServiceAccount"), newPod("app", "default", map[string]interface{}{"serviceAccountName": "web"}), true},
		{"same namespace", inNamespace(newResource("web", "v1", "ServiceAccount"), "prod"), newPod("app", "prod", map[string]interface{}{"serviceAccountName": "web"}), true},
		{"priority class", newResource("high", "scheduling.k8s.io/v1", "PriorityClass"), newPod("app", "prod", map[string]interface{}{"priorityClassName": "high"}), true},
		{"runtime class", newResource("gvisor", "node.k8s.io/v1", "RuntimeClass"), newPod("app", "prod", map[string]interface{}{"runtimeClassName": "gvisor"}), true},
		{"service account of another namespace", inNamespace(newResource("web", "v1", "ServiceAccount"), "dev"), newPod("app", "prod", map[string]interface{}{"serviceAccountName": "web"}), false},
		{"service account of another name", newResource("api", "v1", "ServiceAccount"), newPod("app", "", map[string]interface{}{"serviceAccountName": "web"}), false},
		{"kind of another group", newResource("web", "example.com/v1", "ServiceAccount"), newPod("app", "", map[string]interface{}{"serviceAccountName": "web"}), false},
		{"explicit default namespace on the service account", inNamespace(newResource("web", "v1", "ServiceAccount"), "default"), newPod("app", "", map[string]interface{}{"serviceAccountName": "web"}), true},
		{"namespace only on the service account", inNamespace(newResource("web", "v1", "ServiceAccount"), "prod"), newPod("app", "", map[string]interface{}{"serviceAccountName": "web"}), false},
		{"namespace only on the pod", newResource("web", "v1", "ServiceAccount"), newPod("app", "prod", map[string]interface{}{"serviceAccountName": "web"}), false},
		{"service account renamed after import", withMetadataName(newResource("web", "v1", "ServiceAccount"), "old"), newPod("app", "", map[string]interface{}{"serviceAccountName": "web"}), true},
		{"name that a service account had before", withMetadataName(newResource("web", "v1", "ServiceAccount"), "old"), newPod("app", "", map[string]interface{}{"serviceAccountName": "old"}), false},
		{"priority class renamed after import", withMetadataName(newResource("high", "scheduling.k8s.io/v1", "PriorityClass"), "old"), newPod("app", "", map[string]interface{}{"priorityClassName": "high"}), true},
		{"runtime class renamed after import", withMetadataName(newResource("gvisor", "node.k8s.io/v1", "RuntimeClass"), "old"), newPod("app", "", map[string]interface{}{"runtimeClassName": "gvisor"}), true},
		{"pod without a spec", newResource("web", "v1", "ServiceAccount"), newResource("app", "v1", "Pod"), false},
		{"another kind with the same field", newResource("web", "v1", "ServiceAccount"), ofKind(newPod("app", "", map[string]interface{}{"serviceAccountName": "web"}), "example.com/v1", "Widget"), false},
		{"workload with a controller", newResource("web", "v1", "ServiceAccount"), ofKind(newPod("app", "", map[string]interface{}{"template": map[string]interface{}{"spec": map[string]interface{}{"serviceAccountName": "web"}}}), "apps/v1", "Deployment"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, invert := range []bool{false, true} {
				plan, err := CreatePlan(newDesign("pods", tc.pod, tc.prerequisite), nil, invert)
				if err != nil {
					t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
				}

				from, to := tc.prerequisite.ID.String(), tc.pod.ID.String()
				if invert {
					from, to = to, from
				}
				if !tc.ordered {
					if len(plan.Edges) != 0 {
						t.Errorf("invert=%v: edges %v, want none", invert, plan.Edges)
					}
					continue
				}
				if len(plan.Edges) != 1 || len(plan.Edges[from]) != 1 || plan.Edges[from][0] != to {
					t.Errorf("invert=%v: edges %v, want only %s to %s", invert, plan.Edges, from, to)
				}
			}
		})
	}
}

// A design may declare the opposite order, directly or through another component.
// It could be deployed when the ServiceAccount was there already, and it still
// has to be.
func TestCreatePlanKeepsTheDeclaredOrderOfAPodAndItsServiceAccount(t *testing.T) {
	for _, tc := range []struct {
		name  string
		chain []string
	}{
		{"direct", []string{"app", "web"}},
		{"through another component", []string{"app", "config", "web"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, invert := range []bool{false, true} {
				pod := newPod("app", "", map[string]interface{}{"serviceAccountName": "web"})
				components := []*component.ComponentDefinition{pod}
				for i, name := range tc.chain[1:] {
					next := newComponent(name, tc.chain[i])
					if name == "web" {
						next = ofKind(next, "v1", "ServiceAccount")
					}
					components = append(components, next)
				}

				plan, err := CreatePlan(newDesign("declared", components...), nil, invert)
				if err != nil {
					t.Fatalf("CreatePlan() returned an unexpected error: %v", err)
				}

				run := newExecution()
				run.run(t, plan, nil)

				want := slices.Clone(tc.chain)
				if invert {
					slices.Reverse(want)
				}
				if got := run.order(); !slices.Equal(got, want) {
					t.Errorf("invert=%v: dispatched %v, want %v", invert, got, want)
				}
			}
		})
	}
}
