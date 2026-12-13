# Security Policy

## Reporting a vulnerability

**Please do not report security vulnerabilities through public GitHub issues.**

Report privately via:

1. **GitHub Private Security Advisories** — open the repository's **Security** tab
   and choose **Report a vulnerability**.
2. **Direct contact** — message the maintainer **[@grassclaw](https://github.com/grassclaw)**
   on GitHub.

## Local threat model

muster runs a persistent Unix-socket daemon (`daemon.sock`) that spawns PTY
child processes as the invoking user and reads/writes `.claude/` configuration
files:

- **Unix socket permissions:** The daemon creates its socket directory with
  mode `0700` and socket file with mode `0600` so only the owning user can
  attach, send PTY input, or emit hook events.
- **Atomic configuration edits:** Changes to `.claude/settings.json`,
  `.claude/settings.local.json`, `.claude/agents/*.md`, and workspace files are
  written to a same-directory temporary file and renamed atomically, preserving
  unknown JSON keys and YAML frontmatter fields.
- **Secret redaction in MCP inventory:** Environment values read from `.mcp.json`
  and `~/.claude.json` are redacted (`••••••••`) in `Inventory` outputs, CLI
  JSON, and the Organizer preview pane.
- **Path traversal containment:** Teammate and skill slugs are validated so
  neither reads nor writes escape `.claude/agents/`, `.claude/skills/`, or
  `.claude/skills-disabled/`.

## Supported versions

Report against `main`. A supported-versions policy will be published with the
first tagged release.
