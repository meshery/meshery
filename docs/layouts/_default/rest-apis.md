{{- /*
  Markdown twin of _default/rest-apis.html: the Meshery OSS REST operations
  from the page's OpenAPI document (rest-apis/operations.html), grouped by
  resource. The page has no text of its own, so the default Markdown layout
  would render only its title.
*/ -}}
{{- $api := partialCached "rest-apis/operations.html" . .RelPermalink -}}
{{- $operations := $api.operations -}}
{{- partial "markdown/header.md" . -}}
{{- with .RenderShortcodes | strings.TrimSpace }}

{{ . }}
{{- end }}
{{- if gt (len $operations) 0 }}

{{ len $operations }} API endpoints across {{ len $api.orderedTags }} resources. This reference is generated from the [OpenAPI schema]({{ $api.schemaURL }}) used by the Meshery docs.

Resources:
{{ range $tagName := $api.orderedTags }}
- {{ index $api.tagLabels $tagName | default $tagName }} ({{ index $api.tagCounts $tagName }})
{{- end }}
{{- range $tagName := $api.orderedTags }}
{{- $tagMeta := partial "rest-apis/tag-meta.html" (dict "name" $tagName "tags" $api.tagIndex) }}

## {{ index $api.tagLabels $tagName | default $tagName }}
{{- with $tagMeta.description | strings.TrimSpace }}

{{ . }}
{{- end }}
{{- range where $operations "tag" $tagName }}
{{- $op := . }}
{{- $operation := .data }}
{{- $authSummary := partial "rest-apis/auth-summary.html" (dict "operation" $operation "schemes" $api.securitySchemes) | strings.TrimSpace }}
{{- $parameters := $operation.parameters | default slice }}
{{- $ossServers := slice }}
{{- range .servers | default slice }}
  {{- $serverUrl := index . "url" | default "" }}
  {{- if and $serverUrl (not (strings.Contains $serverUrl "cloud.")) (not (strings.Contains $serverUrl "staging-cloud.")) }}
    {{- $ossServers = $ossServers | append . }}
  {{- end }}
{{- end }}
{{- if eq (len $ossServers) 0 }}
  {{- $ossServers = $ossServers | append $api.defaultOssServer }}
{{- end }}

### {{ upper .method }} {{ .path }}

{{ .summary }}
{{- with .description | strings.TrimSpace }}

{{ . }}
{{- end }}
{{ with $authSummary }}
- **Authentication:** {{ . }}
{{- end }}
{{- range $ossServers }}
- **{{ index . "description" | default "Meshery Server URL" | replaceRE `\s+` " " | strings.TrimSpace }}:** `{{ index . "url" | default "" }}{{ $op.path }}`
{{- end }}
{{- if gt (len $parameters) 0 }}

#### Parameters

| Name | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
{{- range $location := slice "path" "query" "header" "cookie" }}
{{- range where $parameters "in" $location }}
| `{{ .name }}` | {{ $location }} | {{ partial "markdown/table-cell.html" (partial "rest-apis/schema-type.html" (index . "schema" | default dict) | default "schema") }} | {{ if .required }}Yes{{ else }}No{{ end }} | {{ partial "markdown/table-cell.html" (.description | default "No description provided.") }} |
{{- end }}
{{- end }}
{{- end }}
{{- with $operation.requestBody }}
{{- $requestContent := .content | default dict }}

#### Request body

{{ if .required }}Required{{ else }}Optional{{ end }}{{ if eq (len $requestContent) 1 }}{{ range $contentType, $_ := $requestContent }}, `{{ $contentType }}`{{ end }}{{ end }}.
{{- with .description | strings.TrimSpace }}

{{ . }}
{{- end }}
{{- range $contentType, $content := $requestContent }}
{{- partial "rest-apis/media.md" (dict "contentType" $contentType "content" $content "showType" (ne (len $requestContent) 1) "exampleTitle" "Example payload") }}
{{- end }}
{{- end }}
{{- with $operation.responses }}

#### Responses
{{- range $code, $response := . }}
{{- $responseContent := $response.content | default dict }}

##### {{ $code }}{{ if eq (len $responseContent) 1 }}{{ range $contentType, $_ := $responseContent }} (`{{ $contentType }}`){{ end }}{{ end }}

{{ with $response.description | strings.TrimSpace }}{{ . }}{{ else }}No description provided.{{ end }}
{{- range $contentType, $content := $responseContent }}
{{- partial "rest-apis/media.md" (dict "contentType" $contentType "content" $content "showType" (gt (len $responseContent) 1) "exampleTitle" "Example response") }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- else }}

No Meshery OSS REST operations were found in `docs/data/openapi.yml`.
{{- end }}
