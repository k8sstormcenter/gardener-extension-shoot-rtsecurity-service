{{- define "soc.clickhouse.httpEndpoint" -}}
https://{{ include "soc.clickhouse.host" . }}:8443
{{- end -}}

{{- define "soc.clickhouse.host" -}}
{{- if eq .Values.clickhouse.mode "central" -}}{{ .Values.clickhouse.central.host }}{{- else -}}clickhouse-forensic-soc-db.{{ .Values.namespaces.clickhouse }}.svc.{{ .Values.clusterDomain | default "cluster.local" }}{{- end -}}
{{- end }}
{{- define "soc.clickhouse.nativeDSN" -}}
{{ .Values.clickhouse.ingest.user }}@{{ include "soc.clickhouse.host" . }}:9440/forensic_db
{{- end }}
{{- define "soc.clickhouse.httpURL" -}}
https://dx_reader@{{ include "soc.clickhouse.host" . }}:8443/forensic_db
{{- end }}

{{/*
Namespaces the alert binding leaves out: the same list the sensor ignores, plus the
target's while it has no signed-off profile.

The same list on purpose. A namespace the sensor skips produces no profiles at all, so
rules bound there can never fire whatever the binding says — the sensor's list always
wins. Keeping two lists is exactly how a cluster ends up with no workload profiles, no
alerts, and every component reporting healthy.

The target is the one legitimate difference: watched so its runs are learned, not judged
until there is a signed-off profile to judge it by.
*/}}
{{- define "soc.kubescape.bindingExcludeNamespaces" -}}
{{- $ns := .Values.kubescape.excludeNamespaces -}}
{{- if and .Values.target.enabled (not .Values.profiles.enabled) -}}
{{- $ns = append $ns .Values.target.namespace -}}
{{- end -}}
{{- range .Values.kubescape.learnOnlyNamespaces -}}
{{- $ns = append $ns . -}}
{{- end -}}
{{- toJson ($ns | uniq) -}}
{{- end }}

{{/*
learnOnlyNamespaces is SUBTRACTED from the sensor's exclusion above rather than having to be
removed from it by hand. The sensor's list always wins over the binding's, so a namespace in
both would be skipped outright — nothing learned, while the operator is told it is in
learn-only. Earlier this failed the render; subtracting is better, because the chart owns the
24-entry default and is the only place that can take a name out of it. A caller naming a
system namespace no longer has to know what the default contains.

What the render still refuses is a namespace belonging to this stack. The names come from
.Values.namespaces, so the check cannot drift from what the chart actually installs. Letting
the stack learn itself gives the sensor its own profile to govern, and then its own activity
alerts against it: the loop looks like detection and is an artefact.
*/}}
{{- define "soc.kubescape.assertLearnOnly" -}}
{{- $own := list "kubescape" -}}
{{- range $k, $v := .Values.namespaces -}}
{{- $own = append $own $v -}}
{{- end -}}
{{- range .Values.kubescape.learnOnlyNamespaces -}}
{{- if has . $own -}}
{{- fail (printf "kubescape.learnOnlyNamespaces names %q, which is one of this stack's own namespaces (%v). Learning the stack gives the sensor a profile of itself and then alerts on its own activity against it, which reads as detection and is an artefact. Name only workload namespaces." . $own) -}}
{{- end -}}
{{- end -}}
{{- end }}

{{/*
soc.targets normalises the workload declaration to a list, so every guard and every
consumer reads one shape.

A cluster can run the same workload under several scale sets: nnf runs six, three per
runner image, and the agent binds by LABEL, so the unit is one label and the profile set
it names, not one scale set. Hence two levels: a target is one label, and it lists every
scale set whose pods carry it.

The singular `target` is still honoured and maps to exactly one entry, with its
`scaleSetName` becoming a one-element `scaleSetNames`. A cluster declaring `target` renders
byte-identically to before this field existed, which is what keeps k3s-2 off the critical
path of a change made for prod.
*/}}
{{- define "soc.targets" -}}
{{- $src := .Values.targets -}}
{{- if not $src -}}
{{- $src = list .Values.target -}}
{{- end -}}
{{- $out := list -}}
{{- range $src -}}
{{- $names := .scaleSetNames -}}
{{- if and (not $names) .scaleSetName -}}
{{- $names = list .scaleSetName -}}
{{- end -}}
{{- $out = append $out (dict
    "enabled" (default false .enabled)
    "namespace" (default "" .namespace)
    "profileName" (default "" .profileName)
    "scaleSetNames" (default (list) $names)
    "containers" (default (list) .containers)
    "initContainers" (default (list) .initContainers)) -}}
{{- end -}}
{{- $out | toJson -}}
{{- end -}}
