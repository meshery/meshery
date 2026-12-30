package stages

import (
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
// the component's schema accepts it: a Service port has to be a number. Fields
// that take only text, such as the value of an environment variable, and
// fields the schema does not describe keep the text.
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
		if acceptsValue(schemasAt(s, r.path), r.value) {
			r.restore()
		}
	}
}

// acceptsValue reports whether at least one of the schemas of a field states a
// type and all of them accept value.
func acceptsValue(schemas []*openapi3.Schema, value interface{}) bool {
	typed := false
	for _, s := range schemas {
		if jsonschema.Validate(s, value) != nil {
			return false
		}
		typed = typed || statesType(s)
	}
	return typed
}

func statesType(s *openapi3.Schema) bool {
	if s.Type != nil && len(*s.Type) > 0 {
		return true
	}
	for _, branch := range branches(s) {
		if statesType(branch) {
			return true
		}
	}
	return false
}

// schemasAt returns the schemas that s gives for the field at path.
func schemasAt(s *openapi3.Schema, path []interface{}) []*openapi3.Schema {
	if s == nil {
		return nil
	}
	if len(path) == 0 {
		return []*openapi3.Schema{s}
	}
	var found []*openapi3.Schema
	for _, branch := range branches(s) {
		found = append(found, schemasAt(branch, path)...)
	}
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
		found = append(found, schemasAt(next.Value, path[1:])...)
	}
	return found
}

// branches returns the schemas that s combines with allOf, oneOf and anyOf.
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
