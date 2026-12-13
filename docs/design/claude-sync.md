# Subsystem Design: `.claude/` Sync, Teammates, and Hook FSM

## 1. Teammates (`.claude/agents/*.md`)

`internal/teammates` discovers markdown files under `<home>/.claude/agents/*.md` and `<project>/.claude/agents/*.md`. Project teammates shadow global teammates of the same slug in active-project launch pickers while both remain visible in the Teammates Manager.

Supported frontmatter fields:
- `name` (validated slug: `[a-zA-Z0-9_-]+`, rejecting `/` and `..`)
- `description`
- `harness` (optional muster extension; defaults to `"claude"`)
- `model`
- `permissionMode`
- `tools` (parsed from YAML list or Claude Code comma-separated string)
- `disallowedTools`
- `skills` (YAML list or comma-separated)
- Unknown keys are preserved verbatim in `ExtraFrontmatter` and re-emitted on save.

## 2. Tools & Skills Organizer (`internal/organizer`)

- **Skills:** Scans `<base>/skills/<slug>/SKILL.md`, `<base>/skills-disabled/<slug>/SKILL.md`, and `<base>/commands/*.md` for both global (`~/.claude/`) and project (`<project>/.claude/`) scopes. Toggling renames `<base>/skills/<slug>` <-> `<base>/skills-disabled/<slug>` atomically (`os.Rename`), refusing collisions rather than overwriting.
- **MCP Servers:** Reads `<project>/.mcp.json`, `<home>/.claude.json`, `<home>/.claude/settings.json`, and `<project>/.claude/settings.local.json`. Environment values are replaced with `"••••••••"` before leaving `internal/organizer`. Toggling updates `disabledMcpjsonServers` / `enabledMcpjsonServers` inside `<project>/.claude/settings.local.json` while preserving all other JSON keys.
- **Hooks:** `InstallHooks` writes `muster hook <Event>` entries for `SessionStart`, `UserPromptSubmit`, `PreToolUse`, `PermissionRequest`, `Notification`, `Stop`, and `SessionEnd` into `settings.json` idempotently using `map[string]any`, leaving existing user hooks untouched. `UninstallHooks` removes only handlers invoking `muster hook `.

## 3. Session Status FSM (`internal/daemon`)

```text
  SessionStart / SessionEnd ──► idle
  UserPromptSubmit / PreToolUse ──► working (tool_name)
  PermissionRequest / Notification(permission_prompt|elicitation_dialog) ──► blocked
  Stop ──► done
  PTY output burst (when not hook-blocked) ──► working ──(3s silence)──► idle
  Child process exit ──► exited (ExitCode)
```

## 4. Session Capture, External Correlation, and Tab Handoff (`internal/adopt`)

- **Transcript discovery (`ScanTranscripts`):** Reads `<home>/.claude/projects/*/{sessions-index.json,*.jsonl}` (sniffs headers without loading full transcripts) to surface recent resumable sessions with CWD, summary, git branch, and timestamp.
- **Live external correlation (`Discover`):** Enumerates active `claude` processes (`ps` + `lsof` CWD) excluding PIDs/sessions already managed by `muster`, and correlates PIDs to `sessionId` via:
  1. `<configDir>/external-sessions/<pid>.json` written fail-open by `muster hook` (`exact`).
  2. Explicit `--resume` / `--session-id` argv flags (`exact`).
  3. `<home>/.claude/sessions/<pid>.json` metadata (`exact` / CWD narrowing).
  4. Single-process vs multi-process CWD transcript matching (`high` / `ambiguous`).
- **Safe migration (`OpSessionImport`):**
  1. Refuses to stop a live session if no resumable `session_id` is resolved (unless an explicit `--cmd` override is given).
  2. Resolves or auto-creates the target project section.
  3. Gracefully stops the external `claude` PID (`SIGINT` -> `SIGTERM`) so its `.jsonl` transcript flushes cleanly.
  4. Resumes the session in `muster` (`--resume <uuid>`) with runtime hook settings (`--settings <configDir>/runtime-hooks.json`) so busy/blocked/done signals fire immediately.
  5. Writes the `"I've moved to muster"` banner + OSC tab title to the old TTY (`banner`), and in `close` mode closes the original tab (`tmux kill-pane`, targeted `iTerm2`/`Terminal` AppleScript, or safe `SIGHUP`/`SIGTERM` on verified idle parent shells not in `muster`'s ancestor chain).
