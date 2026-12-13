# Repository Readiness Checklist

Verification summary for `github.com/grassclaw/muster` (`v0.1.0`, verified `2026-12-12`).

| Readiness area | Project artifact | Verification command / basis | Status | Notes |
|---|---|---|---|---|
| Public first-use path | [README.md](../README.md), [docs/readme/spec.json](readme/spec.json), [docs/user/getting-started.md](user/getting-started.md) | `go build -o muster ./cmd/muster` + `./hack/acceptance/m0.sh` + Markframe `--verify --check-links` | demonstrated | Pure-stdlib build + one-command `muster setup` (`/muster` skill + global hooks) |
| Architecture & constraints | [docs/DESIGN.md](DESIGN.md), [docs/design/](design/README.md) | `./hack/ci.sh` + Darwin/Linux PTY & Unix-socket tests | demonstrated | Embedded VT100 truecolor engine, POSIX PTY runner, hook/OSC FSM, Darwin `sun_path` sizing |
| Module & dependency boundary | [go.mod](../go.mod) (`github.com/grassclaw/muster`) | `./hack/ci.sh` (`go mod tidy`, `go vet`, `go build`) | demonstrated | Zero external Go module dependencies (Go 1.23+ stdlib only) |
| Phases & local verification gates | [ROADMAP.md](../ROADMAP.md), [docs/PHASES.md](PHASES.md), [hack/acceptance/phases.json](../hack/acceptance/phases.json), [hack/ci.sh](../hack/ci.sh) | `./hack/ci.sh` (all 12 packages `-race -count=1` + race witness) & `./hack/acceptance/m0.sh` | demonstrated | M1–M3 remain honest always-red `# MUSTER-SKELETON` scripts until implemented |
| Contributor workflow & governance | [CONTRIBUTING.md](../CONTRIBUTING.md), [GOVERNANCE.md](../GOVERNANCE.md), [MAINTAINERS.md](../MAINTAINERS.md), [SECURITY.md](../SECURITY.md), [.github/](../.github/PULL_REQUEST_TEMPLATE.md) | Local DCO-signed Conventional Commits (`git log`) + DCO gate in `./hack/ci.sh` | demonstrated | Maintained by `@grassclaw`; GitHub channels apply upon public push |
| Documentation & release consistency | [CHANGELOG.md](../CHANGELOG.md), [docs/user/](user/README.md), [docs/user/limitations.md](user/limitations.md) | Markframe `--verify --check-links` + privacy hygiene scan | demonstrated | `v0.1.0` experimental scope and M0 boundaries clearly documented |
