apiVersion: meshery.io/v1alpha1
kind: MeshSync
metadata:
  name: {{ .Values.name }}
  namespace: {{ .Release.Namespace | quote }}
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
      {{- $trimmed := trim $whitelist }}
      {{- if or (hasPrefix "'" $trimmed) (hasPrefix "\"" $trimmed) }}
      {{- $legacy := fromYaml (printf "value:%s" (nindent 2 $trimmed)) }}
      {{- if or (ne (len $legacy) 1) (not (kindIs "string" $legacy.value)) }}
      {{- fail $whitelistError }}
      {{- end }}
      {{- $whitelist = $legacy.value }}
      {{- $trimmed = trim $whitelist }}
      {{- end }}
      {{- if not (and (hasPrefix "[" $trimmed) (hasSuffix "]" $trimmed)) }}
      {{- fail $whitelistError }}
      {{- end }}
      whitelist: {{ $whitelist | quote }}
