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
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type parserState uint8

const (
	stateGround parserState = iota
	stateEscape
	stateEscInter
	stateCSI
	stateOSC
	stateOSCEsc
	stateString
	stateStringEsc
)

const maxOSCLen = 8192

func (s *Screen) feedByte(b byte) {
	switch s.state {
	case stateGround:
		s.feedGround(b)
	case stateEscape:
		s.feedEscape(b)
	case stateEscInter:
		// Consume single charset designation byte (e.g. ESC ( B).
		s.state = stateGround
	case stateCSI:
		s.feedCSI(b)
	case stateOSC:
		s.feedOSC(b)
	case stateOSCEsc:
		if b == '\\' {
			s.handleOSC()
			s.oscBuf = s.oscBuf[:0]
			s.state = stateGround
		} else {
			s.handleOSC()
			s.oscBuf = s.oscBuf[:0]
			s.state = stateEscape
			s.feedEscape(b)
		}
	case stateString:
		if b == 0x1B {
			s.state = stateStringEsc
		} else if b == 0x9C || b == 0x07 {
			s.state = stateGround
		}
	case stateStringEsc:
		if b == '\\' {
			s.state = stateGround
		} else {
			s.state = stateString
		}
	}
}

func (s *Screen) feedGround(b byte) {
	if s.utf8Need > 0 {
		if b >= 0x80 && b <= 0xBF {
			s.utf8Buf[s.utf8Len] = b
			s.utf8Len++
			if s.utf8Len == s.utf8Need {
				r, _ := utf8.DecodeRune(s.utf8Buf[:s.utf8Len])
				s.utf8Len = 0
				s.utf8Need = 0
				s.putRune(r)
			}
			return
		}
		// Aborted multi-byte sequence: flush replacement and handle byte cleanly.
		s.utf8Len = 0
		s.utf8Need = 0
		s.putRune(utf8.RuneError)
	}

	if b < 0x20 || b == 0x7F {
		s.execControl(b)
		return
	}

	if b < 0x80 {
		s.putRune(rune(b))
		return
	}

	switch {
	case b&0xE0 == 0xC0:
		s.utf8Buf[0] = b
		s.utf8Len = 1
		s.utf8Need = 2
	case b&0xF0 == 0xE0:
		s.utf8Buf[0] = b
		s.utf8Len = 1
		s.utf8Need = 3
	case b&0xF8 == 0xF0:
		s.utf8Buf[0] = b
		s.utf8Len = 1
		s.utf8Need = 4
	default:
		s.putRune(utf8.RuneError)
	}
}

func (s *Screen) execControl(b byte) {
	switch b {
	case '\r':
		s.curX = 0
		s.pendingWrap = false
	case '\n', '\v', '\f':
		s.lineFeed()
	case '\b':
		if s.pendingWrap {
			s.pendingWrap = false
		} else if s.curX > 0 {
			s.curX--
		}
	case '\t':
		s.pendingWrap = false
		next := ((s.curX / 8) + 1) * 8
		if next >= s.cols {
			next = s.cols - 1
		}
		s.curX = next
	case 0x1B:
		s.state = stateEscape
	}
}

func (s *Screen) feedEscape(b byte) {
	switch b {
	case '[':
		s.state = stateCSI
		s.csiParams = s.csiParams[:0]
		s.csiPriv = 0
	case ']':
		s.state = stateOSC
		s.oscBuf = s.oscBuf[:0]
	case 'P', '_', '^', 'X':
		s.state = stateString
	case '(', ')', '*', '+':
		s.escInter = b
		s.state = stateEscInter
	case '7':
		s.saveCursor()
		s.state = stateGround
	case '8':
		s.restoreCursor()
		s.state = stateGround
	case 'D':
		s.lineFeed()
		s.state = stateGround
	case 'E':
		s.curX = 0
		s.pendingWrap = false
		s.lineFeed()
		s.state = stateGround
	case 'M':
		s.reverseIndex()
		s.state = stateGround
	case 'c':
		s.fullReset()
		s.state = stateGround
	default:
		s.state = stateGround
	}
}

func (s *Screen) feedCSI(b byte) {
	if b == 0x1B {
		s.state = stateEscape
		return
	}
	if b < 0x20 {
		s.execControl(b)
		return
	}
	if len(s.csiParams) == 0 && s.csiPriv == 0 && (b == '?' || b == '>' || b == '<' || b == '=') {
		s.csiPriv = b
		return
	}
	if b >= 0x40 && b <= 0x7E {
		s.execCSI(b)
		s.state = stateGround
		return
	}
	if len(s.csiParams) < 256 {
		s.csiParams = append(s.csiParams, b)
	}
}

func (s *Screen) feedOSC(b byte) {
	switch b {
	case 0x07:
		s.handleOSC()
		s.oscBuf = s.oscBuf[:0]
		s.state = stateGround
	case 0x1B:
		s.state = stateOSCEsc
	default:
		if len(s.oscBuf) < maxOSCLen {
			s.oscBuf = append(s.oscBuf, b)
		}
	}
}

func (s *Screen) handleOSC() {
	raw := string(s.oscBuf)
	sep := strings.IndexByte(raw, ';')
	if sep < 0 {
		return
	}
	code := raw[:sep]
	payload := raw[sep+1:]
	switch code {
	case "0", "2":
		s.title = payload
	case "9":
		if payload != "" {
			s.pendingNotifs = append(s.pendingNotifs, payload)
		}
	case "777":
		// Format: notify;Title;Body
		if strings.HasPrefix(payload, "notify;") {
			msg := strings.TrimPrefix(payload, "notify;")
			msg = strings.ReplaceAll(msg, ";", ": ")
			if msg != "" {
				s.pendingNotifs = append(s.pendingNotifs, msg)
			}
		}
	}
}

func (s *Screen) putRune(r rune) {
	w := RuneWidth(r)
	if w == 0 {
		// Combining mark: keep cursor position untouched.
		return
	}

	if s.pendingWrap {
		if s.autoWrap {
			s.curX = 0
			s.pendingWrap = false
			s.lineFeed()
		} else {
			s.curX = s.cols - 1
			s.pendingWrap = false
		}
	}

	if w == 2 && s.cols > 1 && s.curX == s.cols-1 {
		if s.autoWrap {
			s.activeGrid()[s.curY][s.curX] = blankCell(s.curStyle)
			s.curX = 0
			s.lineFeed()
		} else {
			return
		}
	}
	if w == 2 && s.cols == 1 {
		w = 1
	}

	grid := s.activeGrid()
	row := grid[s.curY]

	// Clear broken wide character if overwriting its continuation cell.
	if row[s.curX].Width == 0 && s.curX > 0 {
		row[s.curX-1] = blankCell(row[s.curX-1].Style)
	}
	// Clear continuation cell if overwriting leading wide cell.
	if row[s.curX].Width == 2 && s.curX+1 < s.cols {
		row[s.curX+1] = blankCell(row[s.curX+1].Style)
	}

	row[s.curX] = Cell{
		Rune:  r,
		Width: uint8(w),
		Style: s.curStyle,
	}
	s.lastRune = r

	if w == 2 && s.curX+1 < s.cols {
		if row[s.curX+1].Width == 2 && s.curX+2 < s.cols {
			row[s.curX+2] = blankCell(row[s.curX+2].Style)
		}
		row[s.curX+1] = Cell{
			Rune:  0,
			Width: 0,
			Style: s.curStyle,
		}
	}

	if s.curX+w >= s.cols {
		if s.autoWrap {
			s.curX = s.cols - 1
			s.pendingWrap = true
		}
	} else {
		s.curX += w
	}
}

func (s *Screen) lineFeed() {
	s.pendingWrap = false
	if s.curY == s.scrollBottom {
		s.scrollUp(1)
		return
	}
	if s.curY < s.rows-1 {
		s.curY++
	}
}

func (s *Screen) reverseIndex() {
	s.pendingWrap = false
	if s.curY == s.scrollTop {
		s.scrollDown(1)
		return
	}
	if s.curY > 0 {
		s.curY--
	}
}

func (s *Screen) scrollUp(n int) {
	if n <= 0 {
		return
	}
	top, bot := s.scrollTop, s.scrollBottom
	if n > bot-top+1 {
		n = bot - top + 1
	}
	grid := s.activeGrid()

	if !s.altActive && top == 0 {
		for i := 0; i < n; i++ {
			cp := make([]Cell, len(grid[i]))
			copy(cp, grid[i])
			s.scrollback = append(s.scrollback, cp)
		}
		if len(s.scrollback) > s.maxScrollback {
			excess := len(s.scrollback) - s.maxScrollback
			s.scrollback = append([][]Cell(nil), s.scrollback[excess:]...)
		}
	}

	for r := top; r <= bot-n; r++ {
		grid[r] = grid[r+n]
	}
	for r := bot - n + 1; r <= bot; r++ {
		grid[r] = makeRow(s.cols, s.curStyle)
	}
}

func (s *Screen) scrollDown(n int) {
	if n <= 0 {
		return
	}
	top, bot := s.scrollTop, s.scrollBottom
	if n > bot-top+1 {
		n = bot - top + 1
	}
	grid := s.activeGrid()
	for r := bot; r >= top+n; r-- {
		grid[r] = grid[r-n]
	}
	for r := top; r < top+n; r++ {
		grid[r] = makeRow(s.cols, s.curStyle)
	}
}

func (s *Screen) saveCursor() {
	if s.altActive {
		s.savedAltX = s.curX
		s.savedAltY = s.curY
		s.savedAltStyle = s.curStyle
		return
	}
	s.savedX = s.curX
	s.savedY = s.curY
	s.savedStyle = s.curStyle
}

func (s *Screen) restoreCursor() {
	if s.altActive {
		s.curX = clamp(s.savedAltX, 0, s.cols-1)
		s.curY = clamp(s.savedAltY, 0, s.rows-1)
		s.curStyle = s.savedAltStyle
	} else {
		s.curX = clamp(s.savedX, 0, s.cols-1)
		s.curY = clamp(s.savedY, 0, s.rows-1)
		s.curStyle = s.savedStyle
	}
	s.pendingWrap = false
}

func (s *Screen) fullReset() {
	s.primary = makeGrid(s.rows, s.cols)
	s.alt = makeGrid(s.rows, s.cols)
	s.altActive = false
	s.scrollTop = 0
	s.scrollBottom = s.rows - 1
	s.curX = 0
	s.curY = 0
	s.pendingWrap = false
	s.curStyle = Style{}
	s.cursorVisible = true
	s.autoWrap = true
	s.appCursorKeys = false
	s.bracketedPaste = false
	s.syncOutput = false
	s.mouseMode = 0
	s.sgrMouse = false
	s.title = ""
}

func (s *Screen) execCSI(cmd byte) {
	raw := string(s.csiParams)
	// Strip intermediate bytes like space before DECSCUSR (e.g. CSI 2 SP q).
	rawClean := strings.TrimRight(raw, " !\"#$%&'()*+,-./")

	if s.csiPriv == '?' {
		s.execDECPrivate(cmd, rawClean)
		return
	}
	if s.csiPriv != 0 {
		return
	}

	params := parseParams(rawClean)
	p1 := paramAt(params, 0, 1)

	switch cmd {
	case 'A': // CUU
		s.curY = clamp(s.curY-max1(p1), s.scrollTop, s.rows-1)
		s.pendingWrap = false
	case 'B': // CUD
		s.curY = clamp(s.curY+max1(p1), 0, s.scrollBottom)
		s.pendingWrap = false
	case 'C': // CUF
		s.curX = clamp(s.curX+max1(p1), 0, s.cols-1)
		s.pendingWrap = false
	case 'D': // CUB
		s.curX = clamp(s.curX-max1(p1), 0, s.cols-1)
		s.pendingWrap = false
	case 'E': // CNL
		s.curX = 0
		s.curY = clamp(s.curY+max1(p1), 0, s.scrollBottom)
		s.pendingWrap = false
	case 'F': // CPL
		s.curX = 0
		s.curY = clamp(s.curY-max1(p1), s.scrollTop, s.rows-1)
		s.pendingWrap = false
	case 'G': // CHA
		s.curX = clamp(max1(p1)-1, 0, s.cols-1)
		s.pendingWrap = false
	case 'd': // VPA
		s.curY = clamp(max1(p1)-1, 0, s.rows-1)
		s.pendingWrap = false
	case 'H', 'f': // CUP / HVP
		row := paramAt(params, 0, 1)
		col := paramAt(params, 1, 1)
		s.curY = clamp(max1(row)-1, 0, s.rows-1)
		s.curX = clamp(max1(col)-1, 0, s.cols-1)
		s.pendingWrap = false
	case 's':
		s.saveCursor()
	case 'u':
		s.restoreCursor()
	case 'J': // ED
		mode := paramAt(params, 0, 0)
		s.eraseDisplay(mode)
	case 'K': // EL
		mode := paramAt(params, 0, 0)
		s.eraseLine(mode)
	case 'X': // ECH
		n := max1(paramAt(params, 0, 1))
		row := s.activeGrid()[s.curY]
		for i := 0; i < n && s.curX+i < s.cols; i++ {
			row[s.curX+i] = blankCell(s.curStyle)
		}
	case 'L': // IL
		n := max1(paramAt(params, 0, 1))
		if s.curY >= s.scrollTop && s.curY <= s.scrollBottom {
			oldTop := s.scrollTop
			s.scrollTop = s.curY
			s.scrollDown(n)
			s.scrollTop = oldTop
			s.curX = 0
			s.pendingWrap = false
		}
	case 'M': // DL
		n := max1(paramAt(params, 0, 1))
		if s.curY >= s.scrollTop && s.curY <= s.scrollBottom {
			oldTop := s.scrollTop
			s.scrollTop = s.curY
			s.scrollUp(n)
			s.scrollTop = oldTop
			s.curX = 0
			s.pendingWrap = false
		}
	case '@': // ICH
		n := max1(paramAt(params, 0, 1))
		row := s.activeGrid()[s.curY]
		if n > s.cols-s.curX {
			n = s.cols - s.curX
		}
		for c := s.cols - 1; c >= s.curX+n; c-- {
			row[c] = row[c-n]
		}
		for c := s.curX; c < s.curX+n; c++ {
			row[c] = blankCell(s.curStyle)
		}
	case 'P': // DCH
		n := max1(paramAt(params, 0, 1))
		row := s.activeGrid()[s.curY]
		if n > s.cols-s.curX {
			n = s.cols - s.curX
		}
		for c := s.curX; c < s.cols-n; c++ {
			row[c] = row[c+n]
		}
		for c := s.cols - n; c < s.cols; c++ {
			row[c] = blankCell(s.curStyle)
		}
	case 'S': // SU
		s.scrollUp(max1(paramAt(params, 0, 1)))
	case 'T': // SD
		s.scrollDown(max1(paramAt(params, 0, 1)))
	case 'r': // DECSTBM
		top := paramAt(params, 0, 1)
		bot := paramAt(params, 1, s.rows)
		if top < 1 {
			top = 1
		}
		if bot > s.rows {
			bot = s.rows
		}
		if top < bot {
			s.scrollTop = top - 1
			s.scrollBottom = bot - 1
			s.curX = 0
			s.curY = 0
			s.pendingWrap = false
		}
	case 'b': // REP
		n := max1(paramAt(params, 0, 1))
		if s.lastRune != 0 {
			if n > s.cols*s.rows {
				n = s.cols * s.rows
			}
			for i := 0; i < n; i++ {
				s.putRune(s.lastRune)
			}
		}
	case 'm': // SGR
		s.execSGR(rawClean)
	case 'n': // DSR
		mode := paramAt(params, 0, 0)
		switch mode {
		case 5:
			s.pendingReplies = append(s.pendingReplies, []byte("\x1b[0n"))
		case 6:
			reply := fmt.Sprintf("\x1b[%d;%dR", s.curY+1, s.curX+1)
			s.pendingReplies = append(s.pendingReplies, []byte(reply))
		}
	case 'c': // DA1
		if paramAt(params, 0, 0) == 0 {
			s.pendingReplies = append(s.pendingReplies, []byte("\x1b[?1;2c"))
		}
	}
}

func (s *Screen) execDECPrivate(cmd byte, raw string) {
	if cmd != 'h' && cmd != 'l' {
		return
	}
	set := cmd == 'h'
	for _, p := range parseParams(raw) {
		switch p {
		case 1:
			s.appCursorKeys = set
		case 7:
			s.autoWrap = set
		case 25:
			s.cursorVisible = set
		case 47, 1047:
			s.switchAlt(set, false)
		case 1048:
			if set {
				s.saveCursor()
			} else {
				s.restoreCursor()
			}
		case 1049:
			s.switchAlt(set, true)
		case 1000, 1002, 1003:
			if set {
				s.mouseMode = p
			} else {
				s.mouseMode = 0
			}
		case 1006:
			s.sgrMouse = set
		case 2004:
			s.bracketedPaste = set
		case 2026:
			s.syncOutput = set
		}
	}
}

func (s *Screen) switchAlt(enable bool, saveRestore bool) {
	if enable {
		if saveRestore {
			s.savedX = s.curX
			s.savedY = s.curY
			s.savedStyle = s.curStyle
		}
		if !s.altActive {
			s.alt = makeGrid(s.rows, s.cols)
			s.altActive = true
		}
		s.scrollTop = 0
		s.scrollBottom = s.rows - 1
		s.curX = 0
		s.curY = 0
		s.pendingWrap = false
		return
	}
	if s.altActive {
		s.altActive = false
	}
	s.scrollTop = 0
	s.scrollBottom = s.rows - 1
	if saveRestore {
		s.curX = clamp(s.savedX, 0, s.cols-1)
		s.curY = clamp(s.savedY, 0, s.rows-1)
		s.curStyle = s.savedStyle
	}
	s.pendingWrap = false
}

func (s *Screen) eraseDisplay(mode int) {
	grid := s.activeGrid()
	switch mode {
	case 0: // cursor to end
		s.eraseLine(0)
		for r := s.curY + 1; r < s.rows; r++ {
			grid[r] = makeRow(s.cols, s.curStyle)
		}
	case 1: // start to cursor
		for r := 0; r < s.curY; r++ {
			grid[r] = makeRow(s.cols, s.curStyle)
		}
		s.eraseLine(1)
	case 2: // entire screen
		for r := 0; r < s.rows; r++ {
			grid[r] = makeRow(s.cols, s.curStyle)
		}
	case 3: // screen only; preserve scrollback across TUI redraws
		for r := 0; r < s.rows; r++ {
			grid[r] = makeRow(s.cols, s.curStyle)
		}
	}
}

func (s *Screen) eraseLine(mode int) {
	row := s.activeGrid()[s.curY]
	switch mode {
	case 0:
		for c := s.curX; c < s.cols; c++ {
			row[c] = blankCell(s.curStyle)
		}
	case 1:
		for c := 0; c <= s.curX && c < s.cols; c++ {
			row[c] = blankCell(s.curStyle)
		}
	case 2:
		for c := 0; c < s.cols; c++ {
			row[c] = blankCell(s.curStyle)
		}
	}
}

func (s *Screen) execSGR(raw string) {
	if raw == "" {
		s.curStyle = Style{}
		return
	}
	tokens := strings.Split(raw, ";")
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if strings.Contains(tok, ":") {
			s.applyColonSGR(tok)
			continue
		}
		code := 0
		if tok != "" {
			v, err := strconv.Atoi(tok)
			if err != nil {
				continue
			}
			code = v
		}
		switch {
		case code == 0:
			s.curStyle = Style{}
		case code == 1:
			s.curStyle.Attr |= AttrBold
		case code == 2:
			s.curStyle.Attr |= AttrDim
		case code == 3:
			s.curStyle.Attr |= AttrItalic
		case code == 4:
			s.curStyle.Attr |= AttrUnderline
		case code == 5:
			s.curStyle.Attr |= AttrBlink
		case code == 7:
			s.curStyle.Attr |= AttrInverse
		case code == 8:
			s.curStyle.Attr |= AttrHidden
		case code == 9:
			s.curStyle.Attr |= AttrStrike
		case code == 21, code == 22:
			s.curStyle.Attr &^= AttrBold | AttrDim
		case code == 23:
			s.curStyle.Attr &^= AttrItalic
		case code == 24:
			s.curStyle.Attr &^= AttrUnderline
		case code == 25:
			s.curStyle.Attr &^= AttrBlink
		case code == 27:
			s.curStyle.Attr &^= AttrInverse
		case code == 28:
			s.curStyle.Attr &^= AttrHidden
		case code == 29:
			s.curStyle.Attr &^= AttrStrike
		case code >= 30 && code <= 37:
			s.curStyle.FG = Color{Kind: ColorIndexed, Index: uint8(code - 30)}
		case code == 38:
			if i+1 < len(tokens) {
				mode, _ := strconv.Atoi(tokens[i+1])
				if mode == 5 && i+2 < len(tokens) {
					idx, _ := strconv.Atoi(tokens[i+2])
					s.curStyle.FG = Color{Kind: ColorIndexed, Index: uint8(clamp(idx, 0, 255))}
					i += 2
				} else if mode == 2 && i+4 < len(tokens) {
					r, _ := strconv.Atoi(tokens[i+2])
					g, _ := strconv.Atoi(tokens[i+3])
					b, _ := strconv.Atoi(tokens[i+4])
					s.curStyle.FG = Color{
						Kind: ColorRGB,
						R:    uint8(clamp(r, 0, 255)),
						G:    uint8(clamp(g, 0, 255)),
						B:    uint8(clamp(b, 0, 255)),
					}
					i += 4
				}
			}
		case code == 39:
			s.curStyle.FG = Color{}
		case code >= 40 && code <= 47:
			s.curStyle.BG = Color{Kind: ColorIndexed, Index: uint8(code - 40)}
		case code == 48:
			if i+1 < len(tokens) {
				mode, _ := strconv.Atoi(tokens[i+1])
				if mode == 5 && i+2 < len(tokens) {
					idx, _ := strconv.Atoi(tokens[i+2])
					s.curStyle.BG = Color{Kind: ColorIndexed, Index: uint8(clamp(idx, 0, 255))}
					i += 2
				} else if mode == 2 && i+4 < len(tokens) {
					r, _ := strconv.Atoi(tokens[i+2])
					g, _ := strconv.Atoi(tokens[i+3])
					b, _ := strconv.Atoi(tokens[i+4])
					s.curStyle.BG = Color{
						Kind: ColorRGB,
						R:    uint8(clamp(r, 0, 255)),
						G:    uint8(clamp(g, 0, 255)),
						B:    uint8(clamp(b, 0, 255)),
					}
					i += 4
				}
			}
		case code == 49:
			s.curStyle.BG = Color{}
		case code >= 90 && code <= 97:
			s.curStyle.FG = Color{Kind: ColorIndexed, Index: uint8(code - 90 + 8)}
		case code >= 100 && code <= 107:
			s.curStyle.BG = Color{Kind: ColorIndexed, Index: uint8(code - 100 + 8)}
		}
	}
}

func (s *Screen) applyColonSGR(tok string) {
	parts := strings.Split(tok, ":")
	head, _ := strconv.Atoi(parts[0])
	switch head {
	case 4:
		if len(parts) > 1 && parts[1] == "0" {
			s.curStyle.Attr &^= AttrUnderline
		} else {
			s.curStyle.Attr |= AttrUnderline
		}
	case 38, 48:
		if len(parts) < 3 {
			return
		}
		mode, _ := strconv.Atoi(parts[1])
		var col Color
		switch mode {
		case 5:
			idx, _ := strconv.Atoi(parts[2])
			col = Color{Kind: ColorIndexed, Index: uint8(clamp(idx, 0, 255))}
		case 2:
			// Handles both 38:2:r:g:b and 38:2::r:g:b (with colorspace id slot).
			offset := 2
			if len(parts) >= 6 {
				offset = 3
			}
			if offset+2 >= len(parts) {
				return
			}
			r, _ := strconv.Atoi(parts[offset])
			g, _ := strconv.Atoi(parts[offset+1])
			b, _ := strconv.Atoi(parts[offset+2])
			col = Color{
				Kind: ColorRGB,
				R:    uint8(clamp(r, 0, 255)),
				G:    uint8(clamp(g, 0, 255)),
				B:    uint8(clamp(b, 0, 255)),
			}
		default:
			return
		}
		if head == 38 {
			s.curStyle.FG = col
		} else {
			s.curStyle.BG = col
		}
	}
}

func parseParams(raw string) []int {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ";")
	out := make([]int, len(parts))
	for i, p := range parts {
		if p == "" {
			out[i] = 0
			continue
		}
		v, err := strconv.Atoi(p)
		if err != nil {
			out[i] = 0
			continue
		}
		out[i] = v
	}
	return out
}

func paramAt(params []int, idx int, def int) int {
	if idx >= len(params) || params[idx] == 0 {
		return def
	}
	return params[idx]
}

func max1(v int) int {
	if v < 1 {
		return 1
	}
	return v
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
