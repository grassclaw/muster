# muster roadmap

> The roadmap separates what currently works on `main` from what is planned. The authoritative
> milestone and acceptance ledger lives in [docs/PHASES.md](docs/PHASES.md).

## M0 — Walking skeleton & core workspace (current)

Everything in M0 builds with zero third-party Go dependencies using Go 1.23 stdlib:

- **Persistent daemon + POSIX PTY + VT100/xterm emulator.** Unix-socket background daemon (`0600`) managing live PTY sessions (`TIOCPTYGRANT`/`TIOCPTYUNLK`/`TIOCPTYGNAME` on macOS, `/dev/ptmx` + `TIOCGPTN` on Linux), 4,000-line scrollback, alt-screen, 24-bit SGR colors, DSR replies, and `SIGWINCH` resize propagation.
- **Left sidebar with Project Sections.** Collapsible per-project session groups, live hook-driven status (`working`, `blocked`, `done`, `idle`, `exited`), `Ctrl-B !` attention jump to blocked sessions, and SGR mouse click/scroll support.
- **Teammates (specialized harness agents).** Direct read/write sync with `~/.claude/agents/*.md` and `<project>/.claude/agents/*.md`, YAML frontmatter preservation, and a pluggable `HarnessSpec` registry (`claude`, `codex`, `shell`, plus custom JSON specs in `~/.config/muster/harnesses/*.json`).
- **Tools & Skills Organizer.** Direct non-destructive inspection and toggling of `~/.claude/` and `<project>/.claude/` skills (`skills/` <-> `skills-disabled/`), `.mcp.json` / `~/.claude.json` MCP servers (with env secret redaction and `settings.local.json` toggles), skill-to-teammate assignment, and idempotent Claude Code hook installation.

## M1 — Multi-pane splits & session persistence across daemon restarts (planned)

- Horizontal/vertical pane splits per workspace tab inside the right terminal viewport.
- Claude session ID capture (`--session-id` / `--resume`) to automatically offer resume on daemon restart.
- Optional tmux-style status bar metrics (token/turn counters from hook payloads).

## M2 — Richer multi-harness adapters & live skill/MCP hot-templates (planned)

- First-class hook/status adapters for Codex and custom MCP-aware CLI agents.
- Curated project-section templates that bundle teammate rosters and skill presets cleanly.

## M3 — Packaged releases & public site (planned)

- Tagged binary releases (`darwin/arm64`, `darwin/amd64`, `linux/amd64`, `linux/arm64`) with checksums.
- Public documentation site matching the repository's user reading path.
