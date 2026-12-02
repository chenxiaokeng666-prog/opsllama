# Contributing to opsllama

Thanks for your interest in contributing to **opsllama**!

This project follows the [Contributor Covenant](CODE_OF_CONDUCT.md). By
participating, you agree to uphold it.

## Where to start

- Issues labeled [`good first issue`](https://github.com/devops-thiago/opsllama/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22) are small, well-scoped tasks ideal for first-time contributors.
- Issues labeled [`help wanted`](https://github.com/devops-thiago/opsllama/issues?q=is%3Aissue+is%3Aopen+label%3A%22help+wanted%22) are larger pieces ready to pick up.
- Report bugs and suggest features using the [issue templates](https://github.com/devops-thiago/opsllama/issues/new/choose). For larger architectural changes, please open an issue first to align on the approach before writing code.

## Development setup

You need **Go 1.26.11 or later**, `git`, and optionally `helm` (`v3.16.3`) and
`kubeconform` if modifying the Helm chart under `charts/opsllama/`.

Enable the repository's git hooks so commits and pushes match CI checks:

```bash
git config core.hooksPath .githooks
```

## Architectural invariants

Every PR must preserve opsllama's core safety boundaries:

- **No shell execution in tools or agent:** `os/exec`, `syscall.Exec`, and
  `syscall.ForkExec` are strictly banned in `internal/tools/` and
  `internal/agent/` (enforced by `forbidigo` in `.golangci.yml` and CI). All
  integrations must use Go SDKs or typed HTTP clients.
- **Closed JSON schemas & bounded output:** Every tool parameter schema must be
  strictly typed and bounded; all tool responses must flow through secret
  scrubbing (`internal/sanitize`) and byte budgets (`internal/guard`).
- **Opt-in write tools:** Mutating operations must remain disabled by default
  behind explicit capability flags (`--enable-*`), scoped to `--namespace` /
  `--write-namespaces`, and recorded to the audit log (`internal/audit`).
- **Action pinning:** All GitHub Actions in `.github/workflows/` must come from
  allowed owners and be pinned to full 40-character commit SHAs (verified by
  `internal/build/actions_policy_test.go`).

## Commit conventions

This repository uses [Conventional Commits](https://www.conventionalcommits.org/)
and automated releases via `release-please`.

- Format: `<type>(<scope>): <description>` (allowed types: `feat`, `fix`, `docs`,
  `style`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`, `revert`).
- Commit signing (SSH or GPG) is strongly encouraged.
- Do not include AI tool attribution trailers in commit messages (checked by
  `.githooks/commit-msg` and CI).

## Before opening a pull request

Run the full quality gate locally:

```bash
./scripts/check.sh
```

This checks `gofmt -s`, `go vet ./...`, unit tests (with `-race` on `agent`,
`guard`, and `audit`), `go mod tidy` / `go mod verify`, the `os/exec` ban,
`golangci-lint`, and `govulncheck`.

If you modify `charts/opsllama/`, also validate the chart:

```bash
helm lint charts/opsllama
helm template opsllama charts/opsllama | kubeconform -strict -summary -kubernetes-version 1.30.0
```

## Reporting security issues

Do **not** open a public GitHub issue for security vulnerabilities. Follow the
process in [SECURITY.md](SECURITY.md).
