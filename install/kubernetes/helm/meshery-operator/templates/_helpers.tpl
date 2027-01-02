{{/* vim: set filetype=mustache: */}}
{{/*
Expand the name of the chart.
*/}}
{{- define "meshery-operator.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "meshery-operator.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "meshery-operator.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Common labels
*/}}
{{- define "meshery-operator.labels" -}}
helm.sh/chart: {{ include "meshery-operator.chart" . }}
{{ include "meshery-operator.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/*
Selector labels
*/}}
{{- define "meshery-operator.selectorLabels" -}}
app.kubernetes.io/name: {{ include "meshery-operator.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
Create the name of the service account to use
*/}}
{{- define "meshery-operator.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
    {{ default (include "meshery-operator.fullname" .) .Values.serviceAccount.name }}
{{- else -}}
    {{ default "default" .Values.serviceAccount.name }}
{{- end -}}
{{- end -}}

{{/*
Pod labels for hook Jobs. Deliberately not the selector labels: the manager
Deployment and the metrics Service select on those, so a hook pod carrying
them is added to the Service's endpoints while it runs.
Usage: include "meshery-operator.hookPodLabels" (dict "context" . "component" "crd-update")
*/}}
{{- define "meshery-operator.hookPodLabels" -}}
{{/* Base truncated to 46 so the longest component (webhook-teardown, 16 chars) stays within the 63-char label limit: 46 + 1 + 16 = 63. */}}
app.kubernetes.io/name: {{ include "meshery-operator.name" .context | trunc 46 | trimSuffix "-" }}-{{ .component }}
app.kubernetes.io/instance: {{ .context.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{/* Kubernetes uses the Job name as a label. Keep the hook suffix and distinguish
fullnames that differ only beyond the truncation point. */}}
{{- define "meshery-operator.hookJobName" -}}
{{- $name := printf "%s-%s" .fullname .hook -}}
{{- if le (len $name) 63 -}}
{{- $name -}}
{{- else -}}
{{- /* Of the 63 characters, 8 go to the hash and 2 to hyphens. The prefix and hook share the remaining 53. */ -}}
{{- $prefixLength := int (sub 53 (len .hook)) -}}
{{- $prefix := regexReplaceAll "[.-]+$" (trunc $prefixLength .fullname) "" -}}
{{- printf "%s-%s-%s" $prefix (sha256sum .fullname | trunc 8) .hook -}}
{{- end -}}
{{- end -}}

{{/* Both served schemas are field-identical; clear CA injection and the webhook atomically. */}}
{{- define "meshery-operator.resetConversion" -}}
{"metadata":{"annotations":{"cert-manager.io/inject-ca-from":null}},"spec":{"conversion":{"strategy":"None","webhook":null}}}
{{- end -}}
