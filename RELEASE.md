# Release Process

This document describes how releases are cut and published for **Korvus** (`dgcosenza/korvus`).

## Versioning Policy

Korvus follows [Semantic Versioning](https://semver.org/):

- **MAJOR (`X.0.0`):** Breaking CLI flags, output contracts, or Helm chart schema changes.
- **MINOR (`1.X.0`):** Backward-compatible features, new Kubernetes resource checks, or exporter metrics.
- **PATCH (`1.0.X`):** Bug fixes, security patches, dependency updates, and exception JSON updates.

## Application Release Checklist

1. Update `CHANGELOG.md` with the target release date and summary of changes.
2. Align `version` and `appVersion` in `charts/korvus/Chart.yaml` and update `charts/korvus/README.md` if Helm values changed.
3. Run the full local verification suite:
   ```sh
   make vet
   make test-race
   make vulncheck
   make validate-exception-sorting
   make validate-exception-duplications
   trivy fs --scanners vuln,misconfig --severity LOW,MEDIUM,HIGH,CRITICAL --exit-code 1 .
   ```
4. Tag the release commit on `main` and push the tag:
   ```sh
   git tag -a v1.0.0 -m "Release v1.0.0"
   git push origin v1.0.0
   ```
5. The [`.github/workflows/release.yml`](.github/workflows/release.yml) workflow triggers automatically on `v*` tags and runs GoReleaser v2 to publish:
   - Static, stripped multi-arch archives (`linux`, `darwin`, `windows` for `amd64` and `arm64`)
   - SHA-256 `checksums.txt`
   - GitHub Release notes

## Helm Chart Verification

Before releasing chart changes, validate template rendering and security posture:

```sh
helm lint charts/korvus
helm template korvus charts/korvus --namespace korvus
trivy fs --scanners misconfig --severity LOW,MEDIUM,HIGH,CRITICAL --exit-code 1 charts/korvus
trivy fs --scanners misconfig --severity LOW,MEDIUM,HIGH,CRITICAL --exit-code 1 --helm-values charts/korvus/ci/cronjob-values.yaml charts/korvus
```

## Container Image Builds

The root `Dockerfile` builds a multi-stage static binary from a digest-pinned `golang:1.27.5-trixie` builder into `FROM scratch` as non-root `USER 65532:65532`:

```sh
docker build \
  --build-arg VERSION=1.0.0 \
  --build-arg IMAGE_REVISION="$(git rev-parse HEAD)" \
  --build-arg IMAGE_CREATED="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -t dgcosenza/korvus:1.0.0 \
  .
```
