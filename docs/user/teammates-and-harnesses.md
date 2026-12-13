# Teammates & Harnesses

## Teammates (`.claude/agents/*.md`)

Teammates are specialized agent definitions stored in Claude Code's native markdown format:

- Global teammates: `~/.claude/agents/<name>.md`
- Project teammates: `<project>/.claude/agents/<name>.md`

When both scopes define the same teammate name, the project-level definition shadows the global one inside that project while both remain visible in the Teammates Manager (`Ctrl-B t`). Unknown YAML frontmatter keys are preserved untouched when `muster` edits or assigns skills to a teammate.

### Launching a teammate

Press `Ctrl-B t` to browse teammates, inspect their model, tools, skills, and system prompt, create a new teammate (`c`), or press `Enter` to spawn a session with that teammate in the active project.

From the CLI:

```sh
muster teammate create \
  --name security-reviewer \
  --scope project \
  --project-dir /path/to/repo \
  --harness claude \
  --model sonnet \
  --description "Reviews auth and input validation" \
  --skills api-lint

muster spawn --project my-api --teammate security-reviewer --label sec-review
```

## Pluggable Harnesses (`~/.config/muster/harnesses/*.json`)

Built-in harnesses:
- `claude` — passes `--agent`, `--model`, `--append-system-prompt`, `--allowedTools`, `--mcp-config`, `--resume`, `--session-id`, with native lifecycle hook support.
- `codex` — passes `--model`.
- `shell` — opens `$SHELL` (fallback `/bin/sh`).

You can register custom CLI harnesses by placing a `.json` file in `~/.config/muster/harnesses/<name>.json` matching `HarnessSpec` (`name`, `display_name`, `binary`, `default_args`, `agent_flag`, `model_flag`, `system_prompt_flag`, `env`, `supports_hooks`).
