package stages

import (
	"math"
	"reflect"
	"slices"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/meshery/meshery/server/models/pattern/jsonschema"
	"github.com/meshery/schemas/models/v1beta2/component"
)

// typedReference is a configuration field whose whole value was one reference
// to a number or a boolean. The Filler stage writes the text of the value,
// because it does not know what the field takes.
type typedReference struct {
	// path leads to the field: map keys as strings, slice indexes as ints.
	path []interface{}
	// value is the referenced value in its own type.
	value interface{}
	// restore writes value to the field in place of its text.
	restore func()
}

// RestoreReferenceTypes gives the component's fields that the Filler stage
// filled from a number or a boolean that value in its own type again, where
// the component's schema accepts the type: a Service port has to be a number.
// A value that breaks a constraint, such as a maximum, is restored too, so that
// the schema check reports the constraint and not the type. Fields that take
// only text, such as the value of an environment variable, fields that accept
// the text but not the value, and fields the schema does not describe keep the
// text.
func (d *Data) RestoreReferenceTypes(c *component.ComponentDefinition, schema string) {
	references := d.typedReferences[c]
	if len(references) == 0 || schema == "" {
		return
	}
	s, err := jsonschema.Load([]byte(schema))
	if err != nil {
		// The schema check reports a schema that cannot be loaded.
		return
	}
	for _, r := range references {
		if takesValue(s, r) {
			r.restore()
		}
	}
}

// takesValue reports whether the field of r takes the value in its own type.
func takesValue(s *openapi3.Schema, r typedReference) bool {
	described, accepted := accepts(s, r.path, func(field *openapi3.Schema) bool {
		return acceptsType(field, r.value)
	})
	if !described || !accepted {
		return false
	}
	valid := func(value interface{}) bool {
		_, ok := accepts(s, r.path, func(field *openapi3.Schema) bool {
			return jsonschema.Validate(field, value) == nil
		})
		return ok
	}
	return valid(r.value) || !valid(formatScalar(r.value))
}

// accepts applies check to the schemas s gives for the field at path. It
// reports whether they describe the field, and whether they accept it.
func accepts(s *openapi3.Schema, path []interface{}, check func(*openapi3.Schema) bool) (bool, bool) {
	if s == nil {
		return false, true
	}
	if len(path) == 0 {
		return describes(s), check(s)
	}

	described, accepted := false, true
	var next *openapi3.SchemaRef
	switch key := path[0].(type) {
	case string:
		if next = s.Properties[key]; next == nil {
			next = s.AdditionalProperties.Schema
		}
	case int:
		next = s.Items
	}
	if next != nil {
		branchDescribed, branchAccepted := accepts(next.Value, path[1:], check)
		described = described || branchDescribed
		accepted = accepted && branchAccepted
	}

	for _, branch := range s.AllOf {
		if branch == nil || branch.Value == nil {
			continue
		}
		branchDescribed, branchAccepted := accepts(branch.Value, path, check)
		described = described || branchDescribed
		accepted = accepted && branchAccepted
	}
	for _, group := range []openapi3.SchemaRefs{s.OneOf, s.AnyOf} {
		if len(group) == 0 {
			continue
		}
		groupAccepted := false
		groupDescribed := false
		for _, branch := range group {
			if branch == nil || branch.Value == nil {
				continue
			}
			branchDescribed, branchAccepted := accepts(branch.Value, path, check)
			if branchAccepted {
				groupAccepted = true
				groupDescribed = groupDescribed || branchDescribed
			}
		}
		described = described || groupDescribed
		accepted = accepted && groupAccepted
	}
	return described, accepted
}

// acceptsType reports whether s accepts the type of value, a float64 or a bool.
// It leaves constraints such as a maximum to the schema check.
func acceptsType(s *openapi3.Schema, value interface{}) bool {
	if s.Type != nil && len(*s.Type) > 0 {
		var ok bool
		switch v := value.(type) {
		case bool:
			ok = s.Type.Includes(openapi3.TypeBoolean)
		case float64:
			ok = s.Type.Includes(openapi3.TypeNumber) || s.Type.Includes(openapi3.TypeInteger) && v == math.Trunc(v)
		}
		if !ok {
			return false
		}
	} else if len(s.Enum) > 0 {
		// Without a type, the values of the enum tell what the field takes.
		sameType := func(allowed interface{}) bool { return reflect.TypeOf(allowed) == reflect.TypeOf(value) }
		if !slices.ContainsFunc(s.Enum, sameType) {
			return false
		}
	}
	accepted := func(ref *openapi3.SchemaRef) bool {
		return ref != nil && ref.Value != nil && acceptsType(ref.Value, value)
	}
	for _, ref := range s.AllOf {
		if !accepted(ref) {
			return false
		}
	}
	for _, group := range []openapi3.SchemaRefs{s.OneOf, s.AnyOf} {
		if len(group) > 0 && !slices.ContainsFunc(group, accepted) {
			return false
		}
	}
	return true
}

// describes reports whether s states what the field takes, with a type or an
// enum.
func describes(s *openapi3.Schema) bool {
	if s.Type != nil && len(*s.Type) > 0 || len(s.Enum) > 0 {
		return true
	}
	for _, branch := range branches(s) {
		if describes(branch) {
			return true
		}
	}
	return false
}

func branches(s *openapi3.Schema) []*openapi3.Schema {
	var all []*openapi3.Schema
	for _, refs := range []openapi3.SchemaRefs{s.AllOf, s.OneOf, s.AnyOf} {
		for _, ref := range refs {
			if ref != nil && ref.Value != nil {
				all = append(all, ref.Value)
			}
		}
	}
	return all
}
