package policies

import (
	"regexp/syntax"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// EdgeBindingPolicy handles edge binding relationships (3-party: from, binding, to).
type EdgeBindingPolicy struct{}

func (p *EdgeBindingPolicy) Identifier() string {
	return "edge_binding"
}

func (p *EdgeBindingPolicy) IsImplicatedBy(rel *relationship.RelationshipDefinition) bool {
	return strings.EqualFold(string(rel.Kind), "edge") &&
		strings.EqualFold(rel.RelationshipType, "binding")
}

func (p *EdgeBindingPolicy) IsInvalid(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) bool {
	return fromOrToComponentsDontExist(rel, design) || bindingHasCrossNamespacePair(rel, design)
}

func (p *EdgeBindingPolicy) AlreadyExists(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) bool {
	return relationshipAlreadyExists(design, rel)
}

func (p *EdgeBindingPolicy) IdentifyRelationship(relDef *relationship.RelationshipDefinition, design *pattern.PatternFile) []*relationship.RelationshipDefinition {
	return identifyBindingRelationships(relDef, design)
}

func (p *EdgeBindingPolicy) SideEffects(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) []PolicyAction {
	if bindingHasCrossNamespacePair(rel, design) {
		return nil
	}
	actions, handledByPatch := patchMutatorsActionWithHandled(rel, design)
	if len(actions) > 0 || handledByPatch {
		return actions
	}
	return patchBindingMatchFields(rel, design)
}

// patchBindingMatchFields patches the binding component's configuration
// using values from the match fields of the binding relationship selectors.
// When the relationship is in StatusDeleted, it emits reverse patches (schema
// default when declared, otherwise remove) so deletion restores the
// pre-mutation state. It skips configuration.metadata.name to preserve a
// component's own identity.
func patchBindingMatchFields(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) []PolicyAction {
	if rel.Selectors == nil {
		return nil
	}
	reverse := getRelStatus(rel) == StatusDeleted
	var actions []PolicyAction

	for _, ss := range *rel.Selectors {
		for _, selArr := range [][]relationship.SelectorItem{ss.Allow.From, ss.Allow.To} {
			for _, sel := range selArr {
				if sel.Match == nil {
					continue
				}
				compID := selectorItemID(sel)
				comp := componentDeclarationByID(design, compID)
				if comp == nil {
					continue
				}

				actions = append(actions, patchBindingMatchFieldsForSelector(sel.Match, comp, design, reverse)...)
			}
		}
	}
	return actions
}

// patchBindingMatchFieldsForSelector processes match fields for a single selector.
// If reverse is true, emits cleanup patches (schema default or remove) for fields
// that still hold the mutator's value. It skips configuration.metadata.name to
// preserve a component's own identity.
func patchBindingMatchFieldsForSelector(match *relationship.MatchSelector, _ *component.ComponentDefinition, design *pattern.PatternFile, reverse bool) []PolicyAction {
	var actions []PolicyAction

	type matchSide struct {
		self  *[]relationship.MatchSelectorItem
		other *[]relationship.MatchSelectorItem
	}
	sides := []matchSide{
		{match.From, match.To},
		{match.To, match.From},
	}
	for _, ms := range sides {
		if ms.self == nil || ms.other == nil || len(*ms.self) == 0 || len(*ms.other) == 0 {
			continue
		}
		selfLen := len(*ms.self)
		otherLen := len(*ms.other)
		pairCount := max(selfLen, otherLen)
		if selfLen > 1 && otherLen > 1 {
			pairCount = min(selfLen, otherLen)
		}
		for p := 0; p < pairCount; p++ {
			selfIdx := p
			if selfIdx >= selfLen {
				selfIdx = 0
			}
			otherIdx := p
			if otherIdx >= otherLen {
				otherIdx = 0
			}
			mSel := (*ms.self)[selfIdx]
			if mSel.MutatorRef == nil {
				continue
			}
			matchComp := findMatchSelectorComponent(mSel, design)
			if matchComp == nil {
				continue
			}

			otherSel := (*ms.other)[otherIdx]
			if otherSel.MutatedRef == nil {
				continue
			}
			otherComp := findMatchSelectorComponent(otherSel, design)
			if otherComp == nil {
				continue
			}

			count := min(len(*mSel.MutatorRef), len(*otherSel.MutatedRef))
			pairedTargets := pairedWildcardTargets(*mSel.MutatorRef, *otherSel.MutatedRef, count, matchComp, otherComp, design, reverse)

			for i := range count {
				origMutatorPath := (*mSel.MutatorRef)[i]
				origMutatedPath := (*otherSel.MutatedRef)[i]

				resolvedMutatorPaths := resolveComponentPaths(origMutatorPath, matchComp, design)
				resolvedMutatedPaths := resolveComponentPaths(origMutatedPath, otherComp, design)
				if targets, ok := pairedTargets[i]; ok {
					w := slices.Index(origMutatedPath, "_")
					resolvedMutatedPaths = make([][]string, 0, len(targets))
					for _, idx := range targets {
						p := make([]string, len(origMutatedPath))
						copy(p, origMutatedPath)
						p[w] = strconv.Itoa(idx)
						resolvedMutatedPaths = append(resolvedMutatedPaths, p)
					}
				}

				for j, mutatedPath := range resolvedMutatedPaths {
					oldValue := configurationForComponentAtPath(mutatedPath, otherComp, design)

					if reverse {
						// Skip cleanup for configuration.metadata.name on delete, matching
						// patchMutatorsAction so binding fallback cleanup cannot remove a
						// component's own identity. Forward writes are left unchanged here
						// (tracked separately in #26006 / #26007).
						if isComponentNamePath(mutatedPath) {
							continue
						}
						if !matchesAnyMutatorValue(oldValue, resolvedMutatorPaths, matchComp, design) {
							raw := selectMutatorValue(resolvedMutatorPaths, j, len(resolvedMutatedPaths), matchComp, design)
							defNS := defaultServiceAccountSourceNS(raw, matchComp, origMutatorPath)
							if deepEqual(raw, defNS) || oldValue == nil {
								continue
							}
							cmpOld := oldValue
							if len(mutatedPath) == 4 && mutatedPath[0] == "configuration" && mutatedPath[1] == "subjects" && mutatedPath[3] == "namespace" {
								idx, err := strconv.Atoi(mutatedPath[2])
								if err != nil {
									continue
								}
								cmpOld = legacyRoleBindingSubjectNS(oldValue, otherComp, mutatedPath, idx, design)
							}
							if !deepEqual(cmpOld, defNS) {
								continue
							}
						}
						actions = append(actions, cleanupActionForPath(otherComp.ID.String(), mutatedPath, otherComp))
						continue
					}
					mutatorValue := defaultServiceAccountSourceNS(selectMutatorValue(resolvedMutatorPaths, j, len(resolvedMutatedPaths), matchComp, design), matchComp, origMutatorPath)
					if mutatorValue == nil {
						continue
					}
					if deepEqual(mutatorValue, oldValue) {
						continue
					}
					actions = append(actions, newComponentUpdateAction(getComponentUpdateOp(mutatedPath), otherComp.ID.String(), mutatedPath, mutatorValue))
				}
			}
		}
	}
	if reverse {
		actions = orderCleanupActions(actions)
	}
	return actions
}

func pairedWildcardGroups(mutatedRefs [][]string, count int) map[string][]int {
	groups := map[string][]int{}
	for i := range count {
		if w := slices.Index(mutatedRefs[i], "_"); w > 0 {
			key := strings.Join(mutatedRefs[i][:w], "\x00")
			groups[key] = append(groups[key], i)
		}
	}
	for k, g := range groups {
		if len(g) < 2 {
			delete(groups, k)
		}
	}
	return groups
}

// defaultServiceAccountSourceNS returns "default" when a ServiceAccount
// mutator omits or blanks configuration.metadata.namespace.
func defaultServiceAccountSourceNS(raw interface{}, comp *component.ComponentDefinition, path []string) interface{} {
	if raw != nil && raw != "" {
		return raw
	}
	if comp == nil {
		return raw
	}
	if comp.Component.Kind == "ServiceAccount" && len(path) == 3 &&
		path[0] == "configuration" && path[1] == "metadata" && path[2] == "namespace" {
		return "default"
	}
	return raw
}

// legacyRoleBindingSubjectNS returns raw when present and non-empty, or the
// RoleBinding's namespace when a ServiceAccount subject omits or blanks
// subjects[idx].namespace. Other kinds and paths are returned unchanged.
func legacyRoleBindingSubjectNS(raw interface{}, otherComp *component.ComponentDefinition, elem []string, idx int, design *pattern.PatternFile) interface{} {
	if raw != nil && raw != "" {
		return raw
	}
	if otherComp == nil {
		return raw
	}
	if otherComp.Component.Kind != "RoleBinding" || len(elem) != 4 ||
		elem[0] != "configuration" || elem[1] != "subjects" || elem[3] != "namespace" {
		return raw
	}
	kind := configurationForComponentAtPath([]string{"configuration", "subjects", strconv.Itoa(idx), "kind"}, otherComp, design)
	if kind != "ServiceAccount" {
		return raw
	}
	if ns, ok := configurationForComponentAtPath([]string{"configuration", "metadata", "namespace"}, otherComp, design).(string); ok && ns != "" {
		return ns
	}
	return "default"
}

// pairedWildcardTargets scopes mutatedRef paths that share the same "_" array
// prefix (such as subjects._.kind and subjects._.name) to matching element
// indices instead of expanding each field independently across every entry.
func pairedWildcardTargets(mutatorRefs, mutatedRefs [][]string, count int, matchComp, otherComp *component.ComponentDefinition, design *pattern.PatternFile, reverse bool) map[int][]int {
	groups := pairedWildcardGroups(mutatedRefs, count)
	out := map[int][]int{}
	for _, group := range groups {
		w := slices.Index(mutatedRefs[group[0]], "_")
		prefix := mutatedRefs[group[0]][:w]
		arr, _ := configurationForComponentAtPath(prefix, otherComp, design).([]interface{})
		if len(arr) == 0 {
			var targets []int
			if !reverse {
				targets = []int{0}
			}
			for _, i := range group {
				out[i] = targets
			}
			continue
		}
		wants := make(map[int][]interface{}, len(group))
		tupleCount := 1
		for gi, i := range group {
			mps := resolveComponentPaths(mutatorRefs[i], matchComp, design)
			if reverse {
				vals := make([]interface{}, 0, len(mps))
				for _, mp := range mps {
					vals = append(vals, defaultServiceAccountSourceNS(configurationForComponentAtPath(mp, matchComp, design), matchComp, mp))
				}
				if len(vals) == 0 {
					vals = []interface{}{defaultServiceAccountSourceNS(nil, matchComp, mutatorRefs[i])}
				}
				wants[i] = vals
				if gi == 0 || len(vals) < tupleCount {
					tupleCount = len(vals)
				}
			} else {
				v := defaultServiceAccountSourceNS(selectMutatorValue(mps, 0, 1, matchComp, design), matchComp, mutatorRefs[i])
				wants[i] = []interface{}{v}
			}
		}
		elemPath := func(idx, i int) []string {
			p := make([]string, len(mutatedRefs[i]))
			copy(p, mutatedRefs[i])
			p[w] = strconv.Itoa(idx)
			return p
		}
		var matched []int
		partialIdx, emptyIdx := -1, -1
		for idx := range arr {
			allCompat, allNil := true, true
			cmpVals := make(map[int]interface{}, len(group))
			for _, i := range group {
				ep := elemPath(idx, i)
				got := configurationForComponentAtPath(ep, otherComp, design)
				if got != nil {
					allNil = false
				}
				cmpGot := legacyRoleBindingSubjectNS(got, otherComp, ep, idx, design)
				cmpVals[i] = cmpGot
				if !reverse && wants[i][0] != nil && cmpGot != nil && cmpGot != "" && !deepEqual(wants[i][0], cmpGot) {
					allCompat = false
				}
			}
			isMatch := false
			for k := range tupleCount {
				ok := true
				for _, i := range group {
					if !deepEqual(wants[i][k], cmpVals[i]) {
						ok = false
						break
					}
				}
				if ok {
					isMatch = true
					break
				}
			}
			if isMatch {
				matched = append(matched, idx)
			}
			if allNil && emptyIdx == -1 {
				emptyIdx = idx
			} else if !allNil && allCompat && partialIdx == -1 {
				partialIdx = idx
			}
		}
		var targets []int
		switch {
		case reverse || len(matched) > 0:
			targets = matched
		case partialIdx >= 0:
			targets = []int{partialIdx}
		case emptyIdx >= 0:
			targets = []int{emptyIdx}
		default:
			targets = []int{len(arr)}
		}
		for _, i := range group {
			out[i] = targets
		}
	}
	return out
}

// findMatchSelectorComponent finds the component referenced by a MatchSelectorItem.
func findMatchSelectorComponent(mSel relationship.MatchSelectorItem, design *pattern.PatternFile) *component.ComponentDefinition {
	if mSel.ID == nil {
		return nil
	}
	return componentDeclarationByID(design, mSel.ID.String())
}

// identifyBindingRelationships identifies 3-party binding relationships.
// A candidate only takes part when its kind and model both match the
// selector, checked with bindingSelectorFeasible (anchored kind matching plus
// isRelationshipFeasible for model scoping). Matching by kind alone bound a
// foreign model component as if it belonged to the selector model.
func identifyBindingRelationships(relDef *relationship.RelationshipDefinition, design *pattern.PatternFile) []*relationship.RelationshipDefinition {
	if relDef.Selectors == nil {
		return nil
	}
	var identified []*relationship.RelationshipDefinition
	// The same triple can be reached through more than one selector for a
	// kind. Its generated ID is derived from the triple, so keep one copy.
	seen := make(map[uuid.UUID]bool)

	// Every component takes part in O(N) candidate pairs below. Share its
	// generic-map form across all of them instead of re-encoding it per pair.
	maps := componentMapCache{}

	for _, ss := range *relDef.Selectors {
		bindingKinds := collectBindingKindsTyped(ss.Allow.From, ss.Allow.To)

		fromComps := filterComponentsBySelectorsTyped(design.Components, ss.Allow.From)
		toComps := filterComponentsBySelectorsTyped(design.Components, ss.Allow.To)

		// Iterate kinds in sorted order so identification output (and thus
		// generated relationship IDs) does not depend on map iteration randomness.
		sortedBindingKinds := make([]string, 0, len(bindingKinds))
		for k := range bindingKinds {
			sortedBindingKinds = append(sortedBindingKinds, k)
		}
		sort.Strings(sortedBindingKinds)
		for _, bindingKind := range sortedBindingKinds {
			bindingDecls := filterComponentsByKindTyped(design.Components, bindingKind)
			if len(bindingDecls) == 0 {
				continue
			}

			// Precompute, per bindingDecl, the toDecls whose (kind, mutated value)
			// validate against this binding. Each (bindingDecl, toDecl) pair is
			// checked exactly once here instead of once per matching fromDecl in
			// the loop below, which drops the dominating O(N³) work to O(N²).
			// Lists are appended in design order so output stays deterministic.
			type toMatch struct {
				decl *component.ComponentDefinition
				sel  relationship.SelectorItem
			}
			validToDecls := make(map[uuid.UUID][]toMatch, len(bindingDecls))
			for _, bindingDecl := range bindingDecls {
				for _, toDecl := range toComps {
					if toDecl.ID == bindingDecl.ID {
						continue
					}
					for _, toSel := range ss.Allow.To {
						if !bindingSelectorFeasible(toSel, toDecl) {
							continue
						}
						if !selectorMatchesBindingKind(toSel, ss.Allow.From, bindingDecl.Component.Kind) {
							continue
						}
						if bindingPairMismatch(relDef, toSel, bindingDecl, toDecl, design, maps) != noMismatch {
							continue
						}
						validToDecls[bindingDecl.ID] = append(validToDecls[bindingDecl.ID], toMatch{decl: toDecl, sel: toSel})
					}
				}
			}

			for _, fromDecl := range fromComps {
				for _, fromSel := range ss.Allow.From {
					if !bindingSelectorFeasible(fromSel, fromDecl) {
						continue
					}
					for _, bindingDecl := range bindingDecls {
						if fromDecl.ID == bindingDecl.ID {
							continue
						}
						// When a from selector names a concrete binding kind in
						// its match fields, pair it only with a matching
						// binding kind; otherwise fall back to kinds named by
						// the to selectors. Check the concrete binding kind,
						// not the collected pattern, so mixed exact and pattern
						// selectors pair with the same binding component.
						if !selectorMatchesBindingKind(fromSel, ss.Allow.To, bindingDecl.Component.Kind) {
							continue
						}
						if bindingPairMismatch(relDef, fromSel, fromDecl, bindingDecl, design, maps) != noMismatch {
							continue
						}

						for _, tm := range validToDecls[bindingDecl.ID] {
							toDecl, toSel := tm.decl, tm.sel

							if !bindingComponentModelFeasible(bindingDecl, fromSel, toSel) {
								continue
							}

							if ss.Deny != nil && isRelationshipDenied(fromDecl, toDecl, ss.Deny) {
								continue
							}

							newFromSel := patchBindingSelectorIDsTyped(&fromSel, fromDecl.ID.String(), bindingDecl.ID.String())
							newFromSel.ID = &fromDecl.ID

							newToSel := patchBindingSelectorIDsTyped(&toSel, bindingDecl.ID.String(), toDecl.ID.String())
							newToSel.ID = &toDecl.ID

							selectorSetItem := relationship.SelectorSetItem{
								Allow: relationship.Selector{
									From: []relationship.SelectorItem{newFromSel},
									To:   []relationship.SelectorItem{newToSel},
								},
							}

							seed := map[string]any{
								"from":    fromDecl.ID.String(),
								"binding": bindingDecl.ID.String(),
								"to":      toDecl.ID.String(),
								"relId":   relDef.ID.String(),
							}

							id := staticUUID(seed)
							if seen[id] {
								continue
							}
							seen[id] = true

							// Selectors are replaced below, so leave them out of the copy.
							template := *relDef
							template.Selectors = nil
							decl := deepCopyRelDef(&template)
							decl.ID = id
							selectors := relationship.SelectorSet{selectorSetItem}
							decl.Selectors = &selectors
							setRelStatus(decl, StatusApproved)

							identified = append(identified, decl)
						}
					}
				}
			}
		}
	}
	return identified
}

// bindingPairMismatch returns the first check that rejects one side of a
// binding. comp1 and comp2 are the side's component and the binding, in from,
// binding, to order.
func bindingPairMismatch(
	relDef *relationship.RelationshipDefinition,
	sel relationship.SelectorItem,
	comp1, comp2 *component.ComponentDefinition,
	design *pattern.PatternFile,
	maps componentMapCache,
) mismatch {
	if bindingPairNamespaceScoped(relDef, sel) && pairInDifferentNamespaces(comp1, comp2, design) {
		return namespaceMismatch
	}
	if !isValidBinding(comp1, comp2, sel, design, maps) {
		return valueMismatch
	}
	return noMismatch
}

// collectBindingKindsTyped extracts binding component kinds from both sides of a selector.
func collectBindingKindsTyped(selectorSides ...[]relationship.SelectorItem) map[string]bool {
	kinds := make(map[string]bool)
	for _, selectors := range selectorSides {
		for _, sel := range selectors {
			if sel.Match == nil {
				continue
			}
			for _, matchSels := range []*[]relationship.MatchSelectorItem{sel.Match.From, sel.Match.To} {
				if matchSels == nil {
					continue
				}
				for _, mSel := range *matchSels {
					if isConcreteBindingKind(mSel.Kind) {
						kinds[mSel.Kind] = true
					}
				}
			}
		}
	}
	return kinds
}

const (
	concreteKindCacheMaxEntries = 1024
	// Longer kinds are parsed on each call, so the cache never retains
	// large strings. Kubernetes limits a kind to 63 characters.
	concreteKindCacheMaxKeyLen = 256
)

var (
	concreteKindCache     sync.Map // kind string -> bool
	concreteKindCacheSize atomic.Int32
)

// isConcreteBindingKind reports whether kind names specific kinds rather than
// any kind. Results are cached because identification asks for every pair.
// New kinds are no longer added once the cache is full, and reads take no lock.
func isConcreteBindingKind(kind string) bool {
	if kind == "" || kind == "*" || strings.EqualFold(kind, "self") {
		return false
	}

	if concrete, ok := concreteKindCache.Load(kind); ok {
		return concrete.(bool)
	}
	concrete := parseConcreteBindingKind(kind)
	if len(kind) <= concreteKindCacheMaxKeyLen && concreteKindCacheSize.Load() < concreteKindCacheMaxEntries {
		if concreteKindCacheSize.Add(1) > concreteKindCacheMaxEntries {
			concreteKindCacheSize.Add(-1)
		} else if _, loaded := concreteKindCache.LoadOrStore(kind, concrete); loaded {
			concreteKindCacheSize.Add(-1)
		}
	}
	return concrete
}

func parseConcreteBindingKind(kind string) bool {
	parsed, err := syntax.Parse(kind, syntax.Perl)
	if err != nil {
		return false
	}
	parsed = parsed.Simplify()
	return !matchesEmptyOnly(parsed) &&
		!matchesEveryString(parsed) &&
		!matchesEveryNonEmptyString(parsed)
}

func isEmptyOrAnchorOp(op syntax.Op) bool {
	return op == syntax.OpEmptyMatch ||
		op == syntax.OpBeginLine ||
		op == syntax.OpEndLine ||
		op == syntax.OpBeginText ||
		op == syntax.OpEndText
}

func matchesEmptyOnly(re *syntax.Regexp) bool {
	if isEmptyOrAnchorOp(re.Op) {
		return true
	}
	switch re.Op {
	case syntax.OpCapture, syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		return matchesEmptyOnly(re.Sub[0])
	case syntax.OpConcat, syntax.OpAlternate:
		for _, sub := range re.Sub {
			if !matchesEmptyOnly(sub) {
				return false
			}
		}
		return true
	}
	return false
}

func matchesEveryString(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpCapture:
		return matchesEveryString(re.Sub[0])
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			if matchesEveryString(sub) {
				return true
			}
		}
	case syntax.OpConcat:
		hasUniversal := false
		for _, sub := range re.Sub {
			if matchesEveryString(sub) {
				hasUniversal = true
				continue
			}
			if !isEmptyOrAnchorOp(sub.Op) {
				return false
			}
		}
		return hasUniversal
	case syntax.OpStar:
		return matchesUniversalRuneLanguage(re.Sub[0])
	case syntax.OpPlus:
		return matchesEveryString(re.Sub[0])
	case syntax.OpQuest:
		return matchesEveryString(re.Sub[0]) || matchesEveryNonEmptyString(re.Sub[0])
	case syntax.OpRepeat:
		return re.Min == 0 &&
			re.Max == -1 &&
			matchesUniversalRuneLanguage(re.Sub[0])
	}
	return false
}

func matchesEveryNonEmptyString(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpCapture:
		return matchesEveryNonEmptyString(re.Sub[0])
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			if matchesEveryString(sub) || matchesEveryNonEmptyString(sub) {
				return true
			}
		}
	case syntax.OpConcat:
		everyCount := 0
		nonEmptyCount := 0
		for _, sub := range re.Sub {
			if matchesEveryString(sub) {
				everyCount++
				continue
			}
			if matchesEveryNonEmptyString(sub) {
				nonEmptyCount++
				continue
			}
			if !isEmptyOrAnchorOp(sub.Op) {
				return false
			}
		}
		return nonEmptyCount == 1 || (nonEmptyCount == 0 && everyCount > 0)
	case syntax.OpPlus:
		return matchesUniversalRuneLanguage(re.Sub[0])
	case syntax.OpStar:
		return matchesUniversalRuneLanguage(re.Sub[0])
	case syntax.OpQuest:
		return matchesEveryNonEmptyString(re.Sub[0])
	case syntax.OpRepeat:
		return re.Min <= 1 &&
			re.Max == -1 &&
			matchesUniversalRuneLanguage(re.Sub[0])
	}
	return false
}

func matchesAnyRune(re *syntax.Regexp) bool {
	if re.Op == syntax.OpAnyChar || re.Op == syntax.OpAnyCharNotNL {
		return true
	}
	if re.Op == syntax.OpCapture {
		return matchesAnyRune(re.Sub[0])
	}
	if re.Op == syntax.OpAlternate {
		for _, sub := range re.Sub {
			if matchesAnyRune(sub) || matchesEveryString(sub) || matchesEveryNonEmptyString(sub) {
				return true
			}
		}
	}
	if re.Op != syntax.OpCharClass || len(re.Rune)%2 != 0 {
		return false
	}

	coveredThrough := rune(-1)
	for i := 0; i < len(re.Rune); i += 2 {
		lo, hi := re.Rune[i], re.Rune[i+1]
		if lo > coveredThrough+1 {
			return false
		}
		if hi > coveredThrough {
			coveredThrough = hi
		}
	}
	return coveredThrough == rune(0x10FFFF)
}

func matchesUniversalRuneLanguage(re *syntax.Regexp) bool {
	return matchesAnyRune(re) ||
		matchesEveryString(re) ||
		matchesEveryNonEmptyString(re)
}

// copyMatchSelector creates a deep copy of a MatchSelector, isolating MatchSelectorItem
// slices and their inner ID pointers so that ID patching does not mutate shared
// definitions or corrupt sibling relationships in multi-binding designs.
func copyMatchSelector(m *relationship.MatchSelector) *relationship.MatchSelector {
	if m == nil {
		return nil
	}
	cp := &relationship.MatchSelector{}
	if m.From != nil {
		fromSlice := make([]relationship.MatchSelectorItem, len(*m.From))
		for i, item := range *m.From {
			fromSlice[i] = item
			if item.ID != nil {
				id := *item.ID
				fromSlice[i].ID = &id
			}
		}
		cp.From = &fromSlice
	}
	if m.To != nil {
		toSlice := make([]relationship.MatchSelectorItem, len(*m.To))
		for i, item := range *m.To {
			toSlice[i] = item
			if item.ID != nil {
				id := *item.ID
				toSlice[i].ID = &id
			}
		}
		cp.To = &toSlice
	}
	if m.Refs != nil {
		refsSlice := make([][]string, len(*m.Refs))
		for i, inner := range *m.Refs {
			innerCopy := make([]string, len(inner))
			copy(innerCopy, inner)
			refsSlice[i] = innerCopy
		}
		cp.Refs = &refsSlice
	}
	return cp
}

// patchBindingSelectorIDsTyped deep-copies the selector item and sets the IDs in its match field,
// ensuring the source template and previously identified relationships remain unmodified.
func patchBindingSelectorIDsTyped(sel *relationship.SelectorItem, matchFromID, matchToID string) relationship.SelectorItem {
	cp := *sel
	if cp.Match == nil {
		return cp
	}
	cp.Match = copyMatchSelector(cp.Match)
	fromUUID, _ := uuidFromString(matchFromID)
	toUUID, _ := uuidFromString(matchToID)
	if cp.Match.From != nil {
		for i := range *cp.Match.From {
			(*cp.Match.From)[i].ID = &fromUUID
		}
	}
	if cp.Match.To != nil {
		for i := range *cp.Match.To {
			(*cp.Match.To)[i].ID = &toUUID
		}
	}
	return cp
}

// componentMapCache memoizes toGenericMap per component for the lifetime of
// one identification pass. toGenericMap is a JSON round-trip, and the result
// is only read (by resolvePath), so a component's map can be shared by every
// candidate pair it appears in. A nil cache disables memoization.
type componentMapCache map[*component.ComponentDefinition]map[string]interface{}

func (c componentMapCache) get(comp *component.ComponentDefinition) map[string]interface{} {
	if m, ok := c[comp]; ok {
		return m
	}
	m, _ := toGenericMap(comp)
	if c != nil {
		c[comp] = m
	}
	return m
}

// resolveComponentPath resolves "_" wildcards in path against comp. The
// generic map is only built when the path actually contains a wildcard;
// otherwise resolvePath would return the path unchanged without reading it.
func resolveComponentPath(path []string, comp *component.ComponentDefinition, maps componentMapCache) []string {
	if !slices.Contains(path, "_") {
		return path
	}
	return resolvePath(path, maps.get(comp))
}

// valueForComponentAtPath reads the value at path in comp. Lookups outside
// "configuration" go through the pass cache: configurationForComponentAtPath
// converts the component with toGenericMap on every call for such paths, so
// routing them through maps keeps the one-conversion-per-pass guarantee for
// non-configuration refs too (e.g. ["displayName"]). Configuration paths
// are unchanged, except that an aliased component's parent is also read from
// the cache: getComponentConfiguration converts the parent on every call,
// so without this the parent would be converted once per candidate pair. A
// failed conversion still yields nil, as before.
func valueForComponentAtPath(path []string, comp *component.ComponentDefinition, design *pattern.PatternFile, maps componentMapCache) interface{} {
	if len(path) == 0 {
		return nil
	}
	if path[0] == "configuration" {
		if parent, refPath := resolveComponentAlias(comp.ID.String(), design); parent != nil {
			return objectGetNested(objectGetNested(maps.get(parent), refPath, nil), popFirst(path), nil)
		}
		return configurationForComponentAtPath(path, comp, design)
	}
	return objectGetNested(maps.get(comp), path, nil)
}

// isValidBindingTyped checks if two components match via a binding selector's match field.
func isValidBindingTyped(comp1, comp2 *component.ComponentDefinition, sel relationship.SelectorItem, design *pattern.PatternFile) bool {
	return isValidBinding(comp1, comp2, sel, design, nil)
}

func isClearedSubjectName(path []string, val interface{}) bool {
	return val == "" && len(path) == 4 && path[0] == "configuration" && path[1] == "subjects" && path[3] == "name"
}

// isValidBinding is isValidBindingTyped with a caller-owned componentMapCache,
// so a caller checking many pairs converts each component at most once.
func isValidBinding(comp1, comp2 *component.ComponentDefinition, sel relationship.SelectorItem, design *pattern.PatternFile, maps componentMapCache) bool {
	if sel.Match == nil {
		return false
	}

	mutatorComp, mutatorPaths := extractMutatorFromMatch(sel.Match, comp1, comp2)
	mutatedComp, mutatedPaths := extractMutatedFromMatch(sel.Match, comp1, comp2)
	if mutatorComp == nil || mutatedComp == nil || len(mutatorPaths) == 0 || len(mutatedPaths) == 0 {
		return false
	}

	count := min(len(mutatorPaths), len(mutatedPaths))
	groups := pairedWildcardGroups(mutatedPaths, count)
	grouped := map[int]bool{}
	for _, g := range groups {
		w := slices.Index(mutatedPaths[g[0]], "_")
		prefix := mutatedPaths[g[0]][:w]
		arr, _ := valueForComponentAtPath(prefix, mutatedComp, design, maps).([]interface{})
		if len(arr) > 0 {
			for _, i := range g {
				grouped[i] = true
			}
			anyElem := false
			for idx := range arr {
				ok, allNil := true, true
				for _, i := range g {
					resolvedFrom := resolveComponentPath(mutatorPaths[i], mutatorComp, maps)
					elem := make([]string, len(mutatedPaths[i]))
					copy(elem, mutatedPaths[i])
					elem[w] = strconv.Itoa(idx)
					rawVal1 := valueForComponentAtPath(resolvedFrom, mutatorComp, design, maps)
					val1 := defaultServiceAccountSourceNS(rawVal1, mutatorComp, resolvedFrom)
					defaulted := !deepEqual(rawVal1, val1)
					val2 := valueForComponentAtPath(elem, mutatedComp, design, maps)
					if val2 != nil {
						allNil = false
					}
					cmpVal2 := legacyRoleBindingSubjectNS(val2, mutatedComp, elem, idx, design)
					if val1 != nil && cmpVal2 != nil && !isClearedSubjectName(elem, cmpVal2) && (!defaulted || cmpVal2 != "") && !deepEqual(val1, cmpVal2) {
						ok = false
						break
					}
				}
				if ok && !allNil {
					anyElem = true
					break
				}
			}
			if !anyElem {
				return false
			}
		}
	}

	for i := range count {
		if grouped[i] {
			continue
		}
		resolvedFrom := resolveComponentPath(mutatorPaths[i], mutatorComp, maps)
		resolvedTo := resolveComponentPath(mutatedPaths[i], mutatedComp, maps)
		rawVal1 := valueForComponentAtPath(resolvedFrom, mutatorComp, design, maps)
		val1 := defaultServiceAccountSourceNS(rawVal1, mutatorComp, resolvedFrom)
		defaulted := !deepEqual(rawVal1, val1)
		val2 := valueForComponentAtPath(resolvedTo, mutatedComp, design, maps)
		cmpVal2 := val2
		if len(resolvedTo) == 4 && resolvedTo[0] == "configuration" && resolvedTo[1] == "subjects" && resolvedTo[3] == "namespace" {
			if idx, err := strconv.Atoi(resolvedTo[2]); err == nil {
				cmpVal2 = legacyRoleBindingSubjectNS(val2, mutatedComp, resolvedTo, idx, design)
			}
		}
		if val1 != nil && cmpVal2 != nil && !isClearedSubjectName(resolvedTo, cmpVal2) && (!defaulted || cmpVal2 != "") && !deepEqual(val1, cmpVal2) {
			return false
		}
	}
	return true
}

// extractMutatorFromMatch finds the mutator component and ref paths from a match field.
func extractMutatorFromMatch(match *relationship.MatchSelector, comp1, comp2 *component.ComponentDefinition) (*component.ComponentDefinition, [][]string) {
	if match.From != nil {
		for _, item := range *match.From {
			if item.MutatorRef != nil && len(*item.MutatorRef) > 0 {
				return comp1, *item.MutatorRef
			}
		}
	}
	if match.To != nil {
		for _, item := range *match.To {
			if item.MutatorRef != nil && len(*item.MutatorRef) > 0 {
				return comp2, *item.MutatorRef
			}
		}
	}
	return nil, nil
}

// extractMutatedFromMatch finds the mutated component and ref paths from a match field.
func extractMutatedFromMatch(match *relationship.MatchSelector, comp1, comp2 *component.ComponentDefinition) (*component.ComponentDefinition, [][]string) {
	if match.From != nil {
		for _, item := range *match.From {
			if item.MutatedRef != nil && len(*item.MutatedRef) > 0 {
				return comp1, *item.MutatedRef
			}
		}
	}
	if match.To != nil {
		for _, item := range *match.To {
			if item.MutatedRef != nil && len(*item.MutatedRef) > 0 {
				return comp2, *item.MutatedRef
			}
		}
	}
	return nil, nil
}

// matchBindingKind matches a component kind against a binding selector pattern
// using a full-string anchor so exact kinds (e.g. RoleBinding) do not
// substring-match related kinds (e.g. ClusterRoleBinding), unlike matchName
// which remains unanchored for legacy non-binding model selectors.
func matchBindingKind(kind, pattern string) bool {
	if pattern == "*" {
		return true
	}
	if kind == pattern {
		return true
	}
	re, err := compileRegexCached("^(" + pattern + ")$")
	return err == nil && re.MatchString(kind)
}

// filterComponentsByKindTyped returns components matching the given kind.
func filterComponentsByKindTyped(comps []*component.ComponentDefinition, kind string) []*component.ComponentDefinition {
	if !isConcreteBindingKind(kind) {
		return nil
	}
	var result []*component.ComponentDefinition
	for _, comp := range comps {
		if comp == nil {
			continue
		}
		if matchBindingKind(comp.Component.Kind, kind) {
			result = append(result, comp)
		}
	}
	return result
}

func bindingSelectorFeasible(sel relationship.SelectorItem, comp *component.ComponentDefinition) bool {
	if comp == nil {
		return false
	}
	return matchBindingKind(comp.Component.Kind, selectorItemKind(sel)) &&
		isRelationshipFeasible(sel, comp)
}

// filterComponentsBySelectorsTyped returns components feasible for at least
// one selector, including its kind and model pattern.
func filterComponentsBySelectorsTyped(comps []*component.ComponentDefinition, selectors []relationship.SelectorItem) []*component.ComponentDefinition {
	var result []*component.ComponentDefinition
	for _, comp := range comps {
		if comp == nil {
			continue
		}
		for _, sel := range selectors {
			if bindingSelectorFeasible(sel, comp) {
				result = append(result, comp)
				break
			}
		}
	}
	return result
}

func inspectSelectorBindingKind(sel relationship.SelectorItem, bindingKind string) (matched, hasConcrete bool) {
	if sel.Match == nil {
		return false, false
	}
	for _, matchSels := range []*[]relationship.MatchSelectorItem{sel.Match.From, sel.Match.To} {
		if matchSels == nil {
			continue
		}
		for _, mSel := range *matchSels {
			if isConcreteBindingKind(mSel.Kind) {
				hasConcrete = true
				if matchBindingKind(bindingKind, mSel.Kind) {
					return true, true
				}
			}
		}
	}
	return false, hasConcrete
}

// selectorNamesBindingKind reports whether a selector match field names
// the given binding kind.
func selectorNamesBindingKind(sel relationship.SelectorItem, bindingKind string) bool {
	matched, _ := inspectSelectorBindingKind(sel, bindingKind)
	return matched
}

// selectorMatchesBindingKind checks whether sel permits pairing with bindingKind.
// If sel specifies any concrete binding kind in its match fields, bindingKind
// must match one of them; otherwise it falls back to otherSide.
func selectorMatchesBindingKind(sel relationship.SelectorItem, otherSide []relationship.SelectorItem, bindingKind string) bool {
	matched, hasConcrete := inspectSelectorBindingKind(sel, bindingKind)
	if matched {
		return true
	}
	if hasConcrete {
		return false
	}
	return bindingKindNamedBySelectors(otherSide, bindingKind)
}

func bindingKindNamedBySelectors(selectors []relationship.SelectorItem, bindingKind string) bool {
	for _, sel := range selectors {
		if selectorNamesBindingKind(sel, bindingKind) {
			return true
		}
	}
	return false
}

// bindingComponentModelFeasible checks the binding component against the
// models named by the from and to selectors. The binding kind comes from
// the match fields, which carry no model of their own, so the selector
// models are the only model the relationship declares. An absent, empty or
// wildcard selector model places no restriction, matching
// isRelationshipFeasible, so the binding model is only checked when both
// selectors name a model. Then the binding must belong to at least one of
// them, which keeps a cross model relationship working when the binding
// sits on one side, and rejects a foreign model binding when both
// selectors name the same model.
func bindingComponentModelFeasible(bindingDecl *component.ComponentDefinition, fromSel, toSel relationship.SelectorItem) bool {
	for _, sel := range []relationship.SelectorItem{fromSel, toSel} {
		if sel.Model == nil || sel.Model.Name == "" || sel.Model.Name == "*" {
			return true
		}
	}
	bindingModel := componentModelName(bindingDecl)
	return matchName(bindingModel, fromSel.Model.Name) ||
		matchName(bindingModel, toSel.Model.Name)
}

// bindingSelectorComparesNamespace reports whether a binding selector's match
// block explicitly compares a component's own configuration.metadata.namespace,
// indicating it handles cross-namespace references itself (for example,
// RoleBinding -> ServiceAccount subjects).
func bindingSelectorComparesNamespace(sel relationship.SelectorItem) bool {
	if sel.Match == nil {
		return false
	}
	for _, matchSels := range []*[]relationship.MatchSelectorItem{sel.Match.From, sel.Match.To} {
		if matchSels == nil {
			continue
		}
		for _, mSel := range *matchSels {
			if mSel.MutatorRef != nil && refsCompareNamespace(*mSel.MutatorRef) {
				return true
			}
			if mSel.MutatedRef != nil && refsCompareNamespace(*mSel.MutatedRef) {
				return true
			}
		}
	}
	return false
}

// bindingPairNamespaceScoped mirrors namespaceScoped for one side of a 3-party
// binding relationship so namespaced Kubernetes pairs (such as Role <-> RoleBinding
// or Pod <-> PersistentVolumeClaim) stay within one namespace while pairs that
// explicitly compare metadata.namespace (such as RoleBinding -> ServiceAccount)
// and cluster-scoped resources remain permitted.
func bindingPairNamespaceScoped(relDef *relationship.RelationshipDefinition, sel relationship.SelectorItem) bool {
	return relDef != nil &&
		strings.EqualFold(relDef.Model.Name, "kubernetes") &&
		!bindingSelectorComparesNamespace(sel)
}

// componentIsClusterScoped reports whether a component is known to be
// cluster-scoped so a stray metadata.namespace value on it does not reject or
// retire a valid relationship. It checks Metadata.IsNamespaced and
// AdditionalProperties["isNamespaced"] first (matching pattern.go), then falls
// back to well-known cluster-scoped Kubernetes kinds when scope metadata is
// absent. Components with unknown scope are treated as namespaced so Role and
// PersistentVolumeClaim checks are not weakened.
func componentIsClusterScoped(comp *component.ComponentDefinition, design *pattern.PatternFile) bool {
	if comp == nil {
		return false
	}
	if parent, _ := resolveComponentAlias(comp.ID.String(), design); parent != nil {
		comp = parent
	}
	if comp.Metadata.IsNamespaced {
		return false
	}
	if raw, ok := comp.Metadata.AdditionalProperties["isNamespaced"]; ok {
		if isNamespaced, ok := raw.(bool); ok {
			return !isNamespaced
		}
	}
	switch comp.Component.Kind {
	case "ClusterRole", "ClusterRoleBinding", "PersistentVolume",
		"StorageClass", "DeviceClass", "CSIDriver", "VolumeAttachment",
		"Node", "Namespace",
		"APIService", "CertificateSigningRequest", "ClusterTrustBundle",
		"CSINode", "CustomResourceDefinition", "DeviceTaintRule",
		"FlowSchema", "IngressClass", "IPAddress",
		"MutatingAdmissionPolicy", "MutatingAdmissionPolicyBinding",
		"MutatingWebhookConfiguration", "PriorityClass",
		"PriorityLevelConfiguration", "ResourceSlice", "RuntimeClass",
		"ServiceCIDR", "StorageVersion", "StorageVersionMigration",
		"ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding",
		"ValidatingWebhookConfiguration", "VolumeAttributesClass":
		return true
	}
	return false
}

// pairInDifferentNamespaces checks inDifferentNamespaces only when neither
// component is known to be cluster-scoped.
func pairInDifferentNamespaces(a, b *component.ComponentDefinition, design *pattern.PatternFile) bool {
	if componentIsClusterScoped(a, design) || componentIsClusterScoped(b, design) {
		return false
	}
	return inDifferentNamespaces(a, b, design)
}

// bindingHasCrossNamespacePair reports whether any namespace-scoped selector
// pair in a stored binding relationship links two components that set
// different explicit metadata.namespace values. IsInvalid uses this to retire
// stale edges and SideEffects skips both forward patches and reverse cleanup
// so still-valid fields on the binding component are never rewritten or cleared.
func bindingHasCrossNamespacePair(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) bool {
	if rel == nil || rel.Selectors == nil || !strings.EqualFold(rel.Model.Name, "kubernetes") {
		return false
	}
	for _, ss := range *rel.Selectors {
		for _, selArr := range [][]relationship.SelectorItem{ss.Allow.From, ss.Allow.To} {
			for _, sel := range selArr {
				if !bindingPairNamespaceScoped(rel, sel) || sel.Match == nil || sel.Match.From == nil || sel.Match.To == nil {
					continue
				}
				for _, mFrom := range *sel.Match.From {
					compA := findMatchSelectorComponent(mFrom, design)
					if compA == nil {
						continue
					}
					for _, mTo := range *sel.Match.To {
						compB := findMatchSelectorComponent(mTo, design)
						if compB == nil || compA.ID == compB.ID {
							continue
						}
						if pairInDifferentNamespaces(compA, compB, design) {
							return true
						}
					}
				}
			}
		}
	}
	return false
}
