/*
Copyright 2026 The muster Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package tui

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/grassclaw/muster/internal/vt"
)

// Canvas is a double-buffered 2D terminal cell surface emitting minimal ANSI diffs.
type Canvas struct {
	rows, cols    int
	curr          [][]vt.Cell
	prev          [][]vt.Cell
	forceRedraw   bool
	trueColor     bool
	cursorX       int
	cursorY       int
	cursorVisible bool
}

// NewCanvas allocates a Canvas of rows x cols (24-bit truecolor enabled by default).
func NewCanvas(rows, cols int) *Canvas {
	if rows < 1 {
		rows = 1
	}
	if cols < 1 {
		cols = 1
	}
	c := &Canvas{
		rows:        rows,
		cols:        cols,
		curr:        makeCanvasGrid(rows, cols),
		prev:        makeCanvasGrid(rows, cols),
		forceRedraw: true,
		trueColor:   true,
	}
	return c
}

// SetTrueColor toggles 24-bit SGR output vs xterm-256 quantized color fallback.
func (c *Canvas) SetTrueColor(enabled bool) {
	if c.trueColor != enabled {
		c.trueColor = enabled
		c.forceRedraw = true
	}
}

// SupportsTrueColor detects whether the outer terminal emulator supports 24-bit SGR colors.
func SupportsTrueColor() bool {
	ct := strings.ToLower(strings.TrimSpace(os.Getenv("COLORTERM")))
	if strings.Contains(ct, "truecolor") || strings.Contains(ct, "24bit") {
		return true
	}
	tp := strings.ToLower(strings.TrimSpace(os.Getenv("TERM_PROGRAM")))
	switch tp {
	case "ghostty", "iterm.app", "wezterm", "vscode", "cursor", "kitty", "alacritty", "warpterminal", "rio", "hyper":
		return true
	case "apple_terminal":
		return false
	}
	term := strings.ToLower(strings.TrimSpace(os.Getenv("TERM")))
	return strings.Contains(term, "-direct") ||
		strings.Contains(term, "kitty") ||
		strings.Contains(term, "alacritty") ||
		strings.Contains(term, "ghostty") ||
		strings.Contains(term, "wezterm")
}

// Resize reallocates the canvas when terminal dimensions change.
func (c *Canvas) Resize(rows, cols int) {
	if rows < 1 {
		rows = 1
	}
	if cols < 1 {
		cols = 1
	}
	if c.rows == rows && c.cols == cols {
		return
	}
	c.rows = rows
	c.cols = cols
	c.curr = makeCanvasGrid(rows, cols)
	c.prev = makeCanvasGrid(rows, cols)
	c.forceRedraw = true
}

// Clear resets all cells in the back buffer to spaces with style.
func (c *Canvas) Clear(style vt.Style) {
	c.FillRect(0, 0, c.cols, c.rows, style)
}

// SetCursor configures the hardware cursor target after Flush.
func (c *Canvas) SetCursor(x, y int, visible bool) {
	c.cursorX = x
	c.cursorY = y
	c.cursorVisible = visible
}

// SetCell sets one cell if inside bounds.
func (c *Canvas) SetCell(x, y int, cell vt.Cell) {
	if y < 0 || y >= c.rows || x < 0 || x >= c.cols {
		return
	}
	if cell.Rune == 0 && cell.Width != 0 {
		cell.Rune = ' '
		cell.Width = 1
	}
	c.curr[y][x] = cell
}

// InvertCell toggles reverse-video styling on one cell inside bounds.
func (c *Canvas) InvertCell(x, y int) {
	if y < 0 || y >= c.rows || x < 0 || x >= c.cols {
		return
	}
	c.curr[y][x].Style.Attr ^= vt.AttrInverse
}

// FillRect fills a rectangle with blank cells carrying style.
func (c *Canvas) FillRect(x, y, w, h int, style vt.Style) {
	blank := vt.Cell{Rune: ' ', Width: 1, Style: style}
	for r := y; r < y+h; r++ {
		if r < 0 || r >= c.rows {
			continue
		}
		for col := x; col < x+w; col++ {
			if col < 0 || col >= c.cols {
				continue
			}
			c.curr[r][col] = blank
		}
	}
}

// DrawText renders text clipped cleanly to maxW columns starting at (x, y).
func (c *Canvas) DrawText(x, y, maxW int, text string, style vt.Style) {
	if y < 0 || y >= c.rows || maxW <= 0 {
		return
	}
	col := x
	limit := x + maxW
	if limit > c.cols {
		limit = c.cols
	}
	for _, r := range text {
		if col >= limit {
			break
		}
		w := vt.RuneWidth(r)
		if w == 0 {
			continue
		}
		if w == 2 && col+1 >= limit {
			break
		}
		if col >= 0 {
			c.curr[y][col] = vt.Cell{Rune: r, Width: uint8(w), Style: style}
			if w == 2 && col+1 < c.cols {
				c.curr[y][col+1] = vt.Cell{Rune: 0, Width: 0, Style: style}
			}
		}
		col += w
	}
}

// DrawBox renders a rounded single-line Unicode border box with an optional title.
func (c *Canvas) DrawBox(x, y, w, h int, title string, borderStyle, titleStyle, fillStyle vt.Style) {
	if w < 2 || h < 2 {
		return
	}
	c.FillRect(x, y, w, h, fillStyle)
	c.SetCell(x, y, vt.Cell{Rune: '╭', Width: 1, Style: borderStyle})
	c.SetCell(x+w-1, y, vt.Cell{Rune: '╮', Width: 1, Style: borderStyle})
	c.SetCell(x, y+h-1, vt.Cell{Rune: '╰', Width: 1, Style: borderStyle})
	c.SetCell(x+w-1, y+h-1, vt.Cell{Rune: '╯', Width: 1, Style: borderStyle})

	for col := x + 1; col < x+w-1; col++ {
		c.SetCell(col, y, vt.Cell{Rune: '─', Width: 1, Style: borderStyle})
		c.SetCell(col, y+h-1, vt.Cell{Rune: '─', Width: 1, Style: borderStyle})
	}
	for row := y + 1; row < y+h-1; row++ {
		c.SetCell(x, row, vt.Cell{Rune: '│', Width: 1, Style: borderStyle})
		c.SetCell(x+w-1, row, vt.Cell{Rune: '│', Width: 1, Style: borderStyle})
	}
	if title != "" && w > 4 {
		c.DrawText(x+2, y, w-4, " "+TruncateEllipsis(title, w-6)+" ", titleStyle)
	}
}

// DrawShadow renders a subtle 1-cell drop shadow along the right and bottom edges of a box.
func (c *Canvas) DrawShadow(x, y, w, h int, style vt.Style) {
	if w < 2 || h < 2 {
		return
	}
	c.FillRect(x+w, y+1, 1, h, style)
	c.FillRect(x+1, y+h, w, 1, style)
}

// DimBackdrop tones down existing canvas cells before drawing a floating modal.
func (c *Canvas) DimBackdrop(fg, bg vt.Color) {
	for r := 0; r < c.rows; r++ {
		for col := 0; col < c.cols; col++ {
			cell := &c.curr[r][col]
			cell.Style.Attr |= vt.AttrDim
			cell.Style.FG = fg
			cell.Style.BG = bg
		}
	}
}

// DrawKeyHints renders [key] label pairs separated by middle dots up to maxW columns.
func (c *Canvas) DrawKeyHints(x, y, maxW int, keySt, labelSt, sepSt vt.Style, pairs [][2]string) int {
	if y < 0 || y >= c.rows || maxW <= 0 {
		return 0
	}
	cur := x
	limit := x + maxW
	for i, pair := range pairs {
		keyPart := " " + pair[0] + " "
		labelPart := " " + pair[1]
		need := textDisplayWidth(keyPart) + textDisplayWidth(labelPart)
		sep := ""
		if i > 0 {
			sep = " · "
			need += 3
		}
		if cur+need > limit {
			break
		}
		if sep != "" {
			c.DrawText(cur, y, limit-cur, sep, sepSt)
			cur += 3
		}
		kw := textDisplayWidth(keyPart)
		c.FillRect(cur, y, kw, 1, keySt)
		c.DrawText(cur, y, kw, keyPart, keySt)
		cur += kw
		lw := textDisplayWidth(labelPart)
		c.DrawText(cur, y, lw, labelPart, labelSt)
		cur += lw
	}
	return cur - x
}

// TruncateEllipsis clips s cleanly to maxCols terminal cells, appending "…" when truncated.
func TruncateEllipsis(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if textDisplayWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	var b strings.Builder
	cols := 0
	for _, r := range s {
		w := vt.RuneWidth(r)
		if w == 0 {
			continue
		}
		if cols+w > maxCols-1 {
			break
		}
		b.WriteRune(r)
		cols += w
	}
	b.WriteRune('…')
	return b.String()
}

// DrawGradientText renders text with each rune's foreground linearly interpolated between startFG and endFG.
func (c *Canvas) DrawGradientText(x, y, maxW int, text string, startFG, endFG, bg vt.Color, attr vt.Attr) {
	if y < 0 || y >= c.rows || maxW <= 0 || text == "" {
		return
	}
	runes := []rune(text)
	totalW := textDisplayWidth(text)
	if totalW <= 0 {
		return
	}
	col := x
	limit := x + maxW
	if limit > c.cols {
		limit = c.cols
	}
	pos := 0
	for _, r := range runes {
		if col >= limit {
			break
		}
		w := vt.RuneWidth(r)
		if w == 0 {
			continue
		}
		if w == 2 && col+1 >= limit {
			break
		}
		t := 0.0
		if totalW > 1 {
			t = float64(pos) / float64(totalW-1)
		}
		st := vt.Style{FG: LerpColor(startFG, endFG, t), BG: bg, Attr: attr}
		if col >= 0 {
			c.curr[y][col] = vt.Cell{Rune: r, Width: uint8(w), Style: st}
			if w == 2 && col+1 < c.cols {
				c.curr[y][col+1] = vt.Cell{Rune: 0, Width: 0, Style: st}
			}
		}
		col += w
		pos += w
	}
}

// LerpColor linearly interpolates between two RGB colors with t clamped to [0, 1].
func LerpColor(a, b vt.Color, t float64) vt.Color {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	lerpByte := func(x, y uint8) uint8 {
		v := float64(x) + (float64(y)-float64(x))*t
		if v <= 0 {
			return 0
		}
		if v >= 255 {
			return 255
		}
		return uint8(v + 0.5)
	}
	return vt.Color{
		Kind: vt.ColorRGB,
		R:    lerpByte(a.R, b.R),
		G:    lerpByte(a.G, b.G),
		B:    lerpByte(a.B, b.B),
	}
}

func textDisplayWidth(s string) int {
	cols := 0
	for _, r := range s {
		cols += vt.RuneWidth(r)
	}
	return cols
}

// Flush writes minimal cell diffs from prev -> curr using synchronized terminal output.
func (c *Canvas) Flush(w io.Writer) error {
	var buf bytes.Buffer
	buf.WriteString("\x1b[?2026h\x1b[?25l")

	var activeStyle vt.Style
	hasStyle := false
	lastX, lastY := -1, -1

	for y := 0; y < c.rows; y++ {
		for x := 0; x < c.cols; x++ {
			cell := c.curr[y][x]
			if !c.forceRedraw && cell == c.prev[y][x] {
				continue
			}
			if cell.Width == 0 {
				c.prev[y][x] = cell
				continue
			}
			if y != lastY || x != lastX {
				fmt.Fprintf(&buf, "\x1b[%d;%dH", y+1, x+1)
			}
			if !hasStyle || cell.Style != activeStyle {
				writeSGR(&buf, cell.Style, c.trueColor)
				activeStyle = cell.Style
				hasStyle = true
			}
			r := cell.Rune
			if r == 0 {
				r = ' '
			}
			buf.WriteRune(r)
			c.prev[y][x] = cell
			step := int(cell.Width)
			if step == 0 {
				step = 1
			}
			lastX = x + step
			lastY = y
		}
	}

	buf.WriteString("\x1b[0m")
	if c.cursorVisible && c.cursorX >= 0 && c.cursorX < c.cols && c.cursorY >= 0 && c.cursorY < c.rows {
		fmt.Fprintf(&buf, "\x1b[%d;%dH\x1b[?25h", c.cursorY+1, c.cursorX+1)
	}
	buf.WriteString("\x1b[?2026l")

	c.forceRedraw = false
	_, err := w.Write(buf.Bytes())
	return err
}

// PlainString returns the current canvas contents as plain newline-joined text.
func (c *Canvas) PlainString() string {
	lines := make([]string, c.rows)
	for y := 0; y < c.rows; y++ {
		var b strings.Builder
		for x := 0; x < c.cols; x++ {
			cell := c.curr[y][x]
			if cell.Width == 0 {
				continue
			}
			if cell.Rune == 0 {
				b.WriteByte(' ')
			} else {
				b.WriteRune(cell.Rune)
			}
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return strings.Join(lines, "\n")
}

// ANSIString returns a full ANSI-colored representation of the current canvas.
func (c *Canvas) ANSIString() string {
	var buf bytes.Buffer
	var activeStyle vt.Style
	hasStyle := false
	for y := 0; y < c.rows; y++ {
		for x := 0; x < c.cols; x++ {
			cell := c.curr[y][x]
			if cell.Width == 0 {
				continue
			}
			if !hasStyle || cell.Style != activeStyle {
				writeSGR(&buf, cell.Style, c.trueColor)
				activeStyle = cell.Style
				hasStyle = true
			}
			if cell.Rune == 0 {
				buf.WriteByte(' ')
			} else {
				buf.WriteRune(cell.Rune)
			}
		}
		buf.WriteString("\x1b[0m")
		hasStyle = false
		if y < c.rows-1 {
			buf.WriteByte('\n')
		}
	}
	return buf.String()
}

func writeSGR(buf *bytes.Buffer, st vt.Style, trueColor bool) {
	buf.WriteString("\x1b[0")
	if st.Attr&vt.AttrBold != 0 {
		buf.WriteString(";1")
	}
	if st.Attr&vt.AttrDim != 0 {
		buf.WriteString(";2")
	}
	if st.Attr&vt.AttrItalic != 0 {
		buf.WriteString(";3")
	}
	if st.Attr&vt.AttrUnderline != 0 {
		buf.WriteString(";4")
	}
	if st.Attr&vt.AttrBlink != 0 {
		buf.WriteString(";5")
	}
	if st.Attr&vt.AttrInverse != 0 {
		buf.WriteString(";7")
	}
	if st.Attr&vt.AttrHidden != 0 {
		buf.WriteString(";8")
	}
	if st.Attr&vt.AttrStrike != 0 {
		buf.WriteString(";9")
	}
	switch st.FG.Kind {
	case vt.ColorIndexed:
		fmt.Fprintf(buf, ";38;5;%d", st.FG.Index)
	case vt.ColorRGB:
		if trueColor {
			fmt.Fprintf(buf, ";38;2;%d;%d;%d", st.FG.R, st.FG.G, st.FG.B)
		} else {
			fmt.Fprintf(buf, ";38;5;%d", rgbToANSI256(st.FG.R, st.FG.G, st.FG.B))
		}
	}
	switch st.BG.Kind {
	case vt.ColorIndexed:
		fmt.Fprintf(buf, ";48;5;%d", st.BG.Index)
	case vt.ColorRGB:
		if trueColor {
			fmt.Fprintf(buf, ";48;2;%d;%d;%d", st.BG.R, st.BG.G, st.BG.B)
		} else {
			fmt.Fprintf(buf, ";48;5;%d", rgbToANSI256(st.BG.R, st.BG.G, st.BG.B))
		}
	}
	buf.WriteByte('m')
}

var cubeSteps = [6]uint8{0, 95, 135, 175, 215, 255}

func rgbToANSI256(r, g, b uint8) uint8 {
	cubeIdx := func(v uint8) int {
		best := 0
		bestDist := 1 << 30
		for i, step := range cubeSteps {
			d := int(v) - int(step)
			if d*d < bestDist {
				bestDist = d * d
				best = i
			}
		}
		return best
	}
	ri, gi, bi := cubeIdx(r), cubeIdx(g), cubeIdx(b)
	cr, cg, cb := cubeSteps[ri], cubeSteps[gi], cubeSteps[bi]
	dr, dg, db := int(r)-int(cr), int(g)-int(cg), int(b)-int(cb)
	bestIdx := uint8(16 + 36*ri + 6*gi + bi)
	bestDist := dr*dr + dg*dg + db*db

	for i := 0; i < 24; i++ {
		gv := 8 + i*10
		d1, d2, d3 := int(r)-gv, int(g)-gv, int(b)-gv
		dist := d1*d1 + d2*d2 + d3*d3
		if dist < bestDist {
			bestDist = dist
			bestIdx = uint8(232 + i)
		}
	}
	return bestIdx
}

func makeCanvasGrid(rows, cols int) [][]vt.Cell {
	grid := make([][]vt.Cell, rows)
	for r := 0; r < rows; r++ {
		grid[r] = make([]vt.Cell, cols)
		for c := 0; c < cols; c++ {
			grid[r][c] = vt.Cell{Rune: ' ', Width: 1}
		}
	}
	return grid
}
