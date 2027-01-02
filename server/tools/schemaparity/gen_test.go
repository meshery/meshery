package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	qri "github.com/qri-io/jsonschema"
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

// Every generated number must sit inside the schema's bounds whenever the
// bounds can be met (reviewed on #24688).
func TestGenNumberStaysInBounds(t *testing.T) {
	cases := []struct {
		name   string
		schema string
		want   float64
		// qriCantLoad marks the boolean (OpenAPI 3.0) exclusiveMinimum /
		// exclusiveMaximum form, which qri-io/jsonschema can't load at all.
		qriCantLoad bool
	}{
		{"min and max", `{"type": "integer", "minimum": 5, "maximum": 9}`, 5, false},
		{"multipleOf rounds up inside max", `{"type": "integer", "minimum": 3, "maximum": 12, "multipleOf": 5}`, 5, false},
		{"multipleOf steps down when rounding up overshoots", `{"type": "integer", "minimum": 5, "maximum": 9, "multipleOf": 4}`, 8, false},
		{"boolean exclusiveMinimum", `{"type": "integer", "minimum": 0, "exclusiveMinimum": true}`, 1, true},
		{"boolean exclusiveMaximum", `{"type": "integer", "minimum": 0, "maximum": 1, "exclusiveMaximum": true}`, 0, true},
		{"numeric exclusiveMaximum", `{"type": "integer", "exclusiveMaximum": 0}`, -1, false},
		{"maximum below the default start", `{"type": "integer", "maximum": -3}`, -3, false},
		{"numeric exclusiveMaximum of one", `{"type": "integer", "exclusiveMaximum": 1}`, 0, false},
		{"boolean exclusiveMaximum of one without minimum", `{"type": "integer", "maximum": 1, "exclusiveMaximum": true}`, 0, true},
		{"numeric exclusiveMaximum of one for a number", `{"type": "number", "exclusiveMaximum": 1}`, 0, false},
		{"fractional range for a number", `{"type": "number", "minimum": 0.25, "maximum": 0.5}`, 0.375, false},
		{"numeric exclusiveMinimum for a number", `{"type": "number", "exclusiveMinimum": 2.5}`, 3, false},
		{"integer with a fractional multipleOf", `{"type": "integer", "minimum": 1, "maximum": 8, "multipleOf": 1.5}`, 3, false},
		{"integer with a fractional multipleOf and no bounds", `{"type": "integer", "multipleOf": 2.5}`, 5, false},
		// reviewed on #24688: a rounded candidate must itself be a multiple
		{"multipleOf just above one", `{"type": "integer", "minimum": 1, "maximum": 10000000001, "multipleOf": 1.0000000001}`, 10000000001, false},
		{"fractional multipleOf with only an upper bound", `{"type": "integer", "maximum": -1.5, "multipleOf": 1.5}`, -3, false},
		{"small fractional multipleOf beyond the multiples walk", `{"type": "integer", "minimum": 1, "maximum": 5, "multipleOf": 0.0015}`, 3, false},
		{"large fractional multipleOf beyond the whole-number walk", `{"type": "integer", "minimum": 1, "multipleOf": 1000.5}`, 2001, false},
		{"large fractional multipleOf and no bounds", `{"type": "integer", "multipleOf": 1000.5}`, 2001, false},
		{"large fractional multipleOf below an upper bound", `{"type": "integer", "maximum": -1, "multipleOf": 1000.5}`, -2001, false},
		// reviewed on #24688: a number schema searches multiples too
		{"number multipleOf inside a fractional range", `{"type": "number", "minimum": 0.15, "maximum": 0.31, "multipleOf": 0.1}`, 0.2, false},
		{"number multipleOf and no bounds", `{"type": "number", "multipleOf": 0.15}`, 1.2, false},
		{"number multipleOf 0.35 and no bounds", `{"type": "number", "multipleOf": 0.35}`, 1.4, false},
		// reviewed on #24688 (round 6): allOf keeps a boolean flag with its bound
		{"allOf keeps the exclusive flag of the tighter minimum", `{"type": "integer", "minimum": 0, "exclusiveMinimum": false, "allOf": [{"minimum": 5, "exclusiveMinimum": true}]}`, 6, true},
		{"allOf keeps the exclusive flag of the tighter maximum", `{"type": "integer", "maximum": 10, "exclusiveMaximum": false, "allOf": [{"maximum": -2, "exclusiveMaximum": true}]}`, -3, true},
		{"allOf exclusive minimum wins a tie", `{"type": "integer", "minimum": 5, "allOf": [{"minimum": 5, "exclusiveMinimum": true}]}`, 6, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := decode(t, tc.schema)
			got := gen(s, nil, 0, &genCtx{})
			assert.Equal(t, tc.want, got)

			// Both validators must accept the generated value.
			ks := &openapi3.Schema{}
			require.NoError(t, json.Unmarshal([]byte(tc.schema), ks))
			assert.NoError(t, ks.VisitJSON(got, kinOptions...))
			qs := &qri.Schema{}
			if tc.qriCantLoad {
				require.Error(t, json.Unmarshal([]byte(tc.schema), qs), "qri-io/jsonschema now loads this fixture; check it against qri too")
				return
			}
			require.NoError(t, json.Unmarshal([]byte(tc.schema), qs))
			b, _ := json.Marshal(got)
			errs, err := qs.ValidateBytes(context.Background(), b)
			require.NoError(t, err)
			assert.Empty(t, errs, "qri-io/jsonschema rejects %v", got)
		})
	}
}

// A rounded candidate that is not itself a multiple must not be returned.
func TestGenNumberNeverReturnsANonMultiple(t *testing.T) {
	assert.False(t, isMultiple(1, 1.0000000001))
	assert.True(t, isMultiple(10000000001, 1.0000000001))
	assert.True(t, isMultiple(3, 1.5))
}

// isMultiple must never accept a value qri-io/jsonschema rejects, including
// quotients too large for qri's int conversion.
func TestIsMultipleNoLooserThanQri(t *testing.T) {
	for _, tc := range []struct{ v, m float64 }{{3, 1.5}, {1, 1.0000000001}, {1e19, 1}, {-1e19, 1}, {1e15, 1}} {
		qs := &qri.Schema{}
		require.NoError(t, json.Unmarshal([]byte(fmt.Sprintf(`{"multipleOf": %v}`, tc.m)), qs))
		b, _ := json.Marshal(tc.v)
		errs, err := qs.ValidateBytes(context.Background(), b)
		require.NoError(t, err)
		if isMultiple(tc.v, tc.m) {
			assert.Empty(t, errs, "isMultiple(%v, %v) accepts a value qri rejects", tc.v, tc.m)
		}
	}
	assert.False(t, isMultiple(1e19, 1))
}

// When the bounds can't be met there is no valid value; gen returns the lower
// bound and both validators reject it, which is not a disagreement.
func TestGenNumberUnsatisfiable(t *testing.T) {
	s := decode(t, `{"type": "integer", "minimum": 5, "maximum": 6, "multipleOf": 4}`)
	assert.Equal(t, 5.0, gen(s, nil, 0, &genCtx{}))
}

func TestLengthMutationsStayWithinBudget(t *testing.T) {
	ms := mutationsFor(target{path: []interface{}{"f"}, schema: decode(t, `{"type": "string", "minLength": 1, "maxLength": 1e9}`)})
	var longer, shorter *mutation
	for i := range ms {
		switch ms[i].kind {
		case "longer than maxLength":
			longer = &ms[i]
		case "shorter than minLength":
			shorter = &ms[i]
		}
	}
	require.NotNil(t, longer)
	assert.NotEmpty(t, longer.skip, "a maxLength above the budget must be skipped, not allocated")
	assert.Nil(t, longer.value)
	require.NotNil(t, shorter)
	assert.Empty(t, shorter.skip)
	assert.Equal(t, "", shorter.value)

	got := gen(decode(t, `{"type": "string", "minLength": 1e9}`), nil, 0, &genCtx{})
	assert.LessOrEqual(t, len(got.(string)), maxGeneratedLength)
}

func TestUnresolvedRefs(t *testing.T) {
	ks := &openapi3.Schema{}
	require.NoError(t, json.Unmarshal([]byte(`{"type": "object", "properties": {
		"a": {"$ref": "#/$defs/A"},
		"b": {"type": "array", "items": {"allOf": [{"$ref": "#/definitions/B"}]}},
		"c": {"type": "string"}
	}}`), ks))
	assert.ElementsMatch(t, []string{"#/$defs/A", "#/definitions/B"}, unresolvedRefs(ks))

	plain := &openapi3.Schema{}
	require.NoError(t, json.Unmarshal([]byte(`{"type": "object", "properties": {"c": {"type": "string"}}}`), plain))
	assert.Empty(t, unresolvedRefs(plain))
}

// The latency phase must time a mutation that both validators reject. A field
// with no type accepts a wrong-type mutation, so the next candidate (removing
// a required field) is the one to use.
func TestFirstInvalidUsesVerdicts(t *testing.T) {
	schema := `{"type": "object", "required": ["free"], "properties": {"free": {"properties": {}}}}`
	check, err := newVerdicts([]byte(schema))
	require.NoError(t, err)

	var targets []target
	valid := gen(decode(t, schema), nil, 0, &genCtx{full: true, maxDepth: 3, targets: &targets})
	require.Empty(t, check.bothAccept(valid))

	inst, ok := firstInvalid(valid, targets, check)
	require.True(t, ok)
	q, k := check.rejects(inst)
	assert.True(t, q && k, "firstInvalid returned %v, which is not rejected by both", inst)
	assert.NotContains(t, inst, "free")
}

func TestLatencyRejectsNonPositiveRuns(t *testing.T) {
	for _, runs := range []int{0, -1} {
		err := latency([]string{"unused.json"}, runs)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "-runs must be at least 1")
	}
}

func TestWalkComponentsCountsUnparseableFiles(t *testing.T) {
	dir := t.TempDir()
	comp := filepath.Join(dir, "m", "v1", "v1.0.0", "components")
	require.NoError(t, os.MkdirAll(comp, 0o755))
	write := func(name, body string) {
		require.NoError(t, os.WriteFile(filepath.Join(comp, name), []byte(body), 0o600))
	}
	write("Good.json", `{"component": {"kind": "Good", "schema": "{\"type\": \"object\"}"}}`)
	write("Empty.json", `{"component": {"kind": "Empty", "schema": ""}}`)
	write("Broken.json", `{"component": `)
	write("WrongShape.json", `{"component": {"schema": 42}}`)

	var seen []string
	ws, err := walkComponents(dir, func(rel string, _ componentFile) { seen = append(seen, rel) })
	require.NoError(t, err)
	assert.Equal(t, []string{"m/v1/v1.0.0/components/Good.json"}, seen)
	assert.Equal(t, 1, ws.EmptySchema)
	assert.Equal(t, 2, ws.Unparseable)
	assert.ElementsMatch(t, []string{"m/v1/v1.0.0/components/Broken.json", "m/v1/v1.0.0/components/WrongShape.json"}, ws.UnparseableFiles)
}

// requireBothAccept checks that kin-openapi and qri-io/jsonschema both accept
// v for schema.
func requireBothAccept(t *testing.T, schema string, v interface{}) {
	t.Helper()
	ks := &openapi3.Schema{}
	require.NoError(t, json.Unmarshal([]byte(schema), ks))
	assert.NoError(t, ks.VisitJSON(v, kinOptions...), "kin-openapi rejects %#v", v)
	qs := &qri.Schema{}
	require.NoError(t, json.Unmarshal([]byte(schema), qs))
	b, _ := json.Marshal(v)
	errs, err := qs.ValidateBytes(context.Background(), b)
	require.NoError(t, err)
	assert.Empty(t, errs, "qri-io/jsonschema rejects %#v", v)
}

// Reviewed on #24688: a type list is used for generation and mutations.
func TestGenHandlesTypeLists(t *testing.T) {
	schema := `{"type": ["integer", "null"], "minimum": 0}`
	got := gen(decode(t, schema), nil, 0, &genCtx{})
	assert.Equal(t, 0.0, got)
	requireBothAccept(t, schema, got)

	ms := mutationsFor(target{path: []interface{}{"a"}, schema: decode(t, schema)})
	kinds := map[string]mutation{}
	for _, m := range ms {
		kinds[m.kind] = m
	}
	assert.Contains(t, kinds, "wrong type (integer)")
	assert.True(t, kinds["null on nullable (valid)"].expectValid, "null is in the type list, so null is valid")
	assert.NotContains(t, kinds, "null on non-nullable")

	// A wrong-type value the list allows is not a mutation.
	ms = mutationsFor(target{path: []interface{}{"a"}, schema: decode(t, `{"type": ["integer", "string"]}`)})
	for _, m := range ms {
		assert.NotEqual(t, "wrong type (integer)", m.kind)
	}

	// A fractional value the list allows is not a fractional-integer mutation.
	listed := `{"type": ["integer", "number"]}`
	requireBothAccept(t, listed, 1.5)
	for _, m := range mutationsFor(target{path: []interface{}{"a"}, schema: decode(t, listed)}) {
		assert.NotEqual(t, "fractional integer", m.kind)
	}
}

// Reviewed on #24688: a scalar default is used only when it is valid.
func TestGenSkipsInvalidScalarDefault(t *testing.T) {
	schema := `{"type": "integer", "minimum": 5, "default": 0}`
	got := gen(decode(t, schema), nil, 0, &genCtx{})
	assert.Equal(t, 5.0, got)
	requireBothAccept(t, schema, got)

	assert.Equal(t, 7.0, gen(decode(t, `{"type": "integer", "minimum": 5, "default": 7}`), nil, 0, &genCtx{}))
}

// Reviewed on #24688: padding for minProperties never overwrites a property.
func TestGenMinPropertiesKeepsGeneratedProperties(t *testing.T) {
	schema := `{"type": "object", "required": ["k1"], "properties": {"k1": {"type": "boolean"}}, "minProperties": 2}`
	got := gen(decode(t, schema), nil, 0, &genCtx{})
	obj, ok := got.(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, true, obj["k1"])
	assert.Len(t, obj, 2)
	requireBothAccept(t, schema, got)

	got = gen(decode(t, `{"type": "object", "required": ["a"], "properties": {"a": {"type": "string"}}, "minProperties": 2}`), nil, 0, &genCtx{})
	assert.Contains(t, got, "k1")

	// A declared but not generated property name is not reused as padding:
	// "x" would break k2's integer schema.
	declared := `{"type": "object", "required": ["k1"], "properties": {"k1": {"type": "boolean"}, "k2": {"type": "integer"}}, "minProperties": 3}`
	got = gen(decode(t, declared), nil, 0, &genCtx{})
	assert.Len(t, got, 3)
	requireBothAccept(t, declared, got)
}

// Reviewed on #24688: a format sample is chosen to fit maxLength instead of
// being truncated into an invalid value.
func TestGenFormatSampleFitsMaxLength(t *testing.T) {
	for format, maxLen := range map[string]int{"ipv4": 7, "ipv6": 3, "hostname": 1, "uri": 3, "byte": 4} {
		t.Run(format, func(t *testing.T) {
			schema := fmt.Sprintf(`{"type": "string", "format": %q, "maxLength": %d}`, format, maxLen)
			got := gen(decode(t, schema), nil, 0, &genCtx{})
			str, ok := got.(string)
			require.True(t, ok)
			assert.LessOrEqual(t, len(str), maxLen)
			requireBothAccept(t, schema, got)
		})
	}
}

// Every format sample is accepted by both validators.
func TestFormatSamplesAreValid(t *testing.T) {
	for format, sample := range formatSamples {
		t.Run(format, func(t *testing.T) {
			requireBothAccept(t, fmt.Sprintf(`{"type": "string", "format": %q}`, format), sample)
		})
	}
}

// Reviewed on #24688 (round 5): each case generates a value both validators
// accept.
func TestGenRound5BothAccept(t *testing.T) {
	cases := []struct {
		name, schema string
		want         interface{}
	}{
		{"allOf keeps the tighter minimum", `{"type": "integer", "minimum": 0, "allOf": [{"minimum": 5}]}`, 5.0},
		{"allOf keeps the tighter maximum", `{"type": "integer", "maximum": 10, "allOf": [{"maximum": -2}]}`, -2.0},
		{"allOf keeps the tighter numeric exclusiveMinimum", `{"type": "integer", "exclusiveMinimum": 0, "allOf": [{"exclusiveMinimum": 5}]}`, 6.0},
		{"allOf keeps the tighter numeric exclusiveMaximum", `{"type": "integer", "exclusiveMaximum": 10, "allOf": [{"exclusiveMaximum": -2}]}`, -3.0},
		{"default rejected by qri's multipleOf rule", `{"type": "number", "minimum": 0, "multipleOf": 0.1, "default": 0.3}`, 0.0},
		{"null-only type", `{"type": "null"}`, nil},
		{"null-only type list", `{"type": ["null"]}`, nil},
		{"exclusiveMinimum at 2^53", `{"type": "number", "exclusiveMinimum": 9007199254740992}`, 9007199254740994.0},
		{"exclusiveMaximum at -2^53", `{"type": "number", "exclusiveMaximum": -9007199254740992}`, -9007199254740994.0},
		{"ipv4 under minLength", `{"type": "string", "format": "ipv4", "minLength": 9}`, "100.0.0.1"},
		{"ipv4 with both bounds", `{"type": "string", "format": "ipv4", "minLength": 12, "maxLength": 15}`, "100.100.100.100"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := gen(decode(t, tc.schema), nil, 0, &genCtx{})
			assert.Equal(t, tc.want, got)
			requireBothAccept(t, tc.schema, got)
		})
	}
}

// Reviewed on #24688 (round 5): generated objects respect maxProperties and
// a closed object (additionalProperties: false) is filled from its declared
// properties, not with fresh keys.
func TestGenObjectPropertyLimits(t *testing.T) {
	maxProps := `{"type": "object", "required": ["a"], "maxProperties": 1,
		"properties": {"a": {"type": "string"}, "b": {"type": "string"}}}`
	got := gen(decode(t, maxProps), nil, 0, &genCtx{full: true, maxDepth: 3})
	assert.Equal(t, map[string]interface{}{"a": "x"}, got)
	requireBothAccept(t, maxProps, got)

	closed := `{"type": "object", "required": ["a"], "minProperties": 2, "additionalProperties": false,
		"properties": {"a": {"type": "string"}, "b": {"type": "integer", "minimum": 3}}}`
	got = gen(decode(t, closed), nil, 0, &genCtx{})
	assert.Equal(t, map[string]interface{}{"a": "x", "b": 3.0}, got)
	requireBothAccept(t, closed, got)
}

// Reviewed on #24688 (round 5): mutation labels and values.
func TestMutationsRound5(t *testing.T) {
	kinds := func(schema string) map[string]mutation {
		out := map[string]mutation{}
		for _, m := range mutationsFor(target{path: []interface{}{"a"}, schema: decode(t, schema)}) {
			out[m.kind] = m
		}
		return out
	}

	// A type inferred from properties is not a type constraint.
	assert.NotContains(t, kinds(`{"properties": {}}`), "wrong type (object)")
	assert.Contains(t, kinds(`{"type": "object", "properties": {}}`), "wrong type (object)")

	// Bound mutations move past the bound even at float64 precision.
	m := kinds(`{"type": "number", "maximum": 9007199254740992, "minimum": -9007199254740992}`)
	assert.Greater(t, m["above maximum"].value, 9007199254740992.0)
	assert.Less(t, m["below minimum"].value, -9007199254740992.0)
	assert.Equal(t, 6.0, kinds(`{"type": "integer", "maximum": 5}`)["above maximum"].value)
	assert.NotEmpty(t, kinds(`{"type": "number", "maximum": 1.7976931348623157e308}`)["above maximum"].skip)

	// null allowed by the type but excluded by the enum is not labelled valid.
	m = kinds(`{"type": ["integer", "null"], "enum": [1]}`)
	assert.NotContains(t, m, "null on nullable (valid)")
	assert.False(t, m["null allowed by type, not in enum"].expectValid)
	assert.True(t, kinds(`{"type": ["integer", "null"]}`)["null on nullable (valid)"].expectValid)

	// type null allows null.
	m = kinds(`{"type": "null"}`)
	assert.NotContains(t, m, "null on non-nullable")
	assert.True(t, m["null on nullable (valid)"].expectValid)
}

// Reviewed on #24688 (round 6): allOf pairs a boolean exclusive flag with the
// bound it modifies, so a merged bound is not labelled exclusive when the
// branch that set it is inclusive.
func TestMutationsAllOfExclusiveFlag(t *testing.T) {
	merged := func(schema string) map[string]mutation {
		out := map[string]mutation{}
		for _, m := range mutationsFor(target{path: []interface{}{"a"}, schema: merge(decode(t, schema))}) {
			out[m.kind] = m
		}
		return out
	}

	inclusive := `{"type": "integer", "minimum": 0, "exclusiveMinimum": true, "allOf": [{"minimum": 5}]}`
	ks := &openapi3.Schema{}
	require.NoError(t, json.Unmarshal([]byte(inclusive), ks))
	require.NoError(t, ks.VisitJSON(5.0, kinOptions...), "5 satisfies both branches")
	assert.NotContains(t, merged(inclusive), "equals exclusiveMinimum (boolean form)")

	exclusive := `{"type": "integer", "minimum": 0, "allOf": [{"minimum": 5, "exclusiveMinimum": true}]}`
	m := merged(exclusive)
	assert.Equal(t, 5.0, m["equals exclusiveMinimum (boolean form)"].value)
	assert.Equal(t, 4.0, m["below minimum"].value)
}
