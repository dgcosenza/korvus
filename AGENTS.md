# AGENTS.md

Go CLI (Cobra) and Prometheus exporter that discovers unused Kubernetes resources. Module: `github.com/dgcosenza/korvus`. Go directive in `go.mod` targets Go 1.27 (`go 1.27.0`).

## Commands

- `make build`: compiles stripped binary into `build/korvus` with `-trimpath` and version ldflags.
- `make vet`: runs `go vet` across all packages.
- `make test`: runs `go test -race -coverprofile=coverage.txt -shuffle=on -count=1` across all packages.
- `make test-race`: runs `go test -race -shuffle=on -count=1` across all packages without coverage output.
- Single package test: `go test -race -run 'TestName' ./pkg/korvus`.
- `make lint` / `make lint-fix`: runs `golangci-lint` (v2 config in `.golangci.yaml`). `gci` enforces import grouping: standard library, third-party packages, then `prefix(github.com/dgcosenza/korvus)`.
- `make vulncheck`: runs `govulncheck` across all packages.
- `make trivy`: runs `trivy fs --scanners vuln,misconfig --severity LOW,MEDIUM,HIGH,CRITICAL --exit-code 1 .`.
- Exception JSON maintenance (requires `jq`): `make sort-exception-files` and `make dedup-exception-files`. CI enforces `make validate-exception-sorting` and `make validate-exception-duplications` and exits non-zero on failure.

## Architecture and Layout

- `pkg/korvus/cache.go` (and `ClusterCache` helpers): caches shared Kubernetes API list responses per scan pass to avoid redundant API server requests across resource checkers.
- `pkg/korvus/<resource>s.go`: unused resource detection (`GetUnusedXxxs`) backed by namespace and cluster processors.
- `pkg/korvus/all.go` (`korvus all`), `multi.go` (comma-separated resources), `delete.go` (`--delete` and `--dry-run`), `formatter.go` (`table`, `json`, `yaml`, `--group-by`), and `exporter.go` (`/metrics`, `/healthz`, `/readyz`, `korvus_exporter_scrape_success`, `korvus_exporter_scrape_duration_seconds`).
- `cmd/korvus/<resource>s.go`: Cobra subcommands wiring flags to `filters.Options` and `common.Opts`.
- `pkg/filters`: filter pipeline (`label`, `age`, `korlabel`) and label/annotation evaluation.

## Labels and Annotations

Precedence order for explicit used/unused markers:

1. Label `korvus/used`
2. Annotation `korvus/used`
3. Legacy label `kor/used`
4. Legacy annotation `kor/used`

- Value `true` skips the resource as explicitly used.
- Value `false` force-reports the resource as unused with reason `Marked with unused label`.

## Adding a New Resource Type

Follow `CONTRIBUTING.md`: add detection in `pkg/korvus/<r>s.go`, unit tests in `<r>s_test.go`, fixture helpers in `pkg/korvus/create_test_resources.go`, wiring in `all.go`, `multi.go`, and `delete.go`, subcommand in `cmd/korvus/<r>s.go`, sorted exceptions in `pkg/korvus/exceptions/<r>s/<r>s.json`, read-only `["get", "list"]` RBAC rules in `charts/korvus/values.yaml`, and documentation in `README.md`.

## Exceptions JSON

Files under `pkg/korvus/exceptions/<r>s/<r>s.json` are embedded via `//go:embed` and must stay sorted by `Namespace` then `ResourceName` with no duplicates. Always run `make sort-exception-files` and `make dedup-exception-files` after editing them.

## Container and Helm Chart Standards

- `Dockerfile` uses a digest-pinned `golang:1.27.5-trixie` builder stage targeting `FROM scratch` as non-root `USER 65532:65532` with an exec-form `HEALTHCHECK`.
- `charts/korvus` enforces non-root UID/GID `65532`, `readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, `RuntimeDefault` seccomp, `capabilities.drop: ["ALL"]`, resource requests and limits, `/healthz` and `/readyz` probes, read-only `["get", "list"]` RBAC, and `rbac.allowSecrets: false` by default.
- Both `Dockerfile` and `charts/korvus` must pass `trivy fs --scanners misconfig --severity LOW,MEDIUM,HIGH,CRITICAL .` with zero findings.
