# Security Policy

Maintained by **Daniel G. Cosenza from FNX Labs**.

## Supported Versions

Only the latest release on `main` (currently `v1.0.x`) receives active security fixes and dependency updates.

## Built-In Security Hardening

- **Minimal non-root container image:** Multi-stage build using a digest-pinned Go 1.27 Debian 13 (`trixie`) builder targeting `FROM scratch`, running as non-root `USER 65532:65532` with only the static stripped binary and CA bundle.
- **Hardened Helm chart defaults:** Both the Prometheus exporter Deployment and optional CronJob enforce `runAsNonRoot: true`, UID/GID `65532`, `allowPrivilegeEscalation: false`, `readOnlyRootFilesystem: true`, `seccompProfile.type: RuntimeDefault`, `capabilities.drop: ["ALL"]`, resource requests and limits, and explicit HTTP `/healthz` and `/readyz` probes.
- **Least-privilege Kubernetes RBAC:** Default `Role` and `ClusterRole` manifests grant read-only `["get", "list"]` verbs only (no `watch`, no write verbs), separate namespace-scoped from cluster-scoped resources, and disable `secrets` read access by default (`rbac.allowSecrets: false`).
- **Hardened Prometheus exporter:** Explicit HTTP server timeouts, graceful shutdown handling, non-fatal scrape error recovery, and health/readiness endpoints (`/healthz`, `/readyz`).
- **Hardened Slack client:** Explicit HTTP timeouts, bounded response reads, and strict HTTPS validation for webhook and API requests.
- **Safe deletion workflows:** Supports `--dry-run` previews and interactive confirmation prompts before deleting any Kubernetes resource or removing finalizers.
- **Automated security scanning:** CI runs `go vet`, race-enabled unit tests, `govulncheck`, Trivy vulnerability and misconfiguration scanning, Gitleaks secret scanning across Git history, and GitHub CodeQL Go SAST analysis with SHA-pinned GitHub Actions.

## Reporting a Vulnerability

Please report security vulnerabilities privately via [GitHub Security Advisories](https://github.com/dgcosenza/korvus/security/advisories/new).

Do not open public GitHub issues for undisclosed security vulnerabilities. Include clear reproduction steps, affected version or chart configuration, and impact assessment so the issue can be triaged and patched promptly.
