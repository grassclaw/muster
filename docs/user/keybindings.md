# Keybindings & Navigation

All multiplexer commands use either `Ctrl-B` (`0x02`) or `Ctrl-Space` as the prefix key. Press the prefix then the command key; the bottom status bar highlights active prefix options. On the empty welcome screen (when no session is focused), single keys work directly without a prefix.

## Global prefix commands

| Key | Action |
|---|---|
| `Ctrl-B k` | Open the **Command Palette** (fuzzy filter commands, themes, and sessions) |
| `Ctrl-B c` | Cycle persistent color theme (**Obsidian**, **Amber**, **Nord**, **Paper**) |
| `Ctrl-B 1`–`9` | Jump immediately to session `#1`–`#9` in sidebar order |
| `Ctrl-B /` | Open unified **Search & Import** palette across active, live, and past sessions |
| `Ctrl-B i` | Open **Capture & Import** overlay (`banner`, `close`, or `copy` handoff) |
| `Ctrl-B !` | Jump immediately to the next `blocked` session needing a response |
| `Ctrl-B s` | Toggle focus between the left sidebar and the active terminal PTY |
| `Ctrl-B z` | Collapse or expand the left sidebar |
| `Ctrl-B <` / `Ctrl-B >` | Narrow or widen the left sidebar by 4 columns (persisted) |
| `Ctrl-B ,` | Rename focused/selected session or move it between projects |
| `Ctrl-B p` | Open the **New Project Section** modal |
| `Ctrl-B n` | Open the **Spawn Session** modal |
| `Ctrl-B t` | Open the **Teammates Manager** overlay |
| `Ctrl-B o` | Open the **Tools & Skills Organizer** overlay |
| `Ctrl-B [` | Enter **Scrollback Mode** (`j`/`k`, `Up`/`Down`, `PgUp`/`PgDn`, `g`/`G`, `q`/`Esc`) |
| `Shift+PgUp` / `Shift+PgDn` | Scroll terminal output & seeded transcript history directly from terminal mode |
| `Ctrl-B y` / `Ctrl-B v` | Copy highlighted selection (or full pane) / paste clipboard into PTY or open modal |
| `Ctrl-B m` | Toggle mouse capture off/on when you want native terminal selection / `Cmd-C` |
| `Ctrl-B r` | Respawn the selected exited session |
| `Ctrl-B x` | Kill the selected session |
| `Ctrl-B d` | Detach the TUI client (daemon and PTY sessions stay running) |
| `Ctrl-B Ctrl-B` | Forward a literal `Ctrl-B` byte to the focused PTY |
| `Ctrl-B ?` | Toggle the help overlay |

## Sidebar mode (`Ctrl-B s`)

- `j` / `Down`, `k` / `Up`: move across project headers, sessions, and sidebar shortcuts
- `Enter` / `Space`: collapse or expand a project section, focus a session, or open Teammates/Organizer
- `e`: rename or move the highlighted session
- `c`: cycle color theme
- `:`: open the Command Palette
- `<` / `>`: adjust sidebar width
- `Tab`: return focus directly to the active terminal pane

## Mouse

- **Left-click** in the sidebar: select a session, toggle a project header, or open Teammates / Organizer.
- **Click & drag a session row** onto another project header in the sidebar: move that session to the target project immediately.
- **Drag the `│` divider**: resize and persist the left sidebar width.
- **Click & drag inside the terminal pane**: highlight text and auto-copy selection (`pbcopy` + OSC 52).
- **Scroll wheel** over the terminal pane: scroll through live scrollback and `.jsonl` conversation history.
