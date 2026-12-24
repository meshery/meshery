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
      {{- /* Legacy values supply their own YAML quotes; ordinary JSON arrays need quoting here. */}}
      {{- if and (kindIs "string" $whitelist) (hasPrefix "[" (trim $whitelist)) }}
      whitelist: {{ $whitelist | quote }}
      {{- else }}
      whitelist: {{ $whitelist }}
      {{- end }}
