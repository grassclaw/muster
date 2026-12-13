# Getting Started

## Prerequisites

- Go 1.23 or newer (macOS Darwin or Linux)
- A terminal emulator with UTF-8 and truecolor support (Ghostty, iTerm2, Kitty, Terminal.app, or SSH)
- `claude` CLI on `PATH` for Claude Code sessions (or `codex` / any shell command)

## Build

```sh
git clone https://github.com/grassclaw/muster
cd muster
go build -o muster ./cmd/muster
```

Optionally install `muster` globally on your `PATH`, wire the **`/muster`** Claude Code skill (so `/muster` works from anywhere), and install global lifecycle hooks in one step:

```sh
./muster setup
```

## First session walkthrough

1. Add a project section (or let `muster import` auto-create one from an existing session):

```sh
muster project add my-api --dir /path/to/my-api --harness claude
```

2. Capture & import existing live Claude tabs or past transcripts:

```sh
muster import ls
muster import run --pid <PID> --mode banner   # or --mode close to close the old tab
```

3. Launch the interactive multiplexer:

```sh
muster
```

4. Inside `muster`:
   - Press `Ctrl-B k` for the **Command Palette**, `Ctrl-B c` to switch color themes (**Obsidian**, **Amber**, **Nord**, **Paper**), or `Ctrl-B 1`–`9` to jump between sessions.
   - Press `Ctrl-B /` to search all active & past sessions, `Ctrl-B i` to capture & import sessions, `Ctrl-B n` to spawn a session, `Ctrl-B t` to inspect or create `◈` teammates, `Ctrl-B o` to open the Tools & Skills Organizer, and `Ctrl-B !` whenever any session needs a response.
   - Drag session rows onto projects or press `Ctrl-B ,` to rename/move; drag the `│` border to resize the sidebar; highlight output in the pane to auto-copy.
5. Press `Ctrl-B d` to detach while leaving all sessions running in the background daemon. Reattach anytime with `muster` (or `muster attach`).
