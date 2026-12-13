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
	"strconv"
	"strings"
	"unicode/utf8"
)

// KeyKind identifies non-printable and special terminal keys.
type KeyKind uint8

const (
	KeyNone KeyKind = iota
	KeyRune
	KeyCtrl
	KeyEnter
	KeyTab
	KeyShiftTab
	KeyEsc
	KeyBackspace
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPgUp
	KeyPgDn
	KeyDelete
	KeyPaste
	KeyPasteStart
	KeyPasteEnd
	KeyShiftPgUp
	KeyShiftPgDn
)

// MouseAction classifies SGR/X10 mouse events.
type MouseAction uint8

const (
	MouseNone MouseAction = iota
	MousePress
	MouseRelease
	MouseDrag
	MouseWheelUp
	MouseWheelDown
)

// InputEvent is one decoded keystroke, paste, or mouse action from terminal stdin.
type InputEvent struct {
	IsMouse     bool
	Key         KeyKind
	Rune        rune
	Ctrl        byte
	Paste       string
	Raw         []byte
	MouseX      int // 0-based terminal column
	MouseY      int // 0-based terminal row
	MouseButton int
	MouseAct    MouseAction
}

// ParseInput decodes complete events from data and returns the events plus the
// number of consumed bytes. Incomplete trailing escape/UTF-8 sequences are left unconsumed.
func ParseInput(data []byte, flushPartial bool) ([]InputEvent, int) {
	var events []InputEvent
	i := 0
	for i < len(data) {
		b := data[i]
		if b == 0x1B {
			if bytes.HasPrefix(data[i:], []byte("\x1b[200~")) {
				endIdx := bytes.Index(data[i+6:], []byte("\x1b[201~"))
				if endIdx >= 0 {
					payload := append([]byte(nil), data[i+6:i+6+endIdx]...)
					events = append(events, InputEvent{Key: KeyPaste, Paste: string(payload), Raw: payload})
					i += 6 + endIdx + 6
					continue
				}
				if !flushPartial && len(data)-i < 1<<20 {
					break
				}
				events = append(events, InputEvent{Key: KeyPasteStart, Raw: []byte("\x1b[200~")})
				i += 6
				continue
			}
			if i+1 >= len(data) {
				if !flushPartial {
					break
				}
				events = append(events, InputEvent{Key: KeyEsc, Raw: []byte{0x1B}})
				i++
				continue
			}
			next := data[i+1]
			if next == '[' {
				ev, n, complete := parseCSIInput(data[i:])
				if !complete && !flushPartial {
					break
				}
				if complete {
					events = append(events, ev)
					i += n
					continue
				}
			} else if next == 'O' {
				if i+2 >= len(data) {
					if !flushPartial {
						break
					}
				} else {
					ev, ok := parseSS3Input(data[i : i+3])
					if ok {
						events = append(events, ev)
						i += 3
						continue
					}
				}
			}
			events = append(events, InputEvent{Key: KeyEsc, Raw: []byte{0x1B}})
			i++
			continue
		}

		if b == '\r' || b == '\n' {
			events = append(events, InputEvent{Key: KeyEnter, Raw: []byte{b}})
			i++
			continue
		}
		if b == '\t' {
			events = append(events, InputEvent{Key: KeyTab, Raw: []byte{b}})
			i++
			continue
		}
		if b == 0x7F || b == 0x08 {
			events = append(events, InputEvent{Key: KeyBackspace, Raw: []byte{b}})
			i++
			continue
		}
		if b == 0x00 {
			events = append(events, InputEvent{Key: KeyCtrl, Ctrl: 0x00, Raw: []byte{b}})
			i++
			continue
		}
		if b >= 1 && b <= 26 {
			events = append(events, InputEvent{Key: KeyCtrl, Ctrl: b, Raw: []byte{b}})
			i++
			continue
		}
		if b < 0x80 {
			events = append(events, InputEvent{Key: KeyRune, Rune: rune(b), Raw: []byte{b}})
			i++
			continue
		}

		if !utf8.FullRune(data[i:]) && !flushPartial {
			break
		}
		r, size := utf8.DecodeRune(data[i:])
		if size <= 0 {
			size = 1
		}
		raw := append([]byte(nil), data[i:i+size]...)
		events = append(events, InputEvent{Key: KeyRune, Rune: r, Raw: raw})
		i += size
	}
	return events, i
}

func parseSS3Input(seq []byte) (InputEvent, bool) {
	raw := append([]byte(nil), seq...)
	switch seq[2] {
	case 'A':
		return InputEvent{Key: KeyUp, Raw: raw}, true
	case 'B':
		return InputEvent{Key: KeyDown, Raw: raw}, true
	case 'C':
		return InputEvent{Key: KeyRight, Raw: raw}, true
	case 'D':
		return InputEvent{Key: KeyLeft, Raw: raw}, true
	case 'H':
		return InputEvent{Key: KeyHome, Raw: raw}, true
	case 'F':
		return InputEvent{Key: KeyEnd, Raw: raw}, true
	default:
		return InputEvent{}, false
	}
}

func parseCSIInput(seq []byte) (InputEvent, int, bool) {
	// seq starts with ESC '['
	// Handle X10/normal mouse ESC [ M <cb> <cx> <cy> before CSI final byte scan.
	if len(seq) >= 3 && seq[2] == 'M' {
		if len(seq) < 6 {
			return InputEvent{}, 0, false
		}
		cb := int(seq[3]) - 32
		cx := int(seq[4]) - 32 - 1
		cy := int(seq[5]) - 32 - 1
		raw := append([]byte(nil), seq[:6]...)
		act := MousePress
		switch {
		case cb >= 64 && (cb&67) == 64:
			act = MouseWheelUp
		case cb >= 64 && (cb&67) == 65:
			act = MouseWheelDown
		case (cb & 32) != 0:
			act = MouseDrag
		case (cb & 3) == 3:
			act = MouseRelease
		}
		return InputEvent{
			IsMouse:     true,
			MouseX:      cx,
			MouseY:      cy,
			MouseButton: cb,
			MouseAct:    act,
			Raw:         raw,
		}, 6, true
	}

	end := -1
	for j := 2; j < len(seq) && j < 48; j++ {
		if seq[j] >= 0x40 && seq[j] <= 0x7E {
			end = j
			break
		}
	}
	if end < 0 {
		return InputEvent{}, 0, false
	}
	raw := append([]byte(nil), seq[:end+1]...)
	body := string(seq[2:end])
	final := seq[end]

	// SGR mouse: ESC [ < b ; x ; y M/m
	if strings.HasPrefix(body, "<") && (final == 'M' || final == 'm') {
		parts := strings.Split(body[1:], ";")
		if len(parts) == 3 {
			btn, err1 := strconv.Atoi(parts[0])
			x, err2 := strconv.Atoi(parts[1])
			y, err3 := strconv.Atoi(parts[2])
			if err1 == nil && err2 == nil && err3 == nil {
				act := MousePress
				if final == 'm' {
					act = MouseRelease
				}
				if btn >= 64 && (btn&67) == 64 {
					act = MouseWheelUp
				} else if btn >= 64 && (btn&67) == 65 {
					act = MouseWheelDown
				} else if act == MousePress && (btn&32) != 0 && btn < 64 {
					act = MouseDrag
				}
				return InputEvent{
					IsMouse:     true,
					MouseX:      x - 1,
					MouseY:      y - 1,
					MouseButton: btn,
					MouseAct:    act,
					Raw:         raw,
				}, end + 1, true
			}
		}
	}

	switch final {
	case 'A':
		return InputEvent{Key: KeyUp, Raw: raw}, end + 1, true
	case 'B':
		return InputEvent{Key: KeyDown, Raw: raw}, end + 1, true
	case 'C':
		return InputEvent{Key: KeyRight, Raw: raw}, end + 1, true
	case 'D':
		return InputEvent{Key: KeyLeft, Raw: raw}, end + 1, true
	case 'H':
		return InputEvent{Key: KeyHome, Raw: raw}, end + 1, true
	case 'F':
		return InputEvent{Key: KeyEnd, Raw: raw}, end + 1, true
	case 'Z':
		return InputEvent{Key: KeyShiftTab, Raw: raw}, end + 1, true
	case 'u':
		if ev, ok := parseKittyCSIu(body, raw); ok {
			return ev, end + 1, true
		}
	case '~':
		if ev, ok := parseModifyOtherKeys(body, raw); ok {
			return ev, end + 1, true
		}
		switch body {
		case "1", "7":
			return InputEvent{Key: KeyHome, Raw: raw}, end + 1, true
		case "3":
			return InputEvent{Key: KeyDelete, Raw: raw}, end + 1, true
		case "4", "8":
			return InputEvent{Key: KeyEnd, Raw: raw}, end + 1, true
		case "5":
			return InputEvent{Key: KeyPgUp, Raw: raw}, end + 1, true
		case "5;2":
			return InputEvent{Key: KeyShiftPgUp, Raw: raw}, end + 1, true
		case "6":
			return InputEvent{Key: KeyPgDn, Raw: raw}, end + 1, true
		case "6;2":
			return InputEvent{Key: KeyShiftPgDn, Raw: raw}, end + 1, true
		case "200":
			return InputEvent{Key: KeyPasteStart, Raw: raw}, end + 1, true
		case "201":
			return InputEvent{Key: KeyPasteEnd, Raw: raw}, end + 1, true
		}
	}
	return InputEvent{Key: KeyNone, Raw: raw}, end + 1, true
}

func parseKittyCSIu(body string, raw []byte) (InputEvent, bool) {
	if body == "" {
		return InputEvent{}, false
	}
	parts := splitByte(body, ';')
	if len(parts) > 2 {
		return InputEvent{}, false
	}
	codeStr := parts[0]
	if idx := indexByte(codeStr, ':'); idx >= 0 {
		codeStr = codeStr[:idx]
	}
	code, ok := parseCSIUint(codeStr)
	if !ok {
		return InputEvent{}, false
	}
	mod := 1
	if len(parts) == 2 {
		modStr := parts[1]
		if idx := indexByte(modStr, ':'); idx >= 0 {
			modStr = modStr[:idx]
		}
		m, ok := parseCSIUint(modStr)
		if !ok {
			return InputEvent{}, false
		}
		mod = m
	}
	ev, ok := decodeCSIKey(code, mod, raw)
	return ev, ok
}

func parseModifyOtherKeys(body string, raw []byte) (InputEvent, bool) {
	parts := splitByte(body, ';')
	if len(parts) != 3 || parts[0] != "27" {
		return InputEvent{}, false
	}
	mod, ok := parseCSIUint(parts[1])
	if !ok {
		return InputEvent{}, false
	}
	code, ok := parseCSIUint(parts[2])
	if !ok {
		return InputEvent{}, false
	}
	return decodeCSIKey(code, mod, raw)
}

func decodeCSIKey(code, mod int, raw []byte) (InputEvent, bool) {
	if mod < 1 {
		mod = 1
	}
	mods := mod - 1
	ctrlHeld := (mods & 4) != 0
	shiftHeld := (mods & 1) != 0

	if ctrlHeld {
		switch {
		case code == ' ' || code == '@':
			return InputEvent{Key: KeyCtrl, Ctrl: 0x00, Raw: raw}, true
		case code >= 'a' && code <= 'z':
			return InputEvent{Key: KeyCtrl, Ctrl: byte(code - 'a' + 1), Raw: raw}, true
		case code >= 'A' && code <= 'Z':
			return InputEvent{Key: KeyCtrl, Ctrl: byte(code - 'A' + 1), Raw: raw}, true
		}
	}

	switch code {
	case 13:
		return InputEvent{Key: KeyEnter, Raw: raw}, true
	case 9:
		if shiftHeld {
			return InputEvent{Key: KeyShiftTab, Raw: raw}, true
		}
		return InputEvent{Key: KeyTab, Raw: raw}, true
	case 27:
		return InputEvent{Key: KeyEsc, Raw: raw}, true
	case 127, 8:
		return InputEvent{Key: KeyBackspace, Raw: raw}, true
	}

	if code >= 32 && code <= 0x10FFFF && code != 127 {
		r := rune(code)
		if shiftHeld && r >= 'a' && r <= 'z' {
			r = r - 'a' + 'A'
		}
		return InputEvent{Key: KeyRune, Rune: r, Raw: raw}, true
	}
	return InputEvent{}, false
}

func parseCSIUint(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
		if n > 0x10FFFF {
			return 0, false
		}
	}
	return n, true
}

func splitByte(s string, sep byte) []string {
	var parts []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == sep {
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func indexByte(s string, target byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == target {
			return i
		}
	}
	return -1
}
