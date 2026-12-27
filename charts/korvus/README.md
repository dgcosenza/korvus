# korvus

![Version: 1.0.0](https://img.shields.io/badge/Version-1.0.0-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: 1.0.0](https://img.shields.io/badge/AppVersion-1.0.0-informational?style=flat-square)

Hardened Kubernetes Helm Chart to discover orphaned resources using Korvus, maintained by Daniel G. Cosenza from FNX Labs.

## Maintainers

| Name | URL |
| ---- | --- |
| dgcosenza | <https://github.com/dgcosenza/korvus> |

## Security Defaults

- Both the Prometheus exporter Deployment and optional CronJob run as non-root UID/GID `65532` with `allowPrivilegeEscalation: false`, `readOnlyRootFilesystem: true`, `seccompProfile.type: RuntimeDefault`, and `capabilities.drop: ["ALL"]`.
- Image tags default to `.Chart.AppVersion` (`1.0.0`) with `imagePullPolicy: IfNotPresent` instead of `:latest`.
- RBAC grants read-only `["get", "list"]` permissions only, cleanly separating namespace-scoped `Role` rules from cluster-scoped `ClusterRole` rules.
- Secret scanning access (`secrets` resource) is **disabled by default** (`rbac.allowSecrets: false`) to avoid granting cluster-wide Secret read access unexpectedly. Enable Secret orphan scanning explicitly with `--set rbac.allowSecrets=true` when required.
- Liveness (`/healthz`) and readiness (`/readyz`) HTTP probes and conservative CPU/memory requests and limits are enabled out of the box.

## Quick Install

Install the Prometheus exporter into a dedicated `korvus` namespace:

```sh
helm upgrade --install korvus ./charts/korvus \
  --namespace korvus \
  --create-namespace
```

Enable Secret orphan scanning when your RBAC policy permits read-only Secret metadata listing:

```sh
helm upgrade --install korvus ./charts/korvus \
  --namespace korvus \
  --create-namespace \
  --set rbac.allowSecrets=true
```

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `additionalLabels` | object | `{}` | Custom labels to add into metadata |
| `namespaceOverride` | string | `""` | Override target namespace (defaults to release namespace when non-default, otherwise `"korvus"`) |
| `cronJob.args` | list | `["all"]` | Arguments passed to the CronJob container |
| `cronJob.automountServiceAccountToken` | bool | `true` | Mount the ServiceAccount token for Kubernetes API discovery |
| `cronJob.command` | list | `["/korvus"]` | Command for the CronJob container |
| `cronJob.enabled` | bool | `false` | Deploy Korvus as a scheduled CronJob |
| `cronJob.env` | list | `[]` | Extra environment variables for the CronJob container |
| `cronJob.failedJobsHistoryLimit` | int | `2` | Number of failed Jobs to keep |
| `cronJob.image.repository` | string | `"dgcosenza/korvus"` | Container image repository |
| `cronJob.image.tag` | string | `""` | Image tag (defaults to `.Chart.AppVersion`) |
| `cronJob.imagePullPolicy` | string | `"IfNotPresent"` | Image pull policy |
| `cronJob.imagePullSecrets` | list | `[]` | Image pull secrets |
| `cronJob.name` | string | `"korvus"` | Base name for CronJob resources |
| `cronJob.namespaced` | bool/nil | `nil` | Set `true` or `false` to explicitly return namespaced or non-namespaced resources |
| `cronJob.podAnnotations` | object | `{}` | Annotations added to CronJob pods |
| `cronJob.podSecurityContext` | object | non-root `65532` + `RuntimeDefault` | Pod security context |
| `cronJob.priorityClassName` | string | `""` | Pod priorityClassName |
| `cronJob.resources` | object | `50m/64Mi` req, `500m/256Mi` lim | CPU and memory requests and limits |
| `cronJob.restartPolicy` | string | `"OnFailure"` | Job pod restart policy |
| `cronJob.schedule` | string | `"0 1 * * 1"` | Cron schedule |
| `cronJob.securityContext` | object | read-only rootfs, drop `ALL` | Container security context |
| `cronJob.slackAuthToken` | string | `""` | Slack bot token for file upload reports |
| `cronJob.slackChannel` | string | `""` | Slack channel ID for file upload reports |
| `cronJob.slackWebhookUrl` | string | `""` | Slack incoming webhook URL |
| `cronJob.successfulJobsHistoryLimit` | int | `3` | Number of successful Jobs to keep |
| `prometheusExporter.args` | list | `["exporter"]` | Arguments passed to the exporter container |
| `prometheusExporter.command` | list | `["/korvus"]` | Command for the exporter container |
| `prometheusExporter.deployment.affinity` | object | `{}` | Pod affinity rules |
| `prometheusExporter.deployment.automountServiceAccountToken` | bool | `true` | Mount the ServiceAccount token for Kubernetes API discovery |
| `prometheusExporter.deployment.extraEnv` | list | `[]` | Extra environment variables for the exporter container |
| `prometheusExporter.deployment.image.repository` | string | `"dgcosenza/korvus"` | Container image repository |
| `prometheusExporter.deployment.image.tag` | string | `""` | Image tag (defaults to `.Chart.AppVersion`) |
| `prometheusExporter.deployment.imagePullPolicy` | string | `"IfNotPresent"` | Image pull policy |
| `prometheusExporter.deployment.imagePullSecrets` | list | `[]` | Image pull secrets |
| `prometheusExporter.deployment.livenessProbe` | object | `GET /healthz` on port `http` | Container liveness probe |
| `prometheusExporter.deployment.nodeSelector` | object | `{}` | Pod nodeSelector |
| `prometheusExporter.deployment.podAnnotations` | object | `{}` | Annotations added to exporter pods |
| `prometheusExporter.deployment.podSecurityContext` | object | non-root `65532` + `RuntimeDefault` | Pod security context |
| `prometheusExporter.deployment.priorityClassName` | string | `""` | Pod priorityClassName |
| `prometheusExporter.deployment.readinessProbe` | object | `GET /readyz` on port `http` | Container readiness probe |
| `prometheusExporter.deployment.replicaCount` | int | `1` | Number of exporter replicas |
| `prometheusExporter.deployment.resources` | object | `50m/64Mi` req, `500m/256Mi` lim | CPU and memory requests and limits |
| `prometheusExporter.deployment.restartPolicy` | string | `"Always"` | Pod restart policy |
| `prometheusExporter.deployment.securityContext` | object | read-only rootfs, drop `ALL` | Container security context |
| `prometheusExporter.deployment.tolerations` | list | `[]` | Pod tolerations |
| `prometheusExporter.enabled` | bool | `true` | Deploy the Prometheus exporter |
| `prometheusExporter.exporterInterval` | string | `""` | Scrape interval in minutes (defaults to `10` in Korvus) |
| `prometheusExporter.name` | string | `"korvus-exporter"` | Name of the exporter Deployment, Service, and ServiceMonitor |
| `prometheusExporter.namespaced` | bool/nil | `nil` | Set `true` or `false` to explicitly return namespaced or non-namespaced resources |
| `prometheusExporter.service.annotations` | object | `{}` | Additional Service annotations |
| `prometheusExporter.service.port` | int | `8080` | Service port |
| `prometheusExporter.service.type` | string | `"ClusterIP"` | Kubernetes Service type |
| `prometheusExporter.serviceMonitor.enabled` | bool | `true` | Create a Prometheus Operator ServiceMonitor when CRD is installed |
| `prometheusExporter.serviceMonitor.interval` | string | `"30s"` | Prometheus scrape interval |
| `prometheusExporter.serviceMonitor.labels` | object | `{}` | Additional ServiceMonitor labels |
| `prometheusExporter.serviceMonitor.metricRelabelings` | list | `[]` | Metric relabel configs |
| `prometheusExporter.serviceMonitor.namespace` | string | `""` | Namespace for the ServiceMonitor (defaults to chart namespace) |
| `prometheusExporter.serviceMonitor.relabelings` | list | `[]` | Relabel configs |
| `prometheusExporter.serviceMonitor.targetLabels` | list | `[]` | Service labels copied onto scraped targets |
| `prometheusExporter.serviceMonitor.telemetryPath` | string | `"/metrics"` | Metrics HTTP path |
| `prometheusExporter.serviceMonitor.timeout` | string | `"10s"` | Prometheus scrape timeout |
| `rbac.allowSecrets` | bool | `false` | Opt-in read-only (`get`, `list`) access to Kubernetes Secrets |
| `rbac.clusterRules` | list | cluster-scoped read-only rules | Rules applied only to ClusterRole (default verbs: `["get", "list"]`) |
| `rbac.create` | bool/string | `true` | Create Role and/or ClusterRole (`true`, `false`, `"clusterrole"`, or `"role"`) |
| `rbac.extraRules` | list | `[]` | Additional custom RBAC rules appended to Role and ClusterRole |
| `rbac.namespaceRules` | list | namespace-scoped read-only rules | Rules applied to Role and ClusterRole (default verbs: `["get", "list"]`) |
| `serviceAccount.annotations` | object | `{}` | Annotations to add to the ServiceAccount |
| `serviceAccount.automountServiceAccountToken` | bool | `true` | Mount the ServiceAccount token on pods using this ServiceAccount |
| `serviceAccount.create` | bool | `true` | Create a dedicated ServiceAccount |
| `serviceAccount.name` | string | `""` | ServiceAccount name override |
