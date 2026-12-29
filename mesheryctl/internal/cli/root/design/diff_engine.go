// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package design

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// DiffChangeType describes whether a field or entity was added, removed, or modified.
type DiffChangeType string

const (
	ChangeAdded    DiffChangeType = "added"
	ChangeRemoved  DiffChangeType = "removed"
	ChangeModified DiffChangeType = "modified"
)

// DiffOptions controls semantic normalization before comparing two designs.
type DiffOptions struct {
	IgnoreLayout bool
	IgnoreIDs    bool
}

// FieldDiff represents a single field-level change at a dot/bracket path.
type FieldDiff struct {
	Path   string         `json:"path" yaml:"path"`
	Change DiffChangeType `json:"changeType" yaml:"changeType"`
	Before any            `json:"before,omitempty" yaml:"before,omitempty"`
	After  any            `json:"after,omitempty" yaml:"after,omitempty"`
}

// ComponentDiffEntry identifies a component that was added, removed, or modified.
type ComponentDiffEntry struct {
	Key        string      `json:"key" yaml:"key"`
	Model      string      `json:"model,omitempty" yaml:"model,omitempty"`
	Kind       string      `json:"kind,omitempty" yaml:"kind,omitempty"`
	Namespace  string      `json:"namespace,omitempty" yaml:"namespace,omitempty"`
	Name       string      `json:"name,omitempty" yaml:"name,omitempty"`
	FieldDiffs []FieldDiff `json:"fieldDiffs,omitempty" yaml:"fieldDiffs,omitempty"`
}

// RelationshipDiffEntry identifies a relationship that was added, removed, or modified.
type RelationshipDiffEntry struct {
	Key        string      `json:"key" yaml:"key"`
	Kind       string      `json:"kind,omitempty" yaml:"kind,omitempty"`
	Type       string      `json:"type,omitempty" yaml:"type,omitempty"`
	SubType    string      `json:"subType,omitempty" yaml:"subType,omitempty"`
	FieldDiffs []FieldDiff `json:"fieldDiffs,omitempty" yaml:"fieldDiffs,omitempty"`
}

// EntityDiff groups added, removed, and modified entries.
type EntityDiff[T any] struct {
	Added    []T `json:"added,omitempty" yaml:"added,omitempty"`
	Removed  []T `json:"removed,omitempty" yaml:"removed,omitempty"`
	Modified []T `json:"modified,omitempty" yaml:"modified,omitempty"`
}

// DiffSummary holds aggregate counts of changes across the design.
type DiffSummary struct {
	DesignFieldsModified  int `json:"designFieldsModified" yaml:"designFieldsModified"`
	ComponentsAdded       int `json:"componentsAdded" yaml:"componentsAdded"`
	ComponentsRemoved     int `json:"componentsRemoved" yaml:"componentsRemoved"`
	ComponentsModified    int `json:"componentsModified" yaml:"componentsModified"`
	RelationshipsAdded    int `json:"relationshipsAdded" yaml:"relationshipsAdded"`
	RelationshipsRemoved  int `json:"relationshipsRemoved" yaml:"relationshipsRemoved"`
	RelationshipsModified int `json:"relationshipsModified" yaml:"relationshipsModified"`
}

// DesignDiff is the structured result of comparing two Meshery designs.
type DesignDiff struct {
	LeftSource    string                            `json:"leftSource" yaml:"leftSource"`
	RightSource   string                            `json:"rightSource" yaml:"rightSource"`
	HasChanges    bool                              `json:"hasChanges" yaml:"hasChanges"`
	Summary       DiffSummary                       `json:"summary" yaml:"summary"`
	DesignChanges []FieldDiff                       `json:"designChanges,omitempty" yaml:"designChanges,omitempty"`
	Components    EntityDiff[ComponentDiffEntry]    `json:"components" yaml:"components"`
	Relationships EntityDiff[RelationshipDiffEntry] `json:"relationships" yaml:"relationships"`
}

// indexedEntity is an internal helper holding one normalized component or relationship.
type indexedEntity struct {
	key        string
	sourceID   string
	tieBreak   string
	data       map[string]any
	model      string
	kind       string
	namespace  string
	name       string
	relType    string
	subType    string
	canonicalS string
}

func toGenericMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}

	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}

	if m == nil {
		m = map[string]any{}
	}

	return m, nil
}

// canonicalizeValue recursively rebuilds maps and slices while preserving
// slice order so order-sensitive fields (e.g., command, args, initContainers)
// are never masked. Unordered collections (components, relationships, and
// relationship selector sets / from / to lists) are normalized explicitly.
func canonicalizeValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = canonicalizeValue(val)
		}
		return out

	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = canonicalizeValue(elem)
		}
		return out
	default:
		return v
	}
}

func normalizeDesignMetadata(pf pattern.PatternFile, compIDToKey, relIDToKey map[string]string, opts DiffOptions) (map[string]any, error) {
	m, err := toGenericMap(pf)
	if err != nil {
		return nil, err
	}

	delete(m, "components")
	delete(m, "relationships")

	if opts.IgnoreIDs {
		delete(m, "id")
		normalizeResolvedAliases(m, compIDToKey, relIDToKey)
	}

	return canonicalizeValue(m).(map[string]any), nil
}

// normalizeResolvedAliases remaps UUID keys and references in metadata.resolvedAliases
// to stable logical identities so regenerated UUIDs do not create spurious diffs
// while real target changes remain visible.
func normalizeResolvedAliases(designMap map[string]any, compIDToKey, relIDToKey map[string]string) {
	meta, ok := designMap["metadata"].(map[string]any)
	if !ok {
		return
	}
	aliases, ok := meta["resolvedAliases"].(map[string]any)
	if !ok {
		return
	}

	remapped := make(map[string]any, len(aliases))
	for rawKey, rawVal := range aliases {
		newKey := remapID(rawKey, compIDToKey, relIDToKey)
		if entry, ok := rawVal.(map[string]any); ok {
			out := make(map[string]any, len(entry))
			for k, v := range entry {
				out[k] = v
			}
			for _, field := range []string{"alias_component_id", "immediate_parent_id", "resolved_parent_id"} {
				if idStr, ok := out[field].(string); ok {
					out[field] = remapID(idStr, compIDToKey, nil)
				}
			}
			if idStr, ok := out["relationship_id"].(string); ok {
				out["relationship_id"] = remapID(idStr, nil, relIDToKey)
			}
			remapped[newKey] = out
		} else {
			remapped[newKey] = rawVal
		}
	}
	meta["resolvedAliases"] = remapped
}

func remapID(id string, compIDToKey, relIDToKey map[string]string) string {
	if compIDToKey != nil {
		if k, ok := compIDToKey[id]; ok {
			return k
		}
	}
	if relIDToKey != nil {
		if k, ok := relIDToKey[id]; ok {
			return k
		}
	}
	return id
}

func stripComponentLayout(m map[string]any) {
	if styles, ok := m["styles"].(map[string]any); ok {
		delete(styles, "position")
		delete(styles, "x")
		delete(styles, "y")
		delete(styles, "z-index")
		delete(styles, "width")
		delete(styles, "height")
		if len(styles) == 0 {
			delete(m, "styles")
		}
	}

	if meta, ok := m["metadata"].(map[string]any); ok {
		delete(meta, "whiteboardData")
	}
}

func stripComponentIDs(m map[string]any) {
	delete(m, "id")
	if model, ok := m["model"].(map[string]any); ok {
		delete(model, "id")
	}
	if modelRef, ok := m["modelReference"].(map[string]any); ok {
		delete(modelRef, "id")
	}

	if meta, ok := m["metadata"].(map[string]any); ok {
		if details, ok := meta["instanceDetails"].(map[string]any); ok {
			delete(details, "id")
		}
	}
}

func normalizeRelationshipIDs(m map[string]any, compIDToKey map[string]string) {
	delete(m, "id")
	if model, ok := m["model"].(map[string]any); ok {
		delete(model, "id")
	}
	if selectors, ok := m["selectors"].([]any); ok {
		for _, s := range selectors {
			selMap, ok := s.(map[string]any)
			if !ok {
				continue
			}
			for _, side := range []string{"allow", "deny"} {
				sideMap, ok := selMap[side].(map[string]any)
				if !ok {
					continue
				}
				for _, dir := range []string{"from", "to"} {
					items, ok := sideMap[dir].([]any)
					if !ok {
						continue
					}
					for _, rawItem := range items {
						itemMap, ok := rawItem.(map[string]any)
						if !ok {
							continue
						}
						if idStr, ok := itemMap["id"].(string); ok {
							if logicalKey, mapped := compIDToKey[idStr]; mapped {
								itemMap["id"] = logicalKey
							} else {
								delete(itemMap, "id")
							}
						}
					}
				}
			}
		}
	}
}

func componentModelName(c *component.ComponentDefinition) string {
	if c.ModelReference.Name != "" {
		return c.ModelReference.Name
	}

	if c.Model != nil && c.Model.Name != "" {
		return c.Model.Name
	}

	return ""
}

func componentNamespace(c *component.ComponentDefinition) string {
	if c.Configuration == nil {
		return ""
	}

	meta, ok := c.Configuration["metadata"].(map[string]any)

	if !ok {
		return ""
	}

	ns, _ := meta["namespace"].(string)
	return ns
}

func componentDisplayName(c *component.ComponentDefinition) string {
	// core.NewPatternFile fills an omitted displayName with the component UUID.
	// Prefer a stable configuration.metadata.name over that generated UUID.
	isGeneratedName := c.ID != uuid.Nil && c.DisplayName == c.ID.String()
	if c.DisplayName != "" && !isGeneratedName {
		return c.DisplayName
	}

	if c.Configuration != nil {
		if meta, ok := c.Configuration["metadata"].(map[string]any); ok {
			if name, ok := meta["name"].(string); ok && name != "" {
				return name
			}
		}
	}

	return c.DisplayName
}

func buildComponentBaseKey(c *component.ComponentDefinition, model, kind, namespace, name string) string {
	if model != "" || kind != "" || namespace != "" || name != "" {
		return fmt.Sprintf("%s/%s/%s/%s", model, kind, namespace, name)
	}

	if c.ID != uuid.Nil {
		return c.ID.String()
	}

	return "component"
}

func buildRelationshipBaseKey(r *relationship.RelationshipDefinition, compIDToKey map[string]string) string {
	kind := string(r.Kind)
	relType := r.RelationshipType
	subType := r.SubType

	var endpoints []string
	if r.Selectors != nil {
		for _, sel := range *r.Selectors {
			allowFrom := selectorTokens(sel.Allow.From, compIDToKey)
			allowTo := selectorTokens(sel.Allow.To, compIDToKey)
			entry := fmt.Sprintf("allow:[%s]->[%s]", strings.Join(allowFrom, ","), strings.Join(allowTo, ","))
			if sel.Deny != nil {
				denyFrom := selectorTokens(sel.Deny.From, compIDToKey)
				denyTo := selectorTokens(sel.Deny.To, compIDToKey)
				entry += fmt.Sprintf(";deny:[%s]->[%s]", strings.Join(denyFrom, ","), strings.Join(denyTo, ","))
			}
			endpoints = append(endpoints, entry)
		}
	}
	sort.Strings(endpoints)

	if kind != "" || relType != "" || subType != "" || len(endpoints) > 0 {
		return fmt.Sprintf("%s/%s/%s:%s", kind, relType, subType, strings.Join(endpoints, "|"))
	}
	if r.ID != uuid.Nil {
		return r.ID.String()
	}
	return "relationship"
}

func selectorTokens(items []relationship.SelectorItem, compIDToKey map[string]string) []string {
	tokens := make([]string, 0, len(items))
	for _, item := range items {
		if item.ID != nil && *item.ID != uuid.Nil {
			if key, ok := compIDToKey[item.ID.String()]; ok {
				tokens = append(tokens, key)
				continue
			}
		}
		if item.Kind != nil && *item.Kind != "" {
			tokens = append(tokens, *item.Kind)
			continue
		}
		if item.ID != nil && *item.ID != uuid.Nil {
			tokens = append(tokens, item.ID.String())
			continue
		}
		tokens = append(tokens, "*")
	}
	sort.Strings(tokens)
	return tokens
}

// sortRelationshipSelectors sorts the unordered selector sets and each
// allow/deny from/to slice by canonical JSON so selector reordering never
// creates spurious diffs. Configuration arrays are untouched.
func sortRelationshipSelectors(m map[string]any) {
	selectors, ok := m["selectors"].([]any)
	if !ok {
		return
	}
	for _, s := range selectors {
		selMap, ok := s.(map[string]any)
		if !ok {
			continue
		}
		for _, side := range []string{"allow", "deny"} {
			sideMap, ok := selMap[side].(map[string]any)
			if !ok {
				continue
			}
			for _, dir := range []string{"from", "to"} {
				items, ok := sideMap[dir].([]any)
				if !ok || len(items) < 2 {
					continue
				}
				sortSliceByJSON(items)
			}
		}
	}
	if len(selectors) > 1 {
		sortSliceByJSON(selectors)
	}
}

func sortSliceByJSON(items []any) {
	sort.SliceStable(items, func(i, j int) bool {
		bi, _ := json.Marshal(items[i])
		bj, _ := json.Marshal(items[j])
		return string(bi) < string(bj)
	})
}

// buildComponentRelContext computes a UUID-independent relationship signature
// (including opposite-endpoint neighbor base keys) for each component UUID so
// identical components under --ignore-ids break ties by their relationship roles
// and neighbors rather than their regenerated UUIDs or input order.
func buildComponentRelContext(comps []*component.ComponentDefinition, rels []*relationship.RelationshipDefinition) map[string]string {
	idToBaseKey := make(map[string]string, len(comps))
	for _, c := range comps {
		if c == nil || c.ID == uuid.Nil {
			continue
		}
		modelName := componentModelName(c)
		kind := c.Component.Kind
		namespace := componentNamespace(c)
		name := componentDisplayName(c)
		idToBaseKey[c.ID.String()] = buildComponentBaseKey(c, modelName, kind, namespace, name)
	}

	tokensByID := make(map[string][]string)
	addItems := func(items, opposite []relationship.SelectorItem, role string) {
		neighbors := strings.Join(selectorTokens(opposite, idToBaseKey), ",")
		token := fmt.Sprintf("%s:[%s]", role, neighbors)
		for _, item := range items {
			if item.ID == nil || *item.ID == uuid.Nil {
				continue
			}
			id := item.ID.String()
			tokensByID[id] = append(tokensByID[id], token)
		}
	}
	for _, r := range rels {
		if r == nil || r.Selectors == nil {
			continue
		}
		base := fmt.Sprintf("%s/%s/%s", r.Kind, r.RelationshipType, r.SubType)
		for _, sel := range *r.Selectors {
			addItems(sel.Allow.From, sel.Allow.To, base+":allow:from")
			addItems(sel.Allow.To, sel.Allow.From, base+":allow:to")
			if sel.Deny != nil {
				addItems(sel.Deny.From, sel.Deny.To, base+":deny:from")
				addItems(sel.Deny.To, sel.Deny.From, base+":deny:to")
			}
		}
	}
	sigs := make(map[string]string, len(tokensByID))
	for id, toks := range tokensByID {
		sort.Strings(toks)
		sigs[id] = strings.Join(toks, "|")
	}
	return sigs
}

// buildRelationshipAliasContext computes a UUID-independent alias-reference
// signature for each relationship UUID from metadata.resolvedAliases so
// duplicate relationships under --ignore-ids break ties by alias usage rather
// than input position.
func buildRelationshipAliasContext(meta *pattern.PatternFile_Metadata, compIDToKey map[string]string) map[string]string {
	if meta == nil || meta.ResolvedAliases == nil {
		return nil
	}
	tokensByRelID := make(map[string][]string)
	for rawKey, alias := range *meta.ResolvedAliases {
		if alias.RelationshipId == uuid.Nil {
			continue
		}
		relID := alias.RelationshipId.String()
		keyToken := rawKey
		if mapped, ok := compIDToKey[rawKey]; ok {
			keyToken = mapped
		} else if rawKey == relID {
			keyToken = "<self>"
		}
		tok := fmt.Sprintf("k=%s;a=%s;ip=%s;rp=%s;ir=%s;rr=%s",
			keyToken,
			remapID(alias.AliasComponentId.String(), compIDToKey, nil),
			remapID(alias.ImmediateParentId.String(), compIDToKey, nil),
			remapID(alias.ResolvedParentId.String(), compIDToKey, nil),
			strings.Join(alias.ImmediateRefFieldPath, "/"),
			strings.Join(alias.ResolvedRefFieldPath, "/"),
		)
		tokensByRelID[relID] = append(tokensByRelID[relID], tok)
	}
	sigs := make(map[string]string, len(tokensByRelID))
	for id, toks := range tokensByRelID {
		sort.Strings(toks)
		sigs[id] = strings.Join(toks, "|")
	}
	return sigs
}

// disambiguateEntities sorts items by (baseKey, canonicalJSON, tieBreak) and assigns
// collision-free keys (#2, #3, ...) when multiple items share a base key.
// Generated suffixed keys never overwrite real base keys (e.g. a real "worker#2").
// It also returns a per-entity sourceID -> finalKey map.
func disambiguateEntities(items []indexedEntity) (map[string]indexedEntity, map[string]string) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].key != items[j].key {
			return items[i].key < items[j].key
		}
		if items[i].canonicalS != items[j].canonicalS {
			return items[i].canonicalS < items[j].canonicalS
		}
		return items[i].tieBreak < items[j].tieBreak
	})

	reserved := make(map[string]bool, len(items))
	for _, item := range items {
		reserved[item.key] = true
	}

	used := make(map[string]bool, len(items))
	counts := make(map[string]int, len(items))
	result := make(map[string]indexedEntity, len(items))
	idToFinalKey := make(map[string]string, len(items))

	for _, item := range items {
		counts[item.key]++
		finalKey := item.key
		if counts[item.key] > 1 {
			suffix := counts[item.key]
			for {
				candidate := fmt.Sprintf("%s#%d", item.key, suffix)
				if !reserved[candidate] && !used[candidate] {
					finalKey = candidate
					break
				}
				suffix++
			}
		}
		used[finalKey] = true
		item.key = finalKey
		result[finalKey] = item
		if item.sourceID != "" {
			idToFinalKey[item.sourceID] = finalKey
		}
	}
	return result, idToFinalKey
}

func indexComponents(comps []*component.ComponentDefinition, rels []*relationship.RelationshipDefinition, opts DiffOptions) (map[string]indexedEntity, map[string]string, error) {
	items := make([]indexedEntity, 0, len(comps))
	var relCtx map[string]string
	if opts.IgnoreIDs {
		relCtx = buildComponentRelContext(comps, rels)
	}

	for _, c := range comps {
		if c == nil {
			continue
		}
		m, err := toGenericMap(c)
		if err != nil {
			return nil, nil, err
		}

		modelName := componentModelName(c)
		kind := c.Component.Kind
		namespace := componentNamespace(c)
		name := componentDisplayName(c)
		baseKey := buildComponentBaseKey(c, modelName, kind, namespace, name)

		if opts.IgnoreLayout {
			stripComponentLayout(m)
		}
		if opts.IgnoreIDs {
			stripComponentIDs(m)
			if c.ID != uuid.Nil && c.DisplayName == c.ID.String() {
				delete(m, "displayName")
			}
		}

		canonMap := canonicalizeValue(m).(map[string]any)
		canonBytes, _ := json.Marshal(canonMap)

		sourceID := ""
		if c.ID != uuid.Nil {
			sourceID = c.ID.String()
		}
		tieBreak := sourceID
		if opts.IgnoreIDs {
			tieBreak = relCtx[sourceID]
		}

		items = append(items, indexedEntity{
			key:        baseKey,
			sourceID:   sourceID,
			tieBreak:   tieBreak,
			data:       canonMap,
			model:      modelName,
			kind:       kind,
			namespace:  namespace,
			name:       name,
			canonicalS: string(canonBytes),
		})
	}

	indexed, idToFinalKey := disambiguateEntities(items)
	return indexed, idToFinalKey, nil
}

func indexRelationships(rels []*relationship.RelationshipDefinition, compIDToKey map[string]string, meta *pattern.PatternFile_Metadata, opts DiffOptions) (map[string]indexedEntity, map[string]string, error) {
	items := make([]indexedEntity, 0, len(rels))
	var aliasCtx map[string]string
	if opts.IgnoreIDs {
		aliasCtx = buildRelationshipAliasContext(meta, compIDToKey)
	}

	for _, r := range rels {
		if r == nil {
			continue
		}
		m, err := toGenericMap(r)
		if err != nil {
			return nil, nil, err
		}

		baseKey := buildRelationshipBaseKey(r, compIDToKey)

		if opts.IgnoreIDs {
			normalizeRelationshipIDs(m, compIDToKey)
		}
		sortRelationshipSelectors(m)

		canonMap := canonicalizeValue(m).(map[string]any)
		canonBytes, _ := json.Marshal(canonMap)

		sourceID := ""
		if r.ID != uuid.Nil {
			sourceID = r.ID.String()
		}
		tieBreak := sourceID
		if opts.IgnoreIDs {
			tieBreak = aliasCtx[sourceID]
		}

		items = append(items, indexedEntity{
			key:        baseKey,
			sourceID:   sourceID,
			tieBreak:   tieBreak,
			data:       canonMap,
			kind:       string(r.Kind),
			relType:    r.RelationshipType,
			subType:    r.SubType,
			canonicalS: string(canonBytes),
		})
	}

	indexed, idToFinalKey := disambiguateEntities(items)
	return indexed, idToFinalKey, nil
}

func sortedUnionKeys(left, right map[string]indexedEntity) []string {
	seen := make(map[string]struct{}, len(left)+len(right))
	for k := range left {
		seen[k] = struct{}{}
	}
	for k := range right {
		seen[k] = struct{}{}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func diffMaps(prefix string, left, right map[string]any, out *[]FieldDiff) {
	seen := make(map[string]struct{}, len(left)+len(right))
	for k := range left {
		seen[k] = struct{}{}
	}
	for k := range right {
		seen[k] = struct{}{}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		path := k
		if prefix != "" {
			path = prefix + "." + k
		}
		lv, inLeft := left[k]
		rv, inRight := right[k]
		switch {
		case !inLeft && inRight:
			*out = append(*out, FieldDiff{Path: path, Change: ChangeAdded, After: rv})
		case inLeft && !inRight:
			*out = append(*out, FieldDiff{Path: path, Change: ChangeRemoved, Before: lv})
		default:
			diffValues(path, lv, rv, out)
		}
	}
}

func diffValues(path string, left, right any, out *[]FieldDiff) {
	if reflect.DeepEqual(left, right) {
		return
	}

	lm, lIsMap := left.(map[string]any)
	rm, rIsMap := right.(map[string]any)
	if lIsMap && rIsMap {
		diffMaps(path, lm, rm, out)
		return
	}

	ls, lIsSlice := left.([]any)
	rs, rIsSlice := right.([]any)
	if lIsSlice && rIsSlice {
		maxLen := len(ls)
		if len(rs) > maxLen {
			maxLen = len(rs)
		}
		for i := 0; i < maxLen; i++ {
			elemPath := fmt.Sprintf("%s[%d]", path, i)
			switch {
			case i >= len(ls):
				*out = append(*out, FieldDiff{Path: elemPath, Change: ChangeAdded, After: rs[i]})
			case i >= len(rs):
				*out = append(*out, FieldDiff{Path: elemPath, Change: ChangeRemoved, Before: ls[i]})
			default:
				diffValues(elemPath, ls[i], rs[i], out)
			}
		}
		return
	}

	*out = append(*out, FieldDiff{
		Path:   path,
		Change: ChangeModified,
		Before: left,
		After:  right,
	})
}

func diffComponents(left, right map[string]indexedEntity) EntityDiff[ComponentDiffEntry] {
	var diff EntityDiff[ComponentDiffEntry]
	for _, key := range sortedUnionKeys(left, right) {
		l, inLeft := left[key]
		r, inRight := right[key]
		switch {
		case !inLeft && inRight:
			diff.Added = append(diff.Added, ComponentDiffEntry{
				Key: r.key, Model: r.model, Kind: r.kind, Namespace: r.namespace, Name: r.name,
			})
		case inLeft && !inRight:
			diff.Removed = append(diff.Removed, ComponentDiffEntry{
				Key: l.key, Model: l.model, Kind: l.kind, Namespace: l.namespace, Name: l.name,
			})
		default:
			var fields []FieldDiff
			diffMaps("", l.data, r.data, &fields)
			if len(fields) > 0 {
				diff.Modified = append(diff.Modified, ComponentDiffEntry{
					Key: l.key, Model: l.model, Kind: l.kind, Namespace: l.namespace, Name: l.name,
					FieldDiffs: fields,
				})
			}
		}
	}
	return diff
}

func diffRelationships(left, right map[string]indexedEntity) EntityDiff[RelationshipDiffEntry] {
	var diff EntityDiff[RelationshipDiffEntry]
	for _, key := range sortedUnionKeys(left, right) {
		l, inLeft := left[key]
		r, inRight := right[key]
		switch {
		case !inLeft && inRight:
			diff.Added = append(diff.Added, RelationshipDiffEntry{
				Key: r.key, Kind: r.kind, Type: r.relType, SubType: r.subType,
			})
		case inLeft && !inRight:
			diff.Removed = append(diff.Removed, RelationshipDiffEntry{
				Key: l.key, Kind: l.kind, Type: l.relType, SubType: l.subType,
			})
		default:
			var fields []FieldDiff
			diffMaps("", l.data, r.data, &fields)
			if len(fields) > 0 {
				diff.Modified = append(diff.Modified, RelationshipDiffEntry{
					Key: l.key, Kind: l.kind, Type: l.relType, SubType: l.subType,
					FieldDiffs: fields,
				})
			}
		}
	}
	return diff
}

// diffDesigns semantically compares left and right PatternFiles using opts.
func diffDesigns(leftSource string, left pattern.PatternFile, rightSource string, right pattern.PatternFile, opts DiffOptions) (*DesignDiff, error) {
	leftComps, leftIDToKey, err := indexComponents(left.Components, left.Relationships, opts)
	if err != nil {
		return nil, err
	}
	rightComps, rightIDToKey, err := indexComponents(right.Components, right.Relationships, opts)
	if err != nil {
		return nil, err
	}

	leftRels, leftRelIDToKey, err := indexRelationships(left.Relationships, leftIDToKey, left.Metadata, opts)
	if err != nil {
		return nil, err
	}
	rightRels, rightRelIDToKey, err := indexRelationships(right.Relationships, rightIDToKey, right.Metadata, opts)
	if err != nil {
		return nil, err
	}

	leftMeta, err := normalizeDesignMetadata(left, leftIDToKey, leftRelIDToKey, opts)
	if err != nil {
		return nil, err
	}
	rightMeta, err := normalizeDesignMetadata(right, rightIDToKey, rightRelIDToKey, opts)
	if err != nil {
		return nil, err
	}

	designChanges := make([]FieldDiff, 0)
	diffMaps("", leftMeta, rightMeta, &designChanges)

	compDiff := diffComponents(leftComps, rightComps)
	relDiff := diffRelationships(leftRels, rightRels)

	summary := DiffSummary{
		DesignFieldsModified:  len(designChanges),
		ComponentsAdded:       len(compDiff.Added),
		ComponentsRemoved:     len(compDiff.Removed),
		ComponentsModified:    len(compDiff.Modified),
		RelationshipsAdded:    len(relDiff.Added),
		RelationshipsRemoved:  len(relDiff.Removed),
		RelationshipsModified: len(relDiff.Modified),
	}

	hasChanges := summary.DesignFieldsModified > 0 ||
		summary.ComponentsAdded > 0 ||
		summary.ComponentsRemoved > 0 ||
		summary.ComponentsModified > 0 ||
		summary.RelationshipsAdded > 0 ||
		summary.RelationshipsRemoved > 0 ||
		summary.RelationshipsModified > 0

	return &DesignDiff{
		LeftSource:    leftSource,
		RightSource:   rightSource,
		HasChanges:    hasChanges,
		Summary:       summary,
		DesignChanges: designChanges,
		Components:    compDiff,
		Relationships: relDiff,
	}, nil
}

// escapeControlChars escapes ASCII/C1 control characters and line breaks in
// untrusted design-derived labels, keys, and field paths so they cannot spoof
// terminal output. Normal printable text is returned unchanged.
func escapeControlChars(s string) string {
	hasControl := false
	for _, r := range s {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			hasControl = true
			break
		}
	}
	if !hasControl {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			fmt.Fprintf(&b, `\u%04x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// writeDiffText prints a human-readable summary and field-level diff, returning
// any error from writing to w.
func writeDiffText(w io.Writer, d *DesignDiff) error {
	var buf bytes.Buffer
	_, _ = fmt.Fprintf(&buf, "Diff: %s -> %s\n", escapeControlChars(d.LeftSource), escapeControlChars(d.RightSource))
	if !d.HasChanges {
		_, _ = fmt.Fprintln(&buf, "No differences found.")
		_, err := w.Write(buf.Bytes())
		return err
	}

	s := d.Summary
	_, _ = fmt.Fprintf(&buf, "Summary: components (+%d -%d ~%d), relationships (+%d -%d ~%d), design fields (~%d)\n\n",
		s.ComponentsAdded, s.ComponentsRemoved, s.ComponentsModified,
		s.RelationshipsAdded, s.RelationshipsRemoved, s.RelationshipsModified,
		s.DesignFieldsModified,
	)

	if len(d.DesignChanges) > 0 {
		_, _ = fmt.Fprintln(&buf, "Design:")
		for _, fd := range d.DesignChanges {
			writeFieldDiff(&buf, fd, "  ")
		}
		_, _ = fmt.Fprintln(&buf)
	}

	if s.ComponentsAdded+s.ComponentsRemoved+s.ComponentsModified > 0 {
		_, _ = fmt.Fprintln(&buf, "Components:")
		for _, c := range d.Components.Added {
			_, _ = fmt.Fprintf(&buf, "  + %s\n", escapeControlChars(c.Key))
		}
		for _, c := range d.Components.Removed {
			_, _ = fmt.Fprintf(&buf, "  - %s\n", escapeControlChars(c.Key))
		}
		for _, c := range d.Components.Modified {
			_, _ = fmt.Fprintf(&buf, "  ~ %s\n", escapeControlChars(c.Key))
			for _, fd := range c.FieldDiffs {
				writeFieldDiff(&buf, fd, "      ")
			}
		}
		_, _ = fmt.Fprintln(&buf)
	}

	if s.RelationshipsAdded+s.RelationshipsRemoved+s.RelationshipsModified > 0 {
		_, _ = fmt.Fprintln(&buf, "Relationships:")
		for _, r := range d.Relationships.Added {
			_, _ = fmt.Fprintf(&buf, "  + %s\n", escapeControlChars(r.Key))
		}
		for _, r := range d.Relationships.Removed {
			_, _ = fmt.Fprintf(&buf, "  - %s\n", escapeControlChars(r.Key))
		}
		for _, r := range d.Relationships.Modified {
			_, _ = fmt.Fprintf(&buf, "  ~ %s\n", escapeControlChars(r.Key))
			for _, fd := range r.FieldDiffs {
				writeFieldDiff(&buf, fd, "      ")
			}
		}
	}

	_, err := w.Write(buf.Bytes())
	return err
}

func writeFieldDiff(w io.Writer, fd FieldDiff, indent string) {
	path := escapeControlChars(fd.Path)
	switch fd.Change {
	case ChangeAdded:
		_, _ = fmt.Fprintf(w, "%s+ %s: %s\n", indent, path, formatDiffValue(fd.After))
	case ChangeRemoved:
		_, _ = fmt.Fprintf(w, "%s- %s: %s\n", indent, path, formatDiffValue(fd.Before))
	default:
		_, _ = fmt.Fprintf(w, "%s~ %s: %s -> %s\n", indent, path, formatDiffValue(fd.Before), formatDiffValue(fd.After))
	}
}

func formatDiffValue(v any) string {
	if v == nil {
		return "null"
	}
	switch x := v.(type) {
	case string:
		return fmt.Sprintf("%q", x)
	case bool, float64, int:
		return fmt.Sprintf("%v", x)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprintf("%v", x)
		}
		return string(b)
	}
}
