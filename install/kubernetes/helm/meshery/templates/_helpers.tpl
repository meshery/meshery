{{/* vim: set filetype=mustache: */}}
{{/*
Expand the name of the chart.
*/}}
{{- define "meshery.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "meshery.fullname" -}}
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
{{- define "meshery.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Common labels
*/}}
{{- define "meshery.labels" -}}
helm.sh/chart: {{ include "meshery.chart" . }}
{{ include "meshery.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/*
Selector labels
*/}}
{{- define "meshery.selectorLabels" -}}
app.kubernetes.io/name: {{ include "meshery.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
Whether the release creates the Server's ServiceAccount. Only an explicit false
(a boolean, or the string from --set-string) turns creation off: `helm upgrade
--reuse-values` renders with the previous chart's defaults, which have no
serviceAccount.create, and must keep the account.
*/}}
{{- define "meshery.createServiceAccount" -}}
{{- if ne (toString .Values.serviceAccount.create) "false" -}}
true
{{- end -}}
{{- end -}}

{{/*
Create the name of the service account to use. A created account without a name
is named after the release. An existing account must be named: falling back to
the namespace's default ServiceAccount would grant Meshery's ClusterRole to every
pod that runs as it.
*/}}
{{- define "meshery.serviceAccountName" -}}
{{- if include "meshery.createServiceAccount" . -}}
    {{ default (include "meshery.fullname" .) .Values.serviceAccount.name }}
{{- else -}}
    {{ required "serviceAccount.name is required when serviceAccount.create is false: name the existing ServiceAccount Meshery Server should use" .Values.serviceAccount.name }}
{{- end -}}
{{- end -}}
