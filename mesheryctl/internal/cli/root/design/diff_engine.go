package design

import (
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

		sort.SliceStable(out, func(i, j int) bool {
			bi, _ := json.Marshal(out[i])
			bj, _ := json.Marshal(out[j])
			return string(bi) < string(bj)
		})

		return out
	default:
		return v
	}
}

func normalizeDesignMetadata(pf pattern.PatternFile, opts DiffOptions) (map[string]any, error) {
	m, err := toGenericMap(pf)
	if err != nil {
		return nil, err
	}

	delete(m, "components")
	delete(m, "relationships")

	if opts.IgnoreIDs {
		delete(m, "id")
	}

	return canonicalizeValue(m).(map[string]any), nil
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

func stripRelationshipIDs(m map[string]any) {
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
						if itemMap, ok := rawItem.(map[string]any); ok {
							delete(itemMap, "id")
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
	if c.DisplayName != "" {
		return c.DisplayName
	}

	if c.Configuration != nil {
		if meta, ok := c.Configuration["metadata"].(map[string]any); ok {
			if name, ok := meta["name"].(string); ok {
				return name
			}
		}
	}

	return ""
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
			from := selectorTokens(sel.Allow.From, compIDToKey)
			to := selectorTokens(sel.Allow.To, compIDToKey)
			endpoints = append(endpoints, fmt.Sprintf("[%s]->[%s]", strings.Join(from, ","), strings.Join(to, ",")))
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

// disambiguateEntities sorts items by (baseKey, canonicalJSON) and appends #2, #3...
// only when two items in the same design share the exact same base key.
func disambiguateEntities(items []indexedEntity) (map[string]indexedEntity, map[string]string) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].key != items[j].key {
			return items[i].key < items[j].key
		}
		return items[i].canonicalS < items[j].canonicalS
	})

	counts := make(map[string]int, len(items))
	result := make(map[string]indexedEntity, len(items))
	firstKey := make(map[string]string, len(items))

	for _, item := range items {
		counts[item.key]++
		finalKey := item.key
		if counts[item.key] > 1 {
			finalKey = fmt.Sprintf("%s#%d", item.key, counts[item.key])
		} else {
			firstKey[item.key] = finalKey
		}
		item.key = finalKey
		result[finalKey] = item
	}
	return result, firstKey
}

func indexComponents(comps []*component.ComponentDefinition, opts DiffOptions) (map[string]indexedEntity, map[string]string, error) {
	items := make([]indexedEntity, 0, len(comps))
	idToBaseKey := make(map[string]string, len(comps))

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
		}

		canonMap := canonicalizeValue(m).(map[string]any)
		canonBytes, _ := json.Marshal(canonMap)

		if c.ID != uuid.Nil {
			idToBaseKey[c.ID.String()] = baseKey
		}

		items = append(items, indexedEntity{
			key:        baseKey,
			data:       canonMap,
			model:      modelName,
			kind:       kind,
			namespace:  namespace,
			name:       name,
			canonicalS: string(canonBytes),
		})
	}

	// Sort deterministically before disambiguating duplicate logical keys so
	// reordering alone never swaps #1 and #2.
	indexed, reassigned := disambiguateEntities(items)
	idToFinalKey := make(map[string]string, len(idToBaseKey))
	for id, baseKey := range idToBaseKey {
		if finalKey, ok := reassigned[baseKey]; ok {
			idToFinalKey[id] = finalKey
		} else {
			idToFinalKey[id] = baseKey
		}
	}
	return indexed, idToFinalKey, nil
}

func indexRelationships(rels []*relationship.RelationshipDefinition, compIDToKey map[string]string, opts DiffOptions) (map[string]indexedEntity, error) {
	items := make([]indexedEntity, 0, len(rels))

	for _, r := range rels {
		if r == nil {
			continue
		}
		m, err := toGenericMap(r)
		if err != nil {
			return nil, err
		}

		baseKey := buildRelationshipBaseKey(r, compIDToKey)

		if opts.IgnoreIDs {
			stripRelationshipIDs(m)
		}

		canonMap := canonicalizeValue(m).(map[string]any)
		canonBytes, _ := json.Marshal(canonMap)

		items = append(items, indexedEntity{
			key:        baseKey,
			data:       canonMap,
			kind:       string(r.Kind),
			relType:    r.RelationshipType,
			subType:    r.SubType,
			canonicalS: string(canonBytes),
		})
	}

	indexed, _ := disambiguateEntities(items)
	return indexed, nil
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
	leftMeta, err := normalizeDesignMetadata(left, opts)
	if err != nil {
		return nil, err
	}
	rightMeta, err := normalizeDesignMetadata(right, opts)
	if err != nil {
		return nil, err
	}

	designChanges := make([]FieldDiff, 0)
	diffMaps("", leftMeta, rightMeta, &designChanges)

	leftComps, leftIDToKey, err := indexComponents(left.Components, opts)
	if err != nil {
		return nil, err
	}
	rightComps, rightIDToKey, err := indexComponents(right.Components, opts)
	if err != nil {
		return nil, err
	}

	leftRels, err := indexRelationships(left.Relationships, leftIDToKey, opts)
	if err != nil {
		return nil, err
	}
	rightRels, err := indexRelationships(right.Relationships, rightIDToKey, opts)
	if err != nil {
		return nil, err
	}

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

// writeDiffText prints a human-readable summary and field-level diff.
func writeDiffText(w io.Writer, d *DesignDiff) {
	_, _ = fmt.Fprintf(w, "Diff: %s -> %s\n", d.LeftSource, d.RightSource)
	if !d.HasChanges {
		_, _ = fmt.Fprintln(w, "No differences found.")
		return
	}

	s := d.Summary
	_, _ = fmt.Fprintf(w, "Summary: components (+%d -%d ~%d), relationships (+%d -%d ~%d), design fields (~%d)\n\n",
		s.ComponentsAdded, s.ComponentsRemoved, s.ComponentsModified,
		s.RelationshipsAdded, s.RelationshipsRemoved, s.RelationshipsModified,
		s.DesignFieldsModified,
	)

	if len(d.DesignChanges) > 0 {
		_, _ = fmt.Fprintln(w, "Design:")
		for _, fd := range d.DesignChanges {
			writeFieldDiff(w, fd, "  ")
		}
		_, _ = fmt.Fprintln(w)
	}

	if s.ComponentsAdded+s.ComponentsRemoved+s.ComponentsModified > 0 {
		_, _ = fmt.Fprintln(w, "Components:")
		for _, c := range d.Components.Added {
			_, _ = fmt.Fprintf(w, "  + %s\n", c.Key)
		}
		for _, c := range d.Components.Removed {
			_, _ = fmt.Fprintf(w, "  - %s\n", c.Key)
		}
		for _, c := range d.Components.Modified {
			_, _ = fmt.Fprintf(w, "  ~ %s\n", c.Key)
			for _, fd := range c.FieldDiffs {
				writeFieldDiff(w, fd, "      ")
			}
		}
		_, _ = fmt.Fprintln(w)
	}

	if s.RelationshipsAdded+s.RelationshipsRemoved+s.RelationshipsModified > 0 {
		_, _ = fmt.Fprintln(w, "Relationships:")
		for _, r := range d.Relationships.Added {
			_, _ = fmt.Fprintf(w, "  + %s\n", r.Key)
		}
		for _, r := range d.Relationships.Removed {
			_, _ = fmt.Fprintf(w, "  - %s\n", r.Key)
		}
		for _, r := range d.Relationships.Modified {
			_, _ = fmt.Fprintf(w, "  ~ %s\n", r.Key)
			for _, fd := range r.FieldDiffs {
				writeFieldDiff(w, fd, "      ")
			}
		}
	}
}

func writeFieldDiff(w io.Writer, fd FieldDiff, indent string) {
	switch fd.Change {
	case ChangeAdded:
		_, _ = fmt.Fprintf(w, "%s+ %s: %s\n", indent, fd.Path, formatDiffValue(fd.After))
	case ChangeRemoved:
		_, _ = fmt.Fprintf(w, "%s- %s: %s\n", indent, fd.Path, formatDiffValue(fd.Before))
	default:
		_, _ = fmt.Fprintf(w, "%s~ %s: %s -> %s\n", indent, fd.Path, formatDiffValue(fd.Before), formatDiffValue(fd.After))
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
