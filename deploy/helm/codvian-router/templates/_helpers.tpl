{{/*
Expand the name of the chart.
*/}}
{{- define "codvian-router.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "codvian-router.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Common labels.
*/}}
{{- define "codvian-router.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "codvian-router.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels.
*/}}
{{- define "codvian-router.selectorLabels" -}}
app.kubernetes.io/name: {{ include "codvian-router.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
ServiceAccount to use: an explicit .Values.serviceAccount.name wins,
otherwise the chart's generated ServiceAccount.
*/}}
{{- define "codvian-router.serviceAccountName" -}}
{{- .Values.serviceAccount.name | default (include "codvian-router.fullname" .) -}}
{{- end }}

{{/*
True when the PersistentVolumeClaim can be mounted by more than one pod
at once. ReadWriteMany/ReadOnlyMany are shared; ReadWriteOnce and
ReadWriteOncePod are single-pod. Used to decide the rolling-update
strategy and whether an HPA may scale past one replica.
*/}}
{{- define "codvian-router.multiWriter" -}}
{{- if and .Values.persistence.enabled (has "ReadWriteMany" .Values.persistence.accessModes) -}}
true
{{- else -}}
false
{{- end -}}
{{- end }}