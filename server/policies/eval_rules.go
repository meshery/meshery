package policies

import (
	"encoding/json"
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

// componentDeclarationByID finds a component in the design by its ID.
func componentDeclarationByID(design *pattern.PatternFile, id string) *component.ComponentDefinition {
	for _, comp := range design.Components {
		if comp.ID.String() == id {
			return comp
		}
	}
	return nil
}

// fromComponentID returns the from component ID from a relationship definition.
func fromComponentID(rel *relationship.RelationshipDefinition) string {
	if rel == nil || rel.Selectors == nil {
		return ""
	}
	for _, ss := range *rel.Selectors {
		for _, item := range ss.Allow.From {
			if item.ID != nil && item.ID.String() != "" {
				return item.ID.String()
			}
		}
	}
	return ""
}

// toComponentID returns the to component ID from a relationship definition.
func toComponentID(rel *relationship.RelationshipDefinition) string {
	if rel == nil || rel.Selectors == nil {
		return ""
	}
	for _, ss := range *rel.Selectors {
		for _, item := range ss.Allow.To {
			if item.ID != nil && item.ID.String() != "" {
				return item.ID.String()
			}
		}
	}
	return ""
}

// fromAndToComponentsExist checks if both from and to components still exist in the design.
// It inspects all selectors and all referenced component IDs across From and To clauses
// to guarantee that no dangling component references linger in multi-component or
// multi-selector relationships.
func fromAndToComponentsExist(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) bool {
	if rel == nil || rel.Selectors == nil || len(*rel.Selectors) == 0 || design == nil {
		return false
	}

	for _, ss := range *rel.Selectors {
		if len(ss.Allow.From) == 0 || len(ss.Allow.To) == 0 {
			return false
		}
		for _, fromSel := range ss.Allow.From {
			if fromSel.ID == nil || fromSel.ID.String() == "" {
				return false
			}
			if componentDeclarationByID(design, fromSel.ID.String()) == nil {
				return false
			}
		}
		for _, toSel := range ss.Allow.To {
			if toSel.ID == nil || toSel.ID.String() == "" {
				return false
			}
			if componentDeclarationByID(design, toSel.ID.String()) == nil {
				return false
			}
		}
	}

	return true
}

// fromOrToComponentsDontExist returns true when one or both sides are missing.
func fromOrToComponentsDontExist(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) bool {
	return !fromAndToComponentsExist(rel, design)
}

// approveRelationshipsAction creates update actions to approve relationships with given statuses.
func approveRelationshipsAction(rels []*relationship.RelationshipDefinition, statuses map[string]bool, maxLimit int) []PolicyAction {
	var actions []PolicyAction
	for _, rel := range rels {
		if len(actions) >= maxLimit {
			break
		}
		if !statuses[getRelStatus(rel)] {
			continue
		}
		actions = append(actions, newUpdateRelationshipAction(rel.ID.String(), "/status", StatusApproved))
	}
	return actions
}

// approveIdentifiedRelationshipsAction approves all identified relationships (up to limit).
func approveIdentifiedRelationshipsAction(rels []*relationship.RelationshipDefinition, maxLimit int) []PolicyAction {
	return approveRelationshipsAction(rels, map[string]bool{StatusIdentified: true}, maxLimit)
}

// cleanupDeletedRelationshipsActions creates delete actions for relationships
// with status "deleted". Identification already skips a deleted pair in the
// same evaluation, so the tombstone does not need to survive into later passes.
func cleanupDeletedRelationshipsActions(rels []*relationship.RelationshipDefinition) []PolicyAction {
	var actions []PolicyAction
	for _, rel := range rels {
		if getRelStatus(rel) == StatusDeleted {
			actions = append(actions, newDeleteRelationshipAction(rel.ID.String(), rel))
		}
	}
	return actions
}

// schemaDefaultAtPath walks a component's JSON schema to return the `default`
// declared for the field at the given configuration path. Returns (nil, false)
// when the schema is missing, unparseable, or defines no default at that path.
func schemaDefaultAtPath(comp *component.ComponentDefinition, path []string) (interface{}, bool) {
	if comp == nil || comp.Component.Schema == "" {
		return nil, false
	}
	var schema map[string]interface{}
	if err := json.Unmarshal([]byte(comp.Component.Schema), &schema); err != nil {
		return nil, false
	}
	segs := path
	if len(segs) > 0 && segs[0] == "configuration" {
		segs = segs[1:]
	}
	cursor := schema
	for _, seg := range segs {
		props, ok := cursor["properties"].(map[string]interface{})
		if ok {
			if next, found := props[seg].(map[string]interface{}); found {
				cursor = next
				continue
			}
		}
		// Numeric segments index an array; descend into its item schema.
		if _, err := strconv.Atoi(seg); err == nil {
			if items, isArray := cursor["items"].(map[string]interface{}); isArray {
				cursor = items
				continue
			}
		}
		return nil, false
	}
	def, ok := cursor["default"]
	return def, ok
}

// isComponentNamePath reports whether path targets a component's own
// configuration.metadata.name identity field.
func isComponentNamePath(path []string) bool {
	return len(path) == 3 &&
		path[0] == "configuration" &&
		path[1] == "metadata" &&
		path[2] == "name"
}

// cleanupActionForPath returns the reverse patch for a mutated field on delete:
// the schema default when one is declared, otherwise a remove of the field.
func cleanupActionForPath(mutatedID string, mutatedPath []string, mutatedComp *component.ComponentDefinition) PolicyAction {
	if def, ok := schemaDefaultAtPath(mutatedComp, mutatedPath); ok {
		return newComponentUpdateAction(getComponentUpdateOp(mutatedPath), mutatedID, mutatedPath, def)
	}
	return newComponentRemoveAction(mutatedID, mutatedPath)
}

// patchMutatorsAction creates patch actions for relationships that have mutator/mutated refs.
// When the relationship is in StatusDeleted, it emits reverse patches (schema default when
// declared, otherwise remove) for fields that still hold the mutator's value, so deletion
// restores the pre-mutation state. A nested reference that already points to another
// resource is left as it is. It skips configuration.metadata.name to preserve a
// component's own identity.
func patchMutatorsAction(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) []PolicyAction {
	actions, _ := patchMutatorsActionWithHandled(rel, design)
	return actions
}

type selectorPair struct {
	fromSel relationship.SelectorItem
	toSel   relationship.SelectorItem
}

// selectorAllowPairs pairs allow.from and allow.to items positionally with 1-to-N fan-out.
func selectorAllowPairs(ss relationship.SelectorSetItem) []selectorPair {
	fromCount := len(ss.Allow.From)
	toCount := len(ss.Allow.To)
	if fromCount == 0 || toCount == 0 {
		return nil
	}
	pairCount := min(fromCount, toCount)
	if fromCount == 1 || toCount == 1 {
		pairCount = max(fromCount, toCount)
	}
	pairs := make([]selectorPair, 0, pairCount)
	for p := 0; p < pairCount; p++ {
		fromIdx := p
		if fromIdx >= fromCount {
			fromIdx = 0
		}
		toIdx := p
		if toIdx >= toCount {
			toIdx = 0
		}
		pairs = append(pairs, selectorPair{
			fromSel: ss.Allow.From[fromIdx],
			toSel:   ss.Allow.To[toIdx],
		})
	}
	return pairs
}

// patchMutatorsActionWithHandled behaves like patchMutatorsAction and also reports
// whether reverse cleanup skipped a field that still matched a mutator value: either
// configuration.metadata.name or part of a reference that points to another resource.
// Callers with a fallback path (such as EdgeBindingPolicy.SideEffects) use that flag to
// avoid running the fallback when the patch path already handled the relationship.
func patchMutatorsActionWithHandled(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) ([]PolicyAction, bool) {
	if rel.Selectors == nil {
		return nil, false
	}
	reverse := getRelStatus(rel) == StatusDeleted
	var actions []PolicyAction
	handledByPatch := false

	for _, ss := range *rel.Selectors {
		for _, pair := range selectorAllowPairs(ss) {
			fromSel := pair.fromSel
			toSel := pair.toSel
			if fromSel.RelationshipDefinitionSelectorsPatch == nil || toSel.RelationshipDefinitionSelectorsPatch == nil {
				continue
			}

			fromID := selectorItemID(fromSel)
			toID := selectorItemID(toSel)
			fromComp := componentDeclarationByID(design, fromID)
			toComp := componentDeclarationByID(design, toID)
			if fromComp == nil || toComp == nil {
				continue
			}

			allowUnsetIssuerRefKind := !reverse && getRelStatus(rel) == StatusPending
			if !matchSelectorKind(fromComp.Component.Kind, selectorItemKind(fromSel)) ||
				!matchSelectorKind(toComp.Component.Kind, selectorItemKind(toSel)) ||
				certManagerComponentsMismatch(fromComp, toComp, rel, design, allowUnsetIssuerRefKind) != noMismatch {
				continue
			}

			mutatorRefs, mutatedRefs, mutatorComp, mutatedComp := resolveMutatorMutatedRefs(fromSel.RelationshipDefinitionSelectorsPatch, toSel.RelationshipDefinitionSelectorsPatch, fromComp, toComp)
			if mutatorRefs == nil || mutatedRefs == nil {
				continue
			}

			mutatedID := toID
			if mutatedComp.ID == fromComp.ID {
				mutatedID = fromID
			}

			count := len(mutatorRefs)
			if len(mutatedRefs) < count {
				count = len(mutatedRefs)
			}

			var repointed map[string]bool
			if reverse {
				repointed = repointedReferences(mutatorRefs[:count], mutatedRefs[:count], mutatorComp, mutatedComp, design)
			}

			for i := 0; i < count; i++ {
				origMutatorPath := mutatorRefs[i]
				origMutatedPath := mutatedRefs[i]

				resolvedMutatorPaths := resolveComponentPaths(origMutatorPath, mutatorComp, design)
				resolvedMutatedPaths := resolveComponentPaths(origMutatedPath, mutatedComp, design)

				for j, mutatedPath := range resolvedMutatedPaths {
					oldValue := configurationForComponentAtPath(mutatedPath, mutatedComp, design)
					if reverse {
						// Skip cleanup for configuration.metadata.name on delete:
						// relationships typically match because both names are already
						// equal, so value equality cannot distinguish a relationship-written
						// field from the component's own identity. Forward writes are
						// intentionally left unchanged here (tracked separately in #26006 / #26007).
						if isComponentNamePath(mutatedPath) {
							// Mark the patch path as handled when the name matches a mutator
							// value so EdgeBindingPolicy.SideEffects does not fall back to
							// match-field cleanup (matching pre-change behavior where the
							// name cleanup action prevented the fallback from running).
							if matchesAnyMutatorValue(oldValue, resolvedMutatorPaths, mutatorComp, design) {
								handledByPatch = true
							}
							continue
						}
						if !matchesAnyMutatorValue(oldValue, resolvedMutatorPaths, mutatorComp, design) {
							continue
						}
						// The reference now points to another resource, so this field
						// belongs to that reference even though its value still matches.
						if key, ok := referenceKey(mutatedPath); ok && repointed[key] {
							handledByPatch = true
							continue
						}
						actions = append(actions, cleanupActionForPath(mutatedID, mutatedPath, mutatedComp))
						continue
					}
					mutatorValue := selectMutatorValue(resolvedMutatorPaths, j, len(resolvedMutatedPaths), mutatorComp, design)
					if mutatorValue == nil {
						continue
					}
					if deepEqual(mutatorValue, oldValue) {
						continue
					}
					actions = append(actions, newComponentUpdateAction(getComponentUpdateOp(mutatedPath), mutatedID, mutatedPath, mutatorValue))
				}
			}
		}
	}
	if reverse {
		actions = orderCleanupActions(actions)
	}
	return actions, handledByPatch
}

// referenceKey identifies the nested object that holds the field at path, such as
// spec.issuerRef for spec.issuerRef.name. It returns false for fields that don't
// form a reference together: fields directly under configuration, spec or metadata,
// and entries of a list.
func referenceKey(path []string) (string, bool) {
	if len(path) < 3 {
		return "", false
	}
	if len(path) == 3 && (path[1] == "spec" || path[1] == "metadata") {
		return "", false
	}
	if _, err := strconv.Atoi(path[len(path)-1]); err == nil {
		return "", false
	}
	return strings.Join(path[:len(path)-1], "\x00"), true
}

// repointedReferences returns the keys of the references in which at least one
// mutated field holds a value the mutator didn't write. Fields that are empty, an
// object or a list on either side don't count: editing a copied template, for
// example, doesn't point it to another resource.
func repointedReferences(mutatorRefs, mutatedRefs [][]string, mutatorComp, mutatedComp *component.ComponentDefinition, design *pattern.PatternFile) map[string]bool {
	repointed := make(map[string]bool)
	for i, mutatorRef := range mutatorRefs {
		mutatorPaths := resolveComponentPaths(mutatorRef, mutatorComp, design)
		hasValue := slices.ContainsFunc(mutatorPaths, func(path []string) bool {
			return isReferenceValue(configurationForComponentAtPath(path, mutatorComp, design))
		})
		if !hasValue {
			continue
		}
		for _, mutatedPath := range resolveComponentPaths(mutatedRefs[i], mutatedComp, design) {
			key, ok := referenceKey(mutatedPath)
			if !ok {
				continue
			}
			value := configurationForComponentAtPath(mutatedPath, mutatedComp, design)
			if isReferenceValue(value) && !matchesAnyMutatorValue(value, mutatorPaths, mutatorComp, design) {
				repointed[key] = true
			}
		}
	}
	return repointed
}

// isReferenceValue reports whether value can identify a resource, such as a name or kind.
func isReferenceValue(value interface{}) bool {
	switch value.(type) {
	case nil, map[string]interface{}, []interface{}:
		return false
	}
	return value != ""
}

// resolveComponentPaths resolves wildcards ("_") in a path against a component's effective data.
// For paths starting with "configuration", it navigates the component's effective configuration
// (resolving aliases against design). For other paths, it navigates the component map.
func resolveComponentPaths(path []string, comp *component.ComponentDefinition, design *pattern.PatternFile) [][]string {
	if comp == nil || len(path) == 0 {
		return [][]string{path}
	}
	if !slices.Contains(path, "_") && !slices.Contains(path, "*") {
		return [][]string{path}
	}
	if path[0] == "configuration" {
		config := getComponentConfiguration(comp, design)
		var configMap map[string]interface{}
		if config != nil {
			if m, ok := config.(map[string]interface{}); ok {
				configMap = m
			} else if m, err := toGenericMap(config); err == nil {
				configMap = m
			}
		}
		root := map[string]interface{}{
			"configuration": configMap,
		}
		return resolvePaths(path, root)
	}
	compMap, err := toGenericMap(comp)
	if err != nil {
		return [][]string{path}
	}
	return resolvePaths(path, compMap)
}

// matchesAnyMutatorValue checks whether val matches the value at any of the mutator paths,
// ensuring cleanup ownership remains valid even if target elements were moved or reordered.
func matchesAnyMutatorValue(val interface{}, mutatorPaths [][]string, comp *component.ComponentDefinition, design *pattern.PatternFile) bool {
	if val == nil {
		return false
	}
	for _, mp := range mutatorPaths {
		mVal := configurationForComponentAtPath(mp, comp, design)
		if mVal != nil && deepEqual(val, mVal) {
			return true
		}
	}
	return false
}

// selectMutatorValue stably selects a source mutator value for the target path at targetIdx,
// preventing alternating/oscillating updates when multiple source paths exist.
func selectMutatorValue(resolvedMutatorPaths [][]string, targetIdx int, targetCount int, comp *component.ComponentDefinition, design *pattern.PatternFile) interface{} {
	if len(resolvedMutatorPaths) == 0 {
		return nil
	}
	if len(resolvedMutatorPaths) == targetCount {
		return configurationForComponentAtPath(resolvedMutatorPaths[targetIdx], comp, design)
	}
	if len(resolvedMutatorPaths) == 1 {
		return configurationForComponentAtPath(resolvedMutatorPaths[0], comp, design)
	}
	srcIdx := targetIdx
	if srcIdx >= len(resolvedMutatorPaths) {
		srcIdx = 0
	}
	return configurationForComponentAtPath(resolvedMutatorPaths[srcIdx], comp, design)
}

// orderCleanupActions ensures that within any sequence of cleanup removals
// targeting the same component and parent array, actions are applied in
// descending numeric index order (e.g. index 2 before index 1 before index 0).
// This prevents earlier index removals from shifting the positions of subsequent targets.
// Non-removal actions and actions targeting different arrays maintain their relative order.
func orderCleanupActions(actions []PolicyAction) []PolicyAction {
	if len(actions) <= 1 {
		return actions
	}

	type arrayRemovalIndex struct {
		slotIndex int
		numIndex  int
		action    PolicyAction
	}

	groups := make(map[string][]arrayRemovalIndex)
	for i, a := range actions {
		if a.Op != RemoveComponentConfigurationOp || len(a.UpdatePath) == 0 {
			continue
		}
		lastSeg := a.UpdatePath[len(a.UpdatePath)-1]
		numIdx, err := strconv.Atoi(lastSeg)
		if err != nil || numIdx < 0 {
			continue
		}
		parentKey := a.ID + ":" + strings.Join(a.UpdatePath[:len(a.UpdatePath)-1], "/")
		groups[parentKey] = append(groups[parentKey], arrayRemovalIndex{
			slotIndex: i,
			numIndex:  numIdx,
			action:    a,
		})
	}

	if len(groups) == 0 {
		return actions
	}

	result := make([]PolicyAction, len(actions))
	copy(result, actions)

	for _, group := range groups {
		if len(group) <= 1 {
			continue
		}
		sort.SliceStable(group, func(i, j int) bool {
			return group[i].numIndex > group[j].numIndex
		})
		slotIndices := make([]int, len(group))
		for k, item := range group {
			slotIndices[k] = item.slotIndex
		}
		sort.Ints(slotIndices)
		for k, slot := range slotIndices {
			result[slot] = group[k].action
		}
	}

	return result
}

// selectorItemID returns the ID string from a SelectorItem, or empty if nil.
func selectorItemID(sel relationship.SelectorItem) string {
	if sel.ID == nil {
		return ""
	}
	return sel.ID.String()
}

// selectorItemKind returns the kind string from a SelectorItem, or empty if nil.
func selectorItemKind(sel relationship.SelectorItem) string {
	if sel.Kind == nil {
		return ""
	}
	return *sel.Kind
}

// configurationForComponentAtPath gets the value at a path in a component,
// handling the "configuration" prefix and alias resolution.
func configurationForComponentAtPath(path []string, comp *component.ComponentDefinition, design *pattern.PatternFile) interface{} {
	if len(path) == 0 {
		return nil
	}
	if path[0] == "configuration" {
		config := getComponentConfiguration(comp, design)
		return objectGetNested(config, popFirst(path), nil)
	}
	// For non-configuration paths, convert to map for nested access.
	compMap, err := toGenericMap(comp)
	if err != nil {
		return nil
	}
	return objectGetNested(compMap, path, nil)
}

// resolveComponentAlias checks if a component is an alias and returns the
// resolved parent component and reference path.
func resolveComponentAlias(compID string, design *pattern.PatternFile) (*component.ComponentDefinition, []string) {
	if design.Metadata == nil || design.Metadata.ResolvedAliases == nil {
		return nil, nil
	}
	alias, exists := (*design.Metadata.ResolvedAliases)[compID]
	if !exists {
		return nil, nil
	}
	parent := componentDeclarationByID(design, alias.ResolvedParentId.String())
	if parent == nil {
		return nil, nil
	}
	return parent, alias.ResolvedRefFieldPath
}

// getComponentConfiguration returns the configuration for a component,
// resolving aliases if present.
func getComponentConfiguration(comp *component.ComponentDefinition, design *pattern.PatternFile) interface{} {
	parent, refPath := resolveComponentAlias(comp.ID.String(), design)
	if parent != nil {
		parentMap, err := toGenericMap(parent)
		if err != nil {
			return nil
		}
		return objectGetNested(parentMap, refPath, nil)
	}
	return comp.Configuration
}

// sameRelationshipIdentifier checks if two relationships have the same kind/type/subType.
func sameRelationshipIdentifier(relA, relB *relationship.RelationshipDefinition) bool {
	return strings.EqualFold(string(relA.Kind), string(relB.Kind)) &&
		strings.EqualFold(relA.RelationshipType, relB.RelationshipType) &&
		strings.EqualFold(relA.SubType, relB.SubType)
}

// sameStringMatrix checks if two *[][]string values match, treating nil and empty slices equally.
func sameStringMatrix(a, b *[][]string) bool {
	var matA, matB [][]string
	if a != nil {
		matA = *a
	}
	if b != nil {
		matB = *b
	}
	if len(matA) != len(matB) {
		return false
	}
	for i := range matA {
		if len(matA[i]) != len(matB[i]) {
			return false
		}
		for j := range matA[i] {
			if matA[i][j] != matB[i][j] {
				return false
			}
		}
	}
	return true
}

// sameMatchSelectorItem checks if two MatchSelectorItem values match.
func sameMatchSelectorItem(a, b relationship.MatchSelectorItem) bool {
	if (a.ID == nil) != (b.ID == nil) {
		return false
	}
	if a.ID != nil && *a.ID != *b.ID {
		return false
	}
	return a.Kind == b.Kind &&
		sameStringMatrix(a.MutatedRef, b.MutatedRef) &&
		sameStringMatrix(a.MutatorRef, b.MutatorRef)
}

// sameMatchSelectorSlice checks if two MatchSelectorItem slices match in multiset comparison,
// treating nil and empty slices equally.
func sameMatchSelectorSlice(sliceA, sliceB *[]relationship.MatchSelectorItem) bool {
	var a, b []relationship.MatchSelectorItem
	if sliceA != nil {
		a = *sliceA
	}
	if sliceB != nil {
		b = *sliceB
	}
	if len(a) != len(b) {
		return false
	}
	used := make([]bool, len(b))
	for _, itemA := range a {
		matched := false
		for j, itemB := range b {
			if !used[j] && sameMatchSelectorItem(itemA, itemB) {
				used[j] = true
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// sameMatchSelector checks if two MatchSelector values are equivalent,
// treating nil and empty selectors equally.
func sameMatchSelector(a, b *relationship.MatchSelector) bool {
	if a == nil {
		a = &relationship.MatchSelector{}
	}
	if b == nil {
		b = &relationship.MatchSelector{}
	}
	return sameMatchSelectorSlice(a.From, b.From) &&
		sameMatchSelectorSlice(a.To, b.To) &&
		sameStringMatrix(a.Refs, b.Refs)
}

// sameRelationshipSelectorClause checks if two selector items match across component, patch, match, and strategy matrix clauses.
func sameRelationshipSelectorClause(a, b relationship.SelectorItem) bool {
	return selectorItemKind(a) == selectorItemKind(b) &&
		selectorItemID(a) == selectorItemID(b) &&
		deepEqual(a.RelationshipDefinitionSelectorsPatch, b.RelationshipDefinitionSelectorsPatch) &&
		sameMatchSelector(a.Match, b.Match) &&
		sameStringMatrix(a.MatchStrategyMatrix, b.MatchStrategyMatrix)
}

// sameSelectorSlice checks if two slices of SelectorItem match in multiset comparison.
func sameSelectorSlice(sliceA, sliceB []relationship.SelectorItem) bool {
	if len(sliceA) != len(sliceB) {
		return false
	}
	used := make([]bool, len(sliceB))
	for _, itemA := range sliceA {
		matched := false
		for j, itemB := range sliceB {
			if !used[j] && sameRelationshipSelectorClause(itemA, itemB) {
				used[j] = true
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// sameSelectorSetItem checks if two SelectorSetItem values match across both Allow and Deny clauses.
func sameSelectorSetItem(ssA, ssB relationship.SelectorSetItem) bool {
	if !sameSelectorSlice(ssA.Allow.From, ssB.Allow.From) {
		return false
	}
	if !sameSelectorSlice(ssA.Allow.To, ssB.Allow.To) {
		return false
	}
	if (ssA.Deny == nil) != (ssB.Deny == nil) {
		return false
	}
	if ssA.Deny != nil {
		if !sameSelectorSlice(ssA.Deny.From, ssB.Deny.From) {
			return false
		}
		if !sameSelectorSlice(ssA.Deny.To, ssB.Deny.To) {
			return false
		}
	}
	return true
}

// RelationshipsAreSame checks if two relationships are equivalent across their full selector sets.
func RelationshipsAreSame(relA, relB *relationship.RelationshipDefinition) bool {
	if !sameRelationshipIdentifier(relA, relB) {
		return false
	}
	if relA.Selectors == nil || relB.Selectors == nil {
		return false
	}
	if len(*relA.Selectors) != len(*relB.Selectors) {
		return false
	}

	used := make([]bool, len(*relB.Selectors))
	for _, ssA := range *relA.Selectors {
		matched := false
		for j, ssB := range *relB.Selectors {
			if !used[j] && sameSelectorSetItem(ssA, ssB) {
				used[j] = true
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// relationshipAlreadyExists checks if a relationship already exists in the design.
func relationshipAlreadyExists(design *pattern.PatternFile, rel *relationship.RelationshipDefinition) bool {
	for _, existing := range design.Relationships {
		if getRelStatus(existing) == StatusDeleted {
			continue
		}
		if RelationshipsAreSame(existing, rel) {
			return true
		}
	}
	return false
}

// deletedRelationshipCoversIdentified reports whether a relationship already
// marked deleted connects the same endpoints as a newly identified one.
// Identification runs before reverse cleanup, and relationshipAlreadyExists
// ignores deleted relationships, so without this check discovery recreates the
// edge the user just removed.
func deletedRelationshipCoversIdentified(design *pattern.PatternFile, identified *relationship.RelationshipDefinition) bool {
	if design == nil || identified == nil {
		return false
	}
	fromIDs, toIDs := relationshipEndpointIDs(identified)
	if len(fromIDs) == 0 || len(toIDs) == 0 {
		return false
	}
	for _, existing := range design.Relationships {
		if getRelStatus(existing) != StatusDeleted {
			continue
		}
		if !sameRelationshipIdentifier(existing, identified) {
			continue
		}
		existingFrom, existingTo := relationshipEndpointIDs(existing)
		if !sameStringSet(existingFrom, fromIDs) || !sameStringSet(existingTo, toIDs) {
			continue
		}
		if strings.EqualFold(string(identified.Kind), "edge") &&
			strings.EqualFold(identified.RelationshipType, "binding") &&
			!sameStringSet(relationshipBindingComponentIDs(existing, existingFrom, existingTo), relationshipBindingComponentIDs(identified, fromIDs, toIDs)) {
			continue
		}
		existingField, _, existingIsTagSet := tagSetLabelAndMembers(existing)
		identifiedField, _, identifiedIsTagSet := tagSetLabelAndMembers(identified)
		if existingIsTagSet && identifiedIsTagSet {
			if existingField != identifiedField {
				continue
			}
			if existing.ID != identified.ID {
				continue
			}
			existingValue, existingOK := tagSetSharedLabelValue(existing, design)
			identifiedValue, identifiedOK := tagSetSharedLabelValue(identified, design)
			if existingOK && identifiedOK && existingValue != identifiedValue {
				continue
			}
		}
		return true
	}
	return false
}

func relationshipBindingComponentIDs(rel *relationship.RelationshipDefinition, fromIDs, toIDs []string) []string {
	if rel == nil || rel.Selectors == nil {
		return nil
	}
	endpointIDs := make(map[string]struct{}, len(fromIDs)+len(toIDs))
	for _, id := range fromIDs {
		endpointIDs[id] = struct{}{}
	}
	for _, id := range toIDs {
		endpointIDs[id] = struct{}{}
	}

	var bindingIDs []string
	for _, ss := range *rel.Selectors {
		for _, selectors := range [][]relationship.SelectorItem{ss.Allow.From, ss.Allow.To} {
			for _, selector := range selectors {
				if selector.Match == nil {
					continue
				}
				for _, matchItems := range []*[]relationship.MatchSelectorItem{selector.Match.From, selector.Match.To} {
					if matchItems == nil {
						continue
					}
					for _, item := range *matchItems {
						if item.ID == nil || item.ID.String() == "" {
							continue
						}
						id := item.ID.String()
						if _, isEndpoint := endpointIDs[id]; !isEndpoint {
							bindingIDs = append(bindingIDs, id)
						}
					}
				}
			}
		}
	}
	return bindingIDs
}

func relationshipEndpointIDs(rel *relationship.RelationshipDefinition) (fromIDs, toIDs []string) {
	if rel == nil || rel.Selectors == nil {
		return nil, nil
	}
	for _, ss := range *rel.Selectors {
		for _, item := range ss.Allow.From {
			if id := selectorItemID(item); id != "" {
				fromIDs = append(fromIDs, id)
			}
		}
		for _, item := range ss.Allow.To {
			if id := selectorItemID(item); id != "" {
				toIDs = append(toIDs, id)
			}
		}
	}
	return fromIDs, toIDs
}

func sameStringSet(a, b []string) bool {
	values := make(map[string]struct{}, len(a))
	for _, value := range a {
		values[value] = struct{}{}
	}
	otherValues := make(map[string]struct{}, len(b))
	for _, value := range b {
		otherValues[value] = struct{}{}
	}
	if len(values) != len(otherValues) {
		return false
	}
	for value := range values {
		if _, exists := otherValues[value]; !exists {
			return false
		}
	}
	return true
}

// matchValues checks if two values match according to a strategy.
// Absent (nil) values never match, and unrecognized strategies fail closed.
func matchValues(fromValue, toValue interface{}, strategy string) bool {
	if fromValue == nil || toValue == nil {
		return false
	}
	switch strategy {
	case "equal":
		return deepEqual(fromValue, toValue)
	case "equal_as_strings":
		return fmt.Sprintf("%v", fromValue) == fmt.Sprintf("%v", toValue)
	case "to_contains_from":
		return objectSubset(toValue, fromValue)
	case "not_null":
		return true
	default:
		return false
	}
}

// matchValuesWithStrategies checks if values match all strategies.
func matchValuesWithStrategies(fromValue, toValue interface{}, strategies []string) bool {
	if fromValue == nil || toValue == nil || len(strategies) == 0 {
		return false
	}
	for _, strategy := range strategies {
		if !matchValues(fromValue, toValue, strategy) {
			return false
		}
	}
	return true
}

// objectSubset checks if fromValue is a subset of toValue (for maps and slices).
func objectSubset(toValue, fromValue interface{}) bool {
	if fromValue == nil {
		return toValue == nil
	}
	fromMap, fromOk := asStringInterfaceMap(fromValue)
	toMap, toOk := asStringInterfaceMap(toValue)
	if fromOk && toOk {
		for k, fv := range fromMap {
			tv, exists := toMap[k]
			if !exists || !objectSubset(tv, fv) {
				return false
			}
		}
		return true
	}
	return deepEqual(fromValue, toValue)
}

// buildIdentifiedRelationship builds an identified relationship declaration
// from matched component IDs, selectors, and the relationship definition.
func buildIdentifiedRelationship(
	fromSel, toSel relationship.SelectorItem,
	compFromID, compToID string,
	relDef *relationship.RelationshipDefinition,
) *relationship.RelationshipDefinition {
	newFromSel := fromSel
	fromUUID := uuid.FromStringOrNil(compFromID)
	newFromSel.ID = &fromUUID

	newToSel := toSel
	toUUID := uuid.FromStringOrNil(compToID)
	newToSel.ID = &toUUID

	selectorSet := relationship.SelectorSetItem{
		Allow: relationship.Selector{
			From: []relationship.SelectorItem{newFromSel},
			To:   []relationship.SelectorItem{newToSel},
		},
	}

	decl := deepCopyRelDef(relDef)
	selectors := relationship.SelectorSet{selectorSet}
	decl.Selectors = &selectors
	decl.ID = staticUUID(selectorSet)
	setRelStatus(decl, StatusIdentified)
	return decl
}

// stringConfigOrDefault reads an optional string configuration field and falls back
// to defaultVal when the field is absent or empty. Non-string values return false.
func stringConfigOrDefault(
	path []string,
	comp *component.ComponentDefinition,
	design *pattern.PatternFile,
	defaultVal string,
) (string, bool) {
	val := configurationForComponentAtPath(path, comp, design)
	if val == nil {
		return defaultVal, true
	}
	s, ok := val.(string)
	if !ok {
		return "", false
	}
	if s == "" {
		return defaultVal, true
	}
	return s, true
}

func isCertManagerNamespacedComponent(comp *component.ComponentDefinition) bool {
	if comp == nil {
		return false
	}
	if comp.Component.Kind == "ClusterIssuer" {
		return false
	}
	return comp.Metadata.IsNamespaced ||
		comp.Component.Kind == "Issuer" ||
		comp.Component.Kind == "Certificate" ||
		comp.Component.Kind == "Ingress"
}

func certManagerIssuerCertificatePair(compFrom, compTo *component.ComponentDefinition) (issuerComp, certComp *component.ComponentDefinition) {
	switch {
	case (compFrom.Component.Kind == "Issuer" || compFrom.Component.Kind == "ClusterIssuer") &&
		compTo.Component.Kind == "Certificate":
		return compFrom, compTo
	case (compTo.Component.Kind == "Issuer" || compTo.Component.Kind == "ClusterIssuer") &&
		compFrom.Component.Kind == "Certificate":
		return compTo, compFrom
	default:
		return nil, nil
	}
}

// certManagerComponentsMatch checks cert-manager-specific reference and namespace constraints.
func certManagerComponentsMatch(
	compFrom, compTo *component.ComponentDefinition,
	relDef *relationship.RelationshipDefinition,
	design *pattern.PatternFile,
) bool {
	return certManagerComponentsMismatch(compFrom, compTo, relDef, design, false) == noMismatch
}

func certManagerComponentsMismatch(
	compFrom, compTo *component.ComponentDefinition,
	relDef *relationship.RelationshipDefinition,
	design *pattern.PatternFile,
	allowUnsetIssuerRefKind bool,
) mismatch {
	if relDef == nil || relDef.Model.Name != "cert-manager" {
		return noMismatch
	}
	if compFrom == nil || compTo == nil {
		return kindMismatch
	}

	// Namespaced components must belong to the same namespace.
	if isCertManagerNamespacedComponent(compFrom) && isCertManagerNamespacedComponent(compTo) {
		fromNamespace, fromOK := stringConfigOrDefault(
			[]string{"configuration", "metadata", "namespace"}, compFrom, design, "default",
		)
		toNamespace, toOK := stringConfigOrDefault(
			[]string{"configuration", "metadata", "namespace"}, compTo, design, "default",
		)
		if !fromOK || !toOK {
			return invalidNamespaceMismatch
		}
		if fromNamespace != toNamespace {
			return namespaceMismatch
		}
	}

	// Validate Certificate issuer references regardless of selector direction.
	if issuerComp, certComp := certManagerIssuerCertificatePair(compFrom, compTo); issuerComp != nil && certComp != nil {
		group, groupOK := stringConfigOrDefault(
			[]string{"configuration", "spec", "issuerRef", "group"}, certComp, design, "cert-manager.io",
		)
		if !groupOK || group != "cert-manager.io" {
			return issuerRefGroupMismatch
		}

		defaultKind := "Issuer"
		if allowUnsetIssuerRefKind {
			issuerName, nameOK := stringConfigOrDefault(
				[]string{"configuration", "spec", "issuerRef", "name"}, certComp, design, "",
			)
			if nameOK && issuerName == "" {
				defaultKind = issuerComp.Component.Kind
			}
		}
		kind, kindOK := stringConfigOrDefault(
			[]string{"configuration", "spec", "issuerRef", "kind"}, certComp, design, defaultKind,
		)
		if !kindOK || kind != issuerComp.Component.Kind {
			return issuerRefKindMismatch
		}
	}

	return noMismatch
}

// certManagerRelationshipMatches verifies that every paired component tuple referenced
// by an existing cert-manager relationship still satisfies matchSelectorKind
// and certManagerComponentsMatch.
func certManagerRelationshipMatches(
	rel *relationship.RelationshipDefinition,
	design *pattern.PatternFile,
) bool {
	if rel == nil || rel.Model.Name != "cert-manager" || rel.Selectors == nil || design == nil {
		return true
	}
	for _, ss := range *rel.Selectors {
		for _, pair := range selectorAllowPairs(ss) {
			fromComp := componentDeclarationByID(design, selectorItemID(pair.fromSel))
			toComp := componentDeclarationByID(design, selectorItemID(pair.toSel))
			if fromComp == nil || toComp == nil {
				continue
			}
			if !matchSelectorKind(fromComp.Component.Kind, selectorItemKind(pair.fromSel)) ||
				!matchSelectorKind(toComp.Component.Kind, selectorItemKind(pair.toSel)) ||
				!certManagerComponentsMatch(fromComp, toComp, rel, design) {
				return false
			}
		}
	}
	return true
}

func isCertManagerIssuerRefKindPath(path []string) bool {
	return len(path) == 4 &&
		path[0] == "configuration" &&
		path[1] == "spec" &&
		path[2] == "issuerRef" &&
		path[3] == "kind"
}

func normalizeMutatedValueForMatch(
	relDef *relationship.RelationshipDefinition,
	mutatedComp *component.ComponentDefinition,
	mutatedPath []string,
	mutatedValue interface{},
) interface{} {
	if relDef != nil && relDef.Model.Name == "cert-manager" &&
		mutatedComp != nil && mutatedComp.Component.Kind == "Certificate" &&
		isCertManagerIssuerRefKindPath(mutatedPath) {
		if mutatedValue == nil || mutatedValue == "" {
			return "Issuer"
		}
	}
	return mutatedValue
}

// matchComponentPairs finds all matching component pairs for a given from/to selector pair,
// leaving out the pairs that the selector set's deny selectors exclude.
func matchComponentPairs(
	fromSel, toSel relationship.SelectorItem,
	deny *relationship.Selector,
	comps []*component.ComponentDefinition,
	relDef *relationship.RelationshipDefinition,
	design *pattern.PatternFile,
) []*relationship.RelationshipDefinition {
	var results []*relationship.RelationshipDefinition

	for _, compFrom := range comps {
		if !isRelationshipFeasible(fromSel, compFrom) {
			continue
		}
		for _, compTo := range comps {
			if compFrom.ID == compTo.ID {
				continue
			}
			if !isRelationshipFeasible(toSel, compTo) {
				continue
			}
			if pairMismatch(compFrom, compTo, fromSel, toSel, deny, relDef, design) != noMismatch {
				continue
			}
			results = append(results, buildIdentifiedRelationship(fromSel, toSel, compFrom.ID.String(), compTo.ID.String(), relDef))
		}
	}
	return results
}

// pairMismatch returns the first check that rejects a pair whose components
// each match their own selector.
func pairMismatch(
	compFrom, compTo *component.ComponentDefinition,
	fromSel, toSel relationship.SelectorItem,
	deny *relationship.Selector,
	relDef *relationship.RelationshipDefinition,
	design *pattern.PatternFile,
) mismatch {
	if isRelationshipDenied(compFrom, compTo, deny) {
		return deniedMismatch
	}
	if namespaceScoped(relDef, fromSel, toSel) && pairInDifferentNamespaces(compFrom, compTo, design) {
		return namespaceMismatch
	}
	if reason := certManagerComponentsMismatch(compFrom, compTo, relDef, design, false); reason != noMismatch {
		return reason
	}
	unmatched, ok := matchingMutators(compFrom, compTo, fromSel, toSel, relDef, design)
	switch {
	case ok:
		return noMismatch
	case unmatched < 0:
		return noRefsMismatch
	default:
		return valueMismatch
	}
}

// componentNamespace returns the configured metadata.namespace of a component.
// An alias reports the namespace of the component it resolves to.
func componentNamespace(comp *component.ComponentDefinition, design *pattern.PatternFile) string {
	if parent, _ := resolveComponentAlias(comp.ID.String(), design); parent != nil {
		comp = parent
	}
	namespace, _ := objectGetNested(comp.Configuration, []string{"metadata", "namespace"}, nil).(string)
	return namespace
}

// inDifferentNamespaces reports whether both components set a namespace and
// the namespaces differ. A component without a namespace, such as a
// cluster-scoped resource, can still relate to any namespace.
func inDifferentNamespaces(a, b *component.ComponentDefinition, design *pattern.PatternFile) bool {
	nsA := componentNamespace(a, design)
	nsB := componentNamespace(b, design)
	return nsA != "" && nsB != "" && nsA != nsB
}

// namespaceScoped reports whether a selector pair links components only within
// one namespace. Kubernetes resolves name and label references between
// namespaced resources in the namespace of the referencing resource. Other
// models (such as cert-manager, which applies its own default-namespace checks in
// certManagerComponentsMatch) are handled outside this Kubernetes check, and a
// pair that compares metadata.namespace already scopes the namespace itself.
func namespaceScoped(relDef *relationship.RelationshipDefinition, fromSel, toSel relationship.SelectorItem) bool {
	if relDef == nil {
		return false
	}
	if !strings.EqualFold(relDef.Model.Name, "kubernetes") {
		return false
	}
	for _, sel := range []relationship.SelectorItem{fromSel, toSel} {
		patch := sel.RelationshipDefinitionSelectorsPatch
		if patch == nil {
			continue
		}
		if patch.MutatorRef != nil && refsCompareNamespace(*patch.MutatorRef) {
			return false
		}
		if patch.MutatedRef != nil && refsCompareNamespace(*patch.MutatedRef) {
			return false
		}
	}
	return true
}

// identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields identifies relationships
// where components have matching values at mutator/mutated paths.
func identifyRelationshipsBasedOnMatchingMutatorAndMutatedFields(
	relDef *relationship.RelationshipDefinition,
	design *pattern.PatternFile,
) []*relationship.RelationshipDefinition {
	if relDef.Selectors == nil {
		return nil
	}
	var identified []*relationship.RelationshipDefinition

	for _, ss := range *relDef.Selectors {
		for _, fromSel := range ss.Allow.From {
			for _, toSel := range ss.Allow.To {
				matches := matchComponentPairs(fromSel, toSel, ss.Deny, design.Components, relDef, design)
				identified = append(identified, matches...)
			}
		}
	}
	return identified
}

// resolveMutatorMutatedRefs extracts mutatorRef/mutatedRef paths and the corresponding
// components from the from/to patches.
func resolveMutatorMutatedRefs(
	fromPatch, toPatch *relationship.RelationshipDefinitionSelectorsPatch,
	compFrom, compTo *component.ComponentDefinition,
) (mutatorRefs, mutatedRefs [][]string, mutatorComp, mutatedComp *component.ComponentDefinition) {
	if fromPatch.MutatorRef != nil && toPatch.MutatedRef != nil {
		return *fromPatch.MutatorRef, *toPatch.MutatedRef, compFrom, compTo
	}
	if toPatch.MutatorRef != nil && fromPatch.MutatedRef != nil {
		return *toPatch.MutatorRef, *fromPatch.MutatedRef, compTo, compFrom
	}
	return nil, nil, nil, nil
}

// refsCompareNamespace reports whether any of the refs is a component's own
// metadata.namespace.
func refsCompareNamespace(refs [][]string) bool {
	return slices.ContainsFunc(refs, func(ref []string) bool {
		return slices.Equal(ref, []string{"configuration", "metadata", "namespace"})
	})
}

// matchingMutators checks if the mutator/mutated refs of two components match.
// When they don't, unmatched is the index of the first ref pair whose values
// differ, or -1 if the selectors declare no refs to compare.
func matchingMutators(
	compFrom, compTo *component.ComponentDefinition,
	fromClause, toClause relationship.SelectorItem,
	relDef *relationship.RelationshipDefinition,
	design *pattern.PatternFile,
) (unmatched int, ok bool) {
	if fromClause.RelationshipDefinitionSelectorsPatch == nil || toClause.RelationshipDefinitionSelectorsPatch == nil {
		return -1, false
	}

	mutatorRefs, mutatedRefs, mutatorComp, mutatedComp := resolveMutatorMutatedRefs(fromClause.RelationshipDefinitionSelectorsPatch, toClause.RelationshipDefinitionSelectorsPatch, compFrom, compTo)
	if mutatorRefs == nil || mutatedRefs == nil {
		return -1, false
	}

	count := len(mutatorRefs)
	if len(mutatedRefs) < count {
		count = len(mutatedRefs)
	}
	if count == 0 {
		return -1, false
	}

	strategies := getMatchStrategyForSelector(fromClause)

	for i := 0; i < count; i++ {
		origMutatorPath := mutatorRefs[i]
		origMutatedPath := mutatedRefs[i]

		resolvedMutatorPaths := resolveComponentPaths(origMutatorPath, mutatorComp, design)
		resolvedMutatedPaths := resolveComponentPaths(origMutatedPath, mutatedComp, design)

		strategy := getStrategyForValueAt(strategies, i)

		matchedAny := false
		for _, mutatorPath := range resolvedMutatorPaths {
			for _, mutatedPath := range resolvedMutatedPaths {
				mutatorValue := configurationForComponentAtPath(mutatorPath, mutatorComp, design)
				mutatedValue := normalizeMutatedValueForMatch(
					relDef,
					mutatedComp,
					mutatedPath,
					configurationForComponentAtPath(mutatedPath, mutatedComp, design),
				)
				if mutatorValue == nil || mutatedValue == nil {
					continue
				}
				if matchValuesWithStrategies(mutatorValue, mutatedValue, strategy) {
					matchedAny = true
					break
				}
			}
			if matchedAny {
				break
			}
		}
		if !matchedAny {
			return i, false
		}
	}
	return -1, true
}

// getMatchStrategyForSelector returns the match strategy matrix from a selector item.
func getMatchStrategyForSelector(sel relationship.SelectorItem) [][]string {
	if sel.MatchStrategyMatrix == nil {
		return nil
	}
	return *sel.MatchStrategyMatrix
}

// getStrategyForValueAt returns the match strategy for a specific index.
func getStrategyForValueAt(strategies [][]string, index int) []string {
	if index < len(strategies) && strategies[index] != nil {
		return strategies[index]
	}
	return []string{"equal"}
}

// findRelationshipByID finds a relationship in the design by its ID.
func findRelationshipByID(design *pattern.PatternFile, id string) *relationship.RelationshipDefinition {
	for _, rel := range design.Relationships {
		if rel.ID.String() == id {
			return rel
		}
	}
	return nil
}
