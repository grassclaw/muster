# Changelog

All notable changes to `muster` are documented in this file.

## v0.1.0

- **Zero-dependency core architecture:** POSIX PTY/termios layer (`internal/pty`), incremental VT100/xterm 24-bit truecolor & Kitty/CSI-u input engine (`internal/vt`, `internal/tui`), workspace config (`internal/config`), pluggable harness registry (`internal/harness`), `.claude/agents/*.md` teammates (`internal/teammates`), `.claude/` skills/MCP/hooks organizer (`internal/organizer`), session capture/import & tab handoff (`internal/adopt`), and persistent Unix-socket daemon (`internal/daemon`, `internal/protocol`).
- **TUI UX & visual polish:**
  - Command Palette (`Ctrl-B k`) with live token filtering across actions, themes, and active sessions.
  - Four built-in persisted 24-bit themes (`Ctrl-B c` / `--theme`): **Obsidian**, **Amber**, **Nord**, and **Paper**.
  - Rounded floating modals with dimmed backdrops and drop shadows, animated busy braille spinner, solid header status pills, mode/toast status bar pills, `▎` focus accent bars, and `Ctrl-B 1`–`9` direct session jumping.
  - Resizable left sidebar (drag `│` divider or `Ctrl-B <`/`>`), sidebar click-drag session-to-project moves, sticky Claude `/rename` sync, pane drag-to-copy + OSC 52, bracketed paste (`Ctrl-B v`), mouse capture toggle (`Ctrl-B m`), and full `.jsonl` transcript scrollback seeding.
- **CLI & CI gates:** Full workspace CLI (`project`, `spawn`, `send`, `capture`, `kill`, `rename`/`mv`, `teammate`, `organize`, `import`, `setup`, `render-preview`) and `./hack/ci.sh` local verification gate.
