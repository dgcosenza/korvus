{{/*
Expand the name of the chart.
*/}}
{{- define "korvus.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "korvus.fullname" -}}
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
Resolve a non-default target namespace unless explicitly overridden.
*/}}
{{- define "korvus.namespace" -}}
{{- if .Values.namespaceOverride }}
{{- .Values.namespaceOverride }}
{{- else if and .Release.Namespace (ne .Release.Namespace "default") }}
{{- .Release.Namespace }}
{{- else }}
{{- "korvus" }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "korvus.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "korvus.labels" -}}
helm.sh/chart: {{ include "korvus.chart" . }}
{{ include "korvus.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- with .Values.additionalLabels }}
{{ toYaml . }}
{{- end }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "korvus.selectorLabels" -}}
app.kubernetes.io/name: {{ include "korvus.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "korvus.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "korvus.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Check if Role should be created
*/}}
{{- define "korvus.createRole" -}}
{{- $create := toString (dig "rbac" "create" false (merge (dict) .Values)) -}}
{{- if or (eq $create "true") (eq $create "role") -}}
true
{{- end -}}
{{- end }}

{{/*
Check if ClusterRole should be created
*/}}
{{- define "korvus.createClusterRole" -}}
{{- $create := toString (dig "rbac" "create" false (merge (dict) .Values)) -}}
{{- if or (eq $create "true") (eq $create "clusterrole") -}}
true
{{- end -}}
{{- end }}

{{/*
Render a list of RBAC rule objects with read-only default verbs [get, list]
*/}}
{{- define "korvus.renderRules" -}}
{{- range . }}
- apiGroups:
{{- range .apiGroups }}
    - {{ . | quote }}
{{- end }}
  resources:
    {{- toYaml .resources | nindent 4 }}
  verbs:
  {{- if .verbs }}
    {{- toYaml .verbs | nindent 4 }}
  {{- else }}
    - get
    - list
  {{- end }}
{{- end }}
{{- end }}

{{/*
Generate namespace-scoped RBAC rules for Role
*/}}
{{- define "korvus.namespaceResourceRules" -}}
{{- include "korvus.renderRules" .Values.rbac.namespaceRules }}
{{- if .Values.rbac.allowSecrets }}
- apiGroups:
    - ""
  resources:
    - secrets
  verbs:
    - get
    - list
{{- end }}
{{- with .Values.rbac.extraRules }}
{{- include "korvus.renderRules" . }}
{{- end }}
{{- end }}

{{/*
Generate cluster-wide RBAC rules for ClusterRole
*/}}
{{- define "korvus.clusterResourceRules" -}}
{{- include "korvus.namespaceResourceRules" . }}
{{- include "korvus.renderRules" .Values.rbac.clusterRules }}
{{- end }}
