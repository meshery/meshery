package policies

import (
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// mismatch is the check that kept a relationship from matching. Identification
// and ExplainUnmatched share the checks that return it, so a reported reason is
// the one that identification acted on.
type mismatch int

const (
	noMismatch mismatch = iota
	kindMismatch
	modelMismatch
	deniedMismatch
	namespaceMismatch
	// noRefsMismatch means the selectors declare no fields to compare.
	noRefsMismatch
	valueMismatch
	invalidNamespaceMismatch
	issuerRefGroupMismatch
	issuerRefKindMismatch
)

// isRelationshipFeasible checks if a selector matches a component (kind + model name).
func isRelationshipFeasible(sel relationship.SelectorItem, comp *component.ComponentDefinition) bool {
	return selectorMismatch(sel, comp) == noMismatch
}

// selectorMismatch returns the first check, kind or model name, on which a
// selector rejects a component.
func selectorMismatch(sel relationship.SelectorItem, comp *component.ComponentDefinition) mismatch {
	if comp == nil {
		return kindMismatch
	}
	selKind := selectorItemKind(sel)
	if !matchSelectorKind(comp.Component.Kind, selKind) {
		return kindMismatch
	}
	if sel.Model != nil {
		sModelName := sel.Model.Name
		cModelName := componentModelName(comp)
		if sModelName != "" && !matchName(cModelName, sModelName) {
			return modelMismatch
		}
	}
	return noMismatch
}

// matchSelectorKind matches a component kind against a selector kind.
// Plain kinds must match exactly so "Issuer" does not match "ClusterIssuer".
// Wildcards and regex selectors keep the existing matchName behavior.
func matchSelectorKind(kind, pattern string) bool {
	if pattern == "" || pattern == "*" || kind == pattern {
		return true
	}
	if isPlainKindPattern(pattern) {
		return false
	}
	return matchName(kind, pattern)
}

func isPlainKindPattern(pattern string) bool {
	if pattern == "" {
		return true
	}
	for _, r := range pattern {
		if (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// isRelationshipFeasibleTo checks if a component can be the "to" side of a relationship.
func isRelationshipFeasibleTo(comp *component.ComponentDefinition, rel *relationship.RelationshipDefinition) *relationship.SelectorItem {
	if rel.Selectors == nil {
		return nil
	}
	for _, ss := range *rel.Selectors {
		for i := range ss.Allow.To {
			if isRelationshipFeasible(ss.Allow.To[i], comp) {
				return &ss.Allow.To[i]
			}
		}
	}
	return nil
}

// isRelationshipFeasibleFrom checks if a component can be the "from" side of a relationship.
func isRelationshipFeasibleFrom(comp *component.ComponentDefinition, rel *relationship.RelationshipDefinition) *relationship.SelectorItem {
	if rel.Selectors == nil {
		return nil
	}
	for _, ss := range *rel.Selectors {
		for i := range ss.Allow.From {
			if isRelationshipFeasible(ss.Allow.From[i], comp) {
				return &ss.Allow.From[i]
			}
		}
	}
	return nil
}

// feasibleRelationshipSelectorBetween finds a feasible selector pair between two components.
func feasibleRelationshipSelectorBetween(fromComp, toComp *component.ComponentDefinition, rel *relationship.RelationshipDefinition) *relationship.SelectorSetItem {
	if rel.Selectors == nil {
		return nil
	}
	for i := range *rel.Selectors {
		ss := &(*rel.Selectors)[i]

		// Check deny selectors first.
		if ss.Deny != nil && isRelationshipDenied(fromComp, toComp, ss.Deny) {
			continue
		}

		if isSelectorFeasibleBetween(toComp, fromComp, ss.Allow.To, ss.Allow.From) {
			return ss
		}
	}
	return nil
}

func isSelectorFeasibleBetween(toComp, fromComp *component.ComponentDefinition, toSels, fromSels []relationship.SelectorItem) bool {
	for _, toSel := range toSels {
		if !isRelationshipFeasible(toSel, toComp) {
			continue
		}
		for _, fromSel := range fromSels {
			if isRelationshipFeasible(fromSel, fromComp) {
				return true
			}
		}
	}
	return false
}

// isRelationshipDenied checks if a relationship between two components is denied.
func isRelationshipDenied(fromComp, toComp *component.ComponentDefinition, deny *relationship.Selector) bool {
	if deny == nil || len(deny.From) == 0 || len(deny.To) == 0 {
		return false
	}
	for _, dfSel := range deny.From {
		if !anySelectorMatches(fromComp, dfSel) {
			continue
		}
		for _, dtSel := range deny.To {
			if anySelectorMatches(toComp, dtSel) {
				return true
			}
		}
	}
	return false
}

// anySelectorMatches checks if a selector matches a component's kind and model.
func anySelectorMatches(comp *component.ComponentDefinition, sel relationship.SelectorItem) bool {
	return selectorAndComponentKindMatches(sel, comp) &&
		selectorAndComponentModelMatches(sel, comp)
}

func selectorAndComponentKindMatches(sel relationship.SelectorItem, comp *component.ComponentDefinition) bool {
	if comp == nil {
		return false
	}
	return matchName(comp.Component.Kind, selectorItemKind(sel))
}

func selectorAndComponentModelMatches(sel relationship.SelectorItem, comp *component.ComponentDefinition) bool {
	if sel.Model == nil {
		return true
	}
	sName := sel.Model.Name
	cName := componentModelName(comp)
	if sName != "" && sName != "*" && sName != cName {
		if !matchName(cName, sName) {
			return false
		}
	}
	sRegKind := sel.Model.Registrant.Kind
	cRegKind := componentRegistrantKind(comp)
	if sRegKind != "" && sRegKind != "*" && sRegKind != cRegKind {
		return false
	}
	return true
}

func componentModelName(comp *component.ComponentDefinition) string {
	if comp == nil {
		return ""
	}
	if comp.ModelReference.Name != "" {
		return comp.ModelReference.Name
	}
	if comp.Model != nil {
		return comp.Model.Name
	}
	return ""
}

func componentRegistrantKind(comp *component.ComponentDefinition) string {
	if comp == nil {
		return ""
	}
	if comp.ModelReference.Registrant.Kind != "" {
		return comp.ModelReference.Registrant.Kind
	}
	if comp.Model != nil {
		return comp.Model.Registrant.Kind
	}
	return ""
}
