apiVersion: meshery.io/v1alpha1
kind: MeshSync
metadata:
  name: {{ .Values.name }}
  namespace: {{ .Release.Namespace }}
spec:
  size: {{ .Values.replica }}
  broker:
    native:
      name: {{ .Values.broker.name }}
      namespace: {{ default .Release.Namespace .Values.broker.namespace | quote }}
  watch-list:
    data:
      {{- $whitelist := .Values.watchConfig.whitelist }}
      {{- $whitelistError := "meshery-meshsync.watchConfig.whitelist must be a nonempty string containing a JSON array; use '[]' for an empty array" }}
      {{- if not (kindIs "string" $whitelist) }}
      {{- fail $whitelistError }}
      {{- else if eq (trim $whitelist) "" }}
      {{- fail $whitelistError }}
      {{- end }}
      {{- /* Legacy values supply their own YAML quotes; ordinary JSON arrays need quoting here. */}}
      {{- if hasPrefix "[" (trim $whitelist) }}
      whitelist: {{ $whitelist | quote }}
      {{- else }}
      whitelist: {{ $whitelist }}
      {{- end }}
