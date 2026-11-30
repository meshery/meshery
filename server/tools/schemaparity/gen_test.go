package main

import (
	"encoding/json"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func decode(t *testing.T, s string) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(s), &m))
	return m
}

func TestMergeFlattensAllOf(t *testing.T) {
	s := merge(decode(t, `{
		"description": "outer",
		"allOf": [
			{"type": "object", "properties": {"a": {"type": "string"}}, "required": ["a"]},
			{"properties": {"b": {"type": "integer"}}, "required": ["b"]}
		]
	}`))
	assert.Equal(t, "object", s["type"])
	assert.Equal(t, "outer", s["description"])
	assert.Contains(t, s["properties"], "a")
	assert.Contains(t, s["properties"], "b")
	assert.ElementsMatch(t, []interface{}{"a", "b"}, s["required"])
	assert.NotContains(t, s, "allOf")
}

// Kubernetes puts "default": {} on struct fields; the generator must still
// produce the struct's required fields.
func TestGenIgnoresContainerDefaults(t *testing.T) {
	s := decode(t, `{"type": "object", "properties": {
		"ref": {"default": {}, "allOf": [{"type": "object", "required": ["name"],
			"properties": {"name": {"type": "string"}}}]}
	}, "required": ["ref"]}`)
	got := gen(s, nil, 0, &genCtx{})
	assert.Equal(t, map[string]interface{}{"ref": map[string]interface{}{"name": "x"}}, got)
}

func TestGenRespectsBounds(t *testing.T) {
	s := decode(t, `{"type": "object", "required": ["n", "s", "l", "e", "ex"], "properties": {
		"n":  {"type": "integer", "minimum": 5, "maximum": 9},
		"s":  {"type": "string", "minLength": 3},
		"l":  {"type": "array", "minItems": 2, "items": {"type": "string"}},
		"e":  {"type": "string", "enum": ["only"]},
		"ex": {"type": "integer", "minimum": 0, "exclusiveMinimum": true}
	}}`)
	got := gen(s, nil, 0, &genCtx{}).(map[string]interface{})
	assert.Equal(t, 5.0, got["n"])
	assert.Equal(t, "xxx", got["s"])
	assert.Len(t, got["l"], 2)
	assert.Equal(t, "only", got["e"])
	assert.Equal(t, 1.0, got["ex"])

	ks := &openapi3.Schema{}
	b, _ := json.Marshal(s)
	require.NoError(t, json.Unmarshal(b, ks))
	assert.NoError(t, ks.VisitJSON(got, kinOptions...))
}

func TestApplyCopiesAndMutates(t *testing.T) {
	doc := map[string]interface{}{"spec": map[string]interface{}{"items": []interface{}{"a", "b"}, "keep": "x"}}

	got, ok := apply(doc, mutation{path: []interface{}{"spec", "items", 1}, value: 3.0})
	require.True(t, ok)
	assert.Equal(t, []interface{}{"a", 3.0}, got.(map[string]interface{})["spec"].(map[string]interface{})["items"])

	got, ok = apply(doc, mutation{path: []interface{}{"spec", "keep"}, remove: true})
	require.True(t, ok)
	assert.NotContains(t, got.(map[string]interface{})["spec"], "keep")

	// the original is untouched
	assert.Equal(t, []interface{}{"a", "b"}, doc["spec"].(map[string]interface{})["items"])
	assert.Equal(t, "x", doc["spec"].(map[string]interface{})["keep"])

	_, ok = apply(doc, mutation{path: []interface{}{"spec", "missing", "deeper"}, value: 1.0})
	assert.False(t, ok)
}

func TestMutationsForNullable(t *testing.T) {
	kinds := func(s string) map[string]bool {
		out := map[string]bool{}
		for _, m := range mutationsFor(target{path: []interface{}{"f"}, schema: decode(t, s)}) {
			out[m.kind] = m.expectValid
		}
		return out
	}
	nullable := kinds(`{"type": "integer", "nullable": true}`)
	assert.Contains(t, nullable, "null on nullable (valid)")
	assert.True(t, nullable["null on nullable (valid)"], "null on a nullable field is expected to be valid")
	assert.NotContains(t, nullable, "null on non-nullable")

	plain := kinds(`{"type": "integer"}`)
	assert.Contains(t, plain, "null on non-nullable")
	assert.Contains(t, plain, "wrong type (integer)")
	assert.Contains(t, plain, "fractional integer")
}

func TestConciseKinErrorHasNoSchemaDump(t *testing.T) {
	ks := &openapi3.Schema{}
	require.NoError(t, json.Unmarshal([]byte(`{"type": "object", "properties": {"spec": {"allOf": [
		{"type": "object", "properties": {"replicas": {"type": "integer", "description": "a long description"}}}
	]}}}`), ks))
	err := ks.VisitJSON(map[string]interface{}{"spec": map[string]interface{}{"replicas": "three"}}, kinOptions...)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "/spec")
	assert.Contains(t, err.Error(), "replicas")
	assert.NotContains(t, err.Error(), "Schema:")
	assert.NotContains(t, err.Error(), "a long description")
}
