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
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeTestComp(id uuid.UUID, modelName, kind, namespace, name string, replicas int, x, y float64) *component.ComponentDefinition {
	return &component.ComponentDefinition{
		ID:             id,
		DisplayName:    name,
		ModelReference: model.ModelReference{Name: modelName},
		Component:      component.Component{Kind: kind, Version: "apps/v1"},
		Configuration: map[string]any{
			"metadata": map[string]any{"namespace": namespace},
			"spec":     map[string]any{"replicas": float64(replicas)},
		},
		Styles: &core.ComponentStyles{
			Position: &struct {
				X float64 `json:"x" yaml:"x"`
				Y float64 `json:"y" yaml:"y"`
			}{X: x, Y: y},
			AdditionalProperties: map[string]any{"x": x, "y": y},
		},
	}
}

func makeTestRel(id uuid.UUID, kind, relType, subType string, fromID, toID uuid.UUID) *relationship.RelationshipDefinition {
	sels := relationship.SelectorSet{
		{
			Allow: relationship.Selector{
				From: []relationship.SelectorItem{{ID: &fromID}},
				To:   []relationship.SelectorItem{{ID: &toID}},
			},
		},
	}
	return &relationship.RelationshipDefinition{
		ID:               id,
		Kind:             relationship.RelationshipDefinitionKind(kind),
		RelationshipType: relType,
		SubType:          subType,
		Selectors:        &sels,
	}
}

func TestDiffDesigns_IdenticalAndReordered(t *testing.T) {
	id1 := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	id2 := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	relID := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")

	c1 := makeTestComp(id1, "kubernetes", "Deployment", "default", "web", 2, 10, 20)
	c2 := makeTestComp(id2, "kubernetes", "Service", "default", "web-svc", 1, 30, 40)

	left := pattern.PatternFile{
		Name:          "demo",
		Version:       "0.1.0",
		Components:    []*component.ComponentDefinition{c1, c2},
		Relationships: []*relationship.RelationshipDefinition{makeTestRel(relID, "edge", "binding", "network", id2, id1)},
	}
	right := pattern.PatternFile{
		Name:          "demo",
		Version:       "0.1.0",
		Components:    []*component.ComponentDefinition{c2, c1},
		Relationships: []*relationship.RelationshipDefinition{makeTestRel(relID, "edge", "binding", "network", id2, id1)},
	}

	diff, err := diffDesigns("left.yaml", left, "right.yaml", right, DiffOptions{})
	require.NoError(t, err)
	assert.False(t, diff.HasChanges)
	assert.Equal(t, DiffSummary{}, diff.Summary)
}

func TestDiffDesigns_IgnoreLayoutAndIDs(t *testing.T) {
	idL1 := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	idL2 := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	idR1 := uuid.FromStringOrNil("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	idR2 := uuid.FromStringOrNil("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")

	left := pattern.PatternFile{
		ID:            uuid.FromStringOrNil("00000000-0000-4000-8000-000000000001"),
		Name:          "demo",
		Components:    []*component.ComponentDefinition{makeTestComp(idL1, "kubernetes", "Deployment", "default", "web", 2, 10, 20), makeTestComp(idL2, "kubernetes", "Service", "default", "web-svc", 1, 30, 40)},
		Relationships: []*relationship.RelationshipDefinition{makeTestRel(uuid.Must(uuid.NewV4()), "edge", "binding", "network", idL2, idL1)},
	}
	right := pattern.PatternFile{
		ID:            uuid.FromStringOrNil("00000000-0000-4000-8000-000000000002"),
		Name:          "demo",
		Components:    []*component.ComponentDefinition{makeTestComp(idR1, "kubernetes", "Deployment", "default", "web", 2, 500, 600), makeTestComp(idR2, "kubernetes", "Service", "default", "web-svc", 1, 700, 800)},
		Relationships: []*relationship.RelationshipDefinition{makeTestRel(uuid.Must(uuid.NewV4()), "edge", "binding", "network", idR2, idR1)},
	}

	rawDiff, err := diffDesigns("l", left, "r", right, DiffOptions{})
	require.NoError(t, err)
	assert.True(t, rawDiff.HasChanges)

	cleanDiff, err := diffDesigns("l", left, "r", right, DiffOptions{IgnoreLayout: true, IgnoreIDs: true})
	require.NoError(t, err)
	assert.False(t, cleanDiff.HasChanges, "expected no diff when ignoring layout and IDs, got %+v", cleanDiff)
}

func TestDiffDesigns_AddedRemovedModified(t *testing.T) {
	idWeb := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	idOld := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	idNew := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")
	idRelOld := uuid.FromStringOrNil("44444444-4444-4444-8444-444444444444")
	idRelNew := uuid.FromStringOrNil("55555555-5555-4555-8555-555555555555")

	left := pattern.PatternFile{
		Name: "app",
		Components: []*component.ComponentDefinition{
			makeTestComp(idWeb, "kubernetes", "Deployment", "default", "web", 2, 0, 0),
			makeTestComp(idOld, "kubernetes", "ConfigMap", "default", "old-cm", 1, 0, 0),
		},
		Relationships: []*relationship.RelationshipDefinition{
			makeTestRel(idRelOld, "edge", "binding", "network", idOld, idWeb),
		},
	}
	right := pattern.PatternFile{
		Name: "app",
		Components: []*component.ComponentDefinition{
			makeTestComp(idWeb, "kubernetes", "Deployment", "default", "web", 5, 0, 0),
			makeTestComp(idNew, "kubernetes", "Service", "default", "web-svc", 1, 0, 0),
		},
		Relationships: []*relationship.RelationshipDefinition{
			makeTestRel(idRelNew, "edge", "binding", "network", idNew, idWeb),
		},
	}

	diff, err := diffDesigns("v1.yaml", left, "v2.yaml", right, DiffOptions{})
	require.NoError(t, err)
	assert.True(t, diff.HasChanges)
	assert.Equal(t, 1, diff.Summary.ComponentsAdded)
	assert.Equal(t, 1, diff.Summary.ComponentsRemoved)
	assert.Equal(t, 1, diff.Summary.ComponentsModified)
	assert.Equal(t, 1, diff.Summary.RelationshipsAdded)
	assert.Equal(t, 1, diff.Summary.RelationshipsRemoved)

	mod := diff.Components.Modified[0]
	assert.Equal(t, "kubernetes/Deployment/default/web", mod.Key)
	require.Len(t, mod.FieldDiffs, 1)
	assert.Equal(t, "configuration.spec.replicas", mod.FieldDiffs[0].Path)
	assert.Equal(t, float64(2), mod.FieldDiffs[0].Before)
	assert.Equal(t, float64(5), mod.FieldDiffs[0].After)

	var buf bytes.Buffer
	require.NoError(t, writeDiffText(&buf, diff))
	assert.Contains(t, buf.String(), "configuration.spec.replicas: 2 -> 5")
}

func TestDiffDesigns_DuplicateLogicalIdentities(t *testing.T) {
	c1 := makeTestComp(uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111"), "kubernetes", "Deployment", "default", "worker", 1, 0, 0)
	c2 := makeTestComp(uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222"), "kubernetes", "Deployment", "default", "worker", 3, 0, 0)

	left := pattern.PatternFile{Components: []*component.ComponentDefinition{c1, c2}}
	right := pattern.PatternFile{Components: []*component.ComponentDefinition{c2, c1}}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{})
	require.NoError(t, err)
	assert.False(t, diff.HasChanges)
}

func TestDiffDesigns_NestedConfigPatchesAndMetadata(t *testing.T) {
	id := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	left := pattern.PatternFile{
		Name:    "app",
		Version: "0.1.0",
		Components: []*component.ComponentDefinition{{
			ID:             id,
			DisplayName:    "api",
			ModelReference: model.ModelReference{Name: "kubernetes"},
			Component:      component.Component{Kind: "Deployment"},
			Configuration: map[string]any{
				"metadata": map[string]any{"namespace": "prod", "labels": map[string]any{"tier": "backend", "old": "true"}},
				"spec":     map[string]any{"ports": []any{float64(80)}},
			},
			Metadata: component.ComponentDefinition_Metadata{
				AdditionalProperties: map[string]any{
					"whiteboardData": map[string]any{"style": map[string]any{"z-index": 10}},
				},
			},
		}},
	}
	right := pattern.PatternFile{
		Name:    "app",
		Version: "0.2.0",
		Components: []*component.ComponentDefinition{{
			ID:             id,
			DisplayName:    "api",
			ModelReference: model.ModelReference{Name: "kubernetes"},
			Component:      component.Component{Kind: "Deployment"},
			Configuration: map[string]any{
				"metadata": map[string]any{"namespace": "prod", "labels": map[string]any{"tier": "api", "env": "prod"}},
				"spec":     map[string]any{"ports": []any{float64(80), float64(443)}},
			},
			Metadata: component.ComponentDefinition_Metadata{
				AdditionalProperties: map[string]any{
					"whiteboardData": map[string]any{"style": map[string]any{"z-index": 99}},
				},
			},
		}},
	}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{IgnoreLayout: true})
	require.NoError(t, err)
	assert.Equal(t, 1, diff.Summary.DesignFieldsModified)
	assert.Equal(t, "version", diff.DesignChanges[0].Path)

	require.Len(t, diff.Components.Modified, 1)
	paths := make([]string, 0, len(diff.Components.Modified[0].FieldDiffs))
	for _, fd := range diff.Components.Modified[0].FieldDiffs {
		paths = append(paths, fd.Path)
	}
	assert.Contains(t, paths, "configuration.metadata.labels.env")
	assert.Contains(t, paths, "configuration.metadata.labels.old")
	assert.Contains(t, paths, "configuration.metadata.labels.tier")
	assert.Contains(t, paths, "configuration.spec.ports[1]")
	assert.NotContains(t, paths, "metadata.whiteboardData.style.z-index")
}

func TestDiffDesigns_OrderedSlicesArePreserved(t *testing.T) {
	id := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	left := pattern.PatternFile{
		Components: []*component.ComponentDefinition{{
			ID:             id,
			DisplayName:    "app",
			ModelReference: model.ModelReference{Name: "kubernetes"},
			Component:      component.Component{Kind: "Deployment"},
			Configuration: map[string]any{
				"spec": map[string]any{
					"containers": []any{map[string]any{"command": []any{"echo", "hello"}}},
				},
			},
		}},
	}
	right := pattern.PatternFile{
		Components: []*component.ComponentDefinition{{
			ID:             id,
			DisplayName:    "app",
			ModelReference: model.ModelReference{Name: "kubernetes"},
			Component:      component.Component{Kind: "Deployment"},
			Configuration: map[string]any{
				"spec": map[string]any{
					"containers": []any{map[string]any{"command": []any{"hello", "echo"}}},
				},
			},
		}},
	}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{})
	require.NoError(t, err)
	assert.True(t, diff.HasChanges, "reordered command slice must report a diff")
	require.Len(t, diff.Components.Modified, 1)
}

func TestDiffDesigns_DuplicateComponentRetargetWithIgnoreIDs(t *testing.T) {
	w1 := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	w2 := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	svc := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")
	relID := uuid.FromStringOrNil("44444444-4444-4444-8444-444444444444")

	c1 := makeTestComp(w1, "kubernetes", "Deployment", "default", "worker", 1, 0, 0)
	c2 := makeTestComp(w2, "kubernetes", "Deployment", "default", "worker", 3, 0, 0)
	s := makeTestComp(svc, "kubernetes", "Service", "default", "svc", 1, 0, 0)

	left := pattern.PatternFile{
		Components:    []*component.ComponentDefinition{c1, c2, s},
		Relationships: []*relationship.RelationshipDefinition{makeTestRel(relID, "edge", "binding", "network", svc, w1)},
	}
	right := pattern.PatternFile{
		Components:    []*component.ComponentDefinition{c1, c2, s},
		Relationships: []*relationship.RelationshipDefinition{makeTestRel(relID, "edge", "binding", "network", svc, w2)},
	}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{IgnoreIDs: true})
	require.NoError(t, err)
	assert.True(t, diff.HasChanges, "retargeting relationship from worker to worker#2 must be detected")
	assert.Equal(t, 1, diff.Summary.RelationshipsAdded)
	assert.Equal(t, 1, diff.Summary.RelationshipsRemoved)
}

func TestDiffDesigns_SuffixKeyDoesNotCollideWithLiteralKey(t *testing.T) {
	w1 := makeTestComp(uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111"), "kubernetes", "Deployment", "default", "worker", 1, 0, 0)
	w2 := makeTestComp(uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222"), "kubernetes", "Deployment", "default", "worker", 2, 0, 0)
	wHash2 := makeTestComp(uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333"), "kubernetes", "Deployment", "default", "worker#2", 5, 0, 0)

	left := pattern.PatternFile{Components: []*component.ComponentDefinition{w1, w2, wHash2}}
	right := pattern.PatternFile{Components: []*component.ComponentDefinition{w1, wHash2}}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{})
	require.NoError(t, err)
	assert.True(t, diff.HasChanges)
	assert.Equal(t, 1, diff.Summary.ComponentsRemoved)
}

func TestDiffDesigns_GeneratedUUIDDisplayNameUsesMetadataName(t *testing.T) {
	idL := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	idR := uuid.FromStringOrNil("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")

	left := pattern.PatternFile{Components: []*component.ComponentDefinition{{
		ID:             idL,
		DisplayName:    idL.String(),
		ModelReference: model.ModelReference{Name: "kubernetes"},
		Component:      component.Component{Kind: "Deployment"},
		Configuration:  map[string]any{"metadata": map[string]any{"name": "web", "namespace": "default"}},
	}}}
	right := pattern.PatternFile{Components: []*component.ComponentDefinition{{
		ID:             idR,
		DisplayName:    idR.String(),
		ModelReference: model.ModelReference{Name: "kubernetes"},
		Component:      component.Component{Kind: "Deployment"},
		Configuration:  map[string]any{"metadata": map[string]any{"name": "web", "namespace": "default"}},
	}}}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{IgnoreIDs: true})
	require.NoError(t, err)
	assert.False(t, diff.HasChanges, "generated UUID displayName should fall back to metadata.name, got %+v", diff)
}

func TestDiffDesigns_DenySelectorRetargetWithIgnoreIDs(t *testing.T) {
	c1 := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	c2 := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	src := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")
	relID := uuid.FromStringOrNil("44444444-4444-4444-8444-444444444444")

	makeDenyRel := func(denyTo uuid.UUID) *relationship.RelationshipDefinition {
		sels := relationship.SelectorSet{{
			Allow: relationship.Selector{From: []relationship.SelectorItem{{ID: &src}}},
			Deny:  &relationship.Selector{To: []relationship.SelectorItem{{ID: &denyTo}}},
		}}
		return &relationship.RelationshipDefinition{
			ID:               relID,
			Kind:             relationship.RelationshipDefinitionKind("edge"),
			RelationshipType: "binding",
			SubType:          "network",
			Selectors:        &sels,
		}
	}

	comps := []*component.ComponentDefinition{
		makeTestComp(src, "kubernetes", "Service", "default", "svc", 1, 0, 0),
		makeTestComp(c1, "kubernetes", "Deployment", "default", "a", 1, 0, 0),
		makeTestComp(c2, "kubernetes", "Deployment", "default", "b", 1, 0, 0),
	}
	left := pattern.PatternFile{Components: comps, Relationships: []*relationship.RelationshipDefinition{makeDenyRel(c1)}}
	right := pattern.PatternFile{Components: comps, Relationships: []*relationship.RelationshipDefinition{makeDenyRel(c2)}}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{IgnoreIDs: true})
	require.NoError(t, err)
	assert.True(t, diff.HasChanges, "retargeting deny selector must be detected even with --ignore-ids")
}

func TestDiffDesigns_ResolvedAliasesNormalizedWithIgnoreIDs(t *testing.T) {
	idL := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	idLP := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	relL := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")

	idR := uuid.FromStringOrNil("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	idRP := uuid.FromStringOrNil("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")
	relR := uuid.FromStringOrNil("cccccccc-cccc-4ccc-8ccc-cccccccccccc")

	makeDesign := func(aliasID, parentID, relID uuid.UUID) pattern.PatternFile {
		aliases := map[string]core.ResolvedAlias{
			aliasID.String(): {
				AliasComponentId:  aliasID,
				ImmediateParentId: parentID,
				ResolvedParentId:  parentID,
				RelationshipId:    relID,
			},
		}
		return pattern.PatternFile{
			Metadata: &pattern.PatternFile_Metadata{ResolvedAliases: &aliases},
			Components: []*component.ComponentDefinition{
				makeTestComp(aliasID, "kubernetes", "Container", "default", "c", 1, 0, 0),
				makeTestComp(parentID, "kubernetes", "Deployment", "default", "d", 1, 0, 0),
			},
			Relationships: []*relationship.RelationshipDefinition{
				makeTestRel(relID, "hierarchical", "parent", "alias", aliasID, parentID),
			},
		}
	}

	diff, err := diffDesigns("l", makeDesign(idL, idLP, relL), "r", makeDesign(idR, idRP, relR), DiffOptions{IgnoreIDs: true})
	require.NoError(t, err)
	assert.False(t, diff.HasChanges, "regenerated alias UUIDs should normalize cleanly, got %+v", diff)
}

func TestWriteDiffText_EscapesControlChars(t *testing.T) {
	d := &DesignDiff{
		LeftSource:  "left\x1b[31m.yaml",
		RightSource: "right\nspoofed.yaml",
		HasChanges:  true,
		Summary:     DiffSummary{ComponentsAdded: 1},
		Components: EntityDiff[ComponentDiffEntry]{
			Added: []ComponentDiffEntry{{Key: "k8s/Deploy/ns/bad\n+ fake"}},
		},
	}
	var buf bytes.Buffer
	require.NoError(t, writeDiffText(&buf, d))
	out := buf.String()
	assert.NotContains(t, out, "\x1b[31m")
	assert.NotContains(t, out, "right\nspoofed")
	assert.Contains(t, out, `\u001b[31m`)
	assert.Contains(t, out, `bad\u000a+ fake`)
}

func TestDiffDesigns_ReorderedSelectorsIgnored(t *testing.T) {
	idA := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	idB := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	idC := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")
	relID := uuid.FromStringOrNil("44444444-4444-4444-8444-444444444444")

	selsLeft := relationship.SelectorSet{
		{Allow: relationship.Selector{From: []relationship.SelectorItem{{ID: &idA}, {ID: &idB}}, To: []relationship.SelectorItem{{ID: &idC}}}},
		{Allow: relationship.Selector{From: []relationship.SelectorItem{{ID: &idC}}, To: []relationship.SelectorItem{{ID: &idA}}}},
	}
	selsRight := relationship.SelectorSet{
		{Allow: relationship.Selector{From: []relationship.SelectorItem{{ID: &idC}}, To: []relationship.SelectorItem{{ID: &idA}}}},
		{Allow: relationship.Selector{From: []relationship.SelectorItem{{ID: &idB}, {ID: &idA}}, To: []relationship.SelectorItem{{ID: &idC}}}},
	}

	comps := []*component.ComponentDefinition{
		makeTestComp(idA, "kubernetes", "Service", "default", "a", 1, 0, 0),
		makeTestComp(idB, "kubernetes", "Service", "default", "b", 1, 0, 0),
		makeTestComp(idC, "kubernetes", "Deployment", "default", "c", 1, 0, 0),
	}
	left := pattern.PatternFile{Components: comps, Relationships: []*relationship.RelationshipDefinition{{
		ID: relID, Kind: relationship.RelationshipDefinitionKind("edge"), RelationshipType: "binding", SubType: "network", Selectors: &selsLeft,
	}}}
	right := pattern.PatternFile{Components: comps, Relationships: []*relationship.RelationshipDefinition{{
		ID: relID, Kind: relationship.RelationshipDefinitionKind("edge"), RelationshipType: "binding", SubType: "network", Selectors: &selsRight,
	}}}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{})
	require.NoError(t, err)
	assert.False(t, diff.HasChanges, "reordered selector sets/endpoints must not produce a diff, got %+v", diff)
}

func TestDiffDesigns_IdenticalComponentsSwappedUUIDsWithIgnoreIDs(t *testing.T) {
	// On the left, the targeted worker has the smaller UUID.
	// On the right, the targeted worker has the larger UUID.
	w1L := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	w2L := uuid.FromStringOrNil("99999999-9999-4999-8999-999999999999")
	w1R := uuid.FromStringOrNil("88888888-8888-4888-8888-888888888888")
	w2R := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	svcL := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")
	svcR := uuid.FromStringOrNil("44444444-4444-4444-8444-444444444444")

	left := pattern.PatternFile{
		Components: []*component.ComponentDefinition{
			makeTestComp(w1L, "kubernetes", "Deployment", "default", "worker", 1, 0, 0),
			makeTestComp(w2L, "kubernetes", "Deployment", "default", "worker", 1, 0, 0),
			makeTestComp(svcL, "kubernetes", "Service", "default", "svc", 1, 0, 0),
		},
		Relationships: []*relationship.RelationshipDefinition{
			makeTestRel(uuid.FromStringOrNil("55555555-5555-4555-8555-555555555555"), "edge", "binding", "network", svcL, w1L),
		},
	}
	right := pattern.PatternFile{
		Components: []*component.ComponentDefinition{
			makeTestComp(w1R, "kubernetes", "Deployment", "default", "worker", 1, 0, 0),
			makeTestComp(w2R, "kubernetes", "Deployment", "default", "worker", 1, 0, 0),
			makeTestComp(svcR, "kubernetes", "Service", "default", "svc", 1, 0, 0),
		},
		Relationships: []*relationship.RelationshipDefinition{
			makeTestRel(uuid.FromStringOrNil("66666666-6666-4666-8666-666666666666"), "edge", "binding", "network", svcR, w1R),
		},
	}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{IgnoreIDs: true})
	require.NoError(t, err)
	assert.False(t, diff.HasChanges, "regenerating UUIDs on identical components must not flip tie-breaking, got %+v", diff)
}

func TestDiffDesigns_IdenticalComponentsDifferentNeighborsReversedOrderWithIgnoreIDs(t *testing.T) {
	w1 := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	w2 := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	svcA := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")
	svcB := uuid.FromStringOrNil("44444444-4444-4444-8444-444444444444")

	worker1 := makeTestComp(w1, "kubernetes", "Deployment", "default", "worker", 1, 0, 0)
	worker2 := makeTestComp(w2, "kubernetes", "Deployment", "default", "worker", 1, 0, 0)
	serviceA := makeTestComp(svcA, "kubernetes", "Service", "default", "svc-a", 1, 0, 0)
	serviceB := makeTestComp(svcB, "kubernetes", "Service", "default", "svc-b", 1, 0, 0)

	rels := []*relationship.RelationshipDefinition{
		makeTestRel(uuid.FromStringOrNil("55555555-5555-4555-8555-555555555555"), "edge", "binding", "network", svcA, w1),
		makeTestRel(uuid.FromStringOrNil("66666666-6666-4666-8666-666666666666"), "edge", "binding", "network", svcB, w2),
	}

	left := pattern.PatternFile{
		Components:    []*component.ComponentDefinition{worker1, worker2, serviceA, serviceB},
		Relationships: rels,
	}
	right := pattern.PatternFile{
		// Only component order is reversed; worker1 still links to svc-a and worker2 to svc-b.
		Components:    []*component.ComponentDefinition{worker2, worker1, serviceB, serviceA},
		Relationships: rels,
	}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{IgnoreIDs: true})
	require.NoError(t, err)
	assert.False(t, diff.HasChanges, "reversing identical workers linked to different services must not report a diff under IgnoreIDs, got %+v", diff)
}

func TestDiffDesigns_DuplicateRelationshipsReversedOrderWithResolvedAliases(t *testing.T) {
	aliasID := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	parentID := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	rel1ID := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")
	rel2ID := uuid.FromStringOrNil("44444444-4444-4444-8444-444444444444")

	comps := []*component.ComponentDefinition{
		makeTestComp(aliasID, "kubernetes", "Container", "default", "c", 1, 0, 0),
		makeTestComp(parentID, "kubernetes", "Deployment", "default", "d", 1, 0, 0),
	}
	aliases := map[string]core.ResolvedAlias{
		aliasID.String(): {
			AliasComponentId:      aliasID,
			ImmediateParentId:     parentID,
			ResolvedParentId:      parentID,
			RelationshipId:        rel1ID,
			ImmediateRefFieldPath: []string{"spec", "containers"},
		},
	}
	r1 := makeTestRel(rel1ID, "hierarchical", "parent", "alias", aliasID, parentID)
	r2 := makeTestRel(rel2ID, "hierarchical", "parent", "alias", aliasID, parentID)

	left := pattern.PatternFile{
		Metadata:      &pattern.PatternFile_Metadata{ResolvedAliases: &aliases},
		Components:    comps,
		Relationships: []*relationship.RelationshipDefinition{r1, r2},
	}
	right := pattern.PatternFile{
		Metadata:      &pattern.PatternFile_Metadata{ResolvedAliases: &aliases},
		Components:    comps,
		Relationships: []*relationship.RelationshipDefinition{r2, r1},
	}

	diff, err := diffDesigns("l", left, "r", right, DiffOptions{IgnoreIDs: true})
	require.NoError(t, err)
	assert.False(t, diff.HasChanges, "reversing duplicate relationships referenced by resolvedAliases must not report a diff under IgnoreIDs, got %+v", diff)
}
