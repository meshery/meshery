{{- /*
  Markdown twin of error-codes/page.html. Error code pages are built from
  data (reference/_content.gotmpl) and have no text of their own, so the
  default Markdown layout would render only their title.
*/ -}}
{{- $error := .Params.errorCode -}}
{{- $def := .Params.definition -}}
{{- partial "markdown/header.md" . }}

- **Component:** {{ .Params.componentType }} / {{ .Params.componentName }}
- **Code:** `{{ $def.code }}` (`{{ $error.name }}-{{ $error.code }}`)
{{- with $error.severity }}
- **Severity:** {{ . }}
{{- end }}
{{- with $error.short_description | strings.TrimSpace }}

## Short description

{{ . }}
{{- end }}
{{- with $error.long_description | strings.TrimSpace }}

## Long description

{{ . }}
{{- end }}
{{- with $def.probableCauses }}

## Probable causes

Each cause lists the remediations that address it.
{{- range . }}

### {{ .description | strings.TrimSpace }}
{{ range .remediations }}
- {{ replaceRE `\s*\n\s*` " " .description | strings.TrimSpace }}
  {{- with .actionPolicy }}{{ if ne . "manual" }} _({{ if eq . "requiresApproval" }}a client may run this after you approve it{{ else if eq . "automatic" }}a client may run this automatically{{ else }}{{ . }}{{ end }})_{{ end }}{{ end }}
{{- end }}
{{- end }}
{{- else }}

## Probable cause
{{ with $def.probableCause }}{{ range . }}
- {{ replaceRE `\s*\n\s*` " " . }}
{{- end }}{{ else }}
None documented.
{{- end }}

## Suggested remediation
{{ with $def.suggestedRemediation }}{{ range . }}
- {{ replaceRE `\s*\n\s*` " " . }}
{{- end }}{{ else }}
None documented.
{{- end }}
{{- end }}

[View the complete error code reference]({{ "reference/error-codes/" | relURL }})
