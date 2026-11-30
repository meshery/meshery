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
