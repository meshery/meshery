{{/* vim: set filetype=mustache: */}}
{{/*
Expand the name of the chart.
*/}}
{{- define "meshery-cilium.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "meshery-cilium.fullname" -}}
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
{{- define "meshery-cilium.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Common labels
*/}}
{{- define "meshery-cilium.labels" -}}
helm.sh/chart: {{ include "meshery-cilium.chart" . }}
{{ include "meshery-cilium.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/*
Selector labels
*/}}
{{- define "meshery-cilium.selectorLabels" -}}
app.kubernetes.io/name: {{ include "meshery-cilium.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
Create the name of the service account to use
*/}}
{{- define "meshery-cilium.serviceAccountName" -}}
{{- $path := printf "/%s" .Template.BasePath -}}
{{- $bundled := or (hasSuffix "/meshery/charts/meshery-cilium/templates" $path) (and .Values._bundledWithMeshery (hasSuffix "/charts/meshery-cilium/templates" $path)) -}}
{{- if and $bundled (include "meshery-cilium.usesDefaultServiceAccount" .Values) -}}
    {{- include "meshery-cilium.bundledServiceAccountName" . -}}
{{- else if .Values.serviceAccountNameOverride -}}
    {{- .Values.serviceAccountNameOverride -}}
{{- else -}}
{{- if .Values.serviceAccount.create -}}
    {{ default (include "meshery-cilium.fullname" .) .Values.serviceAccount.name }}
{{- else -}}
    {{ default "default" .Values.serviceAccount.name }}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "meshery-cilium.usesDefaultServiceAccount" -}}
{{- if not (or .serviceAccountNameOverride .serviceAccount.create .serviceAccount.name) -}}
true
{{- end -}}
{{- end -}}

{{- define "meshery-cilium.bundledServiceAccountName" -}}
meshery-server
{{- end -}}
