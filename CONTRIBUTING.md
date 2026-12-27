# Contributing to Korvus

Thank you for your interest in contributing to **Korvus** (`dgcosenza/korvus`), maintained by Daniel G. Cosenza from FNX Labs.

## Ways to Contribute

1. **Report bugs:** Open an issue on [GitHub Issues](https://github.com/dgcosenza/korvus/issues) with reproduction steps, `korvus version`, and Kubernetes cluster version.
2. **Propose improvements or exception rules:** Suggest new Kubernetes resource checks, false-positive exception rules, or Helm chart improvements.
3. **Submit pull requests:** Send focused pull requests with unit tests and clear commit messages following Conventional Commits.

## Local Development

Prerequisites: Go (version specified in `go.mod`), `jq`, and optionally `golangci-lint`, `govulncheck`, and `trivy`.

```sh
# Build local binary into build/korvus
make build

# Run static analysis and race-enabled unit tests
make vet
make test-race

# Run linter and vulnerability/misconfiguration checks
make lint
make vulncheck
make trivy

# Sort, deduplicate, and validate embedded exception JSON files
make sort-exception-files
make dedup-exception-files
make validate-exception-sorting
make validate-exception-duplications
```

## Repository Structure

Adding a new Kubernetes resource type typically touches these paths:

```text
.
├── charts/korvus/
│   ├── values.yaml
│   └── templates/
│       ├── role.yaml
│       └── clusterrole.yaml
├── cmd/korvus/
│   └── <resource>s.go
├── pkg/korvus/
│   ├── exceptions/
│   │   └── <resource>s/
│   │       └── <resource>s.json
│   ├── all.go
│   ├── create_test_resources.go
│   ├── delete.go
│   ├── multi.go
│   ├── <resource>s.go
│   └── <resource>s_test.go
└── README.md
```

- `pkg/korvus/<resource>s.go`: Resource discovery and unused detection logic.
- `pkg/korvus/<resource>s_test.go`: Unit tests using `k8s.io/client-go/kubernetes/fake`.
- `pkg/korvus/create_test_resources.go`: Shared test fixtures.
- `pkg/korvus/all.go`, `multi.go`, `delete.go`: Wiring into `korvus all`, comma-separated resource queries, and `--delete` / `--dry-run`.
- `pkg/korvus/exceptions/<resource>s/<resource>s.json`: Embedded false-positive exception list (must stay sorted and deduplicated).
- `cmd/korvus/<resource>s.go`: Cobra CLI subcommand.
- `charts/korvus/values.yaml`: Read-only `["get", "list"]` RBAC rules in `rbac.namespaceRules` or `rbac.clusterRules`.
- `README.md`: Document the new resource check and any known false positives.

## Pull Request Guidelines

- Run `make vet`, `make test-race`, `make validate-exception-sorting`, and `make validate-exception-duplications` before pushing.
- If modifying `Dockerfile` or `charts/korvus/**`, verify `trivy fs --scanners misconfig --severity LOW,MEDIUM,HIGH,CRITICAL .` reports zero findings.
- Keep `gci` import grouping intact: Go standard library, external modules, then `github.com/dgcosenza/korvus`.

## Code of Conduct and License

All contributions are licensed under the [MIT License](LICENSE). Please keep discussions constructive, concise, and respectful.
