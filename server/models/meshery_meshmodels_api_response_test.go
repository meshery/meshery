package models

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta2/model"
	"github.com/meshery/schemas/models/v1beta3/component"
	connectionv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"
)

// TestMeshmodelsAPIResponse_MarshalEmitsBothKeyFlavors locks in the
// deprecation-window contract: MarshalJSON emits BOTH the canonical
// camelCase keys (`pageSize`, `totalCount`) AND the legacy snake_case
// keys (`page_size`, `total_count`) so external consumers on either
// vocabulary keep working while they migrate.
func TestMeshmodelsAPIResponse_MarshalEmitsBothKeyFlavors(t *testing.T) {
	p := MeshmodelsAPIResponse{Page: 1, PageSize: 25, TotalCount: 7}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatalf("re-decode: %v (out=%s)", err, string(b))
	}
	for _, want := range []string{"pageSize", "page_size", "totalCount", "total_count", "page", "models"} {
		if _, ok := top[want]; !ok {
			t.Errorf("marshal output missing top-level key %q; got keys %v", want, topLevelKeysMeshmodels(top))
		}
	}
}

// TestMeshmodelsAPIResponse_UnmarshalAcceptsEitherKeyFlavor locks in the
// accept-either-on-input rule: clients sending canonical keys work,
// clients sending legacy keys work, and when both are present canonical
// wins.
func TestMeshmodelsAPIResponse_UnmarshalAcceptsEitherKeyFlavor(t *testing.T) {
	cases := []struct {
		name         string
		body         string
		wantPageSize int
		wantTotal    int64
	}{
		{"canonical only", `{"page":1,"pageSize":25,"totalCount":7}`, 25, 7},
		{"legacy only", `{"page":1,"page_size":25,"total_count":7}`, 25, 7},
		{"canonical wins over legacy when both present", `{"page":1,"pageSize":25,"totalCount":7,"page_size":99,"total_count":999}`, 25, 7},
		{"both absent zeroes the fields", `{"page":1}`, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got MeshmodelsAPIResponse
			if err := json.Unmarshal([]byte(tc.body), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.PageSize != tc.wantPageSize {
				t.Errorf("PageSize = %d, want %d", got.PageSize, tc.wantPageSize)
			}
			if got.TotalCount != tc.wantTotal {
				t.Errorf("TotalCount = %d, want %d", got.TotalCount, tc.wantTotal)
			}
		})
	}
}

// TestMeshmodelsAPIResponse_UnmarshalResetsFieldsOnReuse locks in
// stdlib json.Unmarshal semantics: reusing a receiver across decodes,
// if the second input omits PageSize and TotalCount entirely, both
// fields must reset to zero rather than carry stale values forward.
func TestMeshmodelsAPIResponse_UnmarshalResetsFieldsOnReuse(t *testing.T) {
	var p MeshmodelsAPIResponse
	if err := json.Unmarshal([]byte(`{"page":1,"pageSize":50,"totalCount":100}`), &p); err != nil {
		t.Fatalf("prime: %v", err)
	}
	if p.PageSize != 50 || p.TotalCount != 100 {
		t.Fatalf("prime decode wrong: PageSize=%d TotalCount=%d", p.PageSize, p.TotalCount)
	}
	if err := json.Unmarshal([]byte(`{"page":2}`), &p); err != nil {
		t.Fatalf("reuse: %v", err)
	}
	if p.PageSize != 0 {
		t.Errorf("PageSize leaked stale value %d across reuse", p.PageSize)
	}
	if p.TotalCount != 0 {
		t.Errorf("TotalCount leaked stale value %d across reuse", p.TotalCount)
	}
	if p.Page != 2 {
		t.Errorf("Page = %d, want 2", p.Page)
	}
}

// TestMeshmodelsDuplicateAPIResponse_Marshal locks the same dual-emit
// contract on the duplicates variant envelope — they share the wire
// rules and must not diverge in future edits.
func TestMeshmodelsDuplicateAPIResponse_MarshalEmitsBothKeyFlavors(t *testing.T) {
	p := MeshmodelsDuplicateAPIResponse{Page: 1, PageSize: 25, TotalCount: 7}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatalf("re-decode: %v", err)
	}
	for _, want := range []string{"pageSize", "page_size", "totalCount", "total_count"} {
		if _, ok := top[want]; !ok {
			t.Errorf("duplicate-variant marshal missing %q; got %v", want, topLevelKeysMeshmodels(top))
		}
	}
}

// TestDuplicateResponseModels_WireFormat pins the model entries of the registry
// models endpoints: camelCase keys, the legacy v1beta1 keys with equal values
// for the deprecation window, and a registrant that is camelCase only.
func TestDuplicateResponseModels_WireFormat(t *testing.T) {
	registrantID := uuid.Must(uuid.FromString("cf1d6acd-4509-e589-1c1e-3f20f8aaf715"))
	createdAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	in := DuplicateResponseModels{
		ModelDefinition: model.ModelDefinition{
			Name:               "kubernetes",
			RegistrantId:       registrantID,
			Registrant:         connectionv1beta3.Connection{ID: registrantID, Kind: "github", CreatedAt: createdAt},
			ComponentsCount:    7,
			RelationshipsCount: 5,
			CreatedAt:          createdAt,
			UpdatedAt:          createdAt.Add(time.Hour),
		},
		Duplicates: 2,
	}

	b, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatalf("re-decode: %v", err)
	}
	for current, legacy := range map[string]string{
		"registrantId":       "connection_id",
		"componentsCount":    "components_count",
		"relationshipsCount": "relationships_count",
		"createdAt":          "created_at",
		"updatedAt":          "updated_at",
	} {
		if top[current] == nil || string(top[current]) != string(top[legacy]) {
			t.Errorf("%s = %s, %s = %s; want both present and equal", current, top[current], legacy, top[legacy])
		}
	}

	var registrant map[string]json.RawMessage
	if err := json.Unmarshal(top["registrant"], &registrant); err != nil {
		t.Fatalf("decode registrant: %v", err)
	}
	if _, ok := registrant["createdAt"]; !ok {
		t.Errorf("registrant is missing createdAt; got %v", topLevelKeysMeshmodels(registrant))
	}
	if _, ok := registrant["created_at"]; ok {
		t.Error("registrant still emits created_at")
	}

	// The embedded model has its own UnmarshalJSON; duplicates must survive it.
	var out DuplicateResponseModels
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.Duplicates != 2 || out.Name != "kubernetes" || out.ComponentsCount != 7 || out.RegistrantId != registrantID {
		t.Errorf("round trip lost values: %+v", out)
	}
}

func topLevelKeysMeshmodels(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func TestFindDuplicateComponents_Empty(t *testing.T) {
	if got := FindDuplicateComponents(nil); got == nil || len(got) != 0 {
		t.Errorf("expected non-nil empty slice for nil input, got %#v", got)
	}
	if got := FindDuplicateComponents([]component.ComponentDefinition{}); got == nil || len(got) != 0 {
		t.Errorf("expected non-nil empty slice for empty input, got %#v", got)
	}
}

func TestMeshmodelComponentsDuplicateAPIResponse_MarshalEmptyComponentsEmitsEmptyArray(t *testing.T) {
	p := MeshmodelComponentsDuplicateAPIResponse{
		Page:       1,
		PageSize:   25,
		TotalCount: 0,
		Components: FindDuplicateComponents(nil),
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if string(top["components"]) != "[]" {
		t.Errorf("expected components to be [] on wire, got %s", string(top["components"]))
	}
}

func TestFindDuplicateComponents_NilModelSafe(t *testing.T) {
	comps := []component.ComponentDefinition{
		{
			Component: component.Component{
				Kind:    "CustomWorkload",
				Version: "v1",
			},
			Model: nil, // Missing model
		},
		{
			Component: component.Component{
				Kind:    "CustomWorkload",
				Version: "v1",
			},
			Model: nil, // Missing model -> duplicate of index 0
		},
		{
			Component: component.Component{
				Kind:    "CustomWorkload",
				Version: "v1",
			},
			Model: &model.ModelDefinition{
				Name: "", // Non-nil model with empty name -> NOT duplicate of missing model
			},
		},
		{
			Component: component.Component{
				Kind:    "Pod",
				Version: "v1",
			},
			Model: &model.ModelDefinition{
				Name: "kubernetes",
			},
		},
	}

	result := FindDuplicateComponents(comps)
	if len(result) != 4 {
		t.Fatalf("expected 4 results, got %d", len(result))
	}

	if result[0].Duplicates != 1 {
		t.Errorf("expected 1 duplicate for first nil-model component, got %d", result[0].Duplicates)
	}
	if result[1].Duplicates != 1 {
		t.Errorf("expected 1 duplicate for second nil-model component, got %d", result[1].Duplicates)
	}
	if result[2].Duplicates != 0 {
		t.Errorf("expected 0 duplicates for empty-name model (must not bucket with nil model), got %d", result[2].Duplicates)
	}
	if result[3].Duplicates != 0 {
		t.Errorf("expected 0 duplicates for unique component, got %d", result[3].Duplicates)
	}
}

func TestFindDuplicateComponents_Counts(t *testing.T) {
	modelDef := &model.ModelDefinition{Name: "istio"}
	comps := []component.ComponentDefinition{
		{
			Component: component.Component{Kind: "VirtualService", Version: "v1beta1"},
			Model:     modelDef,
		},
		{
			Component: component.Component{Kind: "VirtualService", Version: "v1beta1"},
			Model:     modelDef,
		},
		{
			Component: component.Component{Kind: "VirtualService", Version: "v1beta1"},
			Model:     modelDef,
		},
		{
			Component: component.Component{Kind: "DestinationRule", Version: "v1beta1"},
			Model:     modelDef,
		},
	}

	result := FindDuplicateComponents(comps)
	if len(result) != 4 {
		t.Fatalf("expected 4 results, got %d", len(result))
	}

	for i := 0; i < 3; i++ {
		if result[i].Duplicates != 2 {
			t.Errorf("expected 2 duplicates for component %d, got %d", i, result[i].Duplicates)
		}
	}
	if result[3].Duplicates != 0 {
		t.Errorf("expected 0 duplicates for unique component, got %d", result[3].Duplicates)
	}
}

func TestFindDuplicateModels(t *testing.T) {
	if got := FindDuplicateModels(nil); got == nil || len(got) != 0 {
		t.Errorf("expected non-nil empty slice for nil input, got %#v", got)
	}
	if got := FindDuplicateModels([]model.ModelDefinition{}); got == nil || len(got) != 0 {
		t.Errorf("expected non-nil empty slice for empty input, got %#v", got)
	}

	models := []model.ModelDefinition{
		{Name: "kubernetes", Version: "v1.30.0"},
		{Name: "kubernetes", Version: "v1.30.0"},
		{Name: "istio", Version: "1.22.0"},
	}

	result := FindDuplicateModels(models)
	if len(result) != 3 {
		t.Fatalf("expected 3 results, got %d", len(result))
	}

	if result[0].Duplicates != 1 {
		t.Errorf("expected 1 duplicate for first model, got %d", result[0].Duplicates)
	}
	if result[1].Duplicates != 1 {
		t.Errorf("expected 1 duplicate for second model, got %d", result[1].Duplicates)
	}
	if result[2].Duplicates != 0 {
		t.Errorf("expected 0 duplicates for unique model, got %d", result[2].Duplicates)
	}
}

func TestMeshmodelsDuplicateAPIResponse_MarshalEmptyModelsEmitsEmptyArray(t *testing.T) {
	p := MeshmodelsDuplicateAPIResponse{
		Page:       1,
		PageSize:   25,
		TotalCount: 0,
		Models:     FindDuplicateModels(nil),
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if string(top["models"]) != "[]" {
		t.Errorf("expected models to be [] on wire, got %s", string(top["models"]))
	}
}

func BenchmarkFindDuplicateComponents(b *testing.B) {
	modelDef := &model.ModelDefinition{Name: "benchmark-model"}
	comps := make([]component.ComponentDefinition, 60)
	for i := 0; i < 60; i++ {
		comps[i] = component.ComponentDefinition{
			Component: component.Component{
				Kind:    fmt.Sprintf("Kind-%d", i%20), // 3 duplicates for each of the 20 kinds
				Version: "v1",
			},
			Model: modelDef,
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = FindDuplicateComponents(comps)
	}
}

func BenchmarkFindDuplicateModels(b *testing.B) {
	models := make([]model.ModelDefinition, 60)
	for i := 0; i < 60; i++ {
		models[i] = model.ModelDefinition{
			Name:    fmt.Sprintf("Model-%d", i%20),
			Version: "1.0.0",
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = FindDuplicateModels(models)
	}
}
