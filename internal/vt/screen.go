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

package vt

import (
	"strings"
	"sync"
)

const defaultMaxScrollback = 4000

// Frame is an immutable snapshot of the visible terminal grid and cursor state.
type Frame struct {
	Rows             int      `json:"rows"`
	Cols             int      `json:"cols"`
	Cells            [][]Cell `json:"cells"`
	CursorX          int      `json:"cursor_x"`
	CursorY          int      `json:"cursor_y"`
	CursorVisible    bool     `json:"cursor_visible"`
	Title            string   `json:"title,omitempty"`
	ScrollbackLen    int      `json:"scrollback_len"`
	ScrollOffset     int      `json:"scroll_offset"`
	AltActive        bool     `json:"alt_active"`
	AppCursorKeys    bool     `json:"app_cursor_keys"`
	BracketedPaste   bool     `json:"bracketed_paste"`
	MouseMode        int      `json:"mouse_mode,omitempty"`
	SGRMouse         bool     `json:"sgr_mouse,omitempty"`
	TranscriptSeeded bool     `json:"transcript_seeded,omitempty"`
	Gen              uint64   `json:"gen"`
}

// StyledLine is one pre-styled line seeded directly into scrollback history.
type StyledLine struct {
	Text  string
	Style Style
}

// Screen maintains the full terminal state for one PTY session.
type Screen struct {
	mu sync.Mutex

	rows int
	cols int

	primary   [][]Cell
	alt       [][]Cell
	altActive bool

	scrollTop    int
	scrollBottom int

	curX        int
	curY        int
	pendingWrap bool
	curStyle    Style

	savedX        int
	savedY        int
	savedStyle    Style
	savedAltX     int
	savedAltY     int
	savedAltStyle Style

	cursorVisible  bool
	autoWrap       bool
	appCursorKeys  bool
	bracketedPaste bool
	syncOutput     bool
	mouseMode      int
	sgrMouse       bool

	title            string
	scrollback       [][]Cell
	maxScrollback    int
	transcriptSeeded bool
	gen              uint64
	lastRune         rune

	onReply  func([]byte)
	onNotify func(string)

	state     parserState
	escInter  byte
	csiParams []byte
	csiPriv   byte
	oscBuf    []byte
	utf8Buf   [4]byte
	utf8Len   int
	utf8Need  int

	pendingReplies [][]byte
	pendingNotifs  []string
}

// NewScreen constructs a Screen of size rows x cols.
func NewScreen(rows, cols int) *Screen {
	if rows < 1 {
		rows = 24
	}
	if cols < 1 {
		cols = 80
	}
	s := &Screen{
		rows:          rows,
		cols:          cols,
		primary:       makeGrid(rows, cols),
		alt:           makeGrid(rows, cols),
		scrollTop:     0,
		scrollBottom:  rows - 1,
		cursorVisible: true,
		autoWrap:      true,
		maxScrollback: defaultMaxScrollback,
	}
	return s
}

// SetCallbacks installs optional callbacks invoked outside the screen mutex when
// the terminal generates a DSR/DA reply or an OSC 9/777 notification.
func (s *Screen) SetCallbacks(onReply func([]byte), onNotify func(string)) {
	s.mu.Lock()
	s.onReply = onReply
	s.onNotify = onNotify
	s.mu.Unlock()
}

// Write processes raw PTY output bytes incrementally and triggers callbacks outside locks.
func (s *Screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	for _, b := range p {
		s.feedByte(b)
	}
	s.gen++
	replies := s.pendingReplies
	notifs := s.pendingNotifs
	s.pendingReplies = nil
	s.pendingNotifs = nil
	onReply := s.onReply
	onNotify := s.onNotify
	s.mu.Unlock()

	if onReply != nil {
		for _, r := range replies {
			onReply(r)
		}
	}
	if onNotify != nil {
		for _, msg := range notifs {
			onNotify(msg)
		}
	}
	return len(p), nil
}

// Resize updates the terminal grid dimensions while preserving visible content.
func (s *Screen) Resize(rows, cols int) {
	if rows < 1 {
		rows = 1
	}
	if cols < 1 {
		cols = 1
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.rows == rows && s.cols == cols {
		return
	}
	s.primary = resizeGrid(s.primary, rows, cols)
	s.alt = resizeGrid(s.alt, rows, cols)
	s.rows = rows
	s.cols = cols
	s.scrollTop = 0
	s.scrollBottom = rows - 1
	if s.curX >= cols {
		s.curX = cols - 1
	}
	if s.curY >= rows {
		s.curY = rows - 1
	}
	if s.savedX >= cols {
		s.savedX = cols - 1
	}
	if s.savedY >= rows {
		s.savedY = rows - 1
	}
	s.pendingWrap = false
	s.gen++
}

// Gen returns the monotonic screen mutation counter.
func (s *Screen) Gen() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

// SeedScrollback prepends historical styled lines into scrollback (for resumed sessions).
func (s *Screen) SeedScrollback(lines []StyledLine) {
	if len(lines) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, ln := range lines {
		row := makeRow(s.cols, Style{})
		col := 0
		for _, r := range ln.Text {
			w := RuneWidth(r)
			if w == 0 {
				continue
			}
			if col+w > s.cols {
				break
			}
			row[col] = Cell{
				Rune:  r,
				Width: uint8(w),
				Style: ln.Style,
			}
			if w == 2 && col+1 < s.cols {
				row[col+1] = Cell{
					Rune:  0,
					Width: 0,
					Style: ln.Style,
				}
			}
			col += w
		}
		s.scrollback = append(s.scrollback, row)
	}
	if len(s.scrollback) > s.maxScrollback {
		excess := len(s.scrollback) - s.maxScrollback
		s.scrollback = append([][]Cell(nil), s.scrollback[excess:]...)
	}
	s.transcriptSeeded = true
	s.gen++
}

// Snapshot returns an immutable copy of the screen with optional scrollback offset.
func (s *Screen) Snapshot(scrollOffset int) Frame {
	s.mu.Lock()
	defer s.mu.Unlock()

	if scrollOffset < 0 {
		scrollOffset = 0
	}
	if scrollOffset > len(s.scrollback) {
		scrollOffset = len(s.scrollback)
	}

	grid := s.activeGrid()
	cells := make([][]Cell, s.rows)

	if scrollOffset == 0 {
		for r := 0; r < s.rows; r++ {
			row := make([]Cell, s.cols)
			copy(row, grid[r])
			cells[r] = row
		}
	} else {
		sbStart := len(s.scrollback) - scrollOffset
		for r := 0; r < s.rows; r++ {
			row := make([]Cell, s.cols)
			for c := range row {
				row[c] = blankCell(Style{})
			}
			idx := sbStart + r
			if idx < len(s.scrollback) {
				copyLen := len(s.scrollback[idx])
				if copyLen > s.cols {
					copyLen = s.cols
				}
				copy(row[:copyLen], s.scrollback[idx][:copyLen])
			} else {
				gridRow := idx - len(s.scrollback)
				if gridRow >= 0 && gridRow < s.rows {
					copy(row, grid[gridRow])
				}
			}
			cells[r] = row
		}
	}

	cursorVisible := s.cursorVisible && scrollOffset == 0
	return Frame{
		Rows:             s.rows,
		Cols:             s.cols,
		Cells:            cells,
		CursorX:          s.curX,
		CursorY:          s.curY,
		CursorVisible:    cursorVisible,
		Title:            s.title,
		ScrollbackLen:    len(s.scrollback),
		ScrollOffset:     scrollOffset,
		AltActive:        s.altActive,
		AppCursorKeys:    s.appCursorKeys,
		BracketedPaste:   s.bracketedPaste,
		MouseMode:        s.mouseMode,
		SGRMouse:         s.sgrMouse,
		TranscriptSeeded: s.transcriptSeeded,
		Gen:              s.gen,
	}
}

// PlainText extracts readable lines from the screen (and optionally scrollback).
func (s *Screen) PlainText(includeScrollback bool, maxLines int) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	var lines []string
	if includeScrollback && !s.altActive {
		for _, row := range s.scrollback {
			lines = append(lines, rowToString(row))
		}
	}
	grid := s.activeGrid()
	for _, row := range grid {
		lines = append(lines, rowToString(row))
	}

	// Trim trailing empty rows.
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

func rowToString(row []Cell) string {
	var b strings.Builder
	for _, cell := range row {
		if cell.Width == 0 {
			continue
		}
		if cell.Rune == 0 {
			b.WriteByte(' ')
		} else {
			b.WriteRune(cell.Rune)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func (s *Screen) activeGrid() [][]Cell {
	if s.altActive {
		return s.alt
	}
	return s.primary
}

func makeGrid(rows, cols int) [][]Cell {
	grid := make([][]Cell, rows)
	for r := 0; r < rows; r++ {
		grid[r] = makeRow(cols, Style{})
	}
	return grid
}

func makeRow(cols int, style Style) []Cell {
	row := make([]Cell, cols)
	blank := blankCell(style)
	for c := 0; c < cols; c++ {
		row[c] = blank
	}
	return row
}

func resizeGrid(old [][]Cell, rows, cols int) [][]Cell {
	ng := makeGrid(rows, cols)
	copyRows := len(old)
	if copyRows > rows {
		// Keep bottom-most rows when shrinking vertically.
		offset := len(old) - rows
		for r := 0; r < rows; r++ {
			copyCols := len(old[offset+r])
			if copyCols > cols {
				copyCols = cols
			}
			copy(ng[r][:copyCols], old[offset+r][:copyCols])
		}
		return ng
	}
	for r := 0; r < copyRows; r++ {
		copyCols := len(old[r])
		if copyCols > cols {
			copyCols = cols
		}
		copy(ng[r][:copyCols], old[r][:copyCols])
	}
	return ng
}
