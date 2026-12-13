# muster — design

> `muster`: a terminal-native agent multiplexer with project sections, specialized teammate harnesses, and a direct `.claude/` tools and skills organizer.
>
> Status: v0.1.0 (M0 complete), 2026-12-12.
> Marks: ✅ verified (command named in §9) · ⚠️ verified with constraint · ⬜ planned/pending spike · ❌ excised.

## 1. Context

Developers running multiple parallel AI coding sessions (such as Claude Code across several repositories) lose visibility into which session is actively generating, which is blocked waiting for a permission prompt, and which has finished. Terminal multiplexers like `tmux` treat every pane as an opaque byte stream, while single-purpose sidebar wrappers add agent-state awareness. Neither provides first-class **project sections**, a **teammate harness builder** synced to `.claude/agents/*.md`, or an interactive **tools and skills organizer** backed directly by `~/.claude/` and `<project>/.claude/`.

**Target & outcome.** Runs natively inside any POSIX terminal emulator on macOS (Darwin) and Linux with zero third-party Go module dependencies. A single `muster` binary serves both the persistent Unix-socket daemon and the interactive TUI/CLI client.

## 2. The core constraint

| | Fact | Command | Result |
|---|---|---|---|
| ✅ | Darwin/macOS hosts provide POSIX `/dev/ptmx` + `TIOCPTYGRANT`/`TIOCPTYUNLK`/`TIOCPTYGNAME` ioctls in Go's `syscall` package without cgo or third-party dependencies | `go doc syscall.TIOCPTYGNAME` | `0x40807453` (`[128]byte` slave path buffer) |
| ✅ | Go 1.23 stdlib `syscall.Termios` + `TIOCGETA`/`TIOCSETA`/`TIOCSWINSZ` suffice for raw mode and window resize | `go doc syscall.TIOCSWINSZ` | `0x80087467` |
| ⚠️ | Terminal-native TUI must embed its own VT100/xterm screen state rather than relying on an external compositor | `hack/acceptance/m0.sh` | Clean TUI split panes, scrollback, and alt-screen without external runtime |
| ⚠️ | Standard `claude` CLI flags and lifecycle hooks (`PreToolUse`, `PermissionRequest`, `Notification`, `Stop`, `SessionStart`, `SessionEnd`) allow status tracking without patching the Claude binary | `claude --help` / Claude Code hooks docs | Hook commands receive JSON on stdin and signal `muster daemon` over `$MUSTER_SOCKET` |

**Consequence:** Because `muster` targets zero external dependencies and direct `.claude/` synchronization, it implements its own POSIX PTY wrapper (`internal/pty`), incremental VT100/xterm screen emulator (`internal/vt`), double-buffered ANSI diff canvas (`internal/tui`), and non-destructive JSON/frontmatter editors (`internal/teammates`, `internal/organizer`).

## 3. Review findings and revisions

Initial architecture review against macOS Darwin PTY semantics and `.claude/` configuration safety:

- **Excised ❌ — Destructive overwriting of `.claude/settings.json` or `.claude/agents/*.md` via typed Go structs.** Typed structs drop unknown fields (`permissions`, `env`, custom agent frontmatter). **Revision:** Settings editors parse and mutate `map[string]any` (preserving every unknown key and user hook), and teammate frontmatter preserves `ExtraFrontmatter` untouched.
- **Excised ❌ — Deleting disabled skill folders.** Deleting a skill folder is irreversible. **Revision:** Toggling a skill off moves its directory/symlink atomically (`os.Rename`) to sibling `skills-disabled/<slug>` and moves it back when enabled.
- **Challenged ⚠️ — Parent PTY slave fd lifetime.** Keeping the slave PTY fd open in the daemon prevents `ptmx.Read` from receiving `EOF`/`EIO` when the child exits. **Revision:** Close the slave fd in the daemon immediately after `cmd.Start()`, and treat `syscall.EIO` on master read as clean stream closure.
- **Challenged ⚠️ — DSR (`CSI 6 n`) deadlock risk.** Calling `pty.Write` synchronously inside `vt.Screen.Write` while holding the session mutex can invert lock order if the PTY write buffer is full. **Revision:** Dispatch `onReply` writes outside the screen lock via a bounded helper.

## 4. Architecture

```text
  Terminal Emulator (stdin/stdout raw mode, SGR mouse, SIGWINCH)
         │
         ▼
  cmd/muster (TUI / CLI / hook bridge)
         │  NDJSON over Unix socket ($MUSTER_SOCKET, mode 0600)
         ▼
  internal/daemon (persistent background server)
    ├── internal/config      ──► ~/.config/muster/workspace.json (project sections)
    ├── internal/harness     ──► claude / codex / shell / ~/.config/muster/harnesses/*.json
    ├── internal/teammates   ──► ~/.claude/agents/*.md & <project>/.claude/agents/*.md
    ├── internal/organizer   ──► ~/.claude/ & <project>/.claude/ (skills, .mcp.json, settings)
    └── Session[1..N]
          ├── internal/pty   ──► POSIX /dev/ptmx + child process group
          ├── internal/vt    ──► VT100/xterm 24-bit cell grid + 4000-line scrollback
          └── Status FSM     ◄── `muster hook <Event>` + PTY/OSC heuristic fallback
```

| Component | Responsibility | Package or path |
|---|---|---|
| POSIX PTY & termios | Master/slave allocation, `Setsid`/`Setctty`, `TIOCSWINSZ`, raw terminal state, `KillGroup` | `internal/pty` |
| VT100/xterm emulator | Incremental UTF-8/CSI/OSC/DEC private mode parser, primary+alt grids, scrollback, DSR callbacks | `internal/vt` |
| Workspace config | Project sections (`ID`, `Name`, `RootDir`, `DefaultHarness`, `Collapsed`), atomic persistence | `internal/config` |
| Harness registry | Pluggable CLI flag builder for `claude`, `codex`, `shell`, and custom JSON harness specs | `internal/harness` |
| Teammate manager | Discovery, frontmatter parsing/serialization, creation, deletion for `.claude/agents/*.md` | `internal/teammates` |
| Tools & skills organizer | Discovery, safe skill toggling, MCP discovery + secret redaction, non-destructive hook install | `internal/organizer` |
| Session capture & import | Transcript scanning, external PID correlation, `"I've moved to muster"` banner & safe tab close | `internal/adopt` |
| Wire protocol | NDJSON request/response and coalesced frame-push envelopes | `internal/protocol` |
| Persistent daemon | Session supervision, status FSM, hook ingestion, multi-client broadcast loop | `internal/daemon` |
| Terminal UI | Double-buffered ANSI diff canvas, left project/teammate/organizer sidebar, overlays, mouse/keys | `internal/tui` |
| CLI & hook entrypoint | Subcommands (`attach`, `daemon`, `project`, `spawn`, `teammate`, `organize`, `hook`, `render-preview`) | `cmd/muster` |

## 5. Subsystem designs

Detailed subsystem contracts live in:
- [docs/design/vt-and-pty.md](design/vt-and-pty.md) — PTY lifecycle, process-group cleanup, VT parser state machine, and DSR reply safety.
- [docs/design/claude-sync.md](design/claude-sync.md) — `.claude/` file schemas, frontmatter/JSON preservation guarantees, secret redaction, and hook event state machine.

### Platform constraints

- **Darwin & Linux:** Supported natively via build-tagged PTY/termios files (`pty_darwin.go`, `pty_linux.go`, `termios_darwin.go`, `termios_linux.go`).
- **Terminal requirements:** Any terminal emulator supporting UTF-8, ANSI 24-bit color (or 256-color), alternate screen (`?1049h`/`?1049l`), and SGR mouse (`?1000h`/`?1006h`).

## 6. Repositories

Single standalone Go module repository (`github.com/grassclaw/muster`) with zero external module dependencies (`go.mod` contains only `module` and `go 1.23.0`).

## 7. Build roadmap as slices

- **M0 (current):** Walking skeleton — POSIX PTY, VT100 emulator, workspace project sections, pluggable harnesses, teammate `.claude/agents/` sync, tools/skills/MCP/hooks organizer, persistent daemon, interactive TUI, CLI, and automated `hack/acceptance/m0.sh`.
- **M1 (planned):** Multi-pane viewport splits and `--session-id` / `--resume` recovery across daemon restarts.
- **M2 (planned):** First-class Codex and custom-harness hook adapters plus workspace preset templates.
- **M3 (planned):** Tagged cross-platform binary releases and public documentation site.

## 8. Risks and mitigations

| Risk | Verified how | Mitigation |
|---|---|---|
| Chunked multi-byte UTF-8 or CSI escape sequences split across PTY reads | Unit tests in `internal/vt/vt_test.go` feeding byte-by-byte and arbitrary splits | Stateful incremental parser in `internal/vt/parser.go` buffers incomplete UTF-8 and escape parameters |
| Raw terminal left corrupted on panic or signal | `defer restore()` + `SIGINT`/`SIGTERM` signal trap in `cmd/muster` | Guaranteed restore of `termios`, mouse off, alt-screen off, cursor visible |
| Destructive corruption of user's `.claude/settings.json` | Unit tests in `internal/organizer/organizer_test.go` & `hack/acceptance/m0.sh` | Unknown JSON keys preserved via `map[string]any`; idempotent hook matching; atomic temp+rename writes |
| Race conditions in concurrent PTY I/O, VT writes, and client fanout | `go test -race -count=1 ./...` in `hack/ci.sh` | Session state guarded by `sync.Mutex`; immutable `vt.Frame` snapshots; coalesced tick push |

## 9. Verification

- Local CI gate: `./hack/ci.sh` (`gofmt`, license headers, privacy hygiene, `go vet`, `go build`, `go test -race -count=1 ./...`, race witness check, `go mod tidy`, DCO trailer check).
- M0 end-to-end acceptance gate: `./hack/acceptance/m0.sh` (builds `muster`, boots isolated daemon, adds project sections, tests organizer skill toggle + MCP redaction + idempotent hook install, creates a teammate, spawns a live PTY session, verifies hook-driven `working -> blocked -> done` transitions, sends PTY input, captures rendered output, renders TUI preview, and verifies clean shutdown).

## 10. Prerequisites and decisions

- **Prerequisites:** Go 1.23+ toolchain on Darwin or Linux. `claude` CLI is optional at test/build time (only needed when launching real Claude Code sessions).
- **Settled decisions:**
  - Zero external Go dependencies (stdlib only).
  - Terminal-native TUI + persistent Unix-socket daemon (`0600`).
  - Claude Code first (`--agent`, `--model`, `--append-system-prompt`, `--allowedTools`, `--mcp-config`, hooks), extensible via `HarnessSpec`.
  - Direct non-destructive `.claude/` synchronization.
