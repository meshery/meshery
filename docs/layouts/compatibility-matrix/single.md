{{- /*
  Markdown twin of compatibility-matrix/single.html. The matrix is built from
  the test run pages under project/compatibility/, so the default Markdown
  layout would render only the page title. A page that names no service mesh
  (the old matrix) has no runs to list and keeps only its own text.
*/ -}}
{{- $runs := partialCached "compatibility/test-runs.html" . .RelPermalink -}}
{{- partial "markdown/header.md" . }}
{{- if .Params.serviceMesh | default (index .Params "service-mesh") }}

## {{ .Params.subheading }} Integration Tests

This page shows all the integration test run on {{ .Params.subheading }} in the past.
{{- range $channel := slice (dict "name" "Edge" "runs" $runs.edge) (dict "name" "Stable" "runs" $runs.stable) }}

### {{ $channel.name }} Channel
{{ with $channel.runs }}
| Status | Timestamp | Meshery Component | Meshery Component Version | Meshery Server Version | Infrastructure | Infrastructure Version | Platform | Test results |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
{{- range . }}
{{- $mesh := index .Params "service-mesh" | default "" -}}
{{- $repo := printf "https://github.com/meshery/meshery-%s" (lower $mesh) -}}
{{- $version := index .Params "meshery-component-version" | default "" -}}
{{- $server := index .Params "meshery-server-version" | default "" -}}
{{- $adapter := site.GetPage (printf "extensions/adapters/%s" (lower $mesh)) -}}
{{- $tests := slice -}}
{{- /* Runs record a passing test as "Running" or, in older records, "passing"; anything else, empty included, failed. */ -}}
{{- range $pod, $status := index .Params "tests" | default dict -}}
  {{- $tests = $tests | append (printf "%s: %s" $pod (cond (in (slice "Running" "passing") (trim (printf "%v" ($status | default "")) " ")) "passing" "failing")) -}}
{{- end }}
| {{ partial "markdown/table-cell.html" (trim (index .Params "overall-status" | default "") " ") }} | {{ partial "markdown/table-cell.html" (index .Params "timestamp") }} | [{{ partial "markdown/table-cell.html" (index .Params "meshery-component") }}]({{ $repo }}) | {{ if eq $version "edge" }}[edge]({{ $repo }}/releases){{ else if $version }}[{{ partial "markdown/table-cell.html" $version }}]({{ $repo }}/releases/tag/{{ $version }}){{ else }}-{{ end }} | {{ with $server }}[{{ partial "markdown/table-cell.html" . }}](https://github.com/meshery/meshery/releases/tag/{{ . }}){{ else }}-{{ end }} | {{ if $adapter }}[{{ partial "markdown/table-cell.html" $mesh }}]({{ $adapter.RelPermalink }}){{ else }}{{ partial "markdown/table-cell.html" $mesh }}{{ end }} | {{ partial "markdown/table-cell.html" (index .Params "service-mesh-version") }} | {{ partial "markdown/table-cell.html" (printf "%s %s" (index .Params "k8s-distro" | default "Unknown") (index .Params "k8s-version" | default "")) }} | {{ partial "markdown/table-cell.html" (delimit $tests "; ") }} |
{{- end }}
{{- else }}
No {{ lower $channel.name }} channel test results.
{{- end }}
{{- end }}
{{- end }}
{{- with .RenderShortcodes | strings.TrimSpace }}

{{ . }}
{{- end }}
