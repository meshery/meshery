package policies

import (
	"sort"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// MatchLabelsPolicy handles sibling match-label relationships.
type MatchLabelsPolicy struct{}

const maxMatchLabels = 20

func (p *MatchLabelsPolicy) Identifier() string {
	return "sibling_match_labels_policy"
}

func (p *MatchLabelsPolicy) IsImplicatedBy(rel *relationship.RelationshipDefinition) bool {
	return strings.EqualFold(rel.RelationshipType, "sibling")
}

func (p *MatchLabelsPolicy) IsInvalid(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) bool {
	return fromOrToComponentsDontExist(rel, design) || isOutdatedTagSet(rel, design)
}

func (p *MatchLabelsPolicy) AlreadyExists(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) bool {
	return relationshipAlreadyExists(design, rel)
}

func (p *MatchLabelsPolicy) IdentifyRelationship(relDef *relationship.RelationshipDefinition, design *pattern.PatternFile) []*relationship.RelationshipDefinition {
	return identifyMatchlabelRelationships(relDef, design)
}

func (p *MatchLabelsPolicy) SideEffects(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) []PolicyAction {
	return nil
}

// tagSetLabelsPath is where the shipped TagSets definitions read labels from. A
// relationship in a design no longer carries its definition's Match.Refs.
var tagSetLabelsPath = []string{"configuration", "metadata", "labels"}

// isOutdatedTagSet reports whether an approved TagSet no longer lists exactly
// the components that share its label. Identified TagSets are left alone because
// approvals are limited per evaluation, so they may still be waiting for theirs.
func isOutdatedTagSet(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) bool {
	if getRelStatus(rel) != StatusApproved {
		return false
	}
	field, members, ok := tagSetLabelAndMembers(rel)
	if !ok {
		return false
	}

	// Values are compared the way identifyMatchlabels groups them. Otherwise a
	// TagSet could be removed and identified again on every evaluation.
	var shared string
	sharedKnown := false
	otherValues := make(map[string]bool)
	for _, comp := range design.Components {
		if comp == nil {
			continue
		}
		labels, _ := asStringInterfaceMap(configurationForComponentAtPath(tagSetLabelsPath, comp, design))
		value, hasLabel := labels[field]
		valueKey := canonicalSeed(value)
		if !members[comp.ID] {
			if hasLabel {
				otherValues[valueKey] = true
			}
			continue
		}
		if !hasLabel || (sharedKnown && valueKey != shared) {
			return true
		}
		shared, sharedKnown = valueKey, true
	}
	return sharedKnown && otherValues[shared]
}

// tagSetLabelAndMembers returns the label and the component IDs of a TagSet. ok
// is false when the selectors don't all carry the single-label mutatorRef that
// identifyMatchlabelRelationships sets.
func tagSetLabelAndMembers(rel *relationship.RelationshipDefinition) (field string, members map[uuid.UUID]bool, ok bool) {
	if rel.Selectors == nil || len(*rel.Selectors) != 1 {
		return "", nil, false
	}
	allow := (*rel.Selectors)[0].Allow
	members = make(map[uuid.UUID]bool, len(allow.From))
	for _, items := range [][]relationship.SelectorItem{allow.From, allow.To} {
		for _, item := range items {
			patch := item.RelationshipDefinitionSelectorsPatch
			if item.ID == nil || patch == nil || patch.MutatorRef == nil {
				return "", nil, false
			}
			ref := *patch.MutatorRef
			if len(ref) != 1 || len(ref[0]) != 1 || (len(members) > 0 && ref[0][0] != field) {
				return "", nil, false
			}
			field = ref[0][0]
			members[*item.ID] = true
		}
	}
	return field, members, len(members) > 0
}

// tagSetSharedLabelValue returns the canonical label value shared by a TagSet's
// members, the same way isOutdatedTagSet reads configuration.metadata.labels.
func tagSetSharedLabelValue(rel *relationship.RelationshipDefinition, design *pattern.PatternFile) (string, bool) {
	field, members, ok := tagSetLabelAndMembers(rel)
	if !ok || design == nil {
		return "", false
	}
	var shared string
	known := false
	for _, comp := range design.Components {
		if comp == nil || !members[comp.ID] {
			continue
		}
		labels, _ := asStringInterfaceMap(configurationForComponentAtPath(tagSetLabelsPath, comp, design))
		value, hasLabel := labels[field]
		if !hasLabel {
			return "", false
		}
		valueKey := canonicalSeed(value)
		if known && valueKey != shared {
			return "", false
		}
		shared, known = valueKey, true
	}
	return shared, known
}

// matchLabelGroup represents a group of components sharing a label field+value.
type matchLabelGroup struct {
	Field      string
	Value      interface{}
	Components []*component.ComponentDefinition
}

// identifyMatchlabels finds all matching label groups in the design.
//
// Single-pass bucketing: each component contributes its (field, value) pairs to
// shared buckets once, instead of re-scanning all (comp, other) pairs. Reduces
// the dominating cost from O(N²·F) to O(N·F) where N = components and F =
// average label fields per component. Output groups are byte-identical to the
// previous double-loop implementation on symmetric matchlabels fixtures, which
// is the only shape this policy is exercised against.
func identifyMatchlabels(design *pattern.PatternFile, relDef *relationship.RelationshipDefinition) []matchLabelGroup {
	type bucketKey struct {
		field, valueKey string
	}
	type bucket struct {
		field      string
		value      interface{}
		components []*component.ComponentDefinition
		seen       map[uuid.UUID]bool
		hasFrom    bool
		hasTo      bool
	}
	buckets := make(map[bucketKey]*bucket)

	// ingest extracts (field, value) pairs from a component's config at the
	// selector's Match.Refs paths and appends the component to each matching
	// bucket. isFrom records the component's role so empty-role buckets can be
	// filtered out at emission time (matches the original pair requirement of
	// at least one feasible-from and one feasible-to component).
	ingest := func(comp *component.ComponentDefinition, sel *relationship.SelectorItem, isFrom bool) {
		if comp == nil || sel == nil || sel.Match == nil || sel.Match.Refs == nil {
			return
		}
		// Dedup buckets touched by this component across multiple paths so a
		// component appears at most once per bucket.
		touched := make(map[bucketKey]bool)
		for _, path := range *sel.Match.Refs {
			cfg := configurationForComponentAtPath(path, comp, design)
			cfgMap, ok := asStringInterfaceMap(cfg)
			if !ok {
				continue
			}
			for field, value := range cfgMap {
				key := bucketKey{field: field, valueKey: canonicalSeed(value)}
				if touched[key] {
					continue
				}
				touched[key] = true

				b := buckets[key]
				if b == nil {
					b = &bucket{field: field, value: value, seen: make(map[uuid.UUID]bool)}
					buckets[key] = b
				}
				if !b.seen[comp.ID] {
					b.seen[comp.ID] = true
					b.components = append(b.components, comp)
				}
				if isFrom {
					b.hasFrom = true
				} else {
					b.hasTo = true
				}
			}
		}
	}

	for _, comp := range design.Components {
		ingest(comp, isRelationshipFeasibleFrom(comp, relDef), true)
		ingest(comp, isRelationshipFeasibleTo(comp, relDef), false)
	}

	// Iterate buckets in sorted key order so the output (and the truncation
	// when len > maxMatchLabels) is stable across runs. Key ordering matches
	// the previous `fmt.Sprintf("%s=%v", field, value)` lexicographic sort.
	sortedKeys := make([]bucketKey, 0, len(buckets))
	for k := range buckets {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Slice(sortedKeys, func(i, j int) bool {
		if sortedKeys[i].field != sortedKeys[j].field {
			return sortedKeys[i].field < sortedKeys[j].field
		}
		return sortedKeys[i].valueKey < sortedKeys[j].valueKey
	})

	groups := make([]matchLabelGroup, 0, len(sortedKeys))
	for _, k := range sortedKeys {
		b := buckets[k]
		if !b.hasFrom || !b.hasTo {
			continue
		}
		if len(b.components) < 2 {
			continue
		}
		groups = append(groups, matchLabelGroup{
			Field:      b.field,
			Value:      b.value,
			Components: b.components,
		})
	}
	if len(groups) > maxMatchLabels {
		groups = groups[:maxMatchLabels]
	}
	return groups
}

// identifyMatchlabelRelationships creates relationship definitions from matchlabel groups.
func identifyMatchlabelRelationships(relDef *relationship.RelationshipDefinition, design *pattern.PatternFile) []*relationship.RelationshipDefinition {
	groups := identifyMatchlabels(design, relDef)

	var identified []*relationship.RelationshipDefinition
	seen := make(map[string]bool)

	for _, group := range groups {
		var fromSelectors []relationship.SelectorItem
		for _, comp := range group.Components {
			kind := comp.Component.Kind
			mutatorRef := relationship.MutatorRef{[]string{group.Field}}
			fromSel := relationship.SelectorItem{
				ID:   &comp.ID,
				Kind: &kind,
				RelationshipDefinitionSelectorsPatch: &relationship.RelationshipDefinitionSelectorsPatch{
					MutatorRef: &mutatorRef,
				},
			}
			if comp.ModelReference.Name != "" {
				fromSel.Model = &comp.ModelReference
			}
			fromSelectors = append(fromSelectors, fromSel)
		}

		ss := relationship.SelectorSetItem{
			Allow: relationship.Selector{
				From: fromSelectors,
				To:   fromSelectors,
			},
		}

		compIDs := make([]string, 0, len(group.Components))
		for _, c := range group.Components {
			compIDs = append(compIDs, c.ID.String())
		}
		sort.Strings(compIDs)
		seed := map[string]any{
			"policy": "sibling_match_labels_policy",
			"field":  group.Field,
			"value":  group.Value,
			"comps":  compIDs,
		}
		uuid := staticUUID(seed)
		id := uuid.String()
		if seen[id] {
			continue
		}
		seen[id] = true

		decl := deepCopyRelDef(relDef)
		selectors := relationship.SelectorSet{ss}
		decl.Selectors = &selectors
		decl.ID = uuid
		setRelStatus(decl, StatusIdentified)

		identified = append(identified, decl)
	}
	return identified
}
