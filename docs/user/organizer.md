# Tools & Skills Organizer

Open the Organizer inside the TUI with `Ctrl-B o`, or use `muster organize ...` from the CLI.

## Tabs & operations

1. **Skills (`1`)**
   - Discovers `~/.claude/skills/`, `~/.claude/skills-disabled/`, `~/.claude/commands/`, and `<project>/.claude/{skills,skills-disabled,commands}/`.
   - Press `Space` to enable or disable a skill non-destructively (moves between `skills/<slug>` and `skills-disabled/<slug>` via atomic `os.Rename`).
   - Press `c` to create a new skill scaffold (`SKILL.md`).
   - Press `a` to assign or unassign a skill in a teammate's `.claude/agents/<name>.md` `skills:` list.
2. **MCP Tools (`2`)**
   - Discovers servers from `<project>/.mcp.json`, `~/.claude.json`, `~/.claude/settings.json`, and `<project>/.claude/settings.local.json`.
   - Secret environment values (`env`) are always redacted (`••••••••`) in previews and JSON output.
   - Press `Space` to toggle project `.mcp.json` servers via `disabledMcpjsonServers` / `enabledMcpjsonServers` in `<project>/.claude/settings.local.json`, preserving all other settings.
3. **Hooks (`3`)**
   - Inspects configured Claude Code hooks (`SessionStart`, `UserPromptSubmit`, `PreToolUse`, `PermissionRequest`, `Notification`, `Stop`, `SessionEnd`).
   - Press `h` to install or uninstall `muster hook <Event>` entries idempotently without removing existing user hooks.
