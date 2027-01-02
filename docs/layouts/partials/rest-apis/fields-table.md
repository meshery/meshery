{{- /*
  Markdown table of schema fields, starting with a blank line and with no
  trailing newline. Context: the dict returned by
  rest-apis/schema-properties.html (label, rows).
*/}}

{{ .label }}:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
{{- range .rows }}
| `{{ .name }}` | {{ partial "markdown/table-cell.html" (partial "rest-apis/schema-type.html" .schema) }} | {{ if .required }}Yes{{ else }}No{{ end }} | {{ partial "markdown/table-cell.html" (index .schema "description" | default "No description provided.") }} |
{{- end -}}
