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
		described, accepted := acceptsValue(s, r.path, r.value)
		if described && accepted {
			r.restore()
		}
	}
}

func acceptsValue(s *openapi3.Schema, path []interface{}, value interface{}) (bool, bool) {
	if s == nil {
		return false, true
	}
	if len(path) == 0 {
		return statesType(s), jsonschema.Validate(s, value) == nil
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
		branchDescribed, branchAccepted := acceptsValue(next.Value, path[1:], value)
		described = described || branchDescribed
		accepted = accepted && branchAccepted
	}

	for _, branch := range s.AllOf {
		if branch == nil || branch.Value == nil {
			continue
		}
		branchDescribed, branchAccepted := acceptsValue(branch.Value, path, value)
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
			branchDescribed, branchAccepted := acceptsValue(branch.Value, path, value)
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
