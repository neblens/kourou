{{- define "kourou.selector" -}}
app.kubernetes.io/name: kourou
app.kubernetes.io/instance: {{ .root.Release.Name | quote }}
app.kubernetes.io/component: {{ .component }}
{{- end }}

{{- define "kourou.labels" -}}
{{ include "kourou.selector" . }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
{{- end }}

{{- define "kourou.masterKey" -}}
{{- $key := .root.Values.masterKey }}
{{- if or $key.url $key.name }}
{{- $_ := required "masterKey.url is required when masterKey.name is set" $key.url }}
{{- $_ := required "masterKey.name is required when masterKey.url is set" $key.name }}
{{- end }}
{{- $prefix := upper .component }}
{{- dict (print $prefix "_MASTER_KEY_DRIVER") (ternary "transit" "" (not (empty $key.url))) (print $prefix "_MASTER_KEY_URL") $key.url (print $prefix "_MASTER_KEY_NAME") $key.name | toJson }}
{{- end }}

{{- define "kourou.podSecurity" -}}
automountServiceAccountToken: false
enableServiceLinks: false
securityContext:
  runAsNonRoot: true
  runAsUser: 65532
  runAsGroup: 65532
  seccompProfile:
    type: RuntimeDefault
{{- end }}

{{- define "kourou.container" -}}
{{- $values := index .root.Values .component -}}
name: {{ .component }}
image: ghcr.io/neblens/kourou-{{ .image }}:{{ .root.Chart.AppVersion }}
securityContext:
  allowPrivilegeEscalation: false
  readOnlyRootFilesystem: true
  capabilities:
    drop: [ALL]
envFrom:
  - secretRef:
      name: {{ required (printf "%s.existingSecret is required: the name of a Secret holding the %s_* secret variables" .component (upper .component)) $values.existingSecret | quote }}
{{- $env := dict }}
{{- range $name, $value := .env }}
{{- with $value }}
{{- $_ := set $env $name . }}
{{- end }}
{{- end }}
{{- range $name, $value := $values.env }}
{{- $setting := printf "%s.env.%s" $.component $name }}
{{- if hasSuffix "_STORAGE_DRIVER" $name }}
{{- fail (printf "%s cannot be set: a cluster install needs an S3 bucket, since its pods share no folder" $setting) }}
{{- else if hasKey $.env $name }}
{{- fail (printf "%s is set by the chart: remove it, and use the chart's own value if there is one" $setting) }}
{{- else if regexMatch "_(DATABASE_URL|PASSWORD|TOKEN|ACCESS_KEY_ID|SECRET_ACCESS_KEY|HEADERS)$" $name }}
{{- fail (printf "%s is a secret: put it in the Secret %s.existingSecret names" $setting $.component) }}
{{- else if not (kindIs "string" $value) }}
{{- fail (printf "%s must be a string: quote its value" $setting) }}
{{- end }}
{{- $_ := set $env $name $value }}
{{- end }}
{{- with $env }}
env:
{{- range $name, $value := . }}
  - name: {{ $name }}
    value: {{ $value | quote }}
{{- end }}
{{- end }}
{{- end }}
