package policies

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// identifyInventoryAdditions emits add_component actions for inventory
// parents the relationship implies but the design lacks. For example, it
// creates a Namespace when the design contains a Pod referencing one by
// metadata.namespace but no such Namespace component exists.
//
// Fires only on hierarchical/parent/inventory relationships; everything
// else returns no actions.
func identifyInventoryAdditions(
	design *pattern.PatternFile,
	relsInScope []*relationship.RelationshipDefinition,
) []PolicyAction {
	if design == nil {
		return nil
	}
	var actions []PolicyAction
	// Shared across relationships: the registry ships one Namespace
	// inventory relationship per kubernetes model version, and several
	// children usually reference the same parent.
	emitted := map[string]bool{}
	for _, rel := range relsInScope {
		if !isHierarchicalParentInventory(rel) {
			continue
		}
		actions = append(actions, identifyInventoryAdditionsForRel(rel, design, emitted)...)
	}
	return actions
}

func isHierarchicalParentInventory(rel *relationship.RelationshipDefinition) bool {
	if rel == nil {
		return false
	}
	return strings.EqualFold(string(rel.Kind), "hierarchical") &&
		strings.EqualFold(rel.RelationshipType, "parent") &&
		strings.EqualFold(rel.SubType, "inventory")
}

// identifyInventoryAdditionsForRel handles one relationship: split the
// from/to selectors into mutated/mutator pools, find existing components
// matching the mutated selectors, and for each (mutated component, mutator
// selector) pair that selectorsForNamedParent keeps, emit a new component
// unless one already exists with matching mutatorRef values or an equivalent
// candidate is already in emitted.
func identifyInventoryAdditionsForRel(
	rel *relationship.RelationshipDefinition,
	design *pattern.PatternFile,
	emitted map[string]bool,
) []PolicyAction {
	if rel.Selectors == nil {
		return nil
	}
	var out []PolicyAction

	for _, ss := range *rel.Selectors {
		mutatedSels, mutatorSels := partitionByPatchRole(ss)

		for _, mutatedSel := range mutatedSels {
			mutatedRefs := *mutatedSel.RelationshipDefinitionSelectorsPatch.MutatedRef
			for _, mutatedComp := range design.Components {
				if mutatedComp == nil {
					continue
				}
				if !selectorAndComponentKindMatches(mutatedSel, mutatedComp) {
					continue
				}
				values, ok := extractValuesAtPaths(mutatedComp, mutatedRefs, design)
				if !ok {
					continue
				}

				for _, mutatorSel := range selectorsForNamedParent(design, rel, mutatedComp, mutatorSels, values) {
					mutatorRefs := *mutatorSel.RelationshipDefinitionSelectorsPatch.MutatorRef
					if existsMatchingMutatorComponent(design, mutatorSel, mutatorRefs, values) {
						continue
					}
					candidate := buildInventoryParentCandidate(mutatorSel, mutatorRefs, values)
					if candidate == nil {
						continue
					}
					// Check feasibility against the relationship as a whole, using
					// the existing helper, so cross-model relationships
					// (azure EventSubscription→azure-storage StorageAccount) are
					// treated identically here.
					if feasibleRelationshipSelectorBetween(mutatedComp, candidate, rel) == nil {
						continue
					}
					key := inventoryCandidateKey(candidate)
					if emitted[key] {
						continue
					}
					emitted[key] = true
					out = append(out, newAddComponentAction(candidate))
				}
			}
		}
	}
	return out
}

// selectorsForNamedParent narrows the mutator selectors to those that can stand
// for the parent a child names by kind. Selectors that don't read
// component.kind are returned unchanged.
//
// A candidate's kind comes from its selector, so a selector of another kind can
// never satisfy the reference: its candidate would not match on the next
// evaluation, and another one would be added every time. When a matching parent
// already exists under any of the selectors, or the kind exists in several
// models and the reference doesn't say which, no parent is added.
func selectorsForNamedParent(
	design *pattern.PatternFile,
	rel *relationship.RelationshipDefinition,
	mutatedComp *component.ComponentDefinition,
	mutatorSels []relationship.SelectorItem,
	values []interface{},
) []relationship.SelectorItem {
	var selected, named []relationship.SelectorItem
	models := map[string]bool{}
	parentExists := false
	for _, sel := range mutatorSels {
		refs := *sel.RelationshipDefinitionSelectorsPatch.MutatorRef
		kindRef := slices.IndexFunc(refs, func(path []string) bool {
			return slices.Equal(path, []string{"component", "kind"})
		})
		if kindRef < 0 {
			selected = append(selected, sel)
			continue
		}
		if kindRef >= len(values) || !jsonValuesEqual(values[kindRef], selectorItemKind(sel)) {
			continue
		}
		// An empty name doesn't name a parent, so it must not add one.
		if slices.Contains(values, interface{}("")) {
			continue
		}
		// A parent the relationship denies is not a choice, so it must not make
		// the reference look ambiguous.
		candidate := buildInventoryParentCandidate(sel, refs, values)
		if candidate == nil || feasibleRelationshipSelectorBetween(mutatedComp, candidate, rel) == nil {
			continue
		}
		named = append(named, sel)
		if sel.Model != nil {
			models[sel.Model.Name] = true
		}
		parentExists = parentExists || existsMatchingMutatorComponent(design, sel, refs, values)
	}
	if parentExists || len(models) > 1 {
		return selected
	}
	return append(selected, named...)
}

// partitionByPatchRole walks both allow.from and allow.to and returns
// selectors with mutatedRef separately from those with mutatorRef.
func partitionByPatchRole(ss relationship.SelectorSetItem) (mutated, mutator []relationship.SelectorItem) {
	classify := func(s relationship.SelectorItem) {
		if s.RelationshipDefinitionSelectorsPatch == nil {
			return
		}
		if s.RelationshipDefinitionSelectorsPatch.MutatedRef != nil &&
			len(*s.RelationshipDefinitionSelectorsPatch.MutatedRef) > 0 {
			mutated = append(mutated, s)
		}
		if s.RelationshipDefinitionSelectorsPatch.MutatorRef != nil &&
			len(*s.RelationshipDefinitionSelectorsPatch.MutatorRef) > 0 {
			mutator = append(mutator, s)
		}
	}
	for _, s := range ss.Allow.From {
		classify(s)
	}
	for _, s := range ss.Allow.To {
		classify(s)
	}
	return mutated, mutator
}

// extractValuesAtPaths returns one value per path; a path that resolves to
// nil disqualifies the whole list.
func extractValuesAtPaths(
	comp *component.ComponentDefinition,
	paths [][]string,
	design *pattern.PatternFile,
) ([]interface{}, bool) {
	if len(paths) == 0 {
		return nil, false
	}
	values := make([]interface{}, 0, len(paths))
	for _, p := range paths {
		v := configurationForComponentAtPath(p, comp, design)
		if v == nil {
			return nil, false
		}
		values = append(values, v)
	}
	return values, true
}

// existsMatchingMutatorComponent answers "is there already a parent in the
// design with values at mutatorRef matching the mutated child's values?" If
// yes, no add_component action is emitted — duplicates aren't wanted.
func existsMatchingMutatorComponent(
	design *pattern.PatternFile,
	mutatorSel relationship.SelectorItem,
	mutatorRefs [][]string,
	mutatedValues []interface{},
) bool {
	for _, comp := range design.Components {
		if comp == nil {
			continue
		}
		if !selectorAndComponentKindMatches(mutatorSel, comp) {
			continue
		}
		existing, ok := extractValuesAtPaths(comp, mutatorRefs, design)
		if !ok {
			continue
		}
		if equalValueLists(mutatedValues, existing) {
			return true
		}
	}
	return false
}

// equalValueLists compares two value lists element-wise via JSON
// equality. Mutated/mutator pairs are 1:1 in current relationship JSONs, so
// element-wise is sufficient and avoids a quadratic permutation match.
func equalValueLists(a, b []interface{}) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !jsonValuesEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

// jsonValuesEqual compares two configuration values using their JSON
// serialization, so that strings, numbers and nested maps compare by value.
func jsonValuesEqual(a, b interface{}) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	aBytes, err := json.Marshal(a)
	if err != nil {
		return false
	}
	bBytes, err := json.Marshal(b)
	if err != nil {
		return false
	}
	return string(aBytes) == string(bBytes)
}

// inventoryCandidateKey identifies a candidate parent by what it is rather
// than by its ID, which buildInventoryParentCandidate generates fresh for
// every candidate. The key is the candidate's kind, its full ModelReference
// (name, version and the rest of the reference, as the to-side selector
// supplied it), displayName and configuration.
//
// The configuration is part of the key so parents that differ in a
// configuration patch (e.g. metadata.namespace) stay distinct. The full
// ModelReference is part of the key so a to-side selector that pins a
// distinct model version yields a distinct parent; the relationship's own
// model version is deliberately not part of the key, which is what lets
// the registry's one-Namespace-relationship-per-kubernetes-version copies
// collapse onto a single add_component action.
func inventoryCandidateKey(candidate *component.ComponentDefinition) string {
	content := struct {
		Kind          string                      `json:"kind"`
		Model         modelv1beta1.ModelReference `json:"model"`
		DisplayName   string                      `json:"displayName"`
		Configuration map[string]interface{}      `json:"configuration"`
	}{
		Kind:          candidate.Component.Kind,
		Model:         candidate.ModelReference,
		DisplayName:   string(candidate.DisplayName),
		Configuration: candidate.Configuration,
	}
	key, err := json.Marshal(content)
	if err != nil {
		// Configuration values come from JSON-decoded design content, so
		// marshaling only fails on values JSON cannot represent (e.g. NaN).
		// fmt's textual form is also deterministic (map keys print in
		// sorted order), so distinct candidates keep distinct keys and
		// identical ones still collapse.
		return fmt.Sprintf("%v|%#v|%v|%#v",
			candidate.Component.Kind, candidate.ModelReference, candidate.DisplayName, candidate.Configuration)
	}
	return string(key)
}

// buildInventoryParentCandidate constructs the new component that would be
// added to the design.
//
// The candidate's model comes from the mutator selector (the to-side of an
// inventory relationship), which is always concrete in shipped relationship
// JSONs. The candidate's displayName / configuration is populated by
// applying mutator-path patches: typically mutatorRef=[["displayName"]]
// pairs with mutatedValues=["default"] to produce DisplayName="default".
func buildInventoryParentCandidate(
	mutatorSel relationship.SelectorItem,
	mutatorRefs [][]string,
	mutatedValues []interface{},
) *component.ComponentDefinition {
	kind := selectorItemKind(mutatorSel)
	if kind == "" {
		return nil
	}
	id, err := uuid.NewV4()
	if err != nil {
		return nil
	}

	candidate := &component.ComponentDefinition{
		ID:        id,
		Component: component.Component{Kind: kind},
	}

	// Populate both Model and ModelReference. Callers downstream of this
	// (registry hydration in
	// policy_relationship_handler.processEvaluationResponse) read .Model
	// first and fall back to .ModelReference; populating both also keeps the
	// candidate consistent with engine.go's pre-evaluation normalization
	// invariant.
	if mutatorSel.Model != nil {
		candidate.ModelReference = *mutatorSel.Model
		candidate.Model = &modelv1beta1.ModelDefinition{
			Name:        mutatorSel.Model.Name,
			Version:     mutatorSel.Model.Version,
			DisplayName: mutatorSel.Model.DisplayName,
			Model:       mutatorSel.Model.Model,
		}
	}

	// Apply mutator-path patches (e.g. mutatorRef[i]=["displayName"] with
	// mutatedValues[i]="default" → DisplayName="default"). Inventory
	// relationship JSONs in tree today use only top-level paths and
	// configuration.* paths; cover both shapes.
	count := len(mutatorRefs)
	if len(mutatedValues) < count {
		count = len(mutatedValues)
	}
	for i := 0; i < count; i++ {
		applyPathToCandidate(candidate, mutatorRefs[i], mutatedValues[i])
	}

	return candidate
}

// applyPathToCandidate writes value at path on the candidate. Supports the
// two path shapes inventory relationship JSONs actually emit today:
// top-level [displayName] and configuration.<...>. Anything else is
// dropped silently.
func applyPathToCandidate(comp *component.ComponentDefinition, path []string, value interface{}) {
	if len(path) == 0 {
		return
	}
	if len(path) == 1 && path[0] == "displayName" {
		if s, ok := value.(string); ok {
			comp.DisplayName = s
		}
		return
	}
	if path[0] == "configuration" {
		if comp.Configuration == nil {
			comp.Configuration = map[string]interface{}{}
		}
		setNestedConfigValue(comp.Configuration, path[1:], cloneConfigValue(value))
	}
}

func cloneConfigValue(v interface{}) interface{} {
	switch val := v.(type) {
	case map[string]interface{}:
		cp := make(map[string]interface{}, len(val))
		for k, item := range val {
			cp[k] = cloneConfigValue(item)
		}
		return cp
	case []interface{}:
		cp := make([]interface{}, len(val))
		for i, item := range val {
			cp[i] = cloneConfigValue(item)
		}
		return cp
	default:
		return v
	}
}

func setNestedConfigValue(m map[string]interface{}, path []string, value interface{}) {
	if len(path) == 0 {
		return
	}
	if len(path) == 1 {
		m[path[0]] = value
		return
	}
	next, ok := m[path[0]].(map[string]interface{})
	if !ok {
		next = map[string]interface{}{}
		m[path[0]] = next
	}
	setNestedConfigValue(next, path[1:], value)
}
