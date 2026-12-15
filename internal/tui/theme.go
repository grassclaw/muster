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

// Package tui implements muster's terminal-native multiplexer interface:
// double-buffered ANSI canvas, project-grouped sidebar, teammates manager,
// tools/skills organizer, command palette, themes, and input decoding.
package tui

import (
	"strings"

	"github.com/grassclaw/muster/internal/vt"
)

func rgb(r, g, b uint8) vt.Color {
	return vt.Color{Kind: vt.ColorRGB, R: r, G: g, B: b}
}

// Theme defines a curated 24-bit color palette across every muster surface.
type Theme struct {
	Name        string
	DisplayName string

	ActiveRowBG   vt.Color
	HeaderBG      vt.Color
	ModalBG       vt.Color
	BackdropDimFG vt.Color
	BackdropDimBG vt.Color
	CanvasBG      vt.Color
	AccentStart   vt.Color
	AccentEnd     vt.Color

	Canvas            vt.Style
	Sidebar           vt.Style
	SidebarDim        vt.Style
	SidebarProject    vt.Style
	SidebarSelected   vt.Style
	SidebarAccent     vt.Style
	SidebarHeader     vt.Style
	SectionBar        vt.Style
	SectionDim        vt.Style
	IndexChip         vt.Style
	Brand             vt.Style
	PaneHeader        vt.Style
	PaneHeaderBold    vt.Style
	PaneHeaderDim     vt.Style
	HeaderSep         vt.Style
	HeaderAccentBar   vt.Style
	ProjectChip       vt.Style
	DockBG            vt.Style
	DockItem          vt.Style
	DockDim           vt.Style
	DockKey           vt.Style
	DockTitle         vt.Style
	DockIconPalette   vt.Style
	DockIconImport    vt.Style
	DockIconTeammates vt.Style
	DockIconOrganizer vt.Style
	SwatchCyan        vt.Style
	SwatchGreen       vt.Style
	SwatchAmber       vt.Style
	SwatchPurple      vt.Style
	TeammateGlyph     vt.Style
	StatusBar         vt.Style
	StatusBarKey      vt.Style
	StatusBarSep      vt.Style
	ModePill          vt.Style
	ModePillAlt       vt.Style
	ToastPill         vt.Style
	PrefixBar         vt.Style
	Border            vt.Style
	BorderActive      vt.Style
	Modal             vt.Style
	ModalDim          vt.Style
	ModalSelected     vt.Style
	ModalBorder       vt.Style
	ModalTitle        vt.Style
	TabActive         vt.Style
	TabIdle           vt.Style
	InputActive       vt.Style
	InputIdle         vt.Style
	BadgeWorking      vt.Style
	BadgeBlocked      vt.Style
	BadgeDone         vt.Style
	BadgeIdle         vt.Style
	BadgeExited       vt.Style
	PillWorking       vt.Style
	PillBlocked       vt.Style
	PillDone          vt.Style
	PillIdle          vt.Style
	PillExited        vt.Style
	AlertBadge        vt.Style
	Shadow            vt.Style
	CardBorder        vt.Style
	CardTitle         vt.Style
	KeyCap            vt.Style
}

// ThemeNames lists built-in color themes in cycling order.
var ThemeNames = []string{"obsidian", "amber", "nord", "paper"}

var builtinThemes = map[string]Theme{
	"obsidian": buildTheme(
		"obsidian", "Obsidian",
		rgb(9, 12, 18),   // canvasBG
		rgb(14, 19, 29),  // sidebarBG
		rgb(19, 26, 40),  // sectionBG
		rgb(18, 24, 37),  // dockBG
		rgb(22, 30, 46),  // headerBG
		rgb(30, 45, 69),  // activeRowBG
		rgb(18, 25, 38),  // modalBG
		rgb(4, 6, 10),    // shadowBG
		rgb(72, 86, 108), // dimFG
		rgb(7, 10, 15),   // dimBG
		rgb(232, 238, 248),
		rgb(138, 154, 180),
		rgb(42, 56, 78),
		rgb(56, 189, 248),  // primary sky
		rgb(192, 132, 252), // gradient end violet
		rgb(52, 211, 153),  // green
		rgb(251, 191, 36),  // amber
		rgb(248, 113, 113), // red
		rgb(192, 132, 252), // purple
		rgb(10, 14, 22),    // darkText on bright pill
	),
	"amber": buildTheme(
		"amber", "Amber",
		rgb(16, 13, 10),  // canvasBG
		rgb(24, 19, 14),  // sidebarBG
		rgb(32, 25, 19),  // sectionBG
		rgb(28, 22, 17),  // dockBG
		rgb(38, 30, 22),  // headerBG
		rgb(58, 44, 30),  // activeRowBG
		rgb(28, 22, 17),  // modalBG
		rgb(8, 6, 4),     // shadowBG
		rgb(112, 92, 72), // dimFG
		rgb(12, 9, 7),    // dimBG
		rgb(245, 234, 214),
		rgb(184, 154, 122),
		rgb(74, 56, 40),
		rgb(245, 158, 11),  // primary amber-gold
		rgb(251, 113, 133), // gradient end coral
		rgb(132, 204, 22),  // sage green
		rgb(251, 191, 36),  // bright gold
		rgb(251, 113, 133), // copper coral
		rgb(216, 180, 254), // lavender
		rgb(22, 16, 10),    // darkText
	),
	"nord": buildTheme(
		"nord", "Nord",
		rgb(32, 37, 46), // canvasBG
		rgb(41, 47, 58), // sidebarBG
		rgb(50, 57, 71), // sectionBG
		rgb(46, 52, 64), // dockBG
		rgb(56, 63, 78), // headerBG
		rgb(67, 76, 94), // activeRowBG
		rgb(44, 50, 62), // modalBG
		rgb(20, 24, 30), // shadowBG
		rgb(96, 108, 130),
		rgb(26, 30, 38),
		rgb(236, 239, 244),
		rgb(165, 177, 194),
		rgb(72, 82, 102),
		rgb(136, 192, 208), // frost cyan
		rgb(180, 142, 173), // gradient end purple
		rgb(163, 190, 140), // aurora green
		rgb(235, 203, 139), // aurora yellow
		rgb(191, 97, 106),  // aurora red
		rgb(180, 142, 173), // aurora purple
		rgb(26, 30, 38),
	),
	"paper": buildTheme(
		"paper", "Paper",
		rgb(248, 250, 252), // canvasBG
		rgb(235, 240, 247), // sidebarBG
		rgb(224, 232, 242), // sectionBG
		rgb(229, 235, 244), // dockBG
		rgb(216, 226, 238), // headerBG
		rgb(197, 218, 241), // activeRowBG
		rgb(255, 255, 255), // modalBG
		rgb(190, 200, 215), // shadowBG
		rgb(132, 144, 162), // dimFG
		rgb(232, 237, 244), // dimBG
		rgb(15, 23, 42),    // fg
		rgb(71, 85, 105),   // muted
		rgb(176, 190, 208), // border
		rgb(3, 105, 161),   // primary ocean blue
		rgb(126, 34, 206),  // gradient end purple
		rgb(4, 120, 87),    // forest emerald
		rgb(180, 83, 9),    // burnt amber
		rgb(185, 28, 28),   // crimson
		rgb(126, 34, 206),  // deep purple
		rgb(255, 255, 255), // light text on dark accent pills
	),
}

func buildTheme(
	name, displayName string,
	canvasBG, sidebarBG, sectionBG, dockBG, headerBG, activeRowBG, modalBG, shadowBG, dimFG, dimBG vt.Color,
	fg, muted, border, accent, accentEnd, green, amber, red, purple, pillText vt.Color,
) Theme {
	return Theme{
		Name:              name,
		DisplayName:       displayName,
		ActiveRowBG:       activeRowBG,
		HeaderBG:          headerBG,
		ModalBG:           modalBG,
		BackdropDimFG:     dimFG,
		BackdropDimBG:     dimBG,
		CanvasBG:          canvasBG,
		AccentStart:       accent,
		AccentEnd:         accentEnd,
		Canvas:            vt.Style{FG: fg, BG: canvasBG},
		Sidebar:           vt.Style{FG: fg, BG: sidebarBG},
		SidebarDim:        vt.Style{FG: muted, BG: sidebarBG},
		SidebarProject:    vt.Style{FG: accent, BG: sectionBG, Attr: vt.AttrBold},
		SidebarSelected:   vt.Style{FG: fg, BG: activeRowBG, Attr: vt.AttrBold},
		SidebarAccent:     vt.Style{FG: accent, BG: activeRowBG, Attr: vt.AttrBold},
		SidebarHeader:     vt.Style{FG: fg, BG: headerBG, Attr: vt.AttrBold},
		SectionBar:        vt.Style{FG: accent, BG: sectionBG, Attr: vt.AttrBold},
		SectionDim:        vt.Style{FG: muted, BG: sidebarBG, Attr: vt.AttrBold},
		IndexChip:         vt.Style{FG: accent, BG: activeRowBG},
		Brand:             vt.Style{FG: accent, BG: headerBG, Attr: vt.AttrBold},
		PaneHeader:        vt.Style{FG: fg, BG: headerBG},
		PaneHeaderBold:    vt.Style{FG: accent, BG: headerBG, Attr: vt.AttrBold},
		PaneHeaderDim:     vt.Style{FG: muted, BG: headerBG},
		HeaderSep:         vt.Style{FG: border, BG: canvasBG},
		HeaderAccentBar:   vt.Style{FG: accent, BG: canvasBG, Attr: vt.AttrBold},
		ProjectChip:       vt.Style{FG: accent, BG: activeRowBG, Attr: vt.AttrBold},
		DockBG:            vt.Style{FG: fg, BG: dockBG},
		DockItem:          vt.Style{FG: accent, BG: dockBG, Attr: vt.AttrBold},
		DockDim:           vt.Style{FG: muted, BG: dockBG},
		DockKey:           vt.Style{FG: fg, BG: activeRowBG, Attr: vt.AttrBold},
		DockTitle:         vt.Style{FG: muted, BG: sidebarBG, Attr: vt.AttrBold},
		DockIconPalette:   vt.Style{FG: accent, BG: dockBG, Attr: vt.AttrBold},
		DockIconImport:    vt.Style{FG: green, BG: dockBG, Attr: vt.AttrBold},
		DockIconTeammates: vt.Style{FG: purple, BG: dockBG, Attr: vt.AttrBold},
		DockIconOrganizer: vt.Style{FG: amber, BG: dockBG, Attr: vt.AttrBold},
		SwatchCyan:        vt.Style{FG: accent, BG: dockBG, Attr: vt.AttrBold},
		SwatchGreen:       vt.Style{FG: green, BG: dockBG, Attr: vt.AttrBold},
		SwatchAmber:       vt.Style{FG: amber, BG: dockBG, Attr: vt.AttrBold},
		SwatchPurple:      vt.Style{FG: purple, BG: dockBG, Attr: vt.AttrBold},
		TeammateGlyph:     vt.Style{FG: purple, BG: sidebarBG, Attr: vt.AttrBold},
		StatusBar:         vt.Style{FG: muted, BG: headerBG},
		StatusBarKey:      vt.Style{FG: fg, BG: activeRowBG, Attr: vt.AttrBold},
		StatusBarSep:      vt.Style{FG: border, BG: headerBG},
		ModePill:          vt.Style{FG: pillText, BG: accent, Attr: vt.AttrBold},
		ModePillAlt:       vt.Style{FG: pillText, BG: purple, Attr: vt.AttrBold},
		ToastPill:         vt.Style{FG: pillText, BG: green, Attr: vt.AttrBold},
		PrefixBar:         vt.Style{FG: pillText, BG: amber, Attr: vt.AttrBold},
		Border:            vt.Style{FG: border, BG: sidebarBG},
		BorderActive:      vt.Style{FG: accent, BG: sidebarBG, Attr: vt.AttrBold},
		Modal:             vt.Style{FG: fg, BG: modalBG},
		ModalDim:          vt.Style{FG: muted, BG: modalBG},
		ModalSelected:     vt.Style{FG: fg, BG: activeRowBG, Attr: vt.AttrBold},
		ModalBorder:       vt.Style{FG: accent, BG: modalBG},
		ModalTitle:        vt.Style{FG: accent, BG: modalBG, Attr: vt.AttrBold},
		TabActive:         vt.Style{FG: pillText, BG: accent, Attr: vt.AttrBold},
		TabIdle:           vt.Style{FG: muted, BG: activeRowBG},
		InputActive:       vt.Style{FG: fg, BG: activeRowBG, Attr: vt.AttrUnderline},
		InputIdle:         vt.Style{FG: muted, BG: headerBG},
		BadgeWorking:      vt.Style{FG: accent, BG: sidebarBG, Attr: vt.AttrBold},
		BadgeBlocked:      vt.Style{FG: amber, BG: sidebarBG, Attr: vt.AttrBold},
		BadgeDone:         vt.Style{FG: green, BG: sidebarBG, Attr: vt.AttrBold},
		BadgeIdle:         vt.Style{FG: muted, BG: sidebarBG},
		BadgeExited:       vt.Style{FG: red, BG: sidebarBG},
		PillWorking:       vt.Style{FG: pillText, BG: accent, Attr: vt.AttrBold},
		PillBlocked:       vt.Style{FG: pillText, BG: amber, Attr: vt.AttrBold},
		PillDone:          vt.Style{FG: pillText, BG: green, Attr: vt.AttrBold},
		PillIdle:          vt.Style{FG: fg, BG: activeRowBG},
		PillExited:        vt.Style{FG: pillText, BG: red, Attr: vt.AttrBold},
		AlertBadge:        vt.Style{FG: pillText, BG: amber, Attr: vt.AttrBold},
		Shadow:            vt.Style{FG: shadowBG, BG: shadowBG},
		CardBorder:        vt.Style{FG: border, BG: modalBG},
		CardTitle:         vt.Style{FG: accent, BG: modalBG, Attr: vt.AttrBold},
		KeyCap:            vt.Style{FG: pillText, BG: accent, Attr: vt.AttrBold},
	}
}

// ThemeByName returns a built-in theme by slug, falling back to obsidian.
func ThemeByName(name string) Theme {
	key := strings.ToLower(strings.TrimSpace(name))
	if t, ok := builtinThemes[key]; ok {
		return t
	}
	return builtinThemes["obsidian"]
}

// NextThemeName returns the next built-in theme slug after cur.
func NextThemeName(cur string) string {
	norm := ThemeByName(cur).Name
	for i, name := range ThemeNames {
		if name == norm {
			return ThemeNames[(i+1)%len(ThemeNames)]
		}
	}
	return ThemeNames[0]
}
