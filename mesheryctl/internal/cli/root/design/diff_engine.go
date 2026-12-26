package design

import (
	"encoding/json"
	"sort"

	pattern "github.com/meshery/schemas/models/v1beta3/design"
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
