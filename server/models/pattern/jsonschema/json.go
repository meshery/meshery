// Package jsonschema validates component configurations against component
// schemas.
//
// Component schemas in models/ are OpenAPI 3.0 Schema Objects in practice:
// they use nullable, boolean exclusiveMinimum and x-kubernetes-* extensions,
// and no JSON Schema Draft-07-only keywords. They are validated with
// kin-openapi. The survey and the parity run behind this choice are on
// https://github.com/meshery/meshery/issues/24633.
package jsonschema

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	lru "github.com/hashicorp/golang-lru/v2"
)

// ErrSchemaCreate indicates that a component JSON schema could not be loaded.
var ErrSchemaCreate = errors.New("failed to create schema")

// ValidationError reports that a configuration does not match its schema.
type ValidationError struct {
	// Problems holds one message per violation, as "<json pointer>: <reason>".
	Problems []string
}

func (e *ValidationError) Error() string {
	return "[" + strings.Join(e.Problems, "; ") + "]"
}

// schemaCacheSize bounds the number of loaded schemas kept in memory. A design
// uses a handful of component definitions, and the largest schema in models/
// is about 2 MB of JSON, so this keeps memory bounded while every component of
// a typical deployment stays cached.
const schemaCacheSize = 256

// schemaCache holds loaded schemas keyed by a hash of the schema text, so each
// component definition's schema is parsed once. Loading dominates validation
// cost (about 1.2 s for the largest schema against about 20 µs to validate),
// and a loaded *openapi3.Schema is safe to validate against from many
// goroutines at once.
var schemaCache = mustCache(schemaCacheSize)

func mustCache(size int) *lru.Cache[[sha256.Size]byte, *openapi3.Schema] {
	c, err := lru.New[[sha256.Size]byte, *openapi3.Schema](size)
	if err != nil {
		panic(err) // only possible for a non-positive size
	}
	return c
}

// Load parses schemaBytes into a schema, using the cache when the same schema
// has been loaded before. An unresolved $ref or a pattern that can't be
// compiled is reported here, as a load failure, rather than later as a
// confusing validation error.
func Load(schemaBytes []byte) (*openapi3.Schema, error) {
	key := sha256.Sum256(schemaBytes)
	if s, ok := schemaCache.Get(key); ok {
		return s, nil
	}
	s := &openapi3.Schema{}
	if err := json.Unmarshal(schemaBytes, s); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSchemaCreate, err)
	}
	if err := checkLoadable(s); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSchemaCreate, err)
	}
	schemaCache.Add(key, s)
	return s, nil
}

// ValidateBytes validates the JSON document dataBytes against the schema in
// schemaBytes. It returns an error wrapping ErrSchemaCreate if the schema
// cannot be loaded, a *ValidationError if the document does not match the
// schema, and any other error if the document is not valid JSON.
//
// It is safe for concurrent use.
func ValidateBytes(_ context.Context, schemaBytes, dataBytes []byte) error {
	s, err := Load(schemaBytes)
	if err != nil {
		return err
	}
	var data interface{}
	if err := json.Unmarshal(dataBytes, &data); err != nil {
		return err
	}
	return Validate(s, data)
}

// Validate validates data, as decoded by encoding/json, against s.
func Validate(s *openapi3.Schema, data interface{}) error {
	err := s.VisitJSON(data, validationOptions...)
	if err == nil {
		return nil
	}
	var problems []string
	if !collectProblems(err, &problems) {
		return err
	}
	return &ValidationError{Problems: problems}
}

// collectProblems flattens kin-openapi's validation errors into messages and
// reports false if err contains anything other than a validation error. A
// MultiError and a failed allOf are split, since each of their violations
// must be fixed; a failed oneOf stays one message, since any branch would do.
func collectProblems(err error, out *[]string) bool {
	if multi, ok := err.(openapi3.MultiError); ok {
		for _, e := range multi {
			if !collectProblems(e, out) {
				return false
			}
		}
		return true
	}
	var se *openapi3.SchemaError
	if errors.As(err, &se) {
		var multi openapi3.MultiError
		if se.SchemaField == "allOf" && errors.As(se.Origin, &multi) {
			return collectProblems(multi, out)
		}
		*out = append(*out, se.Error())
		return true
	}
	return false
}

// validationOptions are the VisitJSON options used for component
// configurations:
//
//   - every violation is reported, not only the first
//   - errors are short ("<json pointer>: <reason>"); kin-openapi's default
//     message embeds the failing subschema and value as indented JSON, which
//     on nested Kubernetes schemas is several KB long and the main cost of
//     rejecting a configuration
//   - string formats that the previous validator (qri-io/jsonschema) checked,
//     and that component schemas use, keep being checked; see formats.go
//   - JSON Schema Unicode escapes are translated only for regex compilation,
//     preserving the original pattern in the schema and validation errors
var validationOptions = []openapi3.SchemaValidationOption{
	openapi3.MultiErrors(),
	openapi3.SetSchemaErrorMessageCustomizer(conciseError),
	openapi3.SetSchemaRegexCompiler(func(pattern string) (openapi3.RegexMatcher, error) {
		return regexp.Compile(convertPatternCodepoints(pattern))
	}),
	openapi3.WithStringFormatValidators(formatValidators),
}

// pointerEscaper escapes a JSON Pointer reference token (RFC 6901): "~"
// becomes "~0" and "/" becomes "~1", so a property named "spec/extra" isn't
// read as "spec" then "extra".
var pointerEscaper = strings.NewReplacer("~", "~0", "/", "~1")

func conciseError(err *openapi3.SchemaError) string {
	var sb strings.Builder
	if p := err.JSONPointer(); len(p) > 0 {
		escaped := make([]string, len(p))
		for i, segment := range p {
			escaped[i] = pointerEscaper.Replace(segment)
		}
		sb.WriteString("/" + strings.Join(escaped, "/") + ": ")
	}
	switch {
	case err.SchemaField == "oneOf" && err.Reason != "":
		sb.WriteString(err.Reason)
	case err.Origin != nil:
		sb.WriteString(err.Origin.Error())
	case err.Reason != "":
		sb.WriteString(err.Reason)
	default:
		sb.WriteString(`doesn't match schema "` + err.SchemaField + `"`)
	}
	return sb.String()
}

// convertPatternCodepoints rewrites unescaped \uXXXX escapes to Go regexp syntax
// while leaving escaped literal backslash sequences intact.
func convertPatternCodepoints(pattern string) string {
	var b strings.Builder
	for i := 0; i < len(pattern); {
		if pattern[i] == '\\' {
			j := i
			for j < len(pattern) && pattern[j] == '\\' {
				j++
			}
			if (j-i)%2 == 1 && j+5 <= len(pattern) && pattern[j] == 'u' && isHex4(pattern[j+1:j+5]) {
				b.WriteString(pattern[i : j-1])
				b.WriteString(`\x{`)
				b.WriteString(pattern[j+1 : j+5])
				b.WriteByte('}')
				i = j + 5
				continue
			}
			b.WriteString(pattern[i:j])
			i = j
			continue
		}
		b.WriteByte(pattern[i])
		i++
	}
	return b.String()
}

func isHex4(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(c)) {
			return false
		}
	}
	return len(s) == 4
}

// checkLoadable reports the first $ref in s that was not resolved, or the
// first pattern that Go's regexp can't compile. Component schemas are loaded
// without an OpenAPI document or loader, so a $ref can't be resolved and would
// otherwise surface from VisitJSON as "found unresolved ref"; and kin-openapi
// compiles patterns lazily, so a bad pattern would otherwise be reported as a
// problem with the configuration.
func checkLoadable(s *openapi3.Schema) error {
	var firstErr error
	seen := map[*openapi3.Schema]bool{}
	var visit func(s *openapi3.Schema)
	visitRef := func(r *openapi3.SchemaRef) {
		if r == nil {
			return
		}
		if r.Value == nil {
			if r.Ref != "" && firstErr == nil {
				firstErr = fmt.Errorf("unresolved $ref %q", r.Ref)
			}
			return
		}
		visit(r.Value)
	}
	visit = func(s *openapi3.Schema) {
		if s == nil || seen[s] || firstErr != nil {
			return
		}
		seen[s] = true
		if ref, ok := s.Extensions["$ref"]; ok {
			firstErr = fmt.Errorf("unresolved $ref %q", fmt.Sprint(ref))
			return
		}
		if s.Pattern != "" {
			pattern := convertPatternCodepoints(s.Pattern)
			if _, err := regexp.Compile(pattern); err != nil {
				firstErr = fmt.Errorf("cannot compile pattern %q: %w", s.Pattern, err)
				return
			}
		}
		for _, rs := range []openapi3.SchemaRefs{s.OneOf, s.AnyOf, s.AllOf, s.PrefixItems} {
			for _, r := range rs {
				visitRef(r)
			}
		}
		for _, r := range []*openapi3.SchemaRef{s.Not, s.Items, s.Contains, s.PropertyNames, s.If, s.Then, s.Else, s.AdditionalProperties.Schema} {
			visitRef(r)
		}
		for _, m := range []openapi3.Schemas{s.Properties, s.PatternProperties, s.DependentSchemas} {
			for _, r := range m {
				visitRef(r)
			}
		}
	}
	visit(s)
	return firstErr
}
