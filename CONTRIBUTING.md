# Contributing to muster

Thank you for your interest in contributing to `muster`. This document describes the
local check workflow and commit sign-off rules.

By participating, you agree to abide by our [Code of Conduct](CODE_OF_CONDUCT.md).

## Building and checking locally

`muster` uses only the Go standard library (Go 1.23+) and requires no external module
downloads. The local commit gate is `hack/ci.sh`. Run it from anywhere in the repo before
committing:

```sh
./hack/ci.sh
```

`hack/ci.sh` runs:
1. `gofmt -l .` (no unformatted files)
2. `hack/verify-boilerplate.sh` (Apache-2.0 copyright header on every `.go` file)
3. Privacy hygiene check (no hardcoded host user home paths in tracked files)
4. `go list ./...` fail-closed package enumeration
5. `go vet ./...`
6. `go build ./...`
7. `go test -race -count=1 ./...`
8. Race detector witness (`hack/testdata/racewitness` must trigger `WARNING: DATA RACE`)
9. `go mod tidy` no-diff check
10. DCO `Signed-off-by:` verification on commits

To run the end-to-end M0 acceptance proof:

```sh
./hack/acceptance/m0.sh
```

## Developer Certificate of Origin (DCO)

Every commit must carry a [DCO](DCO) `Signed-off-by:` trailer:

```sh
git commit -s -m "feat(tui): add blocked session attention jump"
```

## Commit messages

Use [Conventional Commits](https://www.conventionalcommits.org/):

```text
<type>(<scope>)<!>: <imperative lowercase summary <=72 chars>
```

Allowed types: `feat`, `fix`, `docs`, `test`, `refactor`, `perf`, `build`, `ci`, `chore`, `revert`.
Scope is the directory/package name changed (`pty`, `vt`, `config`, `harness`, `teammates`,
`organizer`, `protocol`, `daemon`, `tui`, `cmd`, `docs`, `hack`). One commit does one thing.
