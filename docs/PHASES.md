# Phases

The YAML block is authoritative; the prose after it is a mirror for reading. One command per
phase proves it: `hack/acceptance/phases.json` maps each gate to the script whose exit 0 means
met. Unstarted gates ship as always-red `# MUSTER-SKELETON` scripts so nothing passes by accident.

```yaml
schema: phases/v1
current_phase: M0
updated: 2026-12-12
updated_by: grassclaw
phases:
  - id: M0
    title: Walking skeleton — persistent PTY daemon, project sidebar, teammates, and .claude organizer
    status: done
    completed: 2026-12-12
    depends_on: []
    subphases:
      - id: M0.1
        title: POSIX PTY, termios, and incremental VT100/xterm screen engine
        status: done
        deliverables:
          - id: M0.1-d1
            done: true
            desc: internal/pty opens Darwin/Linux PTYs, sets winsize, configures raw mode, and reaps child process groups cleanly
          - id: M0.1-d2
            done: true
            desc: internal/vt decodes UTF-8, CSI/SGR 24-bit colors, alt-screen, scrollback, OSC titles/notifications, and DSR replies across chunk boundaries
        acceptance:
          - id: M0.1-a1
            met: true
            check: go test -race -count=1 ./internal/pty/... ./internal/vt/... passes (verified 2026-12-12 via ./hack/ci.sh)
            method: unit
      - id: M0.2
        title: Workspace projects, pluggable harnesses, teammates, and .claude organizer
        status: done
        deliverables:
          - id: M0.2-d1
            done: true
            desc: internal/config persists project sections atomically; internal/harness builds claude, codex, shell, and custom JSON harness commands
          - id: M0.2-d2
            done: true
            desc: internal/teammates and internal/organizer sync non-destructively with .claude/agents, skills, skills-disabled, .mcp.json (redacted), and settings.json hooks
        acceptance:
          - id: M0.2-a1
            met: true
            check: go test -race -count=1 ./internal/config/... ./internal/harness/... ./internal/teammates/... ./internal/organizer/... passes (verified 2026-12-12 via ./hack/ci.sh)
            method: unit
      - id: M0.3
        title: Persistent Unix-socket daemon, TUI, and CLI hook bridge
        status: done
        deliverables:
          - id: M0.3-d1
            done: true
            desc: internal/daemon supervises PTY sessions, hook-driven status FSM, and coalesced subscriber frame updates
          - id: M0.3-d2
            done: true
            desc: internal/tui and cmd/muster deliver project-grouped sidebar, Ctrl-B ! blocked jump, Command Palette, 4 persisted themes, resizable sidebar, drag-to-project, sticky /rename, Teammates Manager, Organizer, mouse support, and CLI commands
        acceptance:
          - id: M0.3-a1
            met: true
            check: go test -race -count=1 ./internal/protocol/... ./internal/daemon/... ./internal/tui/... ./cmd/muster/... passes (verified 2026-12-12 via ./hack/ci.sh)
            method: integration
      - id: M0.4
        title: M0 gate — end-to-end daemon, organizer, teammate, hook FSM, and TUI preview
        status: done
        deliverables:
          - id: M0.4-d1
            done: true
            desc: hack/acceptance/m0.sh proves the full flow against isolated temp dirs and phases.json marks M0 skeleton=false
        acceptance:
          - id: M0.4-a1
            met: true
            check: ./hack/ci.sh && ./hack/acceptance/m0.sh exits 0 (verified 2026-12-12, all 12 Go packages pass under -race and 12/12 M0 acceptance checks pass)
            method: e2e
  - id: M1
    title: Multi-pane splits and daemon-restart session resume
    status: planned
    depends_on: [M0]
    subphases: []
  - id: M2
    title: Richer multi-harness hook adapters and project preset templates
    status: planned
    depends_on: [M1]
    subphases: []
  - id: M3
    title: Tagged binary releases and public documentation site
    status: planned
    depends_on: [M2]
    subphases: []
```

## Mirror

- **M0 (done 2026-12-12)** delivers the end-to-end terminal multiplexer, project-section sidebar (resizable, drag-to-project, sticky `/rename`), Command Palette (`Ctrl-B k`), 4 persisted 24-bit themes (`Ctrl-B c`), quick session jump (`Ctrl-B 1-9`), teammate `.claude/agents/*.md` sync, `.claude/` tools/skills/hooks organizer, and Markframe dual-mode documentation, proven by `./hack/ci.sh` and `./hack/acceptance/m0.sh`.
- **M1 (planned)** adds multi-pane splits and `--resume` recovery across daemon restarts.
- **M2 (planned)** adds first-class adapters for non-Claude harnesses and reusable project templates.
- **M3 (planned)** adds tagged release artifacts and a public documentation site.
