# Korvus - Kubernetes Orphaned Resources Finder

[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)
[![Go Version](https://img.shields.io/github/go-mod/go-version/dgcosenza/korvus)](go.mod)
[![Release](https://img.shields.io/github/v/release/dgcosenza/korvus?color=blue)](https://github.com/dgcosenza/korvus/releases)
[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/18821/badge)](https://www.bestpractices.dev/projects/18821)

**Korvus** is a fast, hardened, 100% open-source MIT CLI tool, `kubectl` plugin, and Prometheus exporter for discovering unused and orphaned Kubernetes resources. Maintained by **Daniel G. Cosenza from FNX Labs**, Korvus is an independent fork of [`yonahd/kor`](https://github.com/yonahd/kor) focused on performance, least-privilege security, operational reliability, and clean open-source governance.

![Korvus Screenshot](/images/show_reason_screenshot.png)

## Why Korvus v1.0.0

- **Up to 100x fewer Kubernetes API calls (`ClusterCache`):** Caches shared cluster and namespace listings per scan pass instead of re-querying Pods, Workloads, and RBAC objects repeatedly across every resource checker.
- **Backward-compatible labels and annotations:** Supports both `korvus/used` and legacy `kor/used` across labels and annotations (`korvus/used` label, `korvus/used` annotation, `kor/used` label, `kor/used` annotation).
- **Safe deletion previews (`--dry-run`):** Inspect exact deletion and finalizer-removal actions before modifying live cluster state.
- **Hardened Prometheus exporter:** Serves `/metrics`, `/healthz`, and `/readyz` with strict HTTP timeouts, graceful shutdown, resilient scrape error recovery, and `korvus_exporter_scrape_success` plus `korvus_exporter_scrape_duration_seconds` self-monitoring metrics.
- **Hardened Slack client:** Enforces HTTPS validation, request timeouts, and bounded response reads for webhook and bot token notifications.
- **Zero-misconfiguration container and Helm chart:** `FROM scratch` non-root (`65532:65532`) container image and hardened `charts/korvus` Helm chart with read-only root filesystem, `RuntimeDefault` seccomp, dropped Linux capabilities, read-only `["get", "list"]` RBAC, and opt-in `rbac.allowSecrets: false` default (0 Trivy misconfiguration findings across LOW, MEDIUM, HIGH, and CRITICAL).
- **100% free open-source MIT software:** Voluntary donations only, with zero commercial paywalls or upsells.

## Supported Kubernetes Resources

Korvus identifies unused or orphaned instances across 24 Kubernetes resource types:

- ConfigMaps (`configmap`)
- Secrets (`secret`)
- Services (`service`)
- ServiceAccounts (`serviceaccount`)
- Deployments (`deployment`)
- StatefulSets (`statefulset`)
- DaemonSets (`daemonset`)
- ReplicaSets (`replicaset`)
- Pods (`pod`)
- Jobs (`job`)
- HorizontalPodAutoscalers (`hpa`)
- PodDisruptionBudgets (`pdb`)
- Ingresses (`ingress`)
- NetworkPolicies (`networkpolicy`)
- PersistentVolumeClaims (`pvc`)
- PersistentVolumes (`pv`)
- StorageClasses (`storageclass`)
- VolumeAttachments (`volumeattachment`)
- PriorityClasses (`priorityclass`)
- Roles (`role`)
- RoleBindings (`rolebinding`)
- ClusterRoles (`clusterrole`)
- ClusterRoleBindings (`clusterrolebinding`)
- CustomResourceDefinitions (`crd`)

Resources stuck in `Terminating` state waiting on finalizers are also reported with the reason `Pending deletion waiting for finalizers`.

## Installation

### Prebuilt Binaries

Download the latest archive and SHA-256 checksums for Linux, macOS, or Windows (`amd64` / `arm64`) from [GitHub Releases](https://github.com/dgcosenza/korvus/releases).

### Install with Go

```sh
go install github.com/dgcosenza/korvus@latest
```

### Build from Source

```sh
git clone https://github.com/dgcosenza/korvus.git
cd korvus
make build
./build/korvus version
```

### Docker

Run the hardened `scratch` non-root container (`dgcosenza/korvus`) with a read-only kubeconfig mount:

```sh
docker run --rm dgcosenza/korvus:1.0.0 --help

docker run --rm \
  --read-only \
  -v "$HOME/.kube/config:/kubeconfig:ro" \
  dgcosenza/korvus:1.0.0 all --kubeconfig /kubeconfig
```

### Kubectl Krew Plugin

Korvus ships a Krew plugin manifest in [`.krew.yaml`](.krew.yaml) so it can be installed as `kubectl korvus`:

```sh
kubectl krew install --manifest=.krew.yaml
kubectl korvus all
```

### Helm Chart

Deploy the hardened Prometheus exporter into a dedicated `korvus` namespace:

```sh
helm upgrade --install korvus ./charts/korvus \
  --namespace korvus \
  --create-namespace
```

Deploy as a scheduled CronJob (with optional Slack notifications):

```sh
helm upgrade --install korvus ./charts/korvus \
  --namespace korvus \
  --create-namespace \
  --set prometheusExporter.enabled=false \
  --set cronJob.enabled=true
```

> **Least-privilege Secret scanning:** By default, `charts/korvus` sets `rbac.allowSecrets=false` so the cluster Role and ClusterRole do not request `secrets` read permissions. If you want Korvus to scan for unused Secrets in-cluster, opt in explicitly with `--set rbac.allowSecrets=true`.

## Usage

Run `korvus <subcommand> [flags]` or query multiple resource types in a single comma-separated command:

```sh
# Scan all supported resources in one namespace with reasons
korvus all --include-namespaces production --show-reason

# Scan multiple specific resource types in JSON format
korvus configmap,service,pvc -n staging -o json

# Preview deletions without modifying any Kubernetes resource
korvus configmap -n staging --delete --dry-run
```

### Subcommands

- `all` - Scan all supported namespaced and cluster-scoped resources
- `configmap`, `secret`, `service`, `serviceaccount` - Core namespaced resources
- `deployment`, `statefulset`, `daemonset`, `replicaset`, `pod`, `job` - Workload resources
- `hpa`, `pdb`, `ingress`, `networkpolicy` - Scaling, availability, and networking resources
- `pvc`, `pv`, `storageclass`, `volumeattachment`, `priorityclass` - Storage and scheduling resources
- `role`, `rolebinding`, `clusterrole`, `clusterrolebinding`, `crd` - RBAC and API extension resources
- `exporter` - Start the hardened Prometheus metrics HTTP server (`:8080`, `/metrics`, `/healthz`, `/readyz`)
- `version` - Print Korvus version information

### Key Flags

```text
      --cluster-name string          Override the cluster name shown in CLI output and Slack notifications
      --delete                       Delete unused resources (or remove finalizers on resources stuck terminating)
      --dry-run                      Preview resources that would be deleted without making changes
  -l, --exclude-labels strings       Label selectors to exclude (for example: key1=value1,key2=value2)
  -e, --exclude-namespaces strings   Namespaces to exclude, comma-separated (ignored if --include-namespaces is set)
      --group-by string              Group output by "namespace" or "resource" (default "namespace")
  -h, --help                         Show help for korvus
      --ignore-owner-references      Skip resources that have ownerReferences set
      --include-labels string        Label selector to include (for example: key1=value1)
  -n, --include-namespaces strings   Namespaces to scan, comma-separated (ignores non-namespaced resources when set)
  -k, --kubeconfig string            Path to kubeconfig file (optional; uses in-cluster config when available)
      --newer-than string            Maximum resource age to consider unused (for example: 1h2m)
      --no-interactive               Skip confirmation prompts during --delete (use with caution)
      --older-than string            Minimum resource age to consider unused (for example: 24h)
  -o, --output string                Output format: table, json, or yaml (default "table")
      --show-reason                  Print the reason each resource is considered unused
      --skip-namespace-validation    Skip namespace existence checks when using namespace-only RBAC
      --slack-auth-token string      Slack bot token for file uploads (requires --slack-channel; env: SLACK_AUTH_TOKEN)
      --slack-channel string         Slack channel ID for file uploads (requires --slack-auth-token)
      --slack-webhook-url string     Slack webhook URL for raw text summaries (env: SLACK_WEBHOOK_URL)
  -v, --verbose                      Verbose output (include empty namespaces)
```

### Ignoring and Force-Flagging Resources

Korvus evaluates explicit opt-out and force-unused markers in this precedence order:

1. Label `korvus/used`
2. Annotation `korvus/used`
3. Legacy label `kor/used`
4. Legacy annotation `kor/used`

- Set `korvus/used=true` (label or annotation) to exclude a resource from unused reports.
- Set `korvus/used=false` (label or annotation) to always report a resource as unused with reason `Marked with unused label`.

Existing manifests carrying `kor/used=true` or `kor/used=false` continue working with zero migration effort.

### Safe Deletion and Finalizer Cleanup

Always preview deletions first with `--dry-run`:

```sh
korvus configmap --include-namespaces staging --delete --dry-run
```

Interactive deletion prompts for confirmation on each resource:

```sh
korvus configmap --include-namespaces staging --delete
```

For resources already stuck in `Terminating` waiting on finalizers, `--delete` prompts to remove finalizers so deletion can complete. Pass `--no-interactive` only in audited automation pipelines.

### Detection Rules and Known False Positives

| Resource | What Korvus Checks | Known False Positives |
| --- | --- | --- |
| ConfigMaps | Not referenced by Pods, Containers, Volumes, or Env/EnvFrom | ConfigMaps loaded dynamically by sidecars, OPA policies, Grafana dashboard loaders, or custom operators |
| Secrets | Not referenced by Pods, Containers, Volumes, Env, Ingress TLS, ServiceAccounts, or CSI PVs | Secrets referenced only via custom resources or controller-specific Ingress annotations |
| Services | Services with no ready endpoints | Headless or external selectorless Services managed out-of-band |
| ServiceAccounts | Unused by Pods, RoleBindings, or ClusterRoleBindings | ServiceAccounts minted exclusively for external CI tokens |
| Deployments | Deployments scaled to 0 replicas | Intentionally scaled-down standby Deployments |
| StatefulSets | StatefulSets scaled to 0 replicas | Intentionally scaled-down StatefulSets |
| DaemonSets | DaemonSets scheduled on 0 nodes | DaemonSets gated by nodeSelectors on currently absent node pools |
| ReplicaSets | Completed ReplicaSets with 0 replicas | Rollback revision history retained by Deployment `revisionHistoryLimit` |
| Pods | Evicted Failed Pods or Pods in CrashLoopBackOff | Pods kept intentionally for post-mortem debugging |
| Jobs | Completed, suspended, backoff-exceeded, or deadline-exceeded Jobs | Historical Jobs retained for audit logs |
| HPAs | HPAs targeting missing Deployments or StatefulSets | HPAs targeting custom scalable CRDs |
| PDBs | PDBs matching no Deployments, StatefulSets, or running Pods | PDBs waiting for a scaled-to-zero workload |
| Ingresses | Ingresses referencing no valid backend Service | Ingresses pointing to custom resource backends |
| NetworkPolicies | NetworkPolicies selecting no Pods | Default-deny policies placed in currently empty namespaces |
| PVCs | PVCs not mounted by any Pod | Standby PVCs kept for disaster recovery or backups |
| PVs | Unbound PersistentVolumes | Pre-provisioned static PVs awaiting claims |
| StorageClasses | StorageClasses unused by any PV or PVC | Pre-installed cloud provider StorageClasses |
| VolumeAttachments | VolumeAttachments referencing a missing Node, PV, or CSIDriver | Transient attachments during node drain |
| PriorityClasses | PriorityClasses unused by any Pod | System-reserved PriorityClasses |
| Roles | Roles not referenced by any RoleBinding | Template Roles reserved for dynamic onboarding |
| RoleBindings | RoleBindings referencing missing Roles, ClusterRoles, or ServiceAccounts | Bindings targeting external OIDC groups only |
| ClusterRoles | ClusterRoles unused by bindings or aggregation rules | Aggregated or template ClusterRoles |
| ClusterRoleBindings | ClusterRoleBindings referencing missing ClusterRoles or ServiceAccounts | Bindings targeting external OIDC users or groups |
| CRDs | CRDs with zero custom resource instances in the cluster | CRDs installed by operators before first custom resource creation |

## Prometheus Exporter and Grafana Dashboard

In exporter mode (`korvus exporter`), Korvus exposes:

- `GET /metrics`: Prometheus metrics including `kubernetes_orphaned_resources{kind, namespace, resourceName}`, `korvus_exporter_scrape_success`, and `korvus_exporter_scrape_duration_seconds`.
- `GET /healthz`: Liveness probe endpoint.
- `GET /readyz`: Readiness probe endpoint (reports ready once the initial scrape completes cleanly).

Configure scrape cadence in minutes with `EXPORTER_INTERVAL` (defaults to `10`).

Import [`grafana/dashboard.json`](grafana/dashboard.json) into Grafana (`UID: korvus-dashboard`) to monitor exporter scrape health, scrape duration, and orphaned resources by namespace and kind.

![Grafana Dashboard](/grafana/dashboard-screenshot-1.png)

## In-Cluster CronJob and Slack Notifications

```sh
# Send summaries to a Slack incoming webhook
helm upgrade --install korvus ./charts/korvus \
  --namespace korvus \
  --create-namespace \
  --set prometheusExporter.enabled=false \
  --set cronJob.enabled=true \
  --set cronJob.slackWebhookUrl="<slack-webhook-url>"

# Upload full reports to a Slack channel using a bot token
helm upgrade --install korvus ./charts/korvus \
  --namespace korvus \
  --create-namespace \
  --set prometheusExporter.enabled=false \
  --set cronJob.enabled=true \
  --set cronJob.slackChannel="<slack-channel-id>" \
  --set cronJob.slackAuthToken="<slack-bot-token>" \
  --set cronJob.schedule="0 1 * * 1"
```

See [`charts/korvus/README.md`](charts/korvus/README.md) for the complete Helm value reference.

## Voluntary Support

Korvus is 100% free MIT open-source software maintained by **Daniel G. Cosenza from FNX Labs**. If you would like to support ongoing maintenance, see [SUPPORT.md](SUPPORT.md) or donate voluntarily via:

- [Ko-fi](https://ko-fi.com/dgcosenza)
- [Patreon](https://www.patreon.com/c/dgcosenza)
- [PayPal.Me](https://www.paypal.me/dgcosenza)
- [GitHub Sponsors](https://github.com/sponsors/dgcosenza)

## Contributing, Security, and License

- **Contributing:** See [CONTRIBUTING.md](CONTRIBUTING.md)
- **Security Policy:** See [SECURITY.md](SECURITY.md)
- **Release Process:** See [RELEASE.md](RELEASE.md)
- **Third-Party Attribution:** See [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md)
- **License:** [MIT License](LICENSE)
