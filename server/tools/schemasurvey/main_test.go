package main

import (
	"encoding/json"
	"testing"
)

func walkJSON(t *testing.T, schema string) (*fileFeatures, *Stats) {
	t.Helper()
	var doc interface{}
	if err := json.Unmarshal([]byte(schema), &doc); err != nil {
		t.Fatal(err)
	}
	st := newStats()
	ff := &fileFeatures{counter{}, counter{}, counter{}, counter{}}
	walk(doc, ff, st)
	return ff, st
}

// walk counts keywords by position: names under properties are property
// names, and example/default/enum values are data, so neither is a keyword.
// Subschemas under allOf are walked.
func TestWalkCountsKeywordsByPosition(t *testing.T) {
	ff, st := walkJSON(t, `{
		"type": "object",
		"properties": {
			"nullable":    {"type": "string"},
			"const":       {"type": "string"},
			"x-not-an-extension-here": {"type": "string"},
			"config": {
				"type": "object",
				"example": {"nullable": true, "const": 1, "discriminator": {}, "x-foo": 1, "format": "uuid"},
				"default": {"if": {}, "examples": []}
			}
		},
		"allOf": [
			{"properties": {"nested": {"type": "integer", "nullable": true, "format": "int32"}}},
			{"x-kubernetes-preserve-unknown-fields": true}
		]
	}`)

	// one real nullable (inside allOf), not the property named nullable or
	// the key inside example
	if got := ff.openapi["nullable"]; got != 1 {
		t.Errorf("nullable counted %d times, want 1", got)
	}
	// example is an OpenAPI keyword at its position on config
	if got := ff.openapi["example"]; got != 1 {
		t.Errorf("example counted %d times, want 1", got)
	}
	if got := ff.openapi["discriminator"]; got != 0 {
		t.Errorf("discriminator inside an example value counted %d times, want 0", got)
	}
	for _, k := range []string{"const", "if", "examples"} {
		if got := ff.jsonschema[k]; got != 0 {
			t.Errorf("%s counted %d times, want 0 (it is a property name or data)", k, got)
		}
	}
	if got := ff.ext["x-kubernetes-preserve-unknown-fields"]; got != 1 {
		t.Errorf("x-kubernetes-preserve-unknown-fields counted %d times, want 1", got)
	}
	for _, k := range []string{"x-not-an-extension-here", "x-foo"} {
		if got := ff.ext[k]; got != 0 {
			t.Errorf("%s counted %d times, want 0 (property name or data)", k, got)
		}
	}
	if got := st.Formats["int32"]; got != 1 {
		t.Errorf("format int32 (nested under allOf) counted %d times, want 1", got)
	}
	if got := st.Formats["uuid"]; got != 0 {
		t.Errorf("format inside an example value counted %d times, want 0", got)
	}
}
