package policies

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// EvaluateOption adjusts what EvaluateDesign reports. An option never changes
// the evaluated design.
type EvaluateOption func(*evaluateOptions)

type evaluateOptions struct {
	removalReasons bool
}

// WithRemovalReasons lists every removed relationship in Trace.PolicyActions
// along with the reason it was removed.
func WithRemovalReasons() EvaluateOption {
	return func(o *evaluateOptions) { o.removalReasons = true }
}

// The reasons name components and configuration paths, never configuration
// values, because a design can hold credentials.

// removalReason says why validation retires a relationship. It repeats the
// checks behind [RelationshipPolicy.IsInvalid], so it is only called for a
// relationship that has already failed them.
func removalReason(policy RelationshipPolicy, rel *relationship.RelationshipDefinition, design *pattern.PatternFile, labels componentLabels) string {
	if getRelStatus(rel) == StatusDeleted {
		return "it was marked deleted in the design"
	}
	if fromComponentID(rel) == "" || toComponentID(rel) == "" {
		return "it does not name both of the components it links"
	}
	if missing := missingEndpoints(rel, design, labels); len(missing) == 1 {
		return missing[0] + " is not in the design"
	} else if len(missing) > 1 {
		return strings.Join(missing, " and ") + " are not in the design"
	}

	switch policy.(type) {
	case *EdgeBindingPolicy:
		if bindingHasCrossNamespacePair(rel, design) {
			return "it links components in different namespaces"
		}
	case *MatchLabelsPolicy:
		if field, _, ok := tagSetLabelAndMembers(rel); ok {
			return fmt.Sprintf("the components sharing the label %q have changed", field)
		}
	case *AliasPolicy:
		if status := getRelStatus(rel); status != StatusApproved {
			return fmt.Sprintf("its status is %q, not %q", status, StatusApproved)
		}
		toComp := componentDeclarationByID(design, toComponentID(rel))
		if toComp == nil {
			break
		}
		config := getComponentConfiguration(toComp, design)
		for _, ref := range aliasRefsFromRelationship(rel) {
			if objectGetNested(config, popFirst(ref), nil) == nil {
				return fmt.Sprintf("%s is not set on %s", formatConfigPath(ref), labels[toComp.ID.String()])
			}
		}
	}
	return "it is no longer valid under the " + policy.Identifier() + " policy"
}

// missingEndpoints labels the endpoints of a relationship that the design does
// not contain.
func missingEndpoints(rel *relationship.RelationshipDefinition, design *pattern.PatternFile, labels componentLabels) []string {
	var missing []string
	forEachEndpoint(rel, func(sel relationship.SelectorItem) {
		if componentDeclarationByID(design, selectorItemID(sel)) != nil {
			return
		}
		if label := endpointLabel(sel, labels); !slices.Contains(missing, label) {
			missing = append(missing, label)
		}
	})
	return missing
}

func forEachEndpoint(rel *relationship.RelationshipDefinition, visit func(relationship.SelectorItem)) {
	if rel == nil || rel.Selectors == nil {
		return
	}
	for _, ss := range *rel.Selectors {
		for _, sel := range ss.Allow.From {
			visit(sel)
		}
		for _, sel := range ss.Allow.To {
			visit(sel)
		}
	}
}

// removalReasons describes the relationships of a design that an evaluation
// deleted. design is the one that was evaluated, so the reasons reflect the
// state that validation saw.
func (e *GoEngine) removalReasons(actions []PolicyAction, design *pattern.PatternFile) []string {
	deleted := make(map[string]bool)
	for _, action := range actions {
		if action.Op == DeleteRelationshipOp {
			deleted[action.ID] = true
		}
	}
	if len(deleted) == 0 {
		return nil
	}

	labels := newComponentLabels(design)
	var lines []string
	for _, rel := range design.Relationships {
		if rel == nil || !deleted[rel.ID.String()] {
			continue
		}
		for _, policy := range e.policies {
			if policy.IsImplicatedBy(rel) {
				lines = append(lines, fmt.Sprintf("removed %s %s: %s",
					relationshipLabel(rel), endpointsLabel(rel, labels), removalReason(policy, rel, design, labels)))
				break
			}
		}
	}
	return lines
}

// unmatchedExplainer is implemented by the policies that identify a
// relationship by comparing two components. The alias and match label policies
// don't implement it: they derive relationships from a single component's
// fields, so there is no failed pair to report.
type unmatchedExplainer interface {
	explainUnmatched(relDef *relationship.RelationshipDefinition, x *explainer)
}

// ExplainUnmatched says why registered relationship definitions did not link
// components in an evaluated design. It runs the same checks as
// identification and does not modify the design.
//
// It also reports near misses: when the design has components for only one side
// of a definition, a component that fails the other side's selector on its
// model alone, or is the cluster-scoped or namespaced form of the expected kind
// (ClusterIssuer for Issuer).
//
// It reports a pair only when neither component already has that kind of
// relationship with a component of the other's kind. A Service that selects one
// Deployment is not expected to select the rest.
func (e *GoEngine) ExplainUnmatched(
	ctx context.Context,
	design *pattern.PatternFile,
	registeredRelationships []*relationship.RelationshipDefinition,
) ([]string, error) {
	inScope := filterRelationshipsInScope(registeredRelationships, getModelsInDesign(design), design)
	x := newExplainer(design)
	for _, policy := range e.policies {
		explains, ok := policy.(unmatchedExplainer)
		if !ok {
			continue
		}
		for _, relDef := range implicableRelationships(inScope, policy) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if relDef.Selectors != nil {
				explains.explainUnmatched(relDef, x)
			}
		}
	}

	// The registry can hold one definition per model version, and returns them
	// in no fixed order. Sorting keeps the output the same between runs.
	lines := make([]string, 0, len(x.lines))
	for line := range x.lines {
		lines = append(lines, line)
	}
	sort.Strings(lines)
	return lines, nil
}

// explainer collects the reasons for one design. comps leaves out aliases, which
// stand for a field of another component and carry no name or namespace of their
// own, so a failed pair with one would only repeat what its parent reports.
type explainer struct {
	design *pattern.PatternFile
	comps  []*component.ComponentDefinition
	labels componentLabels
	linked map[linkKey]bool
	maps   componentMapCache
	lines  map[string]bool
}

// linkKey records that a component has a relationship of a type with a
// component of another kind.
type linkKey struct {
	relationship string
	component    uuid.UUID
	otherKind    string
}

func newExplainer(design *pattern.PatternFile) *explainer {
	x := &explainer{
		design: design,
		labels: newComponentLabels(design),
		linked: make(map[linkKey]bool),
		maps:   componentMapCache{},
		lines:  make(map[string]bool),
	}
	aliases := make(map[string]bool)
	for _, rel := range design.Relationships {
		if rel == nil || getRelStatus(rel) == StatusDeleted {
			continue
		}
		if isAliasRelationship(rel) {
			aliases[fromComponentID(rel)] = true
		}
		fromIDs, toIDs := relationshipEndpointIDs(rel)
		bindingIDs := relationshipBindingComponentIDs(rel, fromIDs, toIDs)
		x.link(rel, fromIDs, toIDs)
		x.link(rel, fromIDs, bindingIDs)
		x.link(rel, toIDs, bindingIDs)
	}
	for _, comp := range design.Components {
		if comp != nil && !aliases[comp.ID.String()] {
			x.comps = append(x.comps, comp)
		}
	}
	return x
}

func (x *explainer) link(rel *relationship.RelationshipDefinition, aIDs, bIDs []string) {
	label := relationshipLabel(rel)
	for _, aID := range aIDs {
		a := componentDeclarationByID(x.design, aID)
		if a == nil {
			continue
		}
		for _, bID := range bIDs {
			if b := componentDeclarationByID(x.design, bID); b != nil {
				x.linked[linkKey{label, a.ID, b.Component.Kind}] = true
				x.linked[linkKey{label, b.ID, a.Component.Kind}] = true
			}
		}
	}
}

func (x *explainer) report(relDef *relationship.RelationshipDefinition, a, b *component.ComponentDefinition, reason string) {
	label := relationshipLabel(relDef)
	if x.linked[linkKey{label, a.ID, b.Component.Kind}] || x.linked[linkKey{label, b.ID, a.Component.Kind}] {
		return
	}
	x.lines[fmt.Sprintf("not matched %s from %s to %s: %s", label, x.label(a), x.label(b), reason)] = true
}

func (x *explainer) label(comp *component.ComponentDefinition) string {
	return x.labels[comp.ID.String()]
}

func (p *EdgeNonBindingPolicy) explainUnmatched(relDef *relationship.RelationshipDefinition, x *explainer) {
	x.explainPairs(relDef)
}

func (p *HierarchicalParentChildPolicy) explainUnmatched(relDef *relationship.RelationshipDefinition, x *explainer) {
	x.explainPairs(relDef)
}

func (p *HierarchicalWalletPolicy) explainUnmatched(relDef *relationship.RelationshipDefinition, x *explainer) {
	x.explainPairs(relDef)
}

func (p *EdgeBindingPolicy) explainUnmatched(relDef *relationship.RelationshipDefinition, x *explainer) {
	x.explainBindings(relDef)
}

// explainPairs covers the policies built on matchComponentPairs.
func (x *explainer) explainPairs(relDef *relationship.RelationshipDefinition) {
	for _, ss := range *relDef.Selectors {
		for _, fromSel := range ss.Allow.From {
			fromComps := x.feasible(fromSel)
			for _, toSel := range ss.Allow.To {
				toComps := x.feasible(toSel)
				switch {
				case len(toComps) == 0:
					x.explainNearMisses(relDef, fromComps, toSel, false)
				case len(fromComps) == 0:
					x.explainNearMisses(relDef, toComps, fromSel, true)
				}
				for _, from := range fromComps {
					for _, to := range toComps {
						if from.ID == to.ID {
							continue
						}
						if reason := x.pairReason(from, to, fromSel, toSel, ss.Deny, relDef); reason != "" {
							x.report(relDef, from, to, reason)
						}
					}
				}
			}
		}
	}
}

func (x *explainer) feasible(sel relationship.SelectorItem) []*component.ComponentDefinition {
	var comps []*component.ComponentDefinition
	for _, comp := range x.comps {
		if isRelationshipFeasible(sel, comp) {
			comps = append(comps, comp)
		}
	}
	return comps
}

// explainNearMisses covers a definition with components for one side only. It
// reports the components that come close to the other side's selector, since
// listing every definition that needs a kind the design doesn't have would bury
// them.
func (x *explainer) explainNearMisses(relDef *relationship.RelationshipDefinition, matched []*component.ComponentDefinition, sel relationship.SelectorItem, nearIsFrom bool) {
	if len(matched) == 0 {
		return
	}
	for _, near := range x.comps {
		reason := x.nearMissReason(sel, near)
		if reason == "" {
			continue
		}
		for _, comp := range matched {
			switch {
			case comp.ID == near.ID:
			case nearIsFrom:
				x.report(relDef, near, comp, reason)
			default:
				x.report(relDef, comp, near, reason)
			}
		}
	}
}

// nearMissReason returns "" for a component that matches the selector or that
// isn't close to it.
func (x *explainer) nearMissReason(sel relationship.SelectorItem, near *component.ComponentDefinition) string {
	switch wantKind := selectorItemKind(sel); selectorMismatch(sel, near) {
	case modelMismatch:
		return fmt.Sprintf("the selector expects model %q, but %s is from %q", sel.Model.Name, x.label(near), componentModelName(near))
	case kindMismatch:
		if isScopeVariant(near.Component.Kind, wantKind) {
			return fmt.Sprintf("the selector expects kind %q, got %q", wantKind, near.Component.Kind)
		}
	}
	return ""
}

// isScopeVariant reports whether two kinds are the namespaced and
// cluster-scoped forms of one resource, such as Issuer and ClusterIssuer.
func isScopeVariant(a, b string) bool {
	const prefix = "Cluster"
	return a != b && a != prefix && b != prefix &&
		strings.TrimPrefix(a, prefix) == strings.TrimPrefix(b, prefix)
}

// pairReason returns "" for a pair that matches, and for a definition that
// compares no fields. Those are drawn by users and never identified.
func (x *explainer) pairReason(from, to *component.ComponentDefinition, fromSel, toSel relationship.SelectorItem, deny *relationship.Selector, relDef *relationship.RelationshipDefinition) string {
	switch pairMismatch(from, to, fromSel, toSel, deny, relDef, x.design) {
	case deniedMismatch:
		return deniedReason
	case namespaceMismatch:
		return namespaceReason
	case invalidNamespaceMismatch:
		var invalid []string
		for _, comp := range []*component.ComponentDefinition{from, to} {
			if _, ok := stringConfigOrDefault([]string{"configuration", "metadata", "namespace"}, comp, x.design, "default"); !ok {
				invalid = append(invalid, x.label(comp))
			}
		}
		return fmt.Sprintf("configuration.metadata.namespace on %s must be a string", strings.Join(invalid, " and "))
	case issuerRefGroupMismatch:
		_, certComp := certManagerIssuerCertificatePair(from, to)
		if _, ok := stringConfigOrDefault([]string{"configuration", "spec", "issuerRef", "group"}, certComp, x.design, "cert-manager.io"); !ok {
			return fmt.Sprintf("configuration.spec.issuerRef.group on %s must be a string", x.label(certComp))
		}
		return fmt.Sprintf("configuration.spec.issuerRef.group on %s must be %q", x.label(certComp), "cert-manager.io")
	case issuerRefKindMismatch:
		issuerComp, certComp := certManagerIssuerCertificatePair(from, to)
		if _, ok := stringConfigOrDefault([]string{"configuration", "spec", "issuerRef", "kind"}, certComp, x.design, ""); !ok {
			return fmt.Sprintf("configuration.spec.issuerRef.kind on %s must be a string", x.label(certComp))
		}
		return fmt.Sprintf("configuration.spec.issuerRef.kind on %s must be %q", x.label(certComp), issuerComp.Component.Kind)
	case valueMismatch:
		index, _ := matchingMutatorsWithRelDef(from, to, fromSel, toSel, relDef, x.design)
		mutatorRefs, mutatedRefs, mutator, mutated := resolveMutatorMutatedRefs(
			fromSel.RelationshipDefinitionSelectorsPatch, toSel.RelationshipDefinitionSelectorsPatch, from, to)
		return x.valueReason(mutator, mutated, mutatorRefs[index:index+1], mutatedRefs[index:index+1])
	}
	return ""
}

const (
	deniedReason    = "the definition denies this pair"
	namespaceReason = "they are not in the same namespace"
)

// valueReason says which fields differ, or which one is not set.
func (x *explainer) valueReason(a, b *component.ComponentDefinition, aPaths, bPaths [][]string) string {
	for _, side := range []struct {
		comp  *component.ComponentDefinition
		paths [][]string
	}{{a, aPaths}, {b, bPaths}} {
		if len(side.paths) == 1 && !x.isSet(side.comp, side.paths[0]) {
			return fmt.Sprintf("%s is not set on %s", formatConfigPath(side.paths[0]), x.label(side.comp))
		}
	}
	verb := "does"
	if len(aPaths) > 1 {
		verb = "do"
	}
	return fmt.Sprintf("%s on %s %s not match %s on %s",
		formatConfigPaths(aPaths), x.label(a), verb, formatConfigPaths(bPaths), x.label(b))
}

func (x *explainer) isSet(comp *component.ComponentDefinition, path []string) bool {
	for _, resolved := range resolveComponentPaths(path, comp, x.design) {
		if configurationForComponentAtPath(resolved, comp, x.design) != nil {
			return true
		}
	}
	return false
}

// explainBindings covers the three-party binding policy. A binding that is
// already part of a relationship is skipped by report. For the rest, only the
// side that has no match is reported: a RoleBinding that finds its Role but not
// its ServiceAccount is missing the ServiceAccount.
func (x *explainer) explainBindings(relDef *relationship.RelationshipDefinition) {
	for _, ss := range *relDef.Selectors {
		for _, binding := range x.comps {
			if !namesBindingKind(ss, binding.Component.Kind) {
				continue
			}
			from := x.bindingSide(relDef, ss.Allow.From, ss.Allow.To, binding, true)
			to := x.bindingSide(relDef, ss.Allow.To, ss.Allow.From, binding, false)
			for _, side := range []bindingSideResult{from, to} {
				if len(side.matches) > 0 {
					continue
				}
				for _, failed := range side.failures {
					x.report(relDef, failed.first, failed.second, failed.reason)
				}
			}
			x.explainBindingEnds(relDef, ss, binding, from.matches, to.matches)
		}
	}
}

func namesBindingKind(ss relationship.SelectorSetItem, kind string) bool {
	for bindingKind := range collectBindingKindsTyped(ss.Allow.From, ss.Allow.To) {
		if matchBindingKind(kind, bindingKind) {
			return true
		}
	}
	return false
}

type bindingMatch struct {
	comp *component.ComponentDefinition
	sel  relationship.SelectorItem
}

type bindingFailure struct {
	first, second *component.ComponentDefinition
	reason        string
}

type bindingSideResult struct {
	matches  []bindingMatch
	failures []bindingFailure
}

// bindingSide checks the components on one side of a binding. The checks take
// their components in from, binding, to order, as identification does. A side
// with no component to check reports its near misses instead.
func (x *explainer) bindingSide(relDef *relationship.RelationshipDefinition, selectors, otherSide []relationship.SelectorItem, binding *component.ComponentDefinition, isFrom bool) bindingSideResult {
	var result bindingSideResult
	var nearMisses []bindingFailure
	checked := false
	for _, comp := range x.comps {
		if comp.ID == binding.ID {
			continue
		}
		first, second := binding, comp
		if isFrom {
			first, second = comp, binding
		}
		for _, sel := range selectors {
			if !selectorMatchesBindingKind(sel, otherSide, binding.Component.Kind) {
				continue
			}
			if !bindingSelectorFeasible(sel, comp) {
				if reason := x.nearMissReason(sel, comp); reason != "" {
					nearMisses = append(nearMisses, bindingFailure{first, second, reason})
				}
				continue
			}
			checked = true
			switch bindingPairMismatch(relDef, sel, first, second, x.design, x.maps) {
			case noMismatch:
				result.matches = append(result.matches, bindingMatch{comp, sel})
			case namespaceMismatch:
				result.failures = append(result.failures, bindingFailure{first, second, namespaceReason})
			case valueMismatch:
				if sel.Match == nil {
					continue
				}
				mutator, mutatorPaths := extractMutatorFromMatch(sel.Match, first, second)
				mutated, mutatedPaths := extractMutatedFromMatch(sel.Match, first, second)
				count := min(len(mutatorPaths), len(mutatedPaths))
				if count == 0 {
					continue // The selector declares no fields to compare.
				}
				result.failures = append(result.failures, bindingFailure{first, second,
					x.valueReason(mutator, mutated, mutatorPaths[:count], mutatedPaths[:count])})
			}
		}
	}
	if !checked {
		result.failures = nearMisses
	}
	return result
}

// explainBindingEnds covers a binding that matches both sides but still can't
// link them.
func (x *explainer) explainBindingEnds(relDef *relationship.RelationshipDefinition, ss relationship.SelectorSetItem, binding *component.ComponentDefinition, froms, tos []bindingMatch) {
	for _, from := range froms {
		for _, to := range tos {
			switch {
			case !bindingComponentModelFeasible(binding, from.sel, to.sel):
				x.report(relDef, from.comp, to.comp, fmt.Sprintf("%s is from model %q, which neither selector expects", x.label(binding), componentModelName(binding)))
			case isRelationshipDenied(from.comp, to.comp, ss.Deny):
				x.report(relDef, from.comp, to.comp, deniedReason)
			}
		}
	}
}

// relationshipLabel names a relationship as kind/type/subType.
func relationshipLabel(rel *relationship.RelationshipDefinition) string {
	return strings.ToLower(string(rel.Kind) + "/" + rel.RelationshipType + "/" + rel.SubType)
}

// endpointsLabel names the components a relationship links. Match label
// relationships list the same components on both sides.
func endpointsLabel(rel *relationship.RelationshipDefinition, labels componentLabels) string {
	if field, members, ok := tagSetLabelAndMembers(rel); ok {
		return fmt.Sprintf("for the label %q on %d components", field, len(members))
	}
	if rel.Selectors == nil || len(*rel.Selectors) == 0 {
		return "with missing endpoints"
	}
	allow := (*rel.Selectors)[0].Allow
	if len(allow.From) == 0 || len(allow.To) == 0 {
		return "with missing endpoints"
	}
	return "from " + endpointLabel(allow.From[0], labels) + " to " + endpointLabel(allow.To[0], labels)
}

// endpointLabel falls back to the kind and ID of a component that is not in the
// design.
func endpointLabel(sel relationship.SelectorItem, labels componentLabels) string {
	id := selectorItemID(sel)
	if label, ok := labels[id]; ok {
		return label
	}
	kind := selectorItemKind(sel)
	if kind == "" {
		kind = "component"
	}
	if id == "" {
		return kind + " with no id"
	}
	return kind + " " + id
}

// componentLabels holds a name for each component of a design, by component ID.
// Components that share a kind and name also show their ID, so that every
// component has its own label.
type componentLabels map[string]string

func newComponentLabels(design *pattern.PatternFile) componentLabels {
	count := make(map[string]int)
	for _, comp := range design.Components {
		if comp != nil {
			count[componentLabel(comp)]++
		}
	}
	labels := make(componentLabels, len(design.Components))
	for _, comp := range design.Components {
		if comp == nil {
			continue
		}
		label := componentLabel(comp)
		if count[label] > 1 {
			label += " (" + comp.ID.String() + ")"
		}
		labels[comp.ID.String()] = label
	}
	return labels
}

// componentLabel names a component as Kind/name.
func componentLabel(comp *component.ComponentDefinition) string {
	name := comp.DisplayName
	if name == "" {
		name, _ = objectGetNested(comp.Configuration, []string{"metadata", "name"}, nil).(string)
	}
	if name == "" {
		name = comp.ID.String()
	}
	return comp.Component.Kind + "/" + name
}

func formatConfigPaths(paths [][]string) string {
	formatted := make([]string, 0, len(paths))
	for _, path := range paths {
		if p := formatConfigPath(path); !slices.Contains(formatted, p) {
			formatted = append(formatted, p)
		}
	}
	return strings.Join(formatted, ", ")
}

// formatConfigPath renders a ref path. Array positions become [n], or [*] for
// the "_" wildcard.
func formatConfigPath(path []string) string {
	var b strings.Builder
	for i, seg := range path {
		if seg == "_" {
			b.WriteString("[*]")
			continue
		}
		if _, err := strconv.Atoi(seg); err == nil {
			b.WriteString("[" + seg + "]")
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(seg)
	}
	return b.String()
}
