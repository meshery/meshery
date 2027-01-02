package planner

import (
	"fmt"
	"strings"

	"github.com/meshery/meshkit/errors"
)

const (
	ErrInvalidDependencyCode    = "meshery-server-1475"
	ErrUnresolvedDependencyCode = "meshery-server-1476"
	ErrAmbiguousDependencyCode  = "meshery-server-1477"
	ErrUnknownPlanNodeCode      = "meshery-server-1478"
	ErrCyclicDependencyCode     = "meshery-server-1479"
	ErrIgnoredDependencyCode    = "meshery-server-1528"
	ErrInvalidComponentIDCode   = "meshery-server-1542"
)

// Each error below divides its text between the two audiences that read it,
// because one string array cannot serve both. MeshKit renders an array by
// joining its elements, so two elements saying the same thing read as one
// sentence stated twice; the tool that publishes the error reference, in turn,
// reads only string literals and skips anything formatted at runtime.
//
// So the short description and the remediation are single literals, generic
// enough to stand alone in the published reference, and the long description is
// the formatted sentence naming the design and components involved. The long
// description is therefore blank in the published reference by design - it has
// nothing to say until there is a real design to name.

// ErrCyclicDependency reports a design whose components depend on each other in
// a loop, which leaves no order in which they can be acted on.
func ErrCyclicDependency(design string, isDelete bool, cycle []string) error {
	rule := "Meshery deploys a component only once every component it depends on has been deployed, so a loop of dependencies leaves no component that can be deployed first."
	if isDelete {
		rule = "Meshery removes a component only once everything that depends on it has been removed, so a loop of dependencies leaves no component that can be removed first."
	}

	return errors.New(
		ErrCyclicDependencyCode,
		errors.Alert,
		[]string{"The components of a design depend on each other in a loop"},
		[]string{fmt.Sprintf("The components of design %q depend on each other in a loop.%s %s", design, cycleText(cycle), rule)},
		[]string{"Two or more components of the design declare a dependency on each other, either directly or through a chain of other components"},
		[]string{"Open the design in Meshery and remove one of the dependencies that closes the loop, then try again"},
	)
}

// ErrInvalidDependency reports a "dependsOn" declaration that is not a list of
// component names. reason describes the shape that was found instead.
func ErrInvalidDependency(design, component, reason string) error {
	return errors.New(
		ErrInvalidDependencyCode,
		errors.Alert,
		[]string{"A component declares its dependencies in a form Meshery cannot read"},
		[]string{fmt.Sprintf("Component %q of design %q declares its dependencies in a form Meshery cannot read: %q has to be a list of component names, but %s", component, design, "dependsOn", reason)},
		[]string{"The design was written by a tool that spells the dependsOn entry differently, or was hand-edited outside of Meshery"},
		[]string{"Edit the design so that the dependsOn entry on that component is a list of the names of other components in the same design"},
	)
}

// ErrUnresolvedDependency reports a "dependsOn" entry that names no component of
// the design.
func ErrUnresolvedDependency(design, component, dependency string) error {
	return errors.New(
		ErrUnresolvedDependencyCode,
		errors.Alert,
		[]string{"A component depends on something that is not a component of the design"},
		[]string{fmt.Sprintf("Component %q of design %q depends on %q, and no component of that design carries that name", component, design, dependency)},
		[]string{"The component that was depended upon has been renamed or removed while the dependency on it was left in place"},
		[]string{"Open the design in Meshery and either restore a component with the name that was depended upon, or remove that dependency"},
	)
}

// ErrAmbiguousDependency reports a "dependsOn" entry that names more than one
// component of the design.
func ErrAmbiguousDependency(design, component, dependency string, matches int) error {
	return errors.New(
		ErrAmbiguousDependencyCode,
		errors.Alert,
		[]string{"A component depends on a name that more than one component of the design carries"},
		[]string{fmt.Sprintf("Component %q of design %q depends on %q, and %d components of that design carry that name, so it does not identify which one to wait for", component, design, dependency, matches)},
		[]string{"Component names are not required to be unique within a design, and more than one component was given the same name"},
		[]string{"Open the design in Meshery and rename those components so that the one being depended upon is uniquely named"},
	)
}

// ErrUnknownPlanNode reports an execution plan that refers to a component which
// is not part of that plan.
func ErrUnknownPlanNode(missing, referencedBy string) error {
	return errors.New(
		ErrUnknownPlanNodeCode,
		errors.Alert,
		[]string{"The execution plan refers to a component that is not part of it"},
		[]string{fmt.Sprintf("%s refers to %s, but no component with that identifier is being acted on", referencedBy, missing)},
		[]string{"The design is internally inconsistent: it declares a dependency on a component that it does not contain"},
		[]string{"Open the design in Meshery, remove or repoint the dangling dependency, and try again"},
	)
}

// ErrIgnoredDependency reports a dependency that must outlive its ignored dependent.
func ErrIgnoredDependency(design, ignored, dependency string) error {
	return errors.New(
		ErrIgnoredDependencyCode,
		errors.Alert,
		[]string{"An ignored component depends on a component being removed"},
		[]string{fmt.Sprintf("Meshery left design %q in place. The ignored component %q depends on %q, which would be removed.", design, ignored, dependency)},
		[]string{"The component you are removing is still in the dependsOn list of the ignored component", "The component you are removing is the CustomResourceDefinition of the ignored component"},
		[]string{"If you want to remove both components, enable the ignored one before you undeploy. Only remove the dependency if the ignored component can run on its own.", "If you want to keep an ignored custom resource, ignore its CustomResourceDefinition too."},
	)
}

// ErrInvalidComponentID reports a design that contains nil component entries,
// components without an identifier, or components sharing the same identifier,
// which cannot be planned uniquely in the execution plan.
func ErrInvalidComponentID(design, reason string) error {
	return errors.New(
		ErrInvalidComponentIDCode,
		errors.Alert,
		[]string{"A design contains nil component entries or components with missing or duplicate identifiers"},
		[]string{fmt.Sprintf("Design %q cannot be planned because %s. Each component entry in a design must be non-nil and carry a unique non-empty UUID so Meshery can plan and track every component.", design, reason)},
		[]string{"The design contains a nil component entry, was hand-edited without component ids, or had a component block copied without assigning a fresh UUID"},
		[]string{"Remove any nil component entries, ensure every component in the design has a unique non-empty id, and try again"},
	)
}

// cycleText renders a detected dependency cycle as " The cycle is A -> B -> A."
// It returns an empty string when the cycle members are not known, so the
// published error reference (which reads only string literals) is unaffected.
func cycleText(cycle []string) string {
	if len(cycle) == 0 {
		return ""
	}
	return fmt.Sprintf(" The cycle is %s.", strings.Join(cycle, " -> "))
}
