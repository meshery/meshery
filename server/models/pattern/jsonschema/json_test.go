package jsonschema

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

const (
	schemaA = `{
		"$schema": "http://json-schema.org/draft-07/schema#",
		"type": "object",
		"properties": {
			"serviceName": { "type": "string" },
			"port": { "type": "integer", "minimum": 1, "maximum": 65535 }
		},
		"required": ["serviceName", "port"]
	}`

	schemaB = `{
		"$schema": "http://json-schema.org/draft-07/schema#",
		"type": "object",
		"properties": {
			"replicas": { "type": "integer", "minimum": 0 },
			"strategy": { "type": "string", "enum": ["RollingUpdate", "Recreate"] }
		},
		"required": ["replicas", "strategy"]
	}`
)

func validate(t *testing.T, schema, data string) error {
	t.Helper()
	return ValidateBytes(context.Background(), []byte(schema), []byte(data))
}

// assertInvalid fails unless err is a *ValidationError.
func assertInvalid(t *testing.T, err error) {
	t.Helper()
	_ = requireInvalid(t, err)
}

// requireInvalid fails unless err is a *ValidationError, and returns it.
func requireInvalid(t *testing.T, err error) *ValidationError {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected a *ValidationError, got %T: %v", err, err)
	}
	return ve
}

func TestValidateBytes_Success(t *testing.T) {
	if err := validate(t, schemaA, `{"serviceName": "web-svc", "port": 8080}`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateBytes_InvalidData(t *testing.T) {
	ve := requireInvalid(t, validate(t, schemaA, `{"serviceName": "web-svc", "port": 99999}`)) // port exceeds max
	if !strings.Contains(ve.Error(), "/port") {
		t.Fatalf("expected the error to point at /port, got: %v", ve)
	}
}

func TestValidateBytes_InvalidSchema(t *testing.T) {
	err := validate(t, `{invalid-json`, `{}`)
	if !errors.Is(err, ErrSchemaCreate) {
		t.Fatalf("expected ErrSchemaCreate sentinel error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "failed to create schema") {
		t.Fatalf("expected error to contain 'failed to create schema', got: %v", err)
	}
}

func TestValidateBytes_InvalidData_NotJSON(t *testing.T) {
	err := validate(t, schemaA, `{not json`)
	if err == nil || errors.Is(err, ErrSchemaCreate) {
		t.Fatalf("expected a decoding error, got: %v", err)
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		t.Fatalf("a document that is not JSON is not a validation failure: %v", err)
	}
}

// Every violation is reported, each as a short "<json pointer>: <reason>"
// message without kin-openapi's default dump of the schema and value.
func TestValidateBytes_ReportsAllProblemsConcisely(t *testing.T) {
	ve := requireInvalid(t, validate(t, schemaB, `{"replicas": -1, "strategy": "BlueGreen"}`))
	if len(ve.Problems) != 2 {
		t.Fatalf("expected 2 problems, got %d: %v", len(ve.Problems), ve.Problems)
	}
	msg := ve.Error()
	for _, want := range []string{"/replicas", "/strategy"} {
		if !strings.Contains(msg, want) {
			t.Errorf("expected %q in %q", want, msg)
		}
	}
	for _, unwanted := range []string{"Schema:", "Value:", "\n"} {
		if strings.Contains(msg, unwanted) {
			t.Errorf("message should not embed the schema or value (found %q): %q", unwanted, msg)
		}
	}
}

// Component schemas use OpenAPI 3.0's nullable (7,234 subschemas in models/).
// qri-io/jsonschema ignored it and rejected null.
func TestValidateBytes_NullableAcceptsNull(t *testing.T) {
	schema := `{"type": "object", "properties": {
		"replicas": {"type": "integer", "format": "int32", "nullable": true},
		"name":     {"type": "string"}
	}}`
	if err := validate(t, schema, `{"replicas": null}`); err != nil {
		t.Fatalf("null on a nullable field should be accepted: %v", err)
	}
	assertInvalid(t, validate(t, schema, `{"name": null}`))
}

// The boolean (OpenAPI 3.0) form of exclusiveMinimum, used by 48 chaos
// components that qri-io/jsonschema could not load at all.
func TestValidateBytes_BooleanExclusiveMinimum(t *testing.T) {
	schema := `{"type": "object", "properties": {
		"duration": {"type": "integer", "minimum": 0, "exclusiveMinimum": true}
	}}`
	if err := validate(t, schema, `{"duration": 1}`); err != nil {
		t.Fatalf("schema with a boolean exclusiveMinimum should load and accept 1: %v", err)
	}
	assertInvalid(t, validate(t, schema, `{"duration": 0}`))
}

// Component schemas are loaded without a loader, so a $ref can't be resolved.
// It is reported when the schema is loaded, not later as a validation error.
func TestValidateBytes_UnresolvedRefFailsToLoad(t *testing.T) {
	err := validate(t, `{"type": "object", "properties": {"a": {"$ref": "string"}}}`, `{"a": "x"}`)
	if !errors.Is(err, ErrSchemaCreate) {
		t.Fatalf("expected ErrSchemaCreate for an unresolved $ref, got: %v", err)
	}
	if !strings.Contains(err.Error(), `unresolved $ref "string"`) {
		t.Fatalf("expected the ref to be named, got: %v", err)
	}
}

// A $ref on the root schema is not resolved either; it must not load as an
// empty schema that accepts everything.
func TestValidateBytes_RootRefFailsToLoad(t *testing.T) {
	err := validate(t, `{"$ref": "#/definitions/Foo", "definitions": {"Foo": {"type": "string"}}}`, `{"a": 1}`)
	if !errors.Is(err, ErrSchemaCreate) {
		t.Fatalf("expected ErrSchemaCreate for a root $ref, got: %v", err)
	}
}

// Go's regexp has no lookahead, so this ECMA pattern can't be compiled. That
// is a defect in the schema, reported at load, not a problem with the
// configuration, and it is reported even when the field is absent.
func TestValidateBytes_UncompilablePatternFailsToLoad(t *testing.T) {
	schema := `{"type": "object", "properties": {"name": {"type": "string", "pattern": "^(?!x)"}}}`
	for _, data := range []string{`{"name": "y"}`, `{}`} {
		err := validate(t, schema, data)
		if !errors.Is(err, ErrSchemaCreate) {
			t.Fatalf("expected ErrSchemaCreate for an uncompilable pattern with %s, got: %v", data, err)
		}
	}
}

func TestValidateBytes_UnicodePatternEscapes(t *testing.T) {
	cases := []struct {
		name, pattern, valid, invalid string
	}{
		{"lowercase hex", `^\\u00e9$`, `"é"`, `"e"`},
		{"uppercase hex", `^\\u0041$`, `"A"`, `"B"`},
		{"escaped backslash", `^\\\\u1234$`, `"\\u1234"`, `"1234"`},
		{"consecutive escapes", `^\\u0041\\u0042$`, `"AB"`, `"A"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			schema := `{"type": "string", "pattern": "` + tc.pattern + `"}`
			if err := validate(t, schema, tc.valid); err != nil {
				t.Fatalf("%s escape should match %s: %v", tc.name, tc.valid, err)
			}
			assertInvalid(t, validate(t, schema, tc.invalid))
		})
	}
}

func TestValidateBytes_UnicodePatternErrorPreservesOriginalPattern(t *testing.T) {
	schema := `{"type": "string", "pattern": "^\\u00e9$"}`
	err := requireInvalid(t, validate(t, schema, `"e"`))
	if !strings.Contains(err.Error(), `^\u00e9$`) {
		t.Fatalf("validation error should report the original pattern, got: %v", err)
	}
	if strings.Contains(err.Error(), `\x{00e9}`) {
		t.Fatalf("validation error unexpectedly exposed the converted Go pattern: %v", err)
	}
}

// A value that matches no oneOf branch is one problem: fixing either branch
// would do, so the branches must not be listed as separate problems.
func TestValidateBytes_OneOfIsOneProblem(t *testing.T) {
	schema := `{"type": "object", "properties": {"x": {"oneOf": [
		{"type": "object", "required": ["a"]},
		{"type": "object", "required": ["b"]}
	]}}}`
	ve := requireInvalid(t, validate(t, schema, `{"x": {}}`))
	if len(ve.Problems) != 1 {
		t.Fatalf("expected 1 problem, got %d: %v", len(ve.Problems), ve.Problems)
	}
	if !strings.Contains(ve.Problems[0], "oneOf") {
		t.Fatalf("expected the problem to name oneOf, got: %q", ve.Problems[0])
	}
}

// Every allOf branch must hold, so each violated branch is its own problem.
func TestValidateBytes_AllOfReportsEachViolation(t *testing.T) {
	schema := `{"type": "object", "properties": {"x": {"allOf": [
		{"type": "object", "required": ["a"]},
		{"type": "object", "required": ["b"]}
	]}}}`
	ve := requireInvalid(t, validate(t, schema, `{"x": {}}`))
	if len(ve.Problems) != 2 {
		t.Fatalf("expected 2 problems, got %d: %v", len(ve.Problems), ve.Problems)
	}
	for i, want := range []string{`"a"`, `"b"`} {
		if !strings.HasPrefix(ve.Problems[i], "/x") || !strings.Contains(ve.Problems[i], want) {
			t.Errorf("expected problem %d to be at /x and name %s, got: %q", i, want, ve.Problems[i])
		}
	}
}

// GO-2026-6941: with additionalProperties: false, property names that are not
// declared, including nested ones and names that look like nested paths, must
// be rejected.
func TestValidateBytes_AdditionalPropertiesFalse(t *testing.T) {
	schema := `{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"spec": {
				"type": "object",
				"additionalProperties": false,
				"properties": {"replicas": {"type": "integer"}}
			}
		}
	}`
	if err := validate(t, schema, `{"spec": {"replicas": 2}}`); err != nil {
		t.Fatalf("declared properties should be accepted: %v", err)
	}
	for name, data := range map[string]string{
		"top-level unknown property":     `{"spec": {"replicas": 2}, "extra": 1}`,
		"nested unknown property":        `{"spec": {"replicas": 2, "extra": 1}}`,
		"name that looks like a path":    `{"spec": {"replicas": 2}, "spec/extra": 1}`,
		"dotted name that looks nested":  `{"spec": {"replicas": 2}, "spec.extra": 1}`,
		"nested name that looks a level": `{"spec": {"replicas": 2, "replicas/extra": 1}}`,
	} {
		t.Run(name, func(t *testing.T) {
			assertInvalid(t, validate(t, schema, data))
		})
	}
}

func TestValidateBytes_Formats(t *testing.T) {
	cases := []struct {
		format, valid, invalid string
	}{
		{"byte", "aGVsbG8=", "%%not-base64%%"},
		{"date-time", "2024-01-02T03:04:05Z", "yesterday"},
		{"ipv4", "10.0.0.1", "10.0.0.256"},
		{"ipv6", "fd00::1", "10.0.0.1"},
		{"hostname", "my-service.example.com", "-bad-.example.com"},
		{"time", "08:30:06Z", "8 in the morning"},
		{"uri", "https://example.com/path", "%%not-a-uri%%"},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			schema := fmt.Sprintf(`{"type": "object", "properties": {"f": {"type": "string", "format": %q}}}`, tc.format)
			if err := validate(t, schema, fmt.Sprintf(`{"f": %q}`, tc.valid)); err != nil {
				t.Fatalf("%q should be a valid %s: %v", tc.valid, tc.format, err)
			}
			assertInvalid(t, validate(t, schema, fmt.Sprintf(`{"f": %q}`, tc.invalid)))
		})
	}
}

// idn-hostname is not checked: Kubernetes doesn't validate it, and Cilium
// uses it on a field that holds a POSIX regex.
func TestValidateBytes_IDNHostnameNotChecked(t *testing.T) {
	schema := `{"type": "object", "properties": {"host": {"type": "string", "format": "idn-hostname"}}}`
	for _, v := range []string{"foo-bar.com", `foo\.bar\.com`} {
		if err := validate(t, schema, fmt.Sprintf(`{"host": %q}`, v)); err != nil {
			t.Errorf("%q should be accepted: %v", v, err)
		}
	}
}

// Formats are set per call, so kin-openapi's global defaults are untouched.
func TestFormatsDoNotChangeKinDefaults(t *testing.T) {
	schema, err := Load([]byte(`{"type": "string", "format": "ipv4"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.VisitJSON("not-an-ip"); err != nil {
		t.Fatalf("plain VisitJSON (without this package's options) should not check ipv4: %v", err)
	}
}

func TestLoad_CachesSchemas(t *testing.T) {
	first, err := Load([]byte(schemaA))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load([]byte(schemaA))
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("the same schema text should be loaded once and reused")
	}
	other, err := Load([]byte(schemaB))
	if err != nil {
		t.Fatal(err)
	}
	if other == first {
		t.Fatal("different schemas must not share a cache entry")
	}
}

func TestValidateBytes_ConcurrentDifferentSchemas(t *testing.T) {
	const iterations = 50
	var wg sync.WaitGroup

	errCh := make(chan error, iterations*2)

	for i := 0; i < iterations; i++ {
		wg.Add(2)

		// Goroutine validating Schema A
		go func(idx int) {
			defer wg.Done()
			data := []byte(fmt.Sprintf(`{"serviceName": "svc-%d", "port": %d}`, idx, 1000+(idx%1000)))
			if err := ValidateBytes(context.Background(), []byte(schemaA), data); err != nil {
				errCh <- fmt.Errorf("routine A[%d] unexpected error: %w", idx, err)
			}
		}(i)

		// Goroutine validating Schema B
		go func(idx int) {
			defer wg.Done()
			strategy := "RollingUpdate"
			if idx%2 == 0 {
				strategy = "Recreate"
			}
			data := []byte(fmt.Sprintf(`{"replicas": %d, "strategy": "%s"}`, idx, strategy))
			if err := ValidateBytes(context.Background(), []byte(schemaB), data); err != nil {
				errCh <- fmt.Errorf("routine B[%d] unexpected error: %w", idx, err)
			}
		}(i)
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Errorf("concurrency validation failure: %v", err)
	}
}

// Reviewed on #24949: kin-openapi's default date, date-time and byte checks
// are regexps; these formats are now parsed, so impossible dates and
// malformed base64 are rejected while valid values still pass.
func TestValidateBytes_ParsedFormats(t *testing.T) {
	cases := []struct {
		format  string
		valid   []string
		invalid []string
	}{
		{"date", []string{"2024-02-29", "2023-12-31"}, []string{"2024-02-30", "2023-02-29", "2024-13-01"}},
		{"date-time",
			[]string{"2024-02-29T03:04:05Z", "2024-01-02T03:04:05.5+05:30", "2024-02-29t03:04:05z", "2024-02-29t03:04:05Z", "2024-02-29T03:04:05z", "2024-01-02t03:04:05.5+05:30"},
			[]string{"2024-02-30T03:04:05Z", "2024-01-02T25:00:00Z", "2024-02-30t03:04:05z", "2024-01-02t25:00:00z", "2024-01-02t03:04:05,5z", "2024-01-02T03:04:05,5+05:30"}},
		{"time", []string{"08:30:06Z", "08:30:06.283185+01:00", "08:30:06z"}, []string{"08:30:06,283185Z", "25:00:00Z"}},
		{"byte", []string{"aGVsbG8=", "", "aGk=", "_-8="}, []string{"a===", "aGVsbG8", "%%not-base64%%", "aGVs\nbG8=", "aGVs\rbG8=", "aGVs\r\nbG8=", "aGVsbG8=\n"}},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			schema := fmt.Sprintf(`{"type": "object", "properties": {"f": {"type": "string", "format": %q}}}`, tc.format)
			for _, v := range tc.valid {
				if err := validate(t, schema, fmt.Sprintf(`{"f": %q}`, v)); err != nil {
					t.Errorf("%q should be a valid %s: %v", v, tc.format, err)
				}
			}
			for _, v := range tc.invalid {
				t.Run(v, func(t *testing.T) {
					assertInvalid(t, validate(t, schema, fmt.Sprintf(`{"f": %q}`, v)))
				})
			}
		})
	}
}

// Reviewed on #24949: each JSON Pointer token is escaped (RFC 6901), so a
// property named "a/b~c" is reported as /a~1b~0c rather than as a nested path.
func TestValidateBytes_EscapesJSONPointerTokens(t *testing.T) {
	schema := `{"type": "object", "additionalProperties": false, "properties": {
		"a/b~c": {"type": "integer"},
		"spec": {"type": "object", "additionalProperties": false, "properties": {"replicas": {"type": "integer"}}}
	}}`
	ve := requireInvalid(t, validate(t, schema, `{"a/b~c": "x"}`))
	if len(ve.Problems) != 1 || !strings.HasPrefix(ve.Problems[0], "/a~1b~0c: ") {
		t.Fatalf("expected the pointer /a~1b~0c, got %q", ve.Problems)
	}

	// An undeclared slash-bearing name is reported at its parent, with the
	// name itself in the reason, so it can't be mistaken for a nested path.
	ve = requireInvalid(t, validate(t, schema, `{"spec": {"replicas": 2, "replicas/extra": 1}}`))
	if len(ve.Problems) != 1 || !strings.HasPrefix(ve.Problems[0], "/spec: ") || !strings.Contains(ve.Problems[0], `"replicas/extra"`) {
		t.Fatalf("expected /spec with the property name in the reason, got %q", ve.Problems)
	}

	// Ordinary paths are unchanged.
	ve = requireInvalid(t, validate(t, schema, `{"spec": {"replicas": "two"}}`))
	if len(ve.Problems) != 1 || !strings.HasPrefix(ve.Problems[0], "/spec/replicas: ") {
		t.Fatalf("expected /spec/replicas, got %q", ve.Problems)
	}
}
