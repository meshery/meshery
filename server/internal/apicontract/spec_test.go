package apicontract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
)

// specPath is the document the server's Swagger UI is built from. It is
// generated from meshery/schemas, so a wrong entry is fixed there.
var specPath = filepath.Join("..", "..", "..", "docs", "data", "openapi.yml")

// errUndocumented reports an endpoint the spec does not describe.
var errUndocumented = errors.New("endpoint is not in the OpenAPI spec")

// loadSpec is shared by the tests because parsing the document takes seconds.
var loadSpec = sync.OnceValues(func() (routers.Router, error) {
	doc, err := openapi3.NewLoader().LoadFromFile(specPath)
	if err != nil {
		return nil, err
	}
	// The listed servers are public hosts. Match on path alone instead.
	doc.Servers = nil
	return gorillamux.NewRouter(doc)
})

// violations lists, sorted, how a response departs from the spec. want is the
// status the request should produce, so that a request answered with a
// different but still documented status is reported too.
func violations(spec routers.Router, req *http.Request, res response, want int) ([]string, error) {
	route, pathParams, err := spec.FindRoute(req)
	if errors.Is(err, routers.ErrPathNotFound) || errors.Is(err, routers.ErrMethodNotAllowed) {
		return nil, errUndocumented
	}
	if err != nil {
		return nil, err
	}

	var found []string
	if res.status != want {
		found = append(found, fmt.Sprintf("status %d, want %d", res.status, want))
	}
	documented := route.Operation.Responses.Status(res.status)
	if documented == nil {
		return append(found, fmt.Sprintf("status %d is not documented", res.status)), nil
	}

	header := res.header.Clone()
	content := documented.Value.Content
	if len(content) > 0 && content.Get(header.Get("Content-Type")) == nil {
		mediaType, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
		types := slices.Sorted(maps.Keys(content))
		found = append(found, fmt.Sprintf("content type %q, want %s", mediaType, strings.Join(types, " or ")))
		// Still check the body, as the documented type. Otherwise correcting
		// the header would bring up mismatches it had been hiding.
		header.Set("Content-Type", types[0])
	}
	if media := content.Get(header.Get("Content-Type")); media != nil && media.Schema != nil {
		found = append(found, undocumentedProperties(media.Schema.Value, res.body)...)
	}

	err = openapi3filter.ValidateResponse(context.Background(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: req, PathParams: pathParams, Route: route},
		Status:                 res.status,
		Header:                 header,
		Body:                   io.NopCloser(bytes.NewReader(res.body)),
		Options:                &openapi3filter.Options{MultiError: true},
	})
	found = appendViolations(found, err)
	slices.Sort(found)
	return slices.Compact(found), nil
}

// undocumentedProperties lists the top-level properties of body that the schema
// does not mention. OpenAPI accepts those unless the schema forbids them, so a
// renamed field, or a different object altogether, would otherwise pass.
func undocumentedProperties(schema *openapi3.Schema, body []byte) []string {
	documented := map[string]bool{}
	collectProperties(schema, documented, map[*openapi3.Schema]bool{})
	var properties map[string]json.RawMessage
	if len(documented) == 0 || json.Unmarshal(body, &properties) != nil {
		return nil
	}
	var found []string
	for name := range properties {
		if !documented[name] {
			found = append(found, fmt.Sprintf("/%s: not in the spec", name))
		}
	}
	return found
}

// collectProperties adds the properties of schema, and of the schemas it is
// composed of, to into. seen stops at a schema that refers back to itself, and
// a reference that was not resolved has no schema.
func collectProperties(schema *openapi3.Schema, into map[string]bool, seen map[*openapi3.Schema]bool) {
	if schema == nil || seen[schema] {
		return
	}
	seen[schema] = true
	for name := range schema.Properties {
		into[name] = true
	}
	for _, refs := range []openapi3.SchemaRefs{schema.AllOf, schema.AnyOf, schema.OneOf} {
		for _, ref := range refs {
			collectProperties(ref.Value, into, seen)
		}
	}
}

// appendViolations flattens a validation error into one entry per broken rule.
// Entries name the location and the rule instead of quoting kin-openapi's
// message, so upgrading the library does not rewrite the baseline.
func appendViolations(found []string, err error) []string {
	switch e := err.(type) {
	case nil:
		return found
	case openapi3.MultiError:
		for _, inner := range e {
			found = appendViolations(found, inner)
		}
		return found
	case *openapi3.SchemaError:
		if e.SchemaField == "allOf" && e.Origin != nil {
			return appendViolations(found, e.Origin)
		}
		return append(found, describe(e))
	case *openapi3filter.ParseError:
		return append(found, "body cannot be decoded")
	}
	if inner := errors.Unwrap(err); inner != nil {
		return appendViolations(found, inner)
	}
	return append(found, err.Error())
}

func describe(e *openapi3.SchemaError) string {
	pointer := e.JSONPointer()
	for i, key := range pointer {
		// Every item of a list breaks a rule the same way.
		if _, err := strconv.Atoi(key); err == nil {
			pointer[i] = "*"
		}
	}
	at := "/" + strings.Join(pointer, "/")
	switch e.SchemaField {
	case "type":
		return fmt.Sprintf("%s: type, got %s", at, jsonType(e.Value))
	case "properties":
		return fmt.Sprintf("%s: %s", at, e.Reason)
	default:
		return fmt.Sprintf("%s: %s", at, e.SchemaField)
	}
}

func jsonType(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return "number"
	}
}
