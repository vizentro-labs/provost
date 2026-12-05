{{- define "provost.name" -}}{{ .Chart.Name }}{{- end -}}
{{- define "provost.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}{{ .Release.Name | trunc 63 | trimSuffix "-" }}{{- else -}}{{ printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" }}{{- end -}}
{{- end -}}
{{- define "provost.labels" -}}
app.kubernetes.io/name: {{ include "provost.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}
{{- define "provost.selector" -}}
app.kubernetes.io/name: {{ include "provost.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
{{- define "provost.image" -}}{{ .Values.image.repository }}:{{ .Values.image.tag | default .Chart.AppVersion }}{{- end -}}
{{- define "provost.serviceAccount" -}}
{{- if .Values.serviceAccount.create -}}{{ default (include "provost.fullname" .) .Values.serviceAccount.name }}{{- else -}}{{ default "default" .Values.serviceAccount.name }}{{- end -}}
{{- end -}}
{{- define "provost.dbSecretName" -}}{{ default (printf "%s-db" (include "provost.fullname" .)) .Values.database.existingSecret }}{{- end -}}
{{- define "provost.dbSecretKey" -}}{{ if .Values.database.existingSecret }}{{ .Values.database.existingSecretKey }}{{ else }}PROVOST_DATABASE_URL{{ end }}{{- end -}}
{{- define "provost.appSecretName" -}}{{ default (printf "%s-secrets" (include "provost.fullname" .)) .Values.existingSecret }}{{- end -}}

{{/* Shared container env. Call with (dict "ctx" . "role" "all|api|worker"). */}}
{{- define "provost.env" -}}
- name: PROVOST_ROLE
  value: {{ .role | quote }}
- name: PROVOST_ADDR
  value: ":8080"
- name: PROVOST_DB_MAX_CONNS
  value: {{ .ctx.Values.database.maxConns | quote }}
- name: PROVOST_AUTO_MIGRATE
  value: {{ ternary "true" "false" (eq .ctx.Values.migrations.mode "auto") | quote }}
- name: PROVOST_DATABASE_URL
  valueFrom:
    secretKeyRef:
      name: {{ include "provost.dbSecretName" .ctx }}
      key: {{ include "provost.dbSecretKey" .ctx }}
{{- end -}}
