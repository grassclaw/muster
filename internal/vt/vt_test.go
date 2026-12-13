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
	"testing"
)

func TestSGRAndChunkedEscapeSequences(t *testing.T) {
	s := NewScreen(10, 40)
	payload := "\x1b[1;38;2;10;20;30;48:5:196mHello\x1b[0m \x1b[38:2::100:150:200mWorld\x1b[0m"
	// Feed 1 byte at a time to exercise incremental buffering across split escapes.
	for i := 0; i < len(payload); i++ {
		if _, err := s.Write([]byte{payload[i]}); err != nil {
			t.Fatalf("Write byte %d: %v", i, err)
		}
	}

	frame := s.Snapshot(0)
	if got := s.PlainText(false, 0); got != "Hello World" {
		t.Fatalf("PlainText = %q, want %q", got, "Hello World")
	}

	c0 := frame.Cells[0][0]
	if c0.Style.Attr&AttrBold == 0 {
		t.Fatal("expected AttrBold on first cell")
	}
	if c0.Style.FG != (Color{Kind: ColorRGB, R: 10, G: 20, B: 30}) {
		t.Fatalf("unexpected RGB FG: %+v", c0.Style.FG)
	}
	if c0.Style.BG != (Color{Kind: ColorIndexed, Index: 196}) {
		t.Fatalf("unexpected indexed BG: %+v", c0.Style.BG)
	}

	c6 := frame.Cells[0][6]
	if c6.Style.FG != (Color{Kind: ColorRGB, R: 100, G: 150, B: 200}) {
		t.Fatalf("unexpected colon RGB FG: %+v", c6.Style.FG)
	}
}

func TestScrollbackAltScreenAndCallbacks(t *testing.T) {
	s := NewScreen(4, 20)
	var replies []string
	var notifs []string
	s.SetCallbacks(
		func(b []byte) { replies = append(replies, string(b)) },
		func(m string) { notifs = append(notifs, m) },
	)

	// Emit 6 lines to push 2 lines into scrollback.
	_, _ = s.Write([]byte("line1\r\nline2\r\nline3\r\nline4\r\nline5\r\nline6"))
	if snap := s.Snapshot(0); snap.ScrollbackLen != 2 {
		t.Fatalf("ScrollbackLen = %d, want 2", snap.ScrollbackLen)
	}
	scrolled := s.Snapshot(2)
	if scrolled.Cells[0][0].Rune != 'l' || scrolled.Cells[0][4].Rune != '1' {
		t.Fatalf("expected top scrolled row to start with line1, got %q", rowToString(scrolled.Cells[0]))
	}

	// OSC title, OSC 9 notification, and DSR 6n.
	_, _ = s.Write([]byte("\x1b]2;claude-review\x07\x1b]9;Need approval\x1b\\\x1b[2;5H\x1b[6n"))
	if snap := s.Snapshot(0); snap.Title != "claude-review" {
		t.Fatalf("Title = %q, want claude-review", snap.Title)
	}
	if len(notifs) != 1 || notifs[0] != "Need approval" {
		t.Fatalf("notifs = %v, want [Need approval]", notifs)
	}
	if len(replies) != 1 || replies[0] != "\x1b[2;5R" {
		t.Fatalf("replies = %q, want \\x1b[2;5R", replies)
	}

	// Alt screen enter and exit preserves primary content.
	_, _ = s.Write([]byte("\x1b[?1049hALT ONLY\x1b[?1049l"))
	txt := s.PlainText(false, 0)
	if strings.Contains(txt, "ALT ONLY") || !strings.Contains(txt, "line6") {
		t.Fatalf("primary screen not restored properly: %q", txt)
	}
}

func TestChunkedUTF8AndWideRunes(t *testing.T) {
	s := NewScreen(4, 12)
	// "界" is 3-byte UTF-8 and width 2.
	b := []byte("A界B")
	for i := range b {
		_, _ = s.Write(b[i : i+1])
	}
	frame := s.Snapshot(0)
	if frame.Cells[0][1].Rune != '界' || frame.Cells[0][1].Width != 2 || frame.Cells[0][2].Width != 0 {
		t.Fatalf("unexpected wide cell layout: %+v %+v", frame.Cells[0][1], frame.Cells[0][2])
	}
	if frame.Cells[0][3].Rune != 'B' {
		t.Fatalf("expected B at col 3, got %q", frame.Cells[0][3].Rune)
	}
	if got := s.PlainText(false, 0); got != "A界B" {
		t.Fatalf("PlainText = %q, want A界B", got)
	}
}

func TestSeedScrollbackCSI3JPreservationAndAltScroll(t *testing.T) {
	s := NewScreen(4, 30)
	s.SeedScrollback([]StyledLine{
		{Text: "> prior user question", Style: Style{Attr: AttrBold}},
		{Text: "● prior assistant answer"},
	})
	if snap := s.Snapshot(0); !snap.TranscriptSeeded || snap.ScrollbackLen != 2 {
		t.Fatalf("after SeedScrollback: seeded=%v sb=%d, want true/2", snap.TranscriptSeeded, snap.ScrollbackLen)
	}

	// Emit CSI 3J (erase scrollback), enter alt screen, enable SGR mouse tracking.
	_, _ = s.Write([]byte("\x1b[3J\x1b[?1049h\x1b[?1000h\x1b[?1006hLIVE_ALT"))
	live := s.Snapshot(0)
	if !live.AltActive || live.MouseMode != 1000 || !live.SGRMouse || live.ScrollbackLen != 2 {
		t.Fatalf("unexpected live frame metadata after CSI 3J + alt + mouse: %+v", live)
	}
	if !strings.Contains(rowToString(live.Cells[0]), "LIVE_ALT") {
		t.Fatalf("expected LIVE_ALT on alt row 0, got %q", rowToString(live.Cells[0]))
	}

	// Scrolling back while altActive is true should still expose seeded scrollback.
	scrolled := s.Snapshot(2)
	if scrolled.ScrollOffset != 2 || !strings.Contains(rowToString(scrolled.Cells[0]), "> prior user question") {
		t.Fatalf("alt scrollback failed: offset=%d row0=%q", scrolled.ScrollOffset, rowToString(scrolled.Cells[0]))
	}
}
