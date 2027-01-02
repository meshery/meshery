package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/errors"
	_events "github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	component "github.com/meshery/schemas/models/v1beta2/component"
	relationship "github.com/meshery/schemas/models/v1beta2/relationship"
	design "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildDesignPostBody returns a JSON body that wraps a minimal PatternFile
// under the provided key. The PatternFile carries a name so tests can
// assert which spelling "won" when multiple spellings are present. Values
// are json-escaped via json.Marshal so names containing quotes, newlines,
// or backslashes do not produce invalid JSON.
func buildDesignPostBody(key, designName string) string {
	patternFile := map[string]any{
		"id":            "00000000-0000-0000-0000-000000000000",
		"name":          designName,
		"schemaVersion": "designs.meshery.io/v1beta1",
		"version":       "0.0.1",
		"components":    []any{},
		"relationships": []any{},
	}
	body := map[string]any{
		"name": "envelope",
		key:    patternFile,
	}
	out, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// buildDesignPostBodyMulti returns a JSON body with multiple design-file
// spellings present, each carrying a distinct name so precedence tests
// can assert which spelling won.
func buildDesignPostBodyMulti(entries map[string]string) string {
	body := map[string]any{"name": "e"}
	for key, designName := range entries {
		body[key] = map[string]any{
			"id":            "00000000-0000-0000-0000-000000000000",
			"name":          designName,
			"schemaVersion": "designs.meshery.io/v1beta1",
			"version":       "0.0.1",
			"components":    []any{},
			"relationships": []any{},
		}
	}
	out, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// TestDesignPostPayload_UnmarshalAcceptsAllDesignFileKeyFlavors locks in
// the deprecation-window contract for POST /api/pattern: the handler
// accepts the canonical `designFile`, the alternate `patternFile`, and
// the legacy snake_case spellings `design_file` and `pattern_file`.
// Canonical camelCase wins over legacy; `designFile` wins over
// `patternFile` when both are present.
func TestDesignPostPayload_UnmarshalAcceptsAllDesignFileKeyFlavors(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantName string
	}{
		{
			name:     "canonical designFile only",
			body:     buildDesignPostBody("designFile", "from-designFile"),
			wantName: "from-designFile",
		},
		{
			name:     "alternate patternFile only",
			body:     buildDesignPostBody("patternFile", "from-patternFile"),
			wantName: "from-patternFile",
		},
		{
			name:     "legacy design_file only",
			body:     buildDesignPostBody("design_file", "from-design_file"),
			wantName: "from-design_file",
		},
		{
			name:     "legacy pattern_file only",
			body:     buildDesignPostBody("pattern_file", "from-pattern_file"),
			wantName: "from-pattern_file",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got DesignPostPayload
			if err := json.Unmarshal([]byte(tc.body), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.DesignFile.Name != tc.wantName {
				t.Errorf("DesignFile.Name = %q, want %q", got.DesignFile.Name, tc.wantName)
			}
		})
	}
}

// TestDesignPostPayload_UnmarshalPrecedenceCanonicalWins locks the
// canonical-wins-on-conflict rule: when multiple spellings of the
// design-file field are present in one payload, `designFile` wins over
// every other spelling, and `patternFile` wins over the snake_case
// legacies. This is important because clients migrating incrementally
// may temporarily emit both spellings.
func TestDesignPostPayload_UnmarshalPrecedenceCanonicalWins(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantName string
	}{
		{
			name:     "designFile beats patternFile",
			body:     buildDesignPostBodyMulti(map[string]string{"designFile": "canonical", "patternFile": "alternate"}),
			wantName: "canonical",
		},
		{
			name:     "designFile beats design_file",
			body:     buildDesignPostBodyMulti(map[string]string{"designFile": "canonical", "design_file": "legacy-snake"}),
			wantName: "canonical",
		},
		{
			name:     "patternFile beats design_file",
			body:     buildDesignPostBodyMulti(map[string]string{"patternFile": "alternate", "design_file": "legacy-snake"}),
			wantName: "alternate",
		},
		{
			name:     "design_file beats pattern_file",
			body:     buildDesignPostBodyMulti(map[string]string{"design_file": "design-legacy", "pattern_file": "pattern-legacy"}),
			wantName: "design-legacy",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got DesignPostPayload
			if err := json.Unmarshal([]byte(tc.body), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.DesignFile.Name != tc.wantName {
				t.Errorf("DesignFile.Name = %q, want %q (precedence violated)", got.DesignFile.Name, tc.wantName)
			}
		})
	}
}

// TestDesignPostPayload_UnmarshalAllSpellingsAbsentZeroes verifies that
// a payload containing none of the four design-file spellings leaves
// DesignFile at its zero value and does NOT return an error. This
// matches stdlib json.Unmarshal behavior for omitted fields.
func TestDesignPostPayload_UnmarshalAllSpellingsAbsentZeroes(t *testing.T) {
	var got DesignPostPayload
	if err := json.Unmarshal([]byte(`{"name":"envelope-only"}`), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Name != "envelope-only" {
		t.Errorf("Name = %q, want %q", got.Name, "envelope-only")
	}
	if got.DesignFile.Name != "" {
		t.Errorf("DesignFile.Name = %q, want empty when no design-file spelling present", got.DesignFile.Name)
	}
}

// TestDesignPostPayload_UnmarshalResetsDesignFileOnReuse locks in
// stdlib json.Unmarshal semantics: when a single DesignPostPayload is
// reused across decodes, the DesignFile field must reset to its zero
// value before the second payload is applied. Otherwise a prior
// decode's components/relationships could leak into the next request.
func TestDesignPostPayload_UnmarshalResetsDesignFileOnReuse(t *testing.T) {
	var p DesignPostPayload
	first := buildDesignPostBody("designFile", "first-design")
	if err := json.Unmarshal([]byte(first), &p); err != nil {
		t.Fatalf("first unmarshal: %v", err)
	}
	if p.DesignFile.Name != "first-design" {
		t.Fatalf("prime decode wrong: DesignFile.Name = %q", p.DesignFile.Name)
	}
	// Second payload has no design-file spelling at all; DesignFile
	// must reset to zero rather than carry "first-design" forward.
	if err := json.Unmarshal([]byte(`{"name":"second-envelope"}`), &p); err != nil {
		t.Fatalf("second unmarshal: %v", err)
	}
	if p.DesignFile.Name != "" {
		t.Errorf("DesignFile.Name leaked stale value %q across reuse", p.DesignFile.Name)
	}
	if p.Name != "second-envelope" {
		t.Errorf("Name = %q, want %q", p.Name, "second-envelope")
	}
}

// TestDesignPostPayload_MarshalEmitsBothDesignFileKeyFlavors locks in
// the deprecation-window contract: MarshalJSON emits both the
// canonical `designFile` key AND the legacy `design_file` key so any
// external consumer still reading either spelling keeps working while
// they migrate. Once all known consumers have migrated, MarshalJSON
// and this test can be dropped.
func TestDesignPostPayload_MarshalEmitsBothDesignFileKeyFlavors(t *testing.T) {
	var p DesignPostPayload
	body := buildDesignPostBody("designFile", "round-trip")
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("seed unmarshal: %v", err)
	}
	out, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Assert against top-level JSON keys rather than substring-matching
	// the serialized output: the latter can false-pass if the same
	// substrings ever appear inside nested objects or escaped strings.
	var top map[string]json.RawMessage
	if err := json.Unmarshal(out, &top); err != nil {
		t.Fatalf("could not re-decode marshal output to top-level keys: %v (out=%s)", err, string(out))
	}
	for _, wantKey := range []string{"designFile", "design_file"} {
		if _, ok := top[wantKey]; !ok {
			t.Errorf("marshal output missing top-level key %q; got keys %v", wantKey, topLevelKeys(top))
		}
	}
}

func topLevelKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// -----------------------------------------------------------------------------
// MesheryPatternPOSTRequestBody wrapper-key dual-accept tests
// -----------------------------------------------------------------------------

// buildPatternPostBody returns a JSON body that wraps a minimal
// DesignPostPayload (carrying a name) under the provided wrapper key.
// Tests use the inner design name to assert which spelling "won" when
// multiple spellings are present.
func buildPatternPostBody(key, designName string) string {
	inner := map[string]any{
		"id":   "00000000-0000-0000-0000-000000000000",
		"name": designName,
	}
	body := map[string]any{
		"name": "envelope",
		key:    inner,
	}
	out, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// buildPatternPostBodyMulti returns a JSON body with multiple wrapper
// spellings present, each carrying a distinct inner name so precedence
// tests can assert which spelling won.
func buildPatternPostBodyMulti(entries map[string]string) string {
	body := map[string]any{"name": "e"}
	for key, innerName := range entries {
		body[key] = map[string]any{
			"id":   "00000000-0000-0000-0000-000000000000",
			"name": innerName,
		}
	}
	out, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// TestMesheryPatternPOSTRequestBody_UnmarshalAcceptsBothSpellings locks
// in the deprecation-window contract for POST /api/pattern: the
// handler accepts both the canonical `patternData` (camelCase) and the
// legacy `pattern_data` (snake_case) wrapper keys.
func TestMesheryPatternPOSTRequestBody_UnmarshalAcceptsBothSpellings(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantName string
	}{
		{
			name:     "canonical patternData only",
			body:     buildPatternPostBody("patternData", "from-patternData"),
			wantName: "from-patternData",
		},
		{
			name:     "legacy pattern_data only",
			body:     buildPatternPostBody("pattern_data", "from-pattern_data"),
			wantName: "from-pattern_data",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got MesheryPatternPOSTRequestBody
			if err := json.Unmarshal([]byte(tc.body), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.PatternData == nil {
				t.Fatalf("PatternData is nil, want populated")
			}
			if got.PatternData.Name != tc.wantName {
				t.Errorf("PatternData.Name = %q, want %q", got.PatternData.Name, tc.wantName)
			}
		})
	}
}

// TestMesheryPatternPOSTRequestBody_UnmarshalPrecedenceCanonicalWins
// locks the canonical-wins rule: when both `patternData` and
// `pattern_data` are present in one payload, the canonical camelCase
// spelling wins. Migrating clients temporarily emit both.
func TestMesheryPatternPOSTRequestBody_UnmarshalPrecedenceCanonicalWins(t *testing.T) {
	body := buildPatternPostBodyMulti(map[string]string{
		"patternData":  "canonical",
		"pattern_data": "legacy",
	})
	var got MesheryPatternPOSTRequestBody
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.PatternData == nil {
		t.Fatalf("PatternData is nil, want canonical")
	}
	if got.PatternData.Name != "canonical" {
		t.Errorf("PatternData.Name = %q, want %q (precedence violated)", got.PatternData.Name, "canonical")
	}
}

// TestMesheryPatternPOSTRequestBody_UnmarshalAbsentZeroes verifies that
// a payload omitting both wrapper spellings leaves PatternData nil
// without returning an error, matching stdlib json.Unmarshal behavior.
func TestMesheryPatternPOSTRequestBody_UnmarshalAbsentZeroes(t *testing.T) {
	var got MesheryPatternPOSTRequestBody
	if err := json.Unmarshal([]byte(`{"name":"envelope-only"}`), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Name != "envelope-only" {
		t.Errorf("Name = %q, want %q", got.Name, "envelope-only")
	}
	if got.PatternData != nil {
		t.Errorf("PatternData = %+v, want nil", got.PatternData)
	}
}

// TestMesheryPatternPOSTRequestBody_UnmarshalResetsOnReuse locks in
// stdlib json.Unmarshal semantics across decodes: when a single
// MesheryPatternPOSTRequestBody is reused, PatternData must reset to
// nil if the next payload omits both spellings — otherwise stale
// design data leaks across requests.
func TestMesheryPatternPOSTRequestBody_UnmarshalResetsOnReuse(t *testing.T) {
	var p MesheryPatternPOSTRequestBody
	first := buildPatternPostBody("patternData", "first-design")
	if err := json.Unmarshal([]byte(first), &p); err != nil {
		t.Fatalf("first unmarshal: %v", err)
	}
	if p.PatternData == nil || p.PatternData.Name != "first-design" {
		t.Fatalf("prime decode wrong: %+v", p.PatternData)
	}
	if err := json.Unmarshal([]byte(`{"name":"second-envelope"}`), &p); err != nil {
		t.Fatalf("second unmarshal: %v", err)
	}
	if p.PatternData != nil {
		t.Errorf("PatternData leaked stale value %+v across reuse", p.PatternData)
	}
	if p.Name != "second-envelope" {
		t.Errorf("Name = %q, want %q", p.Name, "second-envelope")
	}
}

// -----------------------------------------------------------------------------
// MesheryPatternUPDATERequestBody wrapper-key dual-accept tests
// -----------------------------------------------------------------------------

// buildPatternUpdateBody returns a JSON body for PUT /api/pattern.
// The MesheryPattern wrapped under patternKey carries a name; the
// cytoscape payload is wrapped under cytoscapeKey as a plain string.
// Empty key strings skip emitting that wrapper.
func buildPatternUpdateBody(patternKey, patternName, cytoscapeKey, cytoscapeVal string) string {
	body := map[string]any{
		"name": "envelope",
		"url":  "",
	}
	if patternKey != "" {
		body[patternKey] = map[string]any{
			"id":   "00000000-0000-0000-0000-000000000000",
			"name": patternName,
		}
	}
	if cytoscapeKey != "" {
		body[cytoscapeKey] = cytoscapeVal
	}
	out, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// TestMesheryPatternUPDATERequestBody_UnmarshalPatternDataAcceptsBothSpellings
// locks in the dual-accept contract on PatternData for PUT /api/pattern.
func TestMesheryPatternUPDATERequestBody_UnmarshalPatternDataAcceptsBothSpellings(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantName string
	}{
		{
			name:     "canonical patternData only",
			body:     buildPatternUpdateBody("patternData", "from-patternData", "", ""),
			wantName: "from-patternData",
		},
		{
			name:     "legacy pattern_data only",
			body:     buildPatternUpdateBody("pattern_data", "from-pattern_data", "", ""),
			wantName: "from-pattern_data",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got MesheryPatternUPDATERequestBody
			if err := json.Unmarshal([]byte(tc.body), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.PatternData == nil {
				t.Fatalf("PatternData is nil, want populated")
			}
			if got.PatternData.Name != tc.wantName {
				t.Errorf("PatternData.Name = %q, want %q", got.PatternData.Name, tc.wantName)
			}
		})
	}
}

// TestMesheryPatternUPDATERequestBody_UnmarshalCytoscapeAcceptsBothSpellings
// locks in the dual-accept contract on CytoscapeJSON for PUT /api/pattern.
func TestMesheryPatternUPDATERequestBody_UnmarshalCytoscapeAcceptsBothSpellings(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "canonical cytoscapeJSON only",
			body: buildPatternUpdateBody("", "", "cytoscapeJSON", "graph-canonical"),
			want: "graph-canonical",
		},
		{
			name: "legacy cytoscape_json only",
			body: buildPatternUpdateBody("", "", "cytoscape_json", "graph-legacy"),
			want: "graph-legacy",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got MesheryPatternUPDATERequestBody
			if err := json.Unmarshal([]byte(tc.body), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.CytoscapeJSON != tc.want {
				t.Errorf("CytoscapeJSON = %q, want %q", got.CytoscapeJSON, tc.want)
			}
		})
	}
}

// TestMesheryPatternUPDATERequestBody_UnmarshalPrecedenceCanonicalWins
// locks the canonical-wins rule: when both spellings are present on
// either field, the camelCase spelling wins.
func TestMesheryPatternUPDATERequestBody_UnmarshalPrecedenceCanonicalWins(t *testing.T) {
	raw, err := json.Marshal(map[string]any{
		"name":           "envelope",
		"patternData":    map[string]any{"id": "00000000-0000-0000-0000-000000000000", "name": "canonical"},
		"pattern_data":   map[string]any{"id": "00000000-0000-0000-0000-000000000000", "name": "legacy"},
		"cytoscapeJSON":  "canonical-graph",
		"cytoscape_json": "legacy-graph",
	})
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	var got MesheryPatternUPDATERequestBody
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.PatternData == nil || got.PatternData.Name != "canonical" {
		t.Errorf("PatternData = %+v, want name=%q", got.PatternData, "canonical")
	}
	if got.CytoscapeJSON != "canonical-graph" {
		t.Errorf("CytoscapeJSON = %q, want %q", got.CytoscapeJSON, "canonical-graph")
	}
}

// TestMesheryPatternUPDATERequestBody_UnmarshalAbsentZeroes verifies that
// a payload containing neither PatternData spelling nor either
// CytoscapeJSON spelling leaves both fields at zero values without
// returning an error.
func TestMesheryPatternUPDATERequestBody_UnmarshalAbsentZeroes(t *testing.T) {
	var got MesheryPatternUPDATERequestBody
	if err := json.Unmarshal([]byte(`{"name":"envelope-only"}`), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Name != "envelope-only" {
		t.Errorf("Name = %q, want %q", got.Name, "envelope-only")
	}
	if got.PatternData != nil {
		t.Errorf("PatternData = %+v, want nil", got.PatternData)
	}
	if got.CytoscapeJSON != "" {
		t.Errorf("CytoscapeJSON = %q, want empty", got.CytoscapeJSON)
	}
}

// TestMesheryPatternUPDATERequestBody_UnmarshalResetsOnReuse locks in
// reuse semantics: a reused MesheryPatternUPDATERequestBody must reset
// PatternData to nil and CytoscapeJSON to "" when the next payload
// omits both spellings.
func TestMesheryPatternUPDATERequestBody_UnmarshalResetsOnReuse(t *testing.T) {
	var p MesheryPatternUPDATERequestBody
	first := buildPatternUpdateBody("patternData", "first-design", "cytoscapeJSON", "first-graph")
	if err := json.Unmarshal([]byte(first), &p); err != nil {
		t.Fatalf("first unmarshal: %v", err)
	}
	if p.PatternData == nil || p.PatternData.Name != "first-design" {
		t.Fatalf("prime decode PatternData wrong: %+v", p.PatternData)
	}
	if p.CytoscapeJSON != "first-graph" {
		t.Fatalf("prime decode CytoscapeJSON = %q, want %q", p.CytoscapeJSON, "first-graph")
	}
	if err := json.Unmarshal([]byte(`{"name":"second-envelope"}`), &p); err != nil {
		t.Fatalf("second unmarshal: %v", err)
	}
	if p.PatternData != nil {
		t.Errorf("PatternData leaked stale value %+v across reuse", p.PatternData)
	}
	if p.CytoscapeJSON != "" {
		t.Errorf("CytoscapeJSON leaked stale value %q across reuse", p.CytoscapeJSON)
	}
	if p.Name != "second-envelope" {
		t.Errorf("Name = %q, want %q", p.Name, "second-envelope")
	}
}

// Compile-time type reference: pulls models into the test graph so the
// MesheryPattern field type resolves without introducing import churn
// if the test file grows additional model-backed cases later.
var _ = models.MesheryPattern{}

type legacyHelmProvider struct {
	*mockPatternSourceProvider
	stored *models.MesheryPattern
}

func (p *legacyHelmProvider) SaveMesheryPattern(_ string, pattern *models.MesheryPattern) ([]byte, error) {
	p.stored = pattern
	return json.Marshal([]*models.MesheryPattern{pattern})
}

func TestVerifyAndConvertToDesignDoesNotSaveStaleHelmChart(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")
	h := &Handler{registryManager: rm, log: newTestLogger(t)}
	ctx := context.WithValue(t.Context(), models.TokenCtxKey, "test-token")
	id := uuid.Must(uuid.NewV4())
	source := packageHelmChart(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"values.yaml": "worker:\n  enabled: false\n",
		"templates/shop.yaml": deploymentTemplate("api", "api:1") +
			"{{ if .Values.worker.enabled }}\n" + deploymentTemplate("worker", "worker:1") + "{{ end }}\n",
	})
	imported, _, err := ConvertFileToDesign(FileToImport{FileName: "shop.tgz", Data: source}, rm, h.log)
	require.NoError(t, err)
	require.Len(t, imported.Components, 2)
	assert.Equal(t, "worker", imported.Components[1].DisplayName)
	require.NotNil(t, imported.Components[1].Status)
	assert.Equal(t, component.Ignored, *imported.Components[1].Status)

	for name, current := range map[string]*models.MesheryPattern{
		"edited":  {ID: &id, PatternFile: "newer edit"},
		"deleted": nil,
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := &models.MesheryPattern{
				ID: &id, Name: "shop.tgz",
				Type: sql.NullString{String: string(core.HelmChart), Valid: true},
			}
			provider := &legacyHelmProvider{
				mockPatternSourceProvider: &mockPatternSourceProvider{sourceContent: source},
				stored:                    current,
			}
			require.NoError(t, h.VerifyAndConvertToDesign(ctx, snapshot, provider))
			assert.True(t, provider.stored == current, "read replaced the %s design", name)
			assert.Equal(t, source, snapshot.SourceContent)
			var file design.PatternFile
			require.NoError(t, encoding.Unmarshal([]byte(snapshot.PatternFile), &file))
			require.Len(t, file.Components, 1)
			assert.Equal(t, "api", file.Components[0].DisplayName)
			assert.Equal(t, "0.0.1", file.Version, "a read left the snapshot unversioned")
		})
	}
}

func expectedLegacyDesignName(displayName string) string {
	names := map[string]string{
		"shop.tgz":    "shop",
		"shop":        "shop",
		"shop.TGZ":    "shop",
		"shop.TAR.GZ": "shop",
		"shop.tGz":    "shop",
		"shop.Tar.Gz": "shop",
		"shop.v1":     "shop.v1",
		"shop-1.2.3":  "shop-1.2.3",
	}
	return names[displayName]
}

func TestVerifyAndConvertToDesignKeepsHelmComponentIDsAcrossReads(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")
	h := &Handler{registryManager: rm, log: newTestLogger(t)}
	ctx := context.WithValue(t.Context(), models.TokenCtxKey, "test-token")
	source := packageHelmChart(t, map[string]string{
		"Chart.yaml": "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"templates/shop.yaml": deploymentTemplate("api", "api:1") + deploymentTemplate("api", "api:2") +
			deploymentTemplate("web", "web:1") +
			"---\napiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api, namespace: other}\n",
	})

	read := func(id uuid.UUID, name string) []uuid.UUID {
		snapshot := &models.MesheryPattern{
			ID: &id, Name: name,
			Type: sql.NullString{String: string(core.HelmChart), Valid: true},
		}
		provider := &legacyHelmProvider{mockPatternSourceProvider: &mockPatternSourceProvider{sourceContent: source}}
		require.NoError(t, h.VerifyAndConvertToDesign(ctx, snapshot, provider))
		assert.Nil(t, provider.stored, "a read saved the design")
		var file design.PatternFile
		require.NoError(t, encoding.Unmarshal([]byte(snapshot.PatternFile), &file))
		assert.Equal(t, expectedLegacyDesignName(name), file.Name, "the design name for display name %q", name)
		assert.Equal(t, "0.0.1", file.Version, "a read advanced or dropped the version")
		ids := make([]uuid.UUID, 0, len(file.Components))
		for _, c := range file.Components {
			ids = append(ids, c.ID)
		}
		return ids
	}

	id := uuid.Must(uuid.NewV4())
	first := read(id, "shop.tgz")
	require.Len(t, first, 4)
	unique := map[uuid.UUID]struct{}{}
	for _, cid := range first {
		unique[cid] = struct{}{}
	}
	assert.Len(t, unique, 4, "resources share a component ID")
	assert.Equal(t, first, read(id, "shop.tgz"))
	assert.Equal(t, first, read(id, "shop"))
	assert.Equal(t, first, read(id, "shop.v1"))
	assert.Equal(t, first, read(id, "shop-1.2.3"))
	assert.Equal(t, first, read(id, "shop.TGZ"))
	assert.Equal(t, first, read(id, "shop.TAR.GZ"))
	assert.Equal(t, first, read(id, "shop.tGz"))
	assert.Equal(t, first, read(id, "shop.Tar.Gz"))
	for _, cid := range read(uuid.Must(uuid.NewV4()), "shop.tgz") {
		assert.NotContains(t, first, cid, "another design reused a component ID")
	}

	imported, _, err := ConvertFileToDesign(FileToImport{FileName: "shop.tgz", Data: source}, rm, h.log)
	require.NoError(t, err)
	again, _, err := ConvertFileToDesign(FileToImport{FileName: "shop.tgz", Data: source}, rm, h.log)
	require.NoError(t, err)
	assert.NotEqual(t, imported.Components[0].ID, again.Components[0].ID, "an import reused a component ID")
}

func TestVerifyAndConvertToDesignSetsHelmDocumentID(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")
	h := &Handler{registryManager: rm, log: newTestLogger(t)}
	ctx := context.WithValue(t.Context(), models.TokenCtxKey, "test-token")
	source := packageHelmChart(t, map[string]string{
		"Chart.yaml":          "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"templates/shop.yaml": deploymentTemplate("api", "api:1"),
	})
	provider := &legacyHelmProvider{mockPatternSourceProvider: &mockPatternSourceProvider{sourceContent: source}}
	seen := map[uuid.UUID]bool{}
	for _, name := range []string{"shop", "shop.tgz"} {
		id := uuid.Must(uuid.NewV4())
		snapshot := &models.MesheryPattern{
			ID: &id, Name: name,
			Type: sql.NullString{String: string(core.HelmChart), Valid: true},
		}
		require.NoError(t, h.VerifyAndConvertToDesign(ctx, snapshot, provider))
		var file design.PatternFile
		require.NoError(t, encoding.Unmarshal([]byte(snapshot.PatternFile), &file))
		assert.Equal(t, id, file.ID, name)
		assert.False(t, seen[file.ID], "two designs shared a document ID")
		seen[file.ID] = true
		assert.Equal(t, id, *snapshot.ID, "the record ID changed")
	}
}

// TestConvertFileToDesign_UnsupportedExtensionWrappedAsErrConvertToDesign
// guards the contract that VerifyAndConvertToDesign promotes raw
// ConvertFileToDesign failures into MeshKit-wrapped errors. Without a
// wrap, regressions back to `return err` would silently strip MeshKit
// metadata from the JSON envelope returned to the client. This test
// asserts that:
//  1. ConvertFileToDesign produces an error for an unsupported file
//     extension (the cheapest deterministic failure path that does not
//     require a registry, temp-FS, or fixture data).
//  2. Wrapping that error with ErrConvertToDesign rewrites the MeshKit
//     code to ErrConvertToDesignCode, which is what
//     VerifyAndConvertToDesign at line 450 of meshery_pattern_handler.go
//     returns to the handler.
func TestConvertFileToDesign_UnsupportedExtensionWrappedAsErrConvertToDesign(t *testing.T) {
	log := newTestLogger(t)

	// A bogus extension is rejected by SanitizeFile before any registry
	// or pattern-engine work, so passing a nil registry is safe.
	_, _, err := ConvertFileToDesign(FileToImport{
		Data:     []byte("not a real design"),
		FileName: "fixture.unsupported",
	}, nil, log)
	if err == nil {
		t.Fatal("ConvertFileToDesign accepted an unsupported extension; expected a sanitization failure")
	}

	wrapped := ErrConvertToDesign(err)
	if got, want := errors.GetCode(wrapped), ErrConvertToDesignCode; got != want {
		t.Fatalf("ErrConvertToDesign produced code %q, want %q", got, want)
	}
}

// TestErrEncodePattern_PreservesMeshKitCode mirrors the guard above for
// the encoding.Marshal failure path inside VerifyAndConvertToDesign at
// line 455 of meshery_pattern_handler.go: a regression back to
// `return err` would surface a raw stdlib error with no MeshKit code,
// and the JSON envelope sent to clients would lose its
// code/severity/remediation metadata. The Marshal failure is hard to
// reach deterministically without depending on internal pattern shape,
// so this test asserts the simpler invariant: ErrEncodePattern
// rewrites whatever it wraps to ErrEncodePatternCode.
func TestErrEncodePattern_PreservesMeshKitCode(t *testing.T) {
	wrapped := ErrEncodePattern(json.Unmarshal([]byte("not-json"), &struct{}{}))
	if got, want := errors.GetCode(wrapped), ErrEncodePatternCode; got != want {
		t.Fatalf("ErrEncodePattern produced code %q, want %q", got, want)
	}
}

// TestBuildDesignSavedEventMetadata_UsesCanonicalCamelCaseKeys pins
// the canonical camelCase keys emitted into event_trackers.metadata on
// design-save. Production carried 263,378 rows of legacy snake_case
// `history_title` before this flip; this test guards against
// regression and ensures the legacy spelling cannot be re-introduced
// silently.
func TestBuildDesignSavedEventMetadata_UsesCanonicalCamelCaseKeys(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	df := design.PatternFile{
		ID:            id,
		Name:          "test-design",
		SchemaVersion: "designs.meshery.io/v1beta3",
		Version:       "0.0.1",
		Components:    make([]*component.ComponentDefinition, 3),
		Relationships: make([]*relationship.RelationshipDefinition, 5),
	}

	metadata := buildDesignSavedEventMetadata(df, "http://meshery.test")

	// Canonical camelCase keys MUST be present.
	require.Contains(t, metadata, "historyTitle")
	require.Contains(t, metadata, "design")
	require.Contains(t, metadata, "doclink")
	assert.Equal(t, "http://meshery.test/extension/meshmap?mode=design&design="+id.String(), metadata["designLink"])

	// Legacy snake_case key MUST NOT be present.
	require.NotContains(t, metadata, "history_title")
	assertNoBannedDesignEventMetadataKeys(t, metadata)

	// historyTitle reflects version + counts so future contributors
	// don't repurpose the helper without keeping the user-visible label
	// coherent.
	assert.Contains(t, metadata["historyTitle"], "Version 0.0.1")
	assert.Contains(t, metadata["historyTitle"], "3 components")
	assert.Contains(t, metadata["historyTitle"], "5 relationships")

	// The design is identified, never embedded.
	assert.Equal(t, id, metadata["designId"])
	assert.Equal(t, "test-design", metadata["designName"])
	assert.Equal(t, "0.0.1", metadata["designVersion"])

	// `design` sub-object carries only the design's id and name: the
	// notification center's "Saved design" link reads it.
	designSub, ok := metadata["design"].(map[string]interface{})
	require.True(t, ok, "design field should be a map")
	assert.Equal(t, map[string]interface{}{"name": "test-design", "id": id.String()}, designSub)
}

type mockPatternHandlerProvider struct {
	*models.DefaultLocalProvider
}

func (m *mockPatternHandlerProvider) PersistEvent(event _events.Event, token string) (models.PersistedEvent, error) {
	return models.PersistedEvent{Event: &event, Disposition: models.EventCreated}, nil
}

func (m *mockPatternHandlerProvider) GetProviderToken(_ *http.Request) (string, error) {
	return "test-token", nil
}

func TestDesignFileRequestHandlerWithSourceType_MissingPatternDataReturnsBadRequest(t *testing.T) {
	testCases := []struct {
		name string
		body string
	}{
		{
			name: "empty object",
			body: "{}",
		},
		{
			name: "null literal",
			body: "null",
		},
		{
			name: "body without patternData",
			body: `{"name":"my-design"}`,
		},
	}

	systemID := uuid.Must(uuid.NewV4())
	userID := uuid.Must(uuid.NewV4())

	h := &Handler{
		config: &models.HandlerConfig{
			EventBroadcaster: &models.Broadcast{},
		},
		log:      newTestLogger(t),
		SystemID: &systemID,
	}

	provider := &mockPatternHandlerProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/pattern/manifest", bytes.NewBufferString(tc.body))
			req = mux.SetURLVars(req, map[string]string{"sourcetype": "manifest"})
			ctx := context.WithValue(req.Context(), models.TokenCtxKey, "test-token")
			ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userID})
			ctx = context.WithValue(ctx, models.SystemIDKey, &systemID)
			req = req.WithContext(ctx)

			rec := httptest.NewRecorder()

			// Must not panic on body without patternData (#22898)
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("handler panicked on %s: %v", tc.name, r)
				}
			}()

			h.DesignFileRequestHandlerWithSourceType(rec, req, nil, &models.User{ID: userID}, provider)

			assert.Equal(t, http.StatusBadRequest, rec.Code, "expected 400 Bad Request for %s", tc.name)
			assert.Contains(t, rec.Body.String(), "patternData", "expected error to name the missing field for %s", tc.name)
		})
	}
}

// mockCloneProvider is a minimal Provider mock for CloneMesheryPatternHandler tests.
type mockCloneProvider struct {
	*models.DefaultLocalProvider
	token string
}

func newMockCloneProvider(token string) *mockCloneProvider {
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	return &mockCloneProvider{
		DefaultLocalProvider: base,
		token:                token,
	}
}

func (m *mockCloneProvider) GetProviderToken(r *http.Request) (string, error) {
	return m.token, nil
}

func TestHandleProviderPatternSaveError_InvalidVersionReturnsBadRequest(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	h := newTestHandler(t, map[string]models.Provider{}, "")
	saveErr := models.ErrInvalidDesignVersion("not-semver", fmt.Errorf("invalid semantic version"))
	body, err := json.Marshal(saveErr)
	if err != nil {
		t.Fatalf("marshal error body: %v", err)
	}

	eventBuilder := _events.NewEvent().FromOwner(userID).WithCategory("pattern").WithAction(models.Create)
	provider := &mockPatternHandlerProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	rec := httptest.NewRecorder()

	h.handleProviderPatternSaveError(rec, eventBuilder, userID, body, saveErr, provider, "test-token")

	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	assert.Equal(t, "Invalid design version", payload["error"])
	assert.Equal(t, models.ErrInvalidDesignVersionCode, payload["code"])
	assert.Equal(t, []any{"Set the design file's version to a semver string such as 0.0.1 and save again", "If the patch number is the highest possible, set a higher minor or major version"}, payload["suggestedRemediation"])
}

func TestHandleProviderPatternSaveError_SanitizesBodyWithoutShortDescription(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := &mockPatternHandlerProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	eventBuilder := _events.NewEvent().FromOwner(userID).WithCategory("pattern").WithAction(models.Create)

	tests := []struct {
		name     string
		body     []byte
		err      error
		wantCode string
	}{
		{
			name:     "meshkit code without short description strips diagnostic and unrelated fields",
			body:     []byte(`{"code":"ERR-SAVE-TEST","long_description":["sensitive stack trace"],"internalSecret":"do-not-leak"}`),
			err:      fmt.Errorf("provider rejected save"),
			wantCode: "ERR-SAVE-TEST",
		},
		{
			name:     "empty json object falls back to ErrSavePattern",
			body:     []byte(`{}`),
			err:      nil,
			wantCode: ErrSavePatternCode,
		},
		{
			name:     "unrelated json object falls back to ErrSavePattern without echoing raw fields",
			body:     []byte(`{"internalSecret":"do-not-leak"}`),
			err:      fmt.Errorf("provider rejected save"),
			wantCode: ErrSavePatternCode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.handleProviderPatternSaveError(rec, eventBuilder, userID, tc.body, tc.err, provider, "test-token")

			require.Equal(t, http.StatusInternalServerError, rec.Code)
			assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
			assert.NotContains(t, rec.Body.String(), "internalSecret")
			assert.NotContains(t, rec.Body.String(), "do-not-leak")
			assert.NotContains(t, rec.Body.String(), "sensitive stack trace")
			assert.NotContains(t, rec.Body.String(), "long_description")

			var payload map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
			assert.Equal(t, tc.wantCode, payload["code"])
			assert.NotEmpty(t, payload["error"])
		})
	}
}

func TestErrRequestBody_NilError(t *testing.T) {
	err := ErrRequestBody(nil)
	if err == nil {
		t.Fatal("expected non-nil error from ErrRequestBody(nil)")
	}
	if got, want := errors.GetCode(err), ErrRequestBodyCode; got != want {
		t.Errorf("expected error code %q, got %q", want, got)
	}
}

func TestErrClonePattern_NilError(t *testing.T) {
	err := ErrClonePattern(nil)
	if err == nil {
		t.Fatal("expected non-nil error from ErrClonePattern(nil)")
	}
	if got, want := errors.GetCode(err), ErrClonePatternCode; got != want {
		t.Errorf("expected error code %q, got %q", want, got)
	}
}

func TestCloneMesheryPatternHandler_InvalidID(t *testing.T) {
	tests := []struct {
		name string
		id   string
	}{
		{name: "missing id", id: ""},
		{name: "malformed id", id: "not-a-uuid"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")

			body := bytes.NewBufferString(`{"name":"cloned-design"}`)
			req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/"+tc.id, body)
			req = mux.SetURLVars(req, map[string]string{"id": tc.id})
			rec := httptest.NewRecorder()

			h.CloneMesheryPatternHandler(rec, req, nil, nil, newMockCloneProvider("test-token"))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status 400 Bad Request, got %d (body: %s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
				t.Errorf("expected response to contain %q, got %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
			}
		})
	}
}

func TestCloneMesheryPatternHandler_MalformedBody(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	body := bytes.NewBufferString(`invalid-json`)
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/11111111-1111-1111-1111-111111111111", body)
	req = mux.SetURLVars(req, map[string]string{"id": "11111111-1111-1111-1111-111111111111"})
	rec := httptest.NewRecorder()

	h.CloneMesheryPatternHandler(rec, req, nil, nil, newMockCloneProvider("test-token"))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 Bad Request, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrRequestBodyCode) {
		t.Errorf("expected response to contain ErrRequestBodyCode %q, got %s", ErrRequestBodyCode, rec.Body.String())
	}
}

func TestCloneMesheryPatternHandler_EmptyName(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	body := bytes.NewBufferString(`{"name":""}`)
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/11111111-1111-1111-1111-111111111111", body)
	req = mux.SetURLVars(req, map[string]string{"id": "11111111-1111-1111-1111-111111111111"})
	rec := httptest.NewRecorder()

	h.CloneMesheryPatternHandler(rec, req, nil, nil, newMockCloneProvider("test-token"))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 Bad Request, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrClonePatternCode) {
		t.Errorf("expected response to contain ErrClonePatternCode %q, got %s", ErrClonePatternCode, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "design name is required") {
		t.Errorf("expected response to contain 'design name is required', got %s", rec.Body.String())
	}
}

func TestCloneMesheryPatternHandler_NullBody(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	body := bytes.NewBufferString(`null`)
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/11111111-1111-1111-1111-111111111111", body)
	req = mux.SetURLVars(req, map[string]string{"id": "11111111-1111-1111-1111-111111111111"})
	rec := httptest.NewRecorder()

	h.CloneMesheryPatternHandler(rec, req, nil, nil, newMockCloneProvider("test-token"))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 Bad Request, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), ErrClonePatternCode) {
		t.Errorf("expected response to contain ErrClonePatternCode %q, got %s", ErrClonePatternCode, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "design name is required") {
		t.Errorf("expected response to contain 'design name is required', got %s", rec.Body.String())
	}
}

// A rejected page or pagesize is a client error. Uses the real local provider,
// which parses both values before it touches the database.
func TestGetMesheryPatternsHandler_InvalidPagination_ReturnsBadRequest(t *testing.T) {
	for _, query := range []string{"page=-1", "pagesize=abc"} {
		t.Run(query, func(t *testing.T) {
			provider := &models.DefaultLocalProvider{}
			h := &Handler{log: newTestLogger(t)}

			req := httptest.NewRequest(http.MethodGet, "/api/pattern?"+query, nil)
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			rec := httptest.NewRecorder()

			h.GetMesheryPatternsHandler(rec, req, nil, nil, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d. body: %s", http.StatusBadRequest, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestHandleProviderPatternSaveError_NilDependencies_DoesNotPanic(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	saveErr := models.ErrInvalidDesignVersion("not-semver", fmt.Errorf("invalid semantic version"))
	meshkitBody, err := json.Marshal(saveErr)
	if err != nil {
		t.Fatalf("marshal error body: %v", err)
	}
	var typedNilProvider *models.DefaultLocalProvider

	tests := []struct {
		name         string
		body         []byte
		err          error
		eventBuilder *_events.EventBuilder
		provider     models.Provider
		wantStatus   int
		wantCode     string
	}{
		{
			name:         "nil log with meshkit error body",
			body:         meshkitBody,
			err:          saveErr,
			eventBuilder: _events.NewEvent().FromOwner(userID).WithCategory("pattern").WithAction(models.Create),
			provider:     &mockPatternHandlerProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}},
			wantStatus:   http.StatusBadRequest,
			wantCode:     models.ErrInvalidDesignVersionCode,
		},
		{
			name:         "nil log with non-JSON body",
			body:         []byte("plain failure"),
			err:          fmt.Errorf("storage unavailable"),
			eventBuilder: _events.NewEvent().FromOwner(userID).WithCategory("pattern").WithAction(models.Create),
			provider:     &mockPatternHandlerProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}},
			wantStatus:   http.StatusInternalServerError,
			wantCode:     ErrSavePatternCode,
		},
		{
			name:         "nil log and nil error with non-JSON body",
			body:         []byte("plain failure"),
			err:          nil,
			eventBuilder: _events.NewEvent().FromOwner(userID).WithCategory("pattern").WithAction(models.Create),
			provider:     &mockPatternHandlerProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}},
			wantStatus:   http.StatusInternalServerError,
			wantCode:     ErrSavePatternCode,
		},
		{
			name:         "nil eventBuilder and nil provider",
			body:         meshkitBody,
			err:          saveErr,
			eventBuilder: nil,
			provider:     nil,
			wantStatus:   http.StatusBadRequest,
			wantCode:     models.ErrInvalidDesignVersionCode,
		},
		{
			name:         "typed-nil provider",
			body:         []byte("plain failure"),
			err:          fmt.Errorf("storage unavailable"),
			eventBuilder: _events.NewEvent().FromOwner(userID).WithCategory("pattern").WithAction(models.Create),
			provider:     typedNilProvider,
			wantStatus:   http.StatusInternalServerError,
			wantCode:     ErrSavePatternCode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{
				log:    nil,
				config: &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
			}
			rec := httptest.NewRecorder()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("handleProviderPatternSaveError panicked: %v", r)
				}
			}()

			h.handleProviderPatternSaveError(rec, tc.eventBuilder, userID, tc.body, tc.err, tc.provider, "test-token")

			if rec.Code != tc.wantStatus {
				t.Fatalf("expected status %d, got %d (body: %s)", tc.wantStatus, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantCode) {
				t.Errorf("expected response to contain %q, got %s", tc.wantCode, rec.Body.String())
			}
		})
	}
}

func TestHandleProviderPatternGetError_NilDependencies_DoesNotPanic(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	getErr := models.ErrInvalidDesignVersion("bad-design", fmt.Errorf("invalid design"))
	meshkitBody, err := json.Marshal(getErr)
	if err != nil {
		t.Fatalf("marshal error body: %v", err)
	}
	var typedNilProvider *models.DefaultLocalProvider

	tests := []struct {
		name         string
		body         []byte
		err          error
		eventBuilder *_events.EventBuilder
		provider     models.Provider
		wantStatus   int
		wantCode     string
	}{
		{
			name:         "nil log with meshkit error body",
			body:         meshkitBody,
			err:          getErr,
			eventBuilder: _events.NewEvent().FromOwner(userID).WithCategory("pattern").WithAction("get"),
			provider:     &mockPatternHandlerProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}},
			wantStatus:   http.StatusBadRequest,
			wantCode:     models.ErrInvalidDesignVersionCode,
		},
		{
			name:         "nil log with non-JSON body",
			body:         []byte("plain failure"),
			err:          fmt.Errorf("provider unavailable"),
			eventBuilder: _events.NewEvent().FromOwner(userID).WithCategory("pattern").WithAction("get"),
			provider:     &mockPatternHandlerProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}},
			wantStatus:   http.StatusInternalServerError,
			wantCode:     ErrGetPatternCode,
		},
		{
			name:         "nil eventBuilder and nil provider",
			body:         []byte("plain failure"),
			err:          fmt.Errorf("provider unavailable"),
			eventBuilder: nil,
			provider:     nil,
			wantStatus:   http.StatusInternalServerError,
			wantCode:     ErrGetPatternCode,
		},
		{
			name:         "typed-nil provider",
			body:         meshkitBody,
			err:          getErr,
			eventBuilder: _events.NewEvent().FromOwner(userID).WithCategory("pattern").WithAction("get"),
			provider:     typedNilProvider,
			wantStatus:   http.StatusBadRequest,
			wantCode:     models.ErrInvalidDesignVersionCode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{
				log:    nil,
				config: &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
			}
			rec := httptest.NewRecorder()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("handleProviderPatternGetError panicked: %v", r)
				}
			}()

			h.handleProviderPatternGetError(rec, tc.eventBuilder, userID, tc.body, tc.err, tc.provider, "test-token")

			if rec.Code != tc.wantStatus {
				t.Fatalf("expected status %d, got %d (body: %s)", tc.wantStatus, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantCode) {
				t.Errorf("expected response to contain %q, got %s", tc.wantCode, rec.Body.String())
			}
		})
	}
}

// TestHandleProviderPatternGetError_KeepsProviderStatus pins that a design
// read failure whose body is a MeshKit error is answered with the status the
// remote provider returned, when the error carries one, and 400 otherwise. A
// remote 404 was answered 400 here, while the local provider answers 404.
func TestHandleProviderPatternGetError_KeepsProviderStatus(t *testing.T) {
	getErr := models.ErrInvalidDesignVersion("bad-design", fmt.Errorf("invalid design"))
	meshkitBody, err := json.Marshal(getErr)
	if err != nil {
		t.Fatalf("marshal error body: %v", err)
	}

	tests := []struct {
		name           string
		err            error
		wantStatus     int
		wantRetryAfter string
	}{
		{name: "remote not found", err: httputil.WithProviderStatus(getErr, http.StatusNotFound), wantStatus: http.StatusNotFound},
		{
			name:           "remote rate limited",
			err:            httputil.WithProviderRetryAfter(httputil.WithProviderStatus(getErr, http.StatusTooManyRequests), "7"),
			wantStatus:     http.StatusTooManyRequests,
			wantRetryAfter: "7",
		},
		{
			name:           "remote rate limited without a delay",
			err:            httputil.WithProviderStatus(getErr, http.StatusTooManyRequests),
			wantStatus:     http.StatusTooManyRequests,
			wantRetryAfter: defaultProviderRetryAfterSeconds,
		},
		{name: "remote forbidden", err: httputil.WithProviderStatus(getErr, http.StatusForbidden), wantStatus: http.StatusForbidden},
		{name: "no provider status", err: getErr, wantStatus: http.StatusBadRequest},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{}
			rec := httptest.NewRecorder()

			h.handleProviderPatternGetError(rec, nil, uuid.Must(uuid.NewV4()), meshkitBody, tc.err, nil, "test-token")

			if rec.Code != tc.wantStatus {
				t.Fatalf("expected status %d, got %d (body: %s)", tc.wantStatus, rec.Code, rec.Body.String())
			}
			if rec.Body.String() != string(meshkitBody) {
				t.Errorf("expected the provider body unchanged, got %s", rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != tc.wantRetryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tc.wantRetryAfter)
			}
		})
	}
}
