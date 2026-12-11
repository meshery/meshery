package main

import (
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// conciseKinError renders a kin-openapi SchemaError as "<json pointer>: <reason>"
// instead of the default message, which embeds the whole failing subschema and
// value as indented JSON. On nested Kubernetes schemas that default message is
// both very large and the main cost of validating an invalid config.
func conciseKinError(err *openapi3.SchemaError) string {
	var sb strings.Builder
	if p := err.JSONPointer(); len(p) > 0 {
		sb.WriteString("/" + strings.Join(p, "/") + ": ")
	}
	switch {
	case err.Origin != nil:
		sb.WriteString(err.Origin.Error())
	case err.Reason != "":
		sb.WriteString(err.Reason)
	default:
		sb.WriteString(`doesn't match schema "` + err.SchemaField + `"`)
	}
	return sb.String()
}

// kinOptions are the VisitJSON options the migration would use.
//
// kin-openapi only checks the byte, date and date-time formats by default.
// ipv4/ipv6 are added per call (not via the global Define*Format helpers) so
// oneOf/anyOf branches that rely on them, e.g. Gateway API addresses, keep
// the meaning they have with the current validator.
var kinOptions = []openapi3.SchemaValidationOption{
	openapi3.SetSchemaErrorMessageCustomizer(conciseKinError),
	openapi3.WithStringFormatValidator("ipv4", openapi3.NewIPValidator(true)),
	openapi3.WithStringFormatValidator("ipv6", openapi3.NewIPValidator(false)),
}

// unresolvedRefs lists the $ref values in s that kin-openapi left unresolved.
// Component schemas are loaded with plain json.Unmarshal, without a loader, so
// any $ref stays unresolved and VisitJSON reports "found unresolved ref" as if
// it were an ordinary validation error. Callers use this to set such schemas
// aside instead of counting those errors as rejections.
func unresolvedRefs(s *openapi3.Schema) []string {
	var refs []string
	seen := map[*openapi3.Schema]bool{}
	var visitRef func(r *openapi3.SchemaRef)
	var visit func(s *openapi3.Schema)
	visitRef = func(r *openapi3.SchemaRef) {
		if r == nil {
			return
		}
		if r.Value == nil {
			if r.Ref != "" {
				refs = append(refs, r.Ref)
			}
			return
		}
		visit(r.Value)
	}
	visitRefs := func(rs openapi3.SchemaRefs) {
		for _, r := range rs {
			visitRef(r)
		}
	}
	visitMap := func(m openapi3.Schemas) {
		for _, r := range m {
			visitRef(r)
		}
	}
	visit = func(s *openapi3.Schema) {
		if s == nil || seen[s] {
			return
		}
		seen[s] = true
		visitRefs(s.OneOf)
		visitRefs(s.AnyOf)
		visitRefs(s.AllOf)
		visitRefs(s.PrefixItems)
		visitRef(s.Not)
		visitRef(s.Items)
		visitRef(s.Contains)
		visitRef(s.PropertyNames)
		visitRef(s.If)
		visitRef(s.Then)
		visitRef(s.Else)
		visitRef(s.AdditionalProperties.Schema)
		visitMap(s.Properties)
		visitMap(s.PatternProperties)
		visitMap(s.DependentSchemas)
	}
	visit(s)
	return refs
}
