# Limitations (M0)

1. **Single right-hand terminal viewport:** M0 shows one focused session at a time in the right pane; horizontal/vertical split panes inside the viewport are planned for M1.
2. **Process persistence scope:** Sessions survive TUI detaches and reconnects as long as `muster daemon` stays running. If the daemon itself exits or the host reboots, child PTY processes exit; automatic `--resume` recovery is planned for M1.
3. **Hook status precision:** Spawned and resumed `claude` sessions receive runtime hooks via `--settings <configDir>/runtime-hooks.json` so live `busy` / `needs response` / `completed` signals work automatically; external tabs require `muster setup` (or `muster organize install-hooks --scope global`) for exact PID-to-UUID hook tracking.
4. **Origin tab closing (`--mode close`):** `tmux` panes and `iTerm2`/`Terminal.app` tabs close via their native APIs; Ghostty, WezTerm, Kitty, and Alacritty tabs close via `SIGHUP`/`SIGTERM` to the idle parent shell **only** when zero other child processes remain and the shell is not an ancestor of `muster` itself (otherwise the tab stays open displaying the `"I've moved to muster"` banner).
5. **Cross-platform PTY support:** Implemented for Darwin (macOS) and Linux POSIX PTYs; Windows ConPTY is not supported in M0.
6. **Local-only release state:** M0 runs from source (`go build ./cmd/muster`); prebuilt release tarballs and checksums are planned for M3.
