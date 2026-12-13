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

// Package vt implements an incremental VT100/xterm screen emulator supporting
// 24-bit SGR colors, scrollback, alternate screen buffers, OSC titles/notifications,
// and chunked escape/UTF-8 byte streams.
package vt

// ColorKind identifies how a terminal Color value is interpreted.
type ColorKind uint8

const (
	ColorDefault ColorKind = iota
	ColorIndexed
	ColorRGB
)

// Color represents a foreground or background terminal cell color.
type Color struct {
	Kind  ColorKind `json:"k,omitempty"`
	Index uint8     `json:"i,omitempty"`
	R     uint8     `json:"r,omitempty"`
	G     uint8     `json:"g,omitempty"`
	B     uint8     `json:"b,omitempty"`
}

// Attr is a bitmask of SGR character attributes.
type Attr uint16

const (
	AttrBold Attr = 1 << iota
	AttrDim
	AttrItalic
	AttrUnderline
	AttrBlink
	AttrInverse
	AttrHidden
	AttrStrike
)

// Style holds the foreground, background, and attribute flags of a cell.
type Style struct {
	FG   Color `json:"fg,omitempty"`
	BG   Color `json:"bg,omitempty"`
	Attr Attr  `json:"a,omitempty"`
}

// Cell is one column in the terminal grid. Width is 1 for normal runes,
// 2 for wide runes, and 0 for the trailing continuation cell of a wide rune.
type Cell struct {
	Rune  rune  `json:"c,omitempty"`
	Width uint8 `json:"w,omitempty"`
	Style Style `json:"s,omitempty"`
}

func blankCell(style Style) Cell {
	return Cell{
		Rune:  ' ',
		Width: 1,
		Style: style,
	}
}
