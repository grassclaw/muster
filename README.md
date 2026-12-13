<!-- markframe:start -->
<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/hero.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/hero-light.svg"/><img src="./assets/hero.svg" width="100%" alt="muster -- Parallel Claude sessions in one terminal"/></picture>
</p>

<p align="center">
  <a href="#preview"><picture><source media="(prefers-color-scheme: dark)" srcset="./assets/nav-preview.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/nav-preview-light.svg"/><img src="./assets/nav-preview.svg" alt="Preview"/></picture></a>&nbsp;
  <a href="#architecture"><picture><source media="(prefers-color-scheme: dark)" srcset="./assets/nav-architecture.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/nav-architecture-light.svg"/><img src="./assets/nav-architecture.svg" alt="Architecture"/></picture></a>&nbsp;
  <a href="#quick-start"><picture><source media="(prefers-color-scheme: dark)" srcset="./assets/nav-quick-start.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/nav-quick-start-light.svg"/><img src="./assets/nav-quick-start.svg" alt="Quick Start"/></picture></a>&nbsp;
  <a href="#keybindings"><picture><source media="(prefers-color-scheme: dark)" srcset="./assets/nav-keybindings.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/nav-keybindings-light.svg"/><img src="./assets/nav-keybindings.svg" alt="Keybindings"/></picture></a>&nbsp;
  <a href="#documentation"><picture><source media="(prefers-color-scheme: dark)" srcset="./assets/nav-docs.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/nav-docs-light.svg"/><img src="./assets/nav-docs.svg" alt="Docs"/></picture></a>
</p>

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/stats.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/stats-light.svg"/><img src="./assets/stats.svg" width="100%" alt="WORKSPACE TELEMETRY · PURE STDLIB BUILD -- EXTERNAL DEPS: 0, PACKAGES: 12, THEMES: 4, PROTOCOL: v4"/></picture>
</p>

<p align="center">
  <a href="./docs/user/getting-started.md">
    <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/feature.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/feature-light.svg"/><img src="./assets/feature.svg" width="100%" alt="Full session orchestration without leaving your terminal"/></picture>
  </a>
</p>

<p align="center">
  <a href="./docs/DESIGN.md"><picture><source media="(prefers-color-scheme: dark)" srcset="./assets/card-design.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/card-design-light.svg"/><img src="./assets/card-design.svg" width="48.8%" alt="docs/DESIGN.md"/></picture></a>&nbsp;
  <a href="./docs/user/keybindings.md"><picture><source media="(prefers-color-scheme: dark)" srcset="./assets/card-keybindings.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/card-keybindings-light.svg"/><img src="./assets/card-keybindings.svg" width="48.8%" alt="Keybindings &amp; Workflows"/></picture></a>
</p>

---
<!-- markframe:end -->

<!-- markframe:block:sec-preview:start -->
<a id="preview"></a>
<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/section-sec-preview.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/section-sec-preview-light.svg"/><img src="./assets/section-sec-preview.svg" width="100%" alt="01 -- Terminal UI Preview"/></picture>
</p>
<!-- markframe:block:sec-preview:end -->

<p align="center">
  <img src="docs/assets/muster-preview.svg" width="100%" alt="muster TUI preview showing Obsidian theme, collapsible project sidebar, animated status signals, and Command Palette"/>
</p>

- **Collapsible Project Sections & Drag-to-Organize**: Group sessions by project in the left sidebar (`▾ project (N)`), drag any session row onto another project (or press `Ctrl-B ,` / `muster rename`), resize the sidebar by dragging the `│` divider or pressing `Ctrl-B <` / `>`, and jump directly to session `#1`–`#9` with `Ctrl-B 1`–`9`.
- **Live Session Signals & Animated Status Pills**: Track `working` / busy (`⠋` spinner), `blocked` / needs response (`!`, jumpable with `Ctrl-B !`), `done` / completed (`✓`), `idle` (`○`), and `exited` (`×`) driven by Claude Code lifecycle hooks (`PreToolUse`, `PostToolUse`, `PermissionRequest`, `Notification`, `Stop`, `SessionStart`, `SessionEnd`) plus PTY/OSC fallback.
- **Capture, Search & Import Existing Sessions (`Ctrl-B /` or `Ctrl-B i`)**: Search across active `muster` sessions, live external Claude tabs, and past `~/.claude/projects/` transcripts; migrate live sessions into `muster` (`--resume <uuid>`) while showing `"I've moved to muster"` or closing the old tab without losing state.
- **Transcript Scrollback, Drag-to-Copy & Sticky `/rename`**: Seeds conversation history on `--resume`, scrolls through VT scrollback and `.jsonl` history (`Shift+PgUp/PgDn`, wheel, `Ctrl-B [`), auto-copies pane drag selections (`pbcopy` + OSC 52), supports bracketed paste (`?2004h`, `Ctrl-B v`), and persists Claude `/rename` custom titles.
- **Command Palette & 4 Color Themes (`Ctrl-B k` / `Ctrl-B c`)**: Fuzzy-search every action, theme, and session from `Ctrl-B k`, and inspect/toggle `.claude/agents/*.md` teammates (`◈`), skills, MCP servers, and hooks via `Ctrl-B t` / `Ctrl-B o`.

<!-- markframe:block:sec-architecture:start -->
<a id="architecture"></a>
<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/section-sec-architecture.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/section-sec-architecture-light.svg"/><img src="./assets/section-sec-architecture.svg" width="100%" alt="02 -- Zero-Dependency Architecture"/></picture>
</p>
<!-- markframe:block:sec-architecture:end -->

<!-- markframe:block:arch-flow:start -->
<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/diagram-arch-flow.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/diagram-arch-flow-light.svg"/><img src="./assets/diagram-arch-flow.svg" width="100%" alt="SESSION &amp; HOOK DATA FLOW -- HARNESS → VT ENGINE → DAEMON → TUI / CLI"/></picture>
</p>
<!-- markframe:block:arch-flow:end -->

`muster` isolates interactive agent processes from terminal disconnects: child PTYs stay alive inside the background Unix-socket daemon (`daemon.sock`), while the double-buffered TUI client attaches over streaming NDJSON frames (`OpSubscribe` / `OpSnapshot`).

<!-- markframe:block:concept-note:start -->
<p align="center">
  <a href="./docs/user/limitations.md">
    <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/callout-concept-note.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/callout-concept-note-light.svg"/><img src="./assets/callout-concept-note.svg" width="100%" alt="NOTE: Experimental pure-Go TUI concept"/></picture>
  </a>
</p>
<!-- markframe:block:concept-note:end -->

<!-- markframe:block:sec-quickstart:start -->
<a id="quick-start"></a>
<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/section-sec-quickstart.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/section-sec-quickstart-light.svg"/><img src="./assets/section-sec-quickstart.svg" width="100%" alt="03 -- Quick Start &amp; Setup"/></picture>
</p>
<!-- markframe:block:sec-quickstart:end -->

<!-- markframe:block:quickstart-cli:start -->
<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/code-quickstart-cli.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/code-quickstart-cli-light.svg"/><img src="./assets/code-quickstart-cli.svg" width="100%" alt="SESSION 1 — BUILD FROM SOURCE, INSTALL HOOKS + /MUSTER SKILL, AND LAUNCH"/></picture>
</p>

<details>
<summary>Copy runnable commands</summary>

```bash
git clone https://github.com/grassclaw/muster && cd muster
go build -o muster ./cmd/muster
./muster setup
muster
```

</details>
<!-- markframe:block:quickstart-cli:end -->

Or drive workspaces directly from the CLI or scripts:

```sh
muster project add api --dir /path/to/repo --harness claude
muster teammate create --name reviewer --scope project --project-dir /path/to/repo --harness claude --model sonnet --description "Code review specialist"
muster spawn --project api --teammate reviewer --label review-pr
muster rename s-1 --label api-auth --project api
muster ls
muster attach
```

See [docs/user/getting-started.md](docs/user/getting-started.md) for the full walkthrough.

<!-- markframe:block:sec-keybindings:start -->
<a id="keybindings"></a>
<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/section-sec-keybindings.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/section-sec-keybindings-light.svg"/><img src="./assets/section-sec-keybindings.svg" width="100%" alt="04 -- Themes &amp; Keybindings"/></picture>
</p>
<!-- markframe:block:sec-keybindings:end -->

<!-- markframe:block:themes-table:start -->
<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/table-themes-table.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/table-themes-table-light.svg"/><img src="./assets/table-themes-table.svg" width="100%" alt="TABLE 1 — PERSISTED 24-BIT COLOR THEMES (CYCLE WITH CTRL-B C OR --THEME)"/></picture>
</p>

<details>
<summary>Copy as Markdown</summary>

| Theme | Surface | Accents | Mode |
| :--- | :--- | :--- | ---: |
| `obsidian` | Deep ink-slate (#0d1118) | `Sky · Emerald · Violet` | dark (default) |
| `amber` | Warm espresso (#14110e) | `Amber-Gold · Sage · Coral` | dark warm |
| `nord` | Polar night (#242933) | `Frost · Aurora · Yellow` | dark cool |
| `paper` | Crisp daylight (#f4f6f9) | `Ocean · Forest · Crimson` | light |

<sub>TABLE 1 — PERSISTED 24-BIT COLOR THEMES (CYCLE WITH CTRL-B C OR --THEME)</sub>

</details>
<!-- markframe:block:themes-table:end -->

### Keybindings (`Ctrl-B` or `Ctrl-Space` prefix)

| Keys | Action |
|---|---|
| `Ctrl-B k` | Open **Command Palette** (fuzzy filter actions, themes, sessions) |
| `Ctrl-B c` | Cycle persistent color theme (**Obsidian**, **Amber**, **Nord**, **Paper**) |
| `Ctrl-B 1`–`9` | Jump directly to session `#1`–`#9` in sidebar order |
| `Ctrl-B /` / `Ctrl-B i` | Search all active & past sessions / open Capture & Import overlay |
| `Ctrl-B !` | Jump straight to the next `blocked` session needing a response |
| `Ctrl-B s` / `Ctrl-B z` | Focus or collapse/expand the left sidebar |
| `Ctrl-B <` / `Ctrl-B >` | Shrink or widen the left sidebar (or drag the `│` border) |
| `Ctrl-B ,` | Rename focused/selected session or move it to another project |
| `Ctrl-B p` / `Ctrl-B n` | Create a new project section / spawn a new session |
| `Ctrl-B t` / `Ctrl-B o` | Open **Teammates Manager** / **Tools & Skills Organizer** |
| `Ctrl-B [` / `Shift+PgUp`/`Dn` | Scrollback mode & transcript history navigation |
| `Ctrl-B y` / `Ctrl-B v` / `Ctrl-B m` | Copy pane/selection · paste clipboard · toggle mouse capture (`Cmd-C`) |
| `Ctrl-B r` / `Ctrl-B x` | Respawn an exited session / kill the active session |
| `Ctrl-B d` | Detach TUI (sessions keep running in the daemon) |
| `Ctrl-B Ctrl-B` / `Ctrl-B ?` | Send literal `Ctrl-B` to PTY / open keybinding help overlay |

Full reference: [docs/user/keybindings.md](docs/user/keybindings.md).

<!-- markframe:block:sec-docs:start -->
<a id="documentation"></a>
<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="./assets/section-sec-docs.svg"/><source media="(prefers-color-scheme: light)" srcset="./assets/section-sec-docs-light.svg"/><img src="./assets/section-sec-docs.svg" width="100%" alt="05 -- Subcommands &amp; Documentation"/></picture>
</p>
<!-- markframe:block:sec-docs:end -->

| Command | What it does |
|---|---|
| `muster` / `muster attach` | Ensure the background daemon is running and attach the interactive TUI |
| `muster daemon [stop\|restart]` | Run, stop, or cleanly restart the Unix-socket session daemon |
| `muster ls [--json]` | List project sections and live session statuses |
| `muster project add \| ls \| rm` | Manage project sections in workspace config |
| `muster spawn` | Start a new PTY session (with optional teammate, harness, or command) |
| `muster send` / `muster capture` / `muster kill` | Send input to, capture rendered text from, or terminate a session |
| `muster rename <id>` (`mv`) | Rename a live session or move it between project sections |
| `muster teammate ls \| create` | Discover or create specialized agent markdown definitions in `.claude/agents/` |
| `muster organize ls \| toggle-skill \| toggle-mcp \| create-skill \| install-hooks \| uninstall-hooks` | Inspect and toggle Claude Code skills, MCP servers, and lifecycle hooks |
| `muster import ls \| run` | Discover, search, and capture/migrate external live or past Claude sessions |
| `muster setup [--bin-dir DIR]` | Install `muster` on `PATH`, `/muster` global Claude skill, and global hooks |
| `muster hook <EventName>` | Fast hook bridge invoked by Claude Code `settings.json` hooks |
| `muster render-preview [--theme NAME]` | Render a deterministic TUI snapshot frame for inspection |
| `muster version` | Print version and build metadata |

- User documentation: [docs/user/README.md](docs/user/README.md) · Design: [docs/DESIGN.md](docs/DESIGN.md) · Roadmap: [ROADMAP.md](ROADMAP.md) · Phase ledger: [docs/PHASES.md](docs/PHASES.md)
- Contributing & CI gate (`./hack/ci.sh`): [CONTRIBUTING.md](CONTRIBUTING.md) · Governance & security: [GOVERNANCE.md](GOVERNANCE.md), [MAINTAINERS.md](MAINTAINERS.md), [SECURITY.md](SECURITY.md)

<p align="center">
  <sub>Built with <a href="https://github.com/grassclaw/markframe">markframe</a> · Apache-2.0</sub>
</p>
