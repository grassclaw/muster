# AGENTS.md — Agent Routing for muster

1. Read [CLAUDE.md](CLAUDE.md), [README.md](README.md), [docs/DESIGN.md](docs/DESIGN.md), and [docs/PHASES.md](docs/PHASES.md) before modifying code.
2. Local commit gate: `./hack/ci.sh`.
3. Milestone M0 acceptance gate: `./hack/acceptance/m0.sh`.
4. Maintain clean-room public hygiene: no real names, emails, private local paths, or `/Users/<name>` paths in tracked files.
5. Do not add `.github/workflows/`; all verification runs through `hack/ci.sh` and `hack/acceptance/*.sh`.
