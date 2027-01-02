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
app.kubernetes.io/name: {{ include "meshery.name" . | quote }}
app.kubernetes.io/instance: {{ .Release.Name | quote }}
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

{{/*
Whether the Server database is kept in a PersistentVolumeClaim. `helm upgrade
--reuse-values` renders with the previous chart's defaults, which have no
persistence block, so a missing block means off. The string "false", from
--set-string, means off too.
*/}}
{{- define "meshery.persistenceEnabled" -}}
{{- with .Values.persistence -}}
{{- if and .enabled (ne (toString .enabled) "false") -}}
true
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Name of the PersistentVolumeClaim that holds the Server database.
*/}}
{{- define "meshery.persistenceClaimName" -}}
{{- if .Values.persistence.existingClaim -}}
{{- .Values.persistence.existingClaim -}}
{{- else if .Values.persistence.claimName -}}
{{- .Values.persistence.claimName -}}
{{- else -}}
{{- $fullname := include "meshery.fullname" . -}}
{{- $legacy := printf "%s-config" ($fullname | trunc 56 | trimSuffix "-") -}}
{{- if le (len $fullname) 56 -}}
{{- $legacy -}}
{{- else -}}
{{- /* An older install or a retained claim can already hold this release's database. */ -}}
{{- $claim := lookup "v1" "PersistentVolumeClaim" .Release.Namespace $legacy -}}
{{- $owner := dig "metadata" "annotations" (dict) (default (dict) $claim) -}}
{{- if and (eq (get $owner "meta.helm.sh/release-name") .Release.Name) (eq (get $owner "meta.helm.sh/release-namespace") .Release.Namespace) -}}
{{- $legacy -}}
{{- else -}}
{{- /* 43 prefix characters + "-config-" + 12 hash characters = 63. */ -}}
{{- printf "%s-config-%s" ($fullname | trunc 43 | trimAll ".-") ($fullname | sha256sum | trunc 12) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Folder the Server keeps its database in, where the volume is mounted.
*/}}
{{- define "meshery.persistenceMountPath" -}}
{{- $env := default dict .Values.env -}}
{{- default "/home/appuser/.meshery/config" $env.USER_DATA_FOLDER -}}
{{- end -}}

{{/*
Pod securityContext. With persistence on, fsGroup defaults to the GID of the
image's appuser so that the non-root Server can write to the volume. A fsGroup
the user sets, including 0, is kept.
*/}}
{{- define "meshery.podSecurityContext" -}}
{{- if include "meshery.persistenceEnabled" . -}}
{{- $context := deepCopy (default dict .Values.podSecurityContext) -}}
{{- if not (hasKey $context "fsGroup") -}}
{{- $_ := set $context "fsGroup" 1000 -}}
{{- end -}}
{{- toYaml $context -}}
{{- else -}}
{{- toYaml .Values.podSecurityContext -}}
{{- end -}}
{{- end -}}

{{/*
Label of the pods that mount the database volume.
*/}}
{{- define "meshery.persistenceLabels" -}}
meshery.io/persistence: "true"
{{- end -}}

{{/*
Pod affinity. With persistence on, a required anti-affinity term is added to the
user's own: a deleted or evicted pod is replaced while it is still shutting
down, and the term keeps the replacement off the node until it is gone, so that
two Servers never open the same SQLite file there. The term matches only pods
that mount the volume. Kubernetes applies it to incoming pods too, so matching
every pod of the release would block the rollout that turns persistence off.
*/}}
{{- define "meshery.affinity" -}}
{{- $affinity := deepCopy (default dict .Values.affinity) -}}
{{- if include "meshery.persistenceEnabled" . -}}
{{- $antiAffinity := default dict $affinity.podAntiAffinity -}}
{{- $terms := default list $antiAffinity.requiredDuringSchedulingIgnoredDuringExecution -}}
{{- $term := dict "topologyKey" "kubernetes.io/hostname" "labelSelector" (dict "matchLabels" (merge (include "meshery.selectorLabels" . | fromYaml) (include "meshery.persistenceLabels" . | fromYaml))) -}}
{{- $_ := set $antiAffinity "requiredDuringSchedulingIgnoredDuringExecution" (append $terms $term) -}}
{{- $_ := set $affinity "podAntiAffinity" $antiAffinity -}}
{{- end -}}
{{- if $affinity -}}
{{- toYaml $affinity -}}
{{- end -}}
{{- end -}}
