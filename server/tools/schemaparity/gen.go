package main

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// genCtx holds the options for generating one instance.
type genCtx struct {
	full     bool // also fill optional properties (up to maxDepth)
	maxDepth int
	targets  *[]target // mutation targets collected while generating
}

// target is a location in a generated instance that the mutator can change,
// together with the (allOf-merged) schema that governs it.
type target struct {
	path     []interface{} // string keys / int indexes from the root
	schema   map[string]interface{}
	required bool // the last key is listed in the parent's required
}

// lowerBounds and upperBounds are the keywords that, when several allOf
// branches set them, combine by taking the tighter value.
var lowerBounds = map[string]bool{"minLength": true, "minItems": true, "minProperties": true}
var upperBounds = map[string]bool{"maxLength": true, "maxItems": true, "maxProperties": true}

// mergeNumericBound sets out's bound / exclusive keyword pair (minimum and
// exclusiveMinimum, or maximum and exclusiveMaximum) to the tightest bound
// among schemas; tighter(a, b) reports whether a is stricter than b. A
// boolean exclusive flag goes with the bound it modifies, and an exclusive
// bound wins a tie with an inclusive one. Numeric (Draft-06) exclusive bounds
// stay in that form unless a schema uses the boolean form.
func mergeNumericBound(out map[string]interface{}, schemas []map[string]interface{}, bound, exKey string, tighter func(a, b float64) bool) {
	var inc, exc float64
	hasInc, hasExc, boolForm := false, false, false
	take := func(v float64, ex bool) {
		if ex {
			if !hasExc || tighter(v, exc) {
				exc, hasExc = v, true
			}
		} else if !hasInc || tighter(v, inc) {
			inc, hasInc = v, true
		}
	}
	for _, s := range schemas {
		flag, isBool := s[exKey].(bool)
		boolForm = boolForm || isBool
		if n, ok := num(s[exKey]); ok {
			take(n, true)
		}
		if b, ok := num(s[bound]); ok {
			take(b, isBool && flag)
		}
	}
	if !hasInc && !hasExc {
		return
	}
	delete(out, bound)
	delete(out, exKey)
	if !boolForm {
		if hasInc {
			out[bound] = inc
		}
		if hasExc {
			out[exKey] = exc
		}
		return
	}
	if hasExc && (!hasInc || !tighter(inc, exc)) {
		out[bound], out[exKey] = exc, true
	} else {
		out[bound], out[exKey] = inc, false
	}
}

// mergeKeyword combines a keyword that appears in more than one allOf branch.
// Numeric bounds keep the tighter value, so every branch's constraint holds;
// any other keyword keeps the first value seen.
func mergeKeyword(k string, have, v interface{}) interface{} {
	if have == nil {
		return v
	}
	a, aok := num(have)
	b, bok := num(v)
	switch {
	case aok && bok && lowerBounds[k]:
		return math.Max(a, b)
	case aok && bok && upperBounds[k]:
		return math.Min(a, b)
	}
	return have
}

// merge flattens allOf (Kubernetes wraps every $ref'd type as allOf:[{...}])
// so that properties, required and type from all branches are visible.
func merge(s map[string]interface{}) map[string]interface{} {
	all, ok := s["allOf"].([]interface{})
	if !ok {
		return s
	}
	out := map[string]interface{}{}
	for k, v := range s {
		if k != "allOf" {
			out[k] = v
		}
	}
	props := map[string]interface{}{}
	if p, ok := out["properties"].(map[string]interface{}); ok {
		for k, v := range p {
			props[k] = v
		}
	}
	var req []interface{}
	if r, ok := out["required"].([]interface{}); ok {
		req = append(req, r...)
	}
	parts := []map[string]interface{}{s}
	for _, b := range all {
		bm, ok := b.(map[string]interface{})
		if !ok {
			continue
		}
		bm = merge(bm)
		parts = append(parts, bm)
		for k, v := range bm {
			switch k {
			case "minimum", "exclusiveMinimum", "maximum", "exclusiveMaximum":
			case "properties":
				if p, ok := v.(map[string]interface{}); ok {
					for pk, pv := range p {
						props[pk] = pv
					}
				}
			case "required":
				if r, ok := v.([]interface{}); ok {
					req = append(req, r...)
				}
			default:
				out[k] = mergeKeyword(k, out[k], v)
			}
		}
	}
	mergeNumericBound(out, parts, "minimum", "exclusiveMinimum", func(a, b float64) bool { return a > b })
	mergeNumericBound(out, parts, "maximum", "exclusiveMaximum", func(a, b float64) bool { return a < b })
	if len(props) > 0 {
		out["properties"] = props
	}
	if len(req) > 0 {
		out["required"] = req
	}
	return out
}

func asMap(v interface{}) map[string]interface{} {
	m, _ := v.(map[string]interface{})
	return m
}

func num(v interface{}) (float64, bool) {
	f, ok := v.(float64)
	return f, ok
}

func schemaType(s map[string]interface{}) string {
	if t, ok := s["type"].(string); ok {
		return t
	}
	// A type list (JSON Schema, or OpenAPI 3.1) such as ["integer", "null"]:
	// generate for its first non-null type.
	if ts := typeList(s); len(ts) > 0 {
		for _, t := range ts {
			if t != "null" {
				return t
			}
		}
		return "null"
	}
	if _, ok := s["properties"]; ok {
		return "object"
	}
	if _, ok := s["items"]; ok {
		return "array"
	}
	return ""
}

// typeList returns the entries of a "type" given as a list, or nil.
func typeList(s map[string]interface{}) []string {
	l, ok := s["type"].([]interface{})
	if !ok {
		return nil
	}
	var ts []string
	for _, x := range l {
		if t, ok := x.(string); ok {
			ts = append(ts, t)
		}
	}
	return ts
}

// typeAllows reports whether a "type" list permits v.
func typeAllows(ts []string, v interface{}) bool {
	for _, t := range ts {
		switch x := v.(type) {
		case nil:
			if t == "null" {
				return true
			}
		case bool:
			if t == "boolean" {
				return true
			}
		case string:
			if t == "string" {
				return true
			}
		case float64:
			if t == "number" || (t == "integer" && x == math.Trunc(x)) {
				return true
			}
		case map[string]interface{}:
			if t == "object" {
				return true
			}
		case []interface{}:
			if t == "array" {
				return true
			}
		}
	}
	return false
}

var formatSamples = map[string]string{
	"date-time": "2024-01-02T03:04:05Z", "date": "2024-01-02", "time": "03:04:05Z",
	"byte": "aGVsbG8=", "uuid": "123e4567-e89b-12d3-a456-426614174000",
	"ipv4": "10.0.0.1", "ipv6": "fd00::1", "hostname": "example.com", "idn-hostname": "example.com",
	"uri": "https://example.com", "url": "https://example.com", "email": "a@example.com",
	"duration": "1s", "cidr": "10.0.0.0/8", "int-or-string": "1", "quantity": "1",
}

// altFormatSamples are other valid values of different lengths, used when the
// usual sample doesn't fit minLength / maxLength.
var altFormatSamples = map[string][]string{
	"ipv4":         {"1.1.1.1", "100.0.0.1", "100.100.100.100"},
	"ipv6":         {"::1", "fd00:0:0:0:0:0:0:1"},
	"hostname":     {"a", "www.example.com", "service.namespace.example.com"},
	"idn-hostname": {"a", "www.example.com", "service.namespace.example.com"},
	"uri":          {"a:b", "https://www.example.com/path"},
	"url":          {"a:b", "https://www.example.com/path"},
	"byte":         {"aGk=", "aGVsbG8gd29ybGQ="},
}

// formatSample returns a valid sample for format f whose length is within
// [minLen, maxLen] (maxLen < 0: no upper limit), or the usual sample if none
// fits.
func formatSample(f string, minLen, maxLen float64) (string, bool) {
	sample, ok := formatSamples[f]
	if !ok {
		return "", false
	}
	for _, c := range append([]string{sample}, altFormatSamples[f]...) {
		if n := float64(len(c)); n >= minLen && (maxLen < 0 || n <= maxLen) {
			return c, true
		}
	}
	return sample, true
}

// defaultFits reports whether the scalar default d satisfies s. A schema
// kin-openapi can't check on its own (it fails to load, or has a $ref left
// unresolved) keeps the earlier behavior and uses the default.
func defaultFits(s map[string]interface{}, d interface{}) bool {
	b, err := json.Marshal(s)
	if err != nil {
		return true
	}
	ks := &openapi3.Schema{}
	if err := json.Unmarshal(b, ks); err != nil || len(unresolvedRefs(ks)) > 0 {
		return true
	}
	if ks.VisitJSON(d, kinOptions...) != nil {
		return false
	}
	// kin-openapi allows a small relative error in multipleOf; qri-io does
	// not. Use the default only if both would accept it, so a default the
	// validators disagree on doesn't become the baseline for every mutation.
	if m, ok := num(s["multipleOf"]); ok && m > 0 {
		if f, ok := d.(float64); ok && !isMultiple(f, m) {
			return false
		}
	}
	return true
}

// gen builds a value that should satisfy s.
func gen(raw interface{}, path []interface{}, depth int, c *genCtx) interface{} {
	s := asMap(raw)
	if s == nil {
		return map[string]interface{}{}
	}
	s = merge(s)
	if e, ok := s["enum"].([]interface{}); ok && len(e) > 0 {
		for _, v := range e {
			if v != nil {
				return v
			}
		}
	}
	// Kubernetes puts "default": {} on many struct fields; an empty object
	// default doesn't satisfy the struct's required fields, so only scalar
	// defaults are used.
	// A scalar default is used only if it satisfies the schema; otherwise
	// the value is generated as usual.
	if d, ok := s["default"]; ok && d != nil && !isContainer(d) && defaultFits(s, d) {
		if b, err := json.Marshal(d); err == nil {
			var cp interface{}
			_ = json.Unmarshal(b, &cp)
			return cp
		}
	}
	for _, k := range []string{"oneOf", "anyOf"} {
		if alts, ok := s[k].([]interface{}); ok && len(alts) > 0 && s["type"] == nil && s["properties"] == nil {
			return gen(alts[0], path, depth, c)
		}
	}
	if b, ok := s["x-kubernetes-int-or-string"].(bool); ok && b {
		return "1"
	}

	switch schemaType(s) {
	case "object":
		obj := map[string]interface{}{}
		props := asMap(s["properties"])
		req := map[string]bool{}
		if r, ok := s["required"].([]interface{}); ok {
			for _, x := range r {
				if n, ok := x.(string); ok {
					req[n] = true
				}
			}
		}
		names := make([]string, 0, len(props))
		for n := range props {
			names = append(names, n)
		}
		sort.Strings(names)
		addProp := func(n string) {
			p := append(append([]interface{}{}, path...), n)
			obj[n] = gen(props[n], p, depth+1, c)
			if c.targets != nil {
				*c.targets = append(*c.targets, target{path: p, schema: merge(asMap(props[n])), required: req[n]})
			}
		}
		// Required properties first, then (in full mode) optional ones, up
		// to maxProperties.
		for _, n := range names {
			if req[n] {
				addProp(n)
			}
		}
		// required properties that have no schema of their own
		for n := range req {
			if _, ok := obj[n]; !ok {
				obj[n] = "x"
			}
		}
		maxProps, hasMax := num(s["maxProperties"])
		room := func() bool { return !hasMax || float64(len(obj)) < maxProps }
		if c.full && depth < c.maxDepth {
			for _, n := range names {
				if _, done := obj[n]; !done && room() {
					addProp(n)
				}
			}
		}
		if mp, ok := num(s["minProperties"]); ok && mp <= maxGeneratedLength {
			// Fill up with declared properties first. Only add fresh keys
			// when additionalProperties allows them, never overwrite a
			// property generated above, and never reuse a declared name,
			// whose schema "x" may not satisfy.
			for _, n := range names {
				if _, done := obj[n]; !done && float64(len(obj)) < mp {
					addProp(n)
				}
			}
			if ap, ok := s["additionalProperties"].(bool); !ok || ap {
				for i := len(obj); float64(len(obj)) < mp; i++ {
					k := fmt.Sprintf("k%d", i)
					_, taken := obj[k]
					_, declared := props[k]
					if !taken && !declared {
						obj[k] = "x"
					}
				}
			}
		}
		return obj
	case "array":
		n := 1
		if mi, ok := num(s["minItems"]); ok && int(mi) > n {
			n = int(mi)
		}
		if mx, ok := num(s["maxItems"]); ok && int(mx) < n {
			n = int(mx)
		}
		arr := make([]interface{}, 0, n)
		for i := 0; i < n; i++ {
			p := append(append([]interface{}{}, path...), i)
			v := gen(s["items"], p, depth+1, c)
			if i > 0 {
				// keep items distinct for uniqueItems
				if str, ok := v.(string); ok {
					v = fmt.Sprintf("%s%d", str, i)
				}
			}
			arr = append(arr, v)
		}
		return arr
	case "integer", "number":
		return genNumber(s, schemaType(s) == "integer")
	case "boolean":
		return true
	case "null":
		return nil
	case "string":
		str := "x"
		if f, ok := s["format"].(string); ok {
			minLen, maxLen := 0.0, -1.0
			if ml, ok := num(s["minLength"]); ok {
				minLen = ml
			}
			if ml, ok := num(s["maxLength"]); ok {
				maxLen = ml
			}
			if sample, ok := formatSample(f, minLen, maxLen); ok {
				str = sample
			}
		}
		if ml, ok := num(s["minLength"]); ok && float64(len(str)) < ml {
			// Past the budget the value stays short and both validators
			// reject it, which shows up as "both reject" on the generated
			// cases rather than as a disagreement.
			if ml <= maxGeneratedLength {
				str += strings.Repeat("x", int(ml)-len(str))
			}
		}
		if ml, ok := num(s["maxLength"]); ok && float64(len(str)) > ml {
			str = str[:int(ml)]
		}
		return str
	}
	// no type: anything goes
	return "x"
}

// mutation is one invalid (or, for nullable, valid) change to an instance.
type mutation struct {
	kind        string
	path        []interface{}
	value       interface{} // new value (ignored for remove)
	remove      bool
	expectValid bool   // nullable null is valid by the schema's intent
	skip        string // set when the mutation is not applied, with the reason
}

func mutationsFor(t target) []mutation {
	s := t.schema
	var ms []mutation
	typ := schemaType(s)
	if b, ok := s["x-kubernetes-int-or-string"].(bool); ok && b {
		typ = "int-or-string"
	}
	wrong := map[string]interface{}{
		"string": 12345.0, "integer": "not-a-number", "number": "not-a-number",
		"boolean": "not-a-bool", "object": "not-an-object", "array": "not-an-array",
		"int-or-string": map[string]interface{}{"x": 1.0},
	}
	types := typeList(s)
	// Label a wrong-type mutation only when the schema states its type: a
	// type inferred from properties/items doesn't reject other types.
	explicit := s["type"] != nil || typ == "int-or-string"
	if w, ok := wrong[typ]; ok && explicit && !typeAllows(types, w) {
		ms = append(ms, mutation{kind: "wrong type (" + typ + ")", path: t.path, value: w})
	}
	if typ == "integer" && !typeAllows(types, 1.5) {
		ms = append(ms, mutation{kind: "fractional integer", path: t.path, value: 1.5})
	}
	if e, ok := s["enum"].([]interface{}); ok && len(e) > 0 {
		ms = append(ms, mutation{kind: "not in enum", path: t.path, value: "__not_in_enum__"})
	}
	if lo, ok := num(s["minimum"]); ok {
		ms = append(ms, outsideBound("below minimum", t.path, lo, -1))
		if ex, ok := s["exclusiveMinimum"].(bool); ok && ex {
			ms = append(ms, mutation{kind: "equals exclusiveMinimum (boolean form)", path: t.path, value: lo})
		}
	}
	if hi, ok := num(s["maximum"]); ok {
		ms = append(ms, outsideBound("above maximum", t.path, hi, 1))
	}
	if ml, ok := num(s["minLength"]); ok && ml > 0 {
		if ml-1 > maxGeneratedLength {
			ms = append(ms, mutation{kind: "shorter than minLength", path: t.path, skip: overBudget})
		} else {
			ms = append(ms, mutation{kind: "shorter than minLength", path: t.path, value: strings.Repeat("x", int(ml)-1)})
		}
	}
	if ml, ok := num(s["maxLength"]); ok {
		if ml+1 > maxGeneratedLength {
			ms = append(ms, mutation{kind: "longer than maxLength", path: t.path, skip: overBudget})
		} else {
			ms = append(ms, mutation{kind: "longer than maxLength", path: t.path, value: strings.Repeat("x", int(ml)+1)})
		}
	}
	if typ == "array" {
		if mi, ok := num(s["minItems"]); ok && mi > 0 {
			ms = append(ms, mutation{kind: "fewer than minItems", path: t.path, value: []interface{}{}})
		}
	}
	if f, ok := s["format"].(string); ok && typ == "string" {
		if _, known := formatSamples[f]; known && f != "int-or-string" && f != "quantity" {
			ms = append(ms, mutation{kind: "invalid format (" + f + ")", path: t.path, value: "%%not-a-" + f + "%%"})
		}
	}
	if t.required {
		ms = append(ms, mutation{kind: "missing required", path: t.path, remove: true})
	}
	if n, ok := s["nullable"].(bool); (ok && n) || typ == "null" || typeAllows(types, nil) {
		if e, ok := s["enum"].([]interface{}); ok && len(e) > 0 && !containsNil(e) {
			// The type allows null but the enum doesn't, so null isn't valid.
			ms = append(ms, mutation{kind: "null allowed by type, not in enum", path: t.path, value: nil})
		} else {
			ms = append(ms, mutation{kind: "null on nullable (valid)", path: t.path, value: nil, expectValid: true})
		}
	} else if typ != "" && typ != "int-or-string" {
		ms = append(ms, mutation{kind: "null on non-nullable", path: t.path, value: nil})
	}
	return ms
}

// outsideBound returns a mutation just past bound in direction dir (-1 below,
// 1 above). It steps by 1, or by the next representable float64 when adding 1
// doesn't change the value (|bound| >= 2^53), and is skipped when no finite
// value exists past the bound.
func outsideBound(kind string, path []interface{}, bound, dir float64) mutation {
	v := bound + dir
	if v == bound {
		v = math.Nextafter(bound, math.Inf(int(dir)))
	}
	if v == bound || math.IsInf(v, 0) {
		return mutation{kind: kind, path: path, skip: "no finite value past the bound"}
	}
	return mutation{kind: kind, path: path, value: v}
}

func containsNil(e []interface{}) bool {
	for _, v := range e {
		if v == nil {
			return true
		}
	}
	return false
}

// apply returns a deep copy of doc with m applied, or ok=false if the path no
// longer exists.
func apply(doc interface{}, m mutation) (interface{}, bool) {
	b, _ := json.Marshal(doc)
	var cp interface{}
	_ = json.Unmarshal(b, &cp)
	cur := cp
	for i, step := range m.path {
		last := i == len(m.path)-1
		switch k := step.(type) {
		case string:
			obj, ok := cur.(map[string]interface{})
			if !ok {
				return nil, false
			}
			if last {
				if m.remove {
					delete(obj, k)
				} else {
					obj[k] = m.value
				}
				return cp, true
			}
			cur = obj[k]
		case int:
			arr, ok := cur.([]interface{})
			if !ok || k >= len(arr) {
				return nil, false
			}
			if last {
				arr[k] = m.value
				return cp, true
			}
			cur = arr[k]
		}
	}
	return nil, false
}

func isContainer(v interface{}) bool {
	switch v.(type) {
	case map[string]interface{}, []interface{}:
		return true
	}
	return false
}

// maxMultipleSteps bounds each walk for a whole-number multiple of a
// fractional multipleOf in an integer range.
const maxMultipleSteps = 1000

// isMultiple reports whether v is a multiple of m by the stricter of the two
// validators' rules: qri-io/jsonschema requires v/m to be a whole number in
// floating point that converts to an int without overflow, while kin-openapi
// also allows a tiny relative error. The generator tests check each case
// against both validators.
func isMultiple(v, m float64) bool {
	d := v / m
	return d == math.Trunc(d) && math.Abs(d) < 1<<63
}

// findMultiple walks the candidates at(0), at(1), … (moving in direction dir
// from start) and returns the first one in range that is a multiple of m. It
// stops after maxMultipleSteps candidates or when it leaves the range.
func findMultiple(start, dir, m float64, at func(i float64) float64, inRange func(float64) bool) (float64, bool) {
	for i := 0.0; i < maxMultipleSteps; i++ {
		n := at(i)
		if !inRange(n) {
			if (dir > 0 && n > start) || (dir < 0 && n < start) {
				return 0, false // walked out of range
			}
			continue
		}
		if isMultiple(n, m) {
			return n, true
		}
	}
	return 0, false
}

// findWholeMultiple walks whole numbers from start in direction dir (1 or -1)
// and then the rounded multiples k*m from start, returning the first whole
// number in range that is a multiple of m.
func findWholeMultiple(start, dir, m float64, inRange func(float64) bool) (float64, bool) {
	if n, ok := findMultiple(start, dir, m, func(i float64) float64 { return start + dir*i }, inRange); ok {
		return n, true
	}
	k := math.Ceil(start / m)
	if dir < 0 {
		k = math.Floor(start / m)
	}
	return findMultiple(start, dir, m, func(i float64) float64 { return math.Round((k + dir*i) * m) }, inRange)
}

// maxGeneratedLength caps the strings built for minLength / maxLength, so a
// schema with a huge limit cannot make the harness allocate that much memory.
const maxGeneratedLength = 1 << 16

var overBudget = fmt.Sprintf("length limit above %d", maxGeneratedLength)

// genNumber returns a number inside the schema's bounds: minimum / maximum,
// exclusiveMinimum / exclusiveMaximum in both the boolean (OpenAPI 3.0) and
// numeric (JSON Schema Draft-06+) forms, and multipleOf. It prefers a small
// whole number, and falls back to the middle of the range when no whole number
// (or no multiple) fits. If the bounds can't be met, it returns the lower
// bound, and both validators reject it as a generated-valid miss.
func genNumber(s map[string]interface{}, integer bool) float64 {
	lo, hasLo := num(s["minimum"])
	hi, hasHi := num(s["maximum"])
	loEx, hiEx := false, false
	if b, ok := s["exclusiveMinimum"].(bool); ok && b && hasLo {
		loEx = true
	}
	if b, ok := s["exclusiveMaximum"].(bool); ok && b && hasHi {
		hiEx = true
	}
	if n, ok := num(s["exclusiveMinimum"]); ok && (!hasLo || n >= lo) {
		lo, hasLo, loEx = n, true, true
	}
	if n, ok := num(s["exclusiveMaximum"]); ok && (!hasHi || n <= hi) {
		hi, hasHi, hiEx = n, true, true
	}
	inRange := func(v float64) bool {
		if hasLo && (v < lo || (loEx && v == lo)) {
			return false
		}
		if hasHi && (v > hi || (hiEx && v == hi)) {
			return false
		}
		return true
	}

	// First whole number to try: the smallest above a lower bound, else 1, or
	// the largest below an upper bound when 1 is out of range.
	start := 1.0
	switch {
	case hasLo:
		start = math.Ceil(lo)
		if loEx && start == lo {
			start++
			if start == lo { // |lo| >= 2^53: step to the next representable value
				start = math.Nextafter(lo, math.Inf(1))
			}
		}
	case hasHi && !inRange(1):
		start = math.Floor(hi)
		if hiEx && start == hi {
			start--
			if start == hi {
				start = math.Nextafter(hi, math.Inf(-1))
			}
		}
	}

	m, hasMul := num(s["multipleOf"])
	hasMul = hasMul && m > 0
	if hasMul {
		whole := func(v float64) bool { return !integer || v == math.Trunc(v) }
		up := math.Ceil(start/m) * m
		if inRange(up) && isMultiple(up, m) && whole(up) {
			return up
		}
		if hasHi {
			down := math.Floor(hi/m) * m
			if hiEx && down == hi {
				down -= m
			}
			if inRange(down) && isMultiple(down, m) && whole(down) {
				return down
			}
		}
		if !integer {
			// For a number, try the multiples k*m nearest the bounds:
			// with minimum 0.15, maximum 0.31 and multipleOf 0.1 that is
			// 2*0.1 = 0.2.
			base := start
			if hasLo {
				base = lo
			}
			k := math.Ceil(base / m)
			if n, ok := findMultiple(k*m, 1, m, func(i float64) float64 { return (k + i) * m }, inRange); ok {
				return n
			}
			if hasHi {
				k := math.Floor(hi / m)
				if n, ok := findMultiple(k*m, -1, m, func(i float64) float64 { return (k - i) * m }, inRange); ok {
					return n
				}
			}
		}
		if integer {
			// A fractional multipleOf (1.5, say) has only some whole-number
			// multiples (3, 6, …). Search up from the start and, with an
			// upper bound, down from it, for the first one.
			if n, ok := findWholeMultiple(start, 1, m, inRange); ok {
				return n
			}
			if hasHi {
				top := math.Floor(hi)
				if hiEx && top == hi {
					top--
				}
				if n, ok := findWholeMultiple(top, -1, m, inRange); ok {
					return n
				}
			}
		}
		if hasLo {
			return lo
		}
		return start
	}
	if inRange(start) {
		return start
	}
	if !integer && hasLo && hasHi {
		return lo + (hi-lo)/2
	}
	if hasLo {
		return lo
	}
	return start
}
