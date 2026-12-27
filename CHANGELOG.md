# Changelog

All notable changes to Korvus are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.0.0] - 2026-12-26

Initial release of **Korvus**, an independent, hardened, 100% open-source MIT fork of `yonahd/kor` (`0.3.1`), maintained by Daniel G. Cosenza from FNX Labs.

### Added

- **Cluster-wide API cache (`ClusterCache`):** Eliminates redundant Kubernetes API list calls across multi-resource and `all` scans, reducing cluster API server load by up to 100x on large clusters.
- **Label and annotation compatibility:** Added `korvus/used` label and annotation support while preserving full backward compatibility with legacy `kor/used` labels and annotations (precedence: `korvus/used` label, `korvus/used` annotation, `kor/used` label, `kor/used` annotation).
- **Safe deletion preview (`--dry-run`):** Preview exact deletions and finalizer removals without mutating cluster resources.
- **Hardened Prometheus exporter:** Added `/healthz` liveness and `/readyz` readiness endpoints, exporter scrape health (`korvus_exporter_scrape_success`) and scrape duration (`korvus_exporter_scrape_duration_seconds`) metrics, HTTP server timeouts, graceful shutdown, and non-fatal scrape error recovery.
- **Hardened container image:** Multi-stage `Dockerfile` pinned to `golang:1.27.5-trixie` by SHA-256 digest targeting `FROM scratch`, running as non-root `USER 65532:65532` with OCI metadata labels and exec-form `HEALTHCHECK`.
- **Hardened Helm chart (`charts/korvus`):** Non-root UID/GID `65532`, read-only root filesystem, `RuntimeDefault` seccomp profile, `drop: ["ALL"]` capabilities, default resource requests and limits, `/healthz` and `/readyz` probes, pinned `.Chart.AppVersion` image tag, read-only `["get", "list"]` RBAC split cleanly across namespace `Role` and `ClusterRole`, and opt-in `rbac.allowSecrets: false` default (achieving 0 Trivy misconfiguration findings across all severities).
- **Updated Grafana dashboard (`grafana/dashboard.json`):** Added Exporter Scrape Health and Exporter Scrape Duration stat panels alongside all `kubernetes_orphaned_resources` visualizations.
- **Governance and security automation:** Added `SECURITY.md`, `THIRD-PARTY-NOTICES.md`, `CHANGELOG.md`, `SUPPORT.md` (100% MIT donation-only), SHA-pinned GitHub Actions CI (`go vet`, race tests, `govulncheck`, Trivy, Gitleaks, CodeQL, GoReleaser), and grouped Dependabot updates.

### Fixed

- Fixed duplicate `env:` YAML key rendering bug in `charts/korvus/templates/cronjob.yaml` when combining Slack settings with custom `cronJob.env`.
- Fixed YAML indentation for `metricRelabelings` and `relabelings` in `charts/korvus/templates/servicemonitor.yaml`.
- Fixed broken `xargs` trailing `\;` bug in `Makefile` exception sorting and deduplication targets, and made `validate-exception-sorting` and `validate-exception-duplications` exit non-zero on failure.
- Hardened `hack/find_exceptions.sh` with `set -euo pipefail`, strict variable quoting, and portable lowercase conversion.
- Hardened Slack notification HTTP client with explicit timeouts, strict HTTPS validation, and bounded response handling.

### Removed

- Removed commercial SaaS promotional banners, upsell pages, and legacy promotional assets from upstream documentation.
- Removed unused `watch` verb and unused `endpoints` resource from default Helm chart RBAC rules.
