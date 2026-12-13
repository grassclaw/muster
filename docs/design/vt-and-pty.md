# Subsystem Design: PTY Lifecycle & VT100/xterm Emulator

## 1. PTY Allocation and Process Lifecycle (`internal/pty`)

### Darwin (`/dev/ptmx` + `ioctl`)
1. Open `/dev/ptmx` with `syscall.O_RDWR | syscall.O_CLOEXEC`.
2. Call `syscall.TIOCPTYGRANT`, `syscall.TIOCPTYUNLK`, and `syscall.TIOCPTYGNAME` with an exact `[128]byte` buffer to retrieve the slave `/dev/ttysNNN` path.
3. Open the slave path with `O_RDWR | O_NOCTTY | O_CLOEXEC`.
4. Apply initial window size (`TIOCSWINSZ`).
5. Start child with `SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}` and `Stdin/Stdout/Stderr` bound to the slave file.
6. Close the slave file handle in the parent immediately after `cmd.Start()`.

### Linux (`/dev/ptmx` + `devpts`)
1. Open `/dev/ptmx` with `O_RDWR | O_CLOEXEC`.
2. Unlock via `TIOCSPTLCK` (`0`) and query slave index via `TIOCGPTN` -> `/dev/pts/<n>`.
3. Open slave, set `TIOCSWINSZ`, start child with `Setsid: true, Setctty: true, Ctty: 0`, and close slave handle in parent.

### Termination
`KillGroup(pid)` signals `-pid` with `SIGTERM`, polls `syscall.Kill(-pid, 0)` up to 300ms, and escalates to `SIGKILL` on `-pid` if the group remains alive.

## 2. Incremental VT100/xterm Screen (`internal/vt`)

- **Grid model:** Primary screen and alternate screen (`?47h`, `?1047h`, `?1049h`), each storing `[rows][cols]Cell` (`Rune`, `Width`, `Style`).
- **Scrollback:** Ring buffer up to 4,000 lines when scrolling off the top of the primary grid (when top margin is row 0).
- **Incremental parser:** Handles multi-byte UTF-8 runes and CSI/OSC/ESC sequences split arbitrarily across `Read()` chunks without dropping bytes.
- **Supported CSI/SGR:** Cursor addressing (`A`-`H`, `f`, `d`, `s`, `u`), erase (`J`, `K`, `X`), line/char insert-delete (`L`, `M`, `@`, `P`), scroll regions (`r`, `S`, `T`), SGR attributes (bold/dim/italic/underline/blink/inverse/hidden/strike), 16-color, 256-color, and 24-bit RGB (`38;2;r;g;b` and colon form `38:2::r:g:b`), DEC private modes (`?1`, `?7`, `?25`, `?1000..1006`, `?1049`, `?2004`, `?2026`).
- **Callbacks:** `onReply` emits DSR (`CSI 6 n` -> `ESC [ row ; col R`, `CSI 5 n` -> `ESC [ 0 n`) and DA1 (`ESC [ ? 1 ; 2 c`) asynchronously to avoid mutex inversion with PTY writes. `onNotify` captures OSC 9 / OSC 777 alerts for status transitions.
