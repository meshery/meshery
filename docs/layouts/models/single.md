{{- /*
  Markdown twin of models/single.html. A model page's components, custom
  notes and related designs, tutorials and models all come from front matter
  and site data, so the default Markdown layout would render only its title.
*/ -}}
{{- $related := partialCached "models/related.html" . .RelPermalink -}}
{{- partial "markdown/header.md" . -}}
{{- with .RenderShortcodes | strings.TrimSpace }}

{{ . }}
{{- end }}
{{- with index .Params "integrations-category" }}

- **Category:** {{ . }}{{ with index $.Params "integrations-subcategory" }} / {{ . }}{{ end }}
{{- end }}
{{- with .Params.components }}

## Components ({{ len . }})

The Meshery model for {{ $.Title }} supports the following components.
{{ range . }}{{ if .name }}
- {{ .name }}{{ with .description | strings.TrimSpace }}: {{ replaceRE `\s*\n\s*` " " . }}{{ end }}
{{- end }}{{ end }}
{{- end }}
{{- with index site.Data.modelscustominfo (lower (replace .Title " " "-")) }}

{{ .content | strings.TrimSpace }}
{{- end }}

## Related documentation

- [Models]({{ relref . "concepts/logical/models/index.md" }}), [Components]({{ relref . "concepts/logical/components.md" }}), [Relationships]({{ relref . "concepts/logical/relationships/index.md" }}) and [Designs]({{ relref . "concepts/logical/designs.md" }})
- [Registry]({{ relref . "concepts/logical/registry.md" }}) and [mesheryctl registry]({{ relref . "reference/mesheryctl/registry/_index.md" }})
{{- with $related.designs }}

## Designs containing {{ $.Title }}
{{ range . }}
- [{{ .name }}]({{ .url }})
{{- end }}
{{- end }}
{{- with $related.tutorials }}

## Related Tutorials for {{ $.Title }}
{{ range . }}
- [{{ .Title }}]({{ .RelPermalink }})
{{- end }}
{{- end }}
{{- if ne .Params.suggested_reading false }}
{{- $others := slice }}
{{- range $related.models }}{{ if ne .RelPermalink $.RelPermalink }}{{ $others = $others | append . }}{{ end }}{{ end }}
{{- with $others }}

## Related Models{{ with index $.Params "integrations-category" }} in {{ . }}{{ end }}
{{ range . }}
- [{{ .Title }}]({{ .RelPermalink }}){{ with .Params.abstract }}: {{ . }}{{ end }}
{{- end }}
{{- end }}
{{- end }}
