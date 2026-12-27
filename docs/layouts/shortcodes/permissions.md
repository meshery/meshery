{{- /* The first CSV row groups columns. Use the second row as the header. */ -}}
{{- $csv := os.ReadFile "static/excel/keys.csv" | replaceRE "^[^\n]*\n" "" -}}
{{- $keys := transform.Unmarshal (dict "format" "csv" "targetType" "map") $csv }}

| Category | Key Name | Description | Key ID |
| --- | --- | --- | --- |
{{- range $keys }}
{{- if strings.TrimSpace (index . "Key ID") }}
| {{ partial "markdown/table-cell.html" .Category }} | {{ partial "markdown/table-cell.html" .Function }} | {{ partial "markdown/table-cell.html" .Feature }} | {{ partial "markdown/table-cell.html" (index . "Key ID") }} |
{{- end }}
{{- end }}
