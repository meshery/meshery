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
      {{- if or (not (kindIs "string" $whitelist)) (eq (trim $whitelist) "") }}
      {{- fail "meshery-meshsync.watchConfig.whitelist must be a nonempty string containing a JSON array; use '[]' for an empty array" }}
      {{- end }}
      {{- /* Legacy values supply their own YAML quotes; ordinary JSON arrays need quoting here. */}}
      {{- if hasPrefix "[" (trim $whitelist) }}
      whitelist: {{ $whitelist | quote }}
      {{- else }}
      whitelist: {{ $whitelist }}
      {{- end }}
