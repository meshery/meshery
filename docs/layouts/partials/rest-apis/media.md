{{- /*
  Markdown for one media type of a request body or response, as
  _default/rest-apis.html renders it: the schema description (or its type),
  its fields, its oneOf variants or, after a description, its type, and an
  example. Every block starts with a blank line and the output has no
  trailing newline.

  Context: dict of
    contentType   e.g. application/json
    content       the OpenAPI media type object
    showType      whether to print the content type (several are listed)
    exampleTitle  "Example payload" or "Example response"
*/ -}}
{{- $contentType := .contentType -}}
{{- $schema := index .content "schema" | default dict -}}
{{- $fields := partial "rest-apis/schema-properties.html" $schema -}}
{{- $example := partial "rest-apis/content-example.html" .content -}}
{{- if .showType }}

**{{ $contentType }}**
{{- end }}

{{ with index $schema "description" | strings.TrimSpace }}{{ . }}{{ else }}Schema: `{{ partial "rest-apis/schema-type.html" $schema }}`{{ end }}
{{- if gt (len (index $fields "rows")) 0 }}
{{- partial "rest-apis/fields-table.md" $fields }}
{{- else if index $schema "oneOf" }}
{{- range index $schema "oneOf" }}
{{- $variantFields := partial "rest-apis/schema-properties.html" . }}

One of **{{ index . "title" | default (partial "rest-apis/schema-type.html" .) }}**
{{- with index . "description" | strings.TrimSpace }}

{{ . }}
{{- end }}
{{- if gt (len (index $variantFields "rows")) 0 }}
{{- partial "rest-apis/fields-table.md" $variantFields }}
{{- else }}

Schema: `{{ partial "rest-apis/schema-type.html" . }}`
{{- end }}
{{- end }}
{{- else if index $schema "description" | strings.TrimSpace }}
{{- /* A description took the type's line above; with no fields to list, the type follows it, as in HTML. */}}
{{- with partial "rest-apis/schema-type.html" $schema }}

Schema: `{{ . }}`
{{- end }}
{{- end }}
{{- with $example }}

{{ $.exampleTitle }}:

```{{ if strings.Contains $contentType "json" }}json{{ else }}http{{ end }}
{{ if or (reflect.IsMap .) (reflect.IsSlice .) }}{{ . | jsonify (dict "indent" "  ") }}{{ else }}{{ . }}{{ end }}
```
{{- end -}}
