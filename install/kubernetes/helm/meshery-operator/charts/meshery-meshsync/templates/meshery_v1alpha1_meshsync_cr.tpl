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
      {{- end }}
      {{- $decoded := fromJsonArray (printf "[%s]" $whitelist) }}
      {{- if and (eq (len $decoded) 1) (kindIs "string" (first $decoded)) }}
      {{- $whitelist = first $decoded }}
      {{- $decoded = fromJsonArray (printf "[%s]" $whitelist) }}
      {{- end }}
      {{- if or (ne (len $decoded) 1) (not (kindIs "slice" (first $decoded))) }}
      {{- fail $whitelistError }}
      {{- end }}
      whitelist: {{ $whitelist | quote }}
