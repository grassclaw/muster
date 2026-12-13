# muster

Open-source project maintained by **@grassclaw**. Apache-2.0.
Conventional Commits (closed type set) and DCO (`git commit -s`) apply to every commit.
Run `./hack/ci.sh` before every commit and `./hack/acceptance/m0.sh` for end-to-end M0 verification.

Start with `README.md`, then `ROADMAP.md`, `docs/PHASES.md`, and `docs/DESIGN.md`.
`docs/PHASES.md` holds the authoritative `phases/v1` YAML ledger; `hack/acceptance/phases.json`
maps each milestone gate to its proving script. Keep `docs/setup-review.md` reconciled with
verified command evidence.
