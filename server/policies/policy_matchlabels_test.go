package policies

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// loadTagSetsDefinition loads a TagSets definition that ships with the
// Kubernetes model, so the tests follow what the server registers.
func loadTagSetsDefinition(t *testing.T) *relationship.RelationshipDefinition {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repoRoot(t), "models/kubernetes/*/*/relationships/sibling-tagsets.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no shipped TagSets definition found: %v", err)
	}
	raw, err := os.ReadFile(files[len(files)-1])
	if err != nil {
		t.Fatalf("read TagSets definition: %v", err)
	}
	var relDef relationship.RelationshipDefinition
	if err := json.Unmarshal(raw, &relDef); err != nil {
		t.Fatalf("parse TagSets definition: %v", err)
	}
	return &relDef
}

// tagSetComponent builds a Deployment whose ID depends only on its name.
func tagSetComponent(name string, config map[string]interface{}) *component.ComponentDefinition {
	comp := newTestComponent(name, "Deployment")
	comp.ID = staticUUID(name)
	comp.Configuration = config
	return comp
}

func labelsConfig(labels map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"metadata": map[string]interface{}{"labels": labels}}
}

func appLabel(value interface{}) map[string]interface{} {
	return labelsConfig(map[string]interface{}{"app": value})
}

// tagSetDesign builds a design from component configurations keyed by name.
func tagSetDesign(configs map[string]map[string]interface{}) pattern.PatternFile {
	names := make([]string, 0, len(configs))
	for name := range configs {
		names = append(names, name)
	}
	sort.Strings(names)
	design := pattern.PatternFile{SchemaVersion: "designs.meshery.io/v1beta1", Name: "tagsets"}
	for _, name := range names {
		design.Components = append(design.Components, tagSetComponent(name, configs[name]))
	}
	return design
}

func evaluateTagSets(t *testing.T, design pattern.PatternFile, relDef *relationship.RelationshipDefinition) pattern.EvaluationResponse {
	t.Helper()
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	resp, err := NewGoEngine(log).EvaluateDesign(context.Background(), design, []*relationship.RelationshipDefinition{relDef})
	if err != nil {
		t.Fatalf("EvaluateDesign failed: %v", err)
	}
	return resp
}

// evaluateEditedTagSets also compares the result with the WASM engine.
func evaluateEditedTagSets(t *testing.T, design pattern.PatternFile, relDef *relationship.RelationshipDefinition) pattern.EvaluationResponse {
	t.Helper()
	resp := evaluateTagSets(t, design, relDef)
	assertWasmMatches(t, design, []*relationship.RelationshipDefinition{relDef}, resp)
	return resp
}

// describeTagSets renders each relationship as "status label: members", sorted.
func describeTagSets(t *testing.T, design pattern.PatternFile) []string {
	t.Helper()
	names := make(map[string]string, len(design.Components))
	for _, comp := range design.Components {
		names[comp.ID.String()] = comp.DisplayName
	}
	described := []string{}
	for _, rel := range design.Relationships {
		from := (*rel.Selectors)[0].Allow.From
		members := make([]string, 0, len(from))
		for _, item := range from {
			members = append(members, names[item.ID.String()])
		}
		sort.Strings(members)
		label := (*from[0].RelationshipDefinitionSelectorsPatch.MutatorRef)[0][0]
		described = append(described, fmt.Sprintf("%s %s: %s", getRelStatus(rel), label, strings.Join(members, ",")))
	}
	sort.Strings(described)
	return described
}

func assertTagSets(t *testing.T, stage string, design pattern.PatternFile, want []string) {
	t.Helper()
	if got := describeTagSets(t, design); !reflect.DeepEqual(got, want) {
		t.Errorf("%s: TagSets = %q, want %q", stage, got, want)
	}
}

func TestTagSetsFollowLabelChanges(t *testing.T) {
	relDef := loadTagSetsDefinition(t)
	type configs = map[string]map[string]interface{}

	tests := []struct {
		name   string
		before configs
		after  configs
		// wantBefore and want are the TagSets expected before and after the edit.
		wantBefore []string
		want       []string
	}{
		{
			name:       "labels unchanged",
			before:     configs{"a": appLabel("web"), "b": appLabel("web")},
			after:      configs{"a": appLabel("web"), "b": appLabel("web")},
			wantBefore: []string{"approved app: a,b"},
			want:       []string{"approved app: a,b"},
		},
		{
			name:       "label value changed on one member",
			before:     configs{"a": appLabel("web"), "b": appLabel("web")},
			after:      configs{"a": appLabel("web"), "b": appLabel("other")},
			wantBefore: []string{"approved app: a,b"},
			want:       []string{},
		},
		{
			name:       "label removed from one member",
			before:     configs{"a": appLabel("web"), "b": appLabel("web")},
			after:      configs{"a": appLabel("web"), "b": labelsConfig(map[string]interface{}{"tier": "api"})},
			wantBefore: []string{"approved app: a,b"},
			want:       []string{},
		},
		{
			name:       "label removed from all members",
			before:     configs{"a": appLabel("web"), "b": appLabel("web")},
			after:      configs{"a": labelsConfig(map[string]interface{}{}), "b": labelsConfig(map[string]interface{}{})},
			wantBefore: []string{"approved app: a,b"},
			want:       []string{},
		},
		{
			name:       "all members moved to the same new value",
			before:     configs{"a": appLabel("web"), "b": appLabel("web")},
			after:      configs{"a": appLabel("other"), "b": appLabel("other")},
			wantBefore: []string{"approved app: a,b"},
			want:       []string{"approved app: a,b"},
		},
		{
			name:       "all members replace the label key",
			before:     configs{"a": appLabel("web"), "b": appLabel("web")},
			after:      configs{"a": labelsConfig(map[string]interface{}{"tier": "api"}), "b": labelsConfig(map[string]interface{}{"tier": "api"})},
			wantBefore: []string{"approved app: a,b"},
			want:       []string{"approved tier: a,b"},
		},
		{
			name:       "all members moved into an existing group",
			before:     configs{"a": appLabel("web"), "b": appLabel("web"), "c": appLabel("api"), "d": appLabel("api")},
			after:      configs{"a": appLabel("api"), "b": appLabel("api"), "c": appLabel("api"), "d": appLabel("api")},
			wantBefore: []string{"approved app: a,b", "approved app: c,d"},
			want:       []string{"approved app: a,b,c,d"},
		},
		{
			name:       "component joins",
			before:     configs{"a": appLabel("web"), "b": appLabel("web")},
			after:      configs{"a": appLabel("web"), "b": appLabel("web"), "c": appLabel("web")},
			wantBefore: []string{"approved app: a,b"},
			want:       []string{"approved app: a,b,c"},
		},
		{
			name:       "component leaves a group of three",
			before:     configs{"a": appLabel("web"), "b": appLabel("web"), "c": appLabel("web")},
			after:      configs{"a": appLabel("web"), "b": appLabel("web"), "c": appLabel("other")},
			wantBefore: []string{"approved app: a,b,c"},
			want:       []string{"approved app: a,b"},
		},
		{
			name: "component moves to another group",
			before: configs{
				"a": appLabel("web"), "b": appLabel("web"), "c": appLabel("web"),
				"d": appLabel("api"), "e": appLabel("api"),
			},
			after: configs{
				"a": appLabel("web"), "b": appLabel("web"), "c": appLabel("api"),
				"d": appLabel("api"), "e": appLabel("api"),
			},
			wantBefore: []string{"approved app: a,b,c", "approved app: d,e"},
			want:       []string{"approved app: a,b", "approved app: c,d,e"},
		},
		{
			name: "only the changed label is affected",
			before: configs{
				"a": labelsConfig(map[string]interface{}{"app": "web", "tier": "api"}),
				"b": labelsConfig(map[string]interface{}{"app": "web", "tier": "api"}),
			},
			after: configs{
				"a": labelsConfig(map[string]interface{}{"app": "web", "tier": "api"}),
				"b": labelsConfig(map[string]interface{}{"app": "other", "tier": "api"}),
			},
			wantBefore: []string{"approved app: a,b", "approved tier: a,b"},
			want:       []string{"approved tier: a,b"},
		},
		{
			name:       "non-string label values",
			before:     configs{"a": appLabel(1), "b": appLabel(1), "c": appLabel(nil), "d": appLabel(nil)},
			after:      configs{"a": appLabel(1), "b": appLabel(1), "c": appLabel(nil), "d": appLabel(nil)},
			wantBefore: []string{"approved app: a,b", "approved app: c,d"},
			want:       []string{"approved app: a,b", "approved app: c,d"},
		},
		{
			name:       "member loses its labels",
			before:     configs{"a": appLabel("web"), "b": appLabel("web"), "c": appLabel("web")},
			after:      configs{"a": appLabel("web"), "b": appLabel("web"), "c": {"metadata": map[string]interface{}{"labels": nil}}},
			wantBefore: []string{"approved app: a,b,c"},
			want:       []string{"approved app: a,b"},
		},
		{
			name:       "member loses its metadata",
			before:     configs{"a": appLabel("web"), "b": appLabel("web")},
			after:      configs{"a": {}, "b": appLabel("web")},
			wantBefore: []string{"approved app: a,b"},
			want:       []string{},
		},
		{
			name:       "member loses its configuration",
			before:     configs{"a": appLabel("web"), "b": appLabel("web")},
			after:      configs{"a": nil, "b": appLabel("web")},
			wantBefore: []string{"approved app: a,b"},
			want:       []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := evaluateTagSets(t, tagSetDesign(tt.before), relDef).Design
			assertTagSets(t, "before the edit", first, tt.wantBefore)

			edited := tagSetDesign(tt.after)
			edited.Relationships = first.Relationships
			second := evaluateEditedTagSets(t, edited, relDef).Design
			assertTagSets(t, "after the edit", second, tt.want)

			fresh := evaluateTagSets(t, tagSetDesign(tt.after), relDef).Design
			assertTagSets(t, "from scratch", fresh, tt.want)

			again := evaluateTagSets(t, second, relDef)
			if len(again.Actions) != 0 {
				t.Errorf("evaluating again without edits produced %d actions, want 0", len(again.Actions))
			}
			assertTagSets(t, "evaluated again", again.Design, tt.want)
		})
	}
}

// TestDeletedTagSetDoesNotCoverSameKeyDifferentValue checks that a deleted
// app=web TagSet does not suppress rediscovery after both members move to app=api.
func TestDeletedTagSetDoesNotCoverSameKeyDifferentValue(t *testing.T) {
	relDef := loadTagSetsDefinition(t)
	first := evaluateTagSets(t, tagSetDesign(map[string]map[string]interface{}{
		"a": appLabel("web"),
		"b": appLabel("web"),
	}), relDef).Design
	assertTagSets(t, "before the edit", first, []string{"approved app: a,b"})

	edited := tagSetDesign(map[string]map[string]interface{}{
		"a": appLabel("api"),
		"b": appLabel("api"),
	})
	edited.Relationships = first.Relationships
	for _, rel := range edited.Relationships {
		setRelStatus(rel, StatusDeleted)
	}

	second := evaluateEditedTagSets(t, edited, relDef).Design
	assertTagSets(t, "after the value change", second, []string{"approved app: a,b"})
}

// Identification stops at maxMatchLabels groups, so an edit can push a valid
// TagSet out of that window. It still matches the labels and must be kept.
func TestTagSetsBeyondGroupLimitAreKept(t *testing.T) {
	relDef := loadTagSetsDefinition(t)
	configs := map[string]map[string]interface{}{"z1": appLabel("zz"), "z2": appLabel("zz")}
	first := evaluateTagSets(t, tagSetDesign(configs), relDef).Design
	assertTagSets(t, "before the edit", first, []string{"approved app: z1,z2"})

	want := []string{"approved app: z1,z2"}
	for i := range maxMatchLabels {
		one, two := fmt.Sprintf("m%02d-1", i), fmt.Sprintf("m%02d-2", i)
		value := fmt.Sprintf("group-%02d", i)
		configs[one], configs[two] = appLabel(value), appLabel(value)
		want = append(want, fmt.Sprintf("approved app: %s,%s", one, two))
	}
	sort.Strings(want)

	edited := tagSetDesign(configs)
	edited.Relationships = first.Relationships
	second := evaluateEditedTagSets(t, edited, relDef).Design
	assertTagSets(t, "after the edit", second, want)

	again := evaluateTagSets(t, second, relDef)
	if len(again.Actions) != 0 {
		t.Errorf("evaluating again without edits produced %d actions, want 0", len(again.Actions))
	}
	assertTagSets(t, "evaluated again", again.Design, want)
}

// An aliased component takes its labels from its parent, so a TagSet has to
// follow changes to the parent's configuration.
func TestTagSetsFollowAliasedLabels(t *testing.T) {
	relDef := loadTagSetsDefinition(t)
	newDesign := func(templateApp string) pattern.PatternFile {
		design := tagSetDesign(map[string]map[string]interface{}{
			"alias":  nil,
			"parent": {"spec": map[string]interface{}{"template": appLabel(templateApp)}},
			"pod":    appLabel("web"),
		})
		aliases := map[string]core.ResolvedAlias{
			staticUUID("alias").String(): {
				ResolvedParentId:     staticUUID("parent"),
				ResolvedRefFieldPath: []string{"configuration", "spec", "template"},
			},
		}
		design.Metadata = &pattern.PatternFile_Metadata{ResolvedAliases: &aliases}
		return design
	}

	first := evaluateTagSets(t, newDesign("web"), relDef).Design
	assertTagSets(t, "before the edit", first, []string{"approved app: alias,pod"})

	unchanged := evaluateTagSets(t, first, relDef)
	if len(unchanged.Actions) != 0 {
		t.Errorf("evaluating again without edits produced %d actions, want 0", len(unchanged.Actions))
	}

	edited := newDesign("other")
	edited.Relationships = first.Relationships
	assertTagSets(t, "after the edit", evaluateEditedTagSets(t, edited, relDef).Design, []string{})
}

func TestMatchLabelsPolicyIsInvalid(t *testing.T) {
	relDef := loadTagSetsDefinition(t)
	// Each case identifies the TagSet in valid and checks it against stale.
	valid := tagSetDesign(map[string]map[string]interface{}{"a": appLabel("web"), "b": appLabel("web")})
	stale := tagSetDesign(map[string]map[string]interface{}{"a": appLabel("web"), "b": appLabel("other")})

	tests := []struct {
		name string
		edit func(rel *relationship.RelationshipDefinition)
		want bool
	}{
		{
			name: "approved TagSet",
			edit: func(rel *relationship.RelationshipDefinition) { setRelStatus(rel, StatusApproved) },
			want: true,
		},
		{
			name: "identified TagSet is kept",
			edit: func(rel *relationship.RelationshipDefinition) { setRelStatus(rel, StatusIdentified) },
		},
		{
			name: "no status",
			edit: func(rel *relationship.RelationshipDefinition) { rel.Status = nil },
		},
		{
			name: "no patch",
			edit: func(rel *relationship.RelationshipDefinition) {
				setRelStatus(rel, StatusApproved)
				for i := range (*rel.Selectors)[0].Allow.From {
					(*rel.Selectors)[0].Allow.From[i].RelationshipDefinitionSelectorsPatch = nil
				}
			},
		},
		{
			name: "no mutatorRef",
			edit: func(rel *relationship.RelationshipDefinition) {
				setRelStatus(rel, StatusApproved)
				for i := range (*rel.Selectors)[0].Allow.From {
					(*rel.Selectors)[0].Allow.From[i].RelationshipDefinitionSelectorsPatch.MutatorRef = nil
				}
			},
		},
		{
			name: "mutatorRef is a configuration path",
			edit: func(rel *relationship.RelationshipDefinition) {
				setRelStatus(rel, StatusApproved)
				for i := range (*rel.Selectors)[0].Allow.From {
					ref := relationship.MutatorRef{{"configuration", "metadata", "name"}}
					(*rel.Selectors)[0].Allow.From[i].RelationshipDefinitionSelectorsPatch.MutatorRef = &ref
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			identified := (&MatchLabelsPolicy{}).IdentifyRelationship(relDef, &valid)
			if len(identified) != 1 {
				t.Fatalf("identified %d TagSets, want 1", len(identified))
			}
			tt.edit(identified[0])
			if got := (&MatchLabelsPolicy{}).IsInvalid(identified[0], &stale); got != tt.want {
				t.Errorf("IsInvalid() = %v, want %v", got, tt.want)
			}
		})
	}
}
