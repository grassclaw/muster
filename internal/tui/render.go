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
	"fmt"
	"strings"
	"time"

	"github.com/grassclaw/muster/internal/adopt"
	"github.com/grassclaw/muster/internal/config"
	"github.com/grassclaw/muster/internal/protocol"
	"github.com/grassclaw/muster/internal/vt"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func workingSpinner(tick int) string {
	if tick <= 0 {
		return "●"
	}
	return spinnerFrames[(tick-1)%len(spinnerFrames)]
}

// RenderToString renders a complete frame into plain text (or ANSI when ansi=true).
func (a *App) RenderToString(cols, rows int, ansi bool) string {
	a.SetSize(rows, cols)
	a.rebuildSidebarRows()
	c := NewCanvas(a.rows, a.cols)
	a.Render(c)
	if ansi {
		return c.ANSIString()
	}
	return c.PlainString()
}

// Render paints the entire TUI state onto canvas.
func (a *App) Render(c *Canvas) {
	th := a.activeTheme()
	c.Clear(th.Canvas)
	a.rebuildSidebarRows()

	tx, ty, tw, thRect := a.TerminalRect()
	sw := 0
	if !a.sidebarCollapsed && a.cols >= 60 {
		sw = tx - 1
	}

	if sw > 0 {
		a.renderSidebar(c, sw)
		divSt := th.Border
		if a.resizingSidebar {
			divSt = th.BorderActive
		}
		for y := 0; y < a.rows-1; y++ {
			c.SetCell(sw, y, vt.Cell{Rune: '│', Width: 1, Style: divSt})
		}
	}

	a.renderTerminalPane(c, tx, ty, tw, thRect)
	a.renderStatusBar(c)

	switch a.mode {
	case ModeTeammates:
		a.renderTeammatesModal(c)
	case ModeOrganizer:
		a.renderOrganizerModal(c)
	case ModeModalProject:
		a.renderFormModal(c, "New Project Section", "Enter submit · Tab next · Esc cancel")
	case ModeModalSpawn:
		a.renderFormModal(c, "Spawn Session", "Enter submit · Left/Right cycle · Esc cancel")
	case ModeModalRename:
		a.renderFormModal(c, "Rename / Move Session", "Enter save · Tab next · Left/Right project · Esc cancel")
	case ModeModalNewTeammate:
		a.renderFormModal(c, "Create Teammate (.claude/agents/)", "Enter submit · Tab next · Esc cancel")
	case ModeModalNewSkill:
		a.renderFormModal(c, "Create Skill (SKILL.md)", "Enter submit · Tab next · Esc cancel")
	case ModeModalAssignSkill:
		a.renderAssignSkillModal(c)
	case ModeImport:
		a.renderImportModal(c)
	case ModePalette:
		a.renderPaletteModal(c)
	case ModeHelp:
		a.renderHelpModal(c)
	}
}

func (a *App) activeTheme() Theme {
	if a.theme.Name == "" {
		return ThemeByName("obsidian")
	}
	return a.theme
}

func (a *App) renderSidebar(c *Canvas, sw int) {
	th := a.activeTheme()
	c.FillRect(0, 0, sw, a.rows-1, th.Sidebar)
	c.FillRect(0, 0, sw, 1, th.SidebarHeader)
	c.DrawText(1, 0, 2, "◈", th.Brand)
	c.DrawText(3, 0, sw-4, "muster", th.SidebarHeader)

	workingCount, blockedCount, doneCount := 0, 0, 0
	for _, s := range a.sessions {
		switch s.Status {
		case protocol.StatusWorking:
			workingCount++
		case protocol.StatusBlocked:
			blockedCount++
		case protocol.StatusDone:
			doneCount++
		}
	}
	rightX := sw - 1
	if blockedCount > 0 {
		badge := fmt.Sprintf(" !%d ", blockedCount)
		rightX -= len(badge)
		if rightX > 9 {
			c.FillRect(rightX, 0, len(badge), 1, th.AlertBadge)
			c.DrawText(rightX, 0, len(badge), badge, th.AlertBadge)
		}
		rightX--
	}
	if workingCount > 0 || doneCount > 0 {
		summary := fmt.Sprintf("●%d ✓%d", workingCount, doneCount)
		if rightX-len(summary) > 9 {
			rightX -= len(summary)
			c.DrawText(rightX, 0, len(summary), summary, th.SidebarHeader)
		}
	}

	footerStart := a.rows - 8
	if footerStart < 3 {
		footerStart = 3
	}

	sessionIdx := 0
	for idx, row := range a.sidebarRows {
		if row.kind == rowShortcutImport || row.kind == rowShortcutTeammates || row.kind == rowShortcutOrganizer {
			continue
		}
		if row.y >= footerStart {
			break
		}
		selected := a.mode == ModeSidebar && idx == a.sidebarCursor
		switch row.kind {
		case rowProject:
			proj := findProjectByID(a.projects, row.projectID)
			if proj == nil {
				continue
			}
			arrow := "▾"
			if proj.Collapsed {
				arrow = "▸"
			}
			count := countProjectSessions(a.sessions, proj.ID)
			nameBudget := maxInt(4, sw-8)
			line := fmt.Sprintf("%s %s (%d)", arrow, TruncateEllipsis(proj.Name, nameBudget), count)
			st := th.SidebarProject
			if a.dragSessionID != "" && a.dragMoved && a.dragTargetProj == proj.ID {
				line = fmt.Sprintf("→ %s (%d)", TruncateEllipsis(proj.Name, nameBudget), count)
				c.FillRect(0, row.y, sw, 1, th.PrefixBar)
				st = th.PrefixBar
			} else if selected {
				c.FillRect(0, row.y, sw, 1, th.SidebarSelected)
				c.DrawText(0, row.y, 1, "▎", th.SidebarAccent)
				st = th.SidebarSelected
			}
			c.DrawText(1, row.y, sw-2, line, st)
		case rowSession:
			sessionIdx++
			sess := findSessionByID(a.sessions, row.sessionID)
			if sess == nil {
				continue
			}
			isFocused := sess.ID == a.focusSessionID
			rowSt := th.Sidebar
			if selected || isFocused {
				c.FillRect(0, row.y, sw, 1, th.SidebarSelected)
				c.DrawText(0, row.y, 1, "▎", th.SidebarAccent)
				rowSt = th.SidebarSelected
			}
			glyph, badgeSt := a.statusGlyphStyle(sess.Status, true)
			if selected || isFocused {
				badgeSt.BG = th.ActiveRowBG
			}
			c.DrawText(2, row.y, 2, glyph, badgeSt)
			labelX := 4
			if sess.Teammate != "" {
				tmSt := th.TeammateGlyph
				if selected || isFocused {
					tmSt.BG = th.ActiveRowBG
				}
				c.DrawText(4, row.y, 2, "◈", tmSt)
				labelX = 6
			}
			age := formatElapsed(sess.UpdatedAt)
			if sessionIdx <= 9 && sw >= 30 && age != "" {
				age = fmt.Sprintf("%s %d", age, sessionIdx)
			}
			labelMax := sw - labelX - 2 - len(age)
			if labelMax < 4 {
				labelMax = 4
			}
			c.DrawText(labelX, row.y, labelMax, TruncateEllipsis(sess.Label, labelMax), rowSt)
			if age != "" && sw-len(age)-1 > labelX+2 {
				dimSt := th.SidebarDim
				if selected || isFocused {
					dimSt = th.SidebarSelected
				}
				c.DrawText(sw-len(age)-1, row.y, len(age), age, dimSt)
			}
		}
	}

	// Bottom sidebar sections: Import + Teammates + Organizer summary.
	for col := 0; col < sw; col++ {
		c.SetCell(col, footerStart-1, vt.Cell{Rune: '─', Width: 1, Style: th.Border})
	}
	impSt := th.SidebarProject
	if a.mode == ModeSidebar && a.sidebarCursor < len(a.sidebarRows) && a.sidebarRows[a.sidebarCursor].kind == rowShortcutImport {
		c.FillRect(0, footerStart, sw, 1, th.SidebarSelected)
		c.DrawText(0, footerStart, 1, "▎", th.SidebarAccent)
		impSt = th.SidebarSelected
	}
	c.DrawText(1, footerStart, sw-2, "↓ IMPORT / SEARCH [i]", impSt)

	tmY := footerStart + 1
	tmLine := fmt.Sprintf("◈ TEAMMATES (%d) [t]", len(a.teammateList))
	tmSt := th.SidebarProject
	if a.mode == ModeSidebar && a.sidebarCursor < len(a.sidebarRows) && a.sidebarRows[a.sidebarCursor].kind == rowShortcutTeammates {
		c.FillRect(0, tmY, sw, 1, th.SidebarSelected)
		c.DrawText(0, tmY, 1, "▎", th.SidebarAccent)
		tmSt = th.SidebarSelected
	}
	c.DrawText(1, tmY, sw-2, tmLine, tmSt)
	for i := 0; i < 2; i++ {
		if i < len(a.teammateList) {
			tm := a.teammateList[i]
			c.DrawText(2, tmY+1+i, sw-3, TruncateEllipsis(fmt.Sprintf("◈ %s (%s)", tm.Name, tm.Scope[:1]), sw-3), th.SidebarDim)
		} else if i == 0 {
			c.DrawText(2, tmY+1, sw-3, "(none discovered)", th.SidebarDim)
		}
	}

	orgY := footerStart + 4
	if orgY < a.rows-1 {
		orgSt := th.SidebarProject
		if a.mode == ModeSidebar && a.sidebarCursor < len(a.sidebarRows) && a.sidebarRows[a.sidebarCursor].kind == rowShortcutOrganizer {
			c.FillRect(0, orgY, sw, 1, th.SidebarSelected)
			c.DrawText(0, orgY, 1, "▎", th.SidebarAccent)
			orgSt = th.SidebarSelected
		}
		c.DrawText(1, orgY, sw-2, "ORGANIZER [o]", orgSt)
		enabledSkills, totalSkills := 0, 0
		mcpCount := 0
		hookMark := "○"
		if a.inventory != nil {
			totalSkills = len(a.inventory.Skills)
			for _, sk := range a.inventory.Skills {
				if sk.Enabled {
					enabledSkills++
				}
			}
			mcpCount = len(a.inventory.MCPServers)
			if a.inventory.MusterHooksGlobal || a.inventory.MusterHooksProject {
				hookMark = "✓"
			}
		}
		if orgY+1 < a.rows-1 {
			c.DrawText(2, orgY+1, sw-3, fmt.Sprintf("Skills %d/%d · MCP %d", enabledSkills, totalSkills, mcpCount), th.SidebarDim)
		}
		if orgY+2 < a.rows-1 {
			c.DrawText(2, orgY+2, sw-3, fmt.Sprintf("Hooks %s · %s", hookMark, th.DisplayName), th.SidebarDim)
		}
	}
}

func (a *App) renderTerminalPane(c *Canvas, tx, ty, tw, height int) {
	th := a.activeTheme()
	c.FillRect(tx, 0, tw, 1, th.PaneHeader)
	sess := a.focusedSession()
	if sess == nil {
		c.DrawText(tx+1, 0, tw-2, "◈ muster — no active session", th.PaneHeaderBold)
		a.renderEmptyState(c, tx, ty, tw, height)
		c.SetCursor(0, 0, false)
		return
	}

	pillText := a.animatedStatusPillText(sess.Status)
	pillSt := a.statusPillStyle(sess.Status)
	liveSB := 0
	if a.frame != nil {
		liveSB = a.frame.ScrollbackLen
	}
	extra := a.extraHistoryLines()
	scrollBadge := ""
	if a.scrollOffset > 0 {
		tag := "SCROLL"
		if a.scrollOffset > liveSB && len(extra) > 0 {
			tag = "HISTORY"
		}
		scrollBadge = fmt.Sprintf("[%s -%d]", tag, a.scrollOffset)
	}
	pill := " " + pillText + " "
	rightReserve := len([]rune(pill)) + 2
	if scrollBadge != "" {
		rightReserve += len(scrollBadge) + 1
	}

	displayLabel := sess.Label
	if sess.Teammate != "" {
		displayLabel = "◈ " + displayLabel
	}
	header := fmt.Sprintf("[%s] %s (%s)", sess.ProjectID, displayLabel, sess.Harness)
	if sess.StatusDetail != "" {
		header += " · " + sess.StatusDetail
	}
	if sess.Title != "" && sess.Title != sess.Label {
		header += " — " + sess.Title
	}
	headerMax := maxInt(8, tw-rightReserve-1)
	c.DrawText(tx+1, 0, headerMax, TruncateEllipsis(header, headerMax), th.PaneHeaderBold)

	pillW := textDisplayWidth(pill)
	if pillW+2 < tw {
		px := tx + tw - pillW - 1
		if scrollBadge != "" && px-len(scrollBadge)-1 > tx+4 {
			sbX := px - len(scrollBadge) - 1
			c.DrawText(sbX, 0, len(scrollBadge), scrollBadge, th.PaneHeaderDim)
		}
		c.FillRect(px, 0, pillW, 1, pillSt)
		c.DrawText(px, 0, pillW, pill, pillSt)
	}

	if a.scrollOffset > liveSB && len(extra) > 0 {
		extraScroll := a.scrollOffset - liveSB
		start := len(extra) - extraScroll
		for r := 0; r < height; r++ {
			vIdx := start + r
			if vIdx >= 0 && vIdx < len(extra) {
				ln := extra[vIdx]
				st := th.Canvas
				switch ln.Kind {
				case adopt.LineUser:
					st = vt.Style{Attr: vt.AttrBold, FG: th.PaneHeaderBold.FG, BG: th.CanvasBG}
				case adopt.LineTool:
					st = vt.Style{Attr: vt.AttrDim, FG: th.SidebarDim.FG, BG: th.CanvasBG}
				case adopt.LineSep:
					st = vt.Style{Attr: vt.AttrDim, FG: th.Border.FG, BG: th.CanvasBG}
				}
				c.DrawText(tx, ty+r, tw, ln.Text, st)
				continue
			}
			fr := vIdx - len(extra)
			if a.frame != nil && fr >= 0 && fr < len(a.frame.Cells) {
				row := a.frame.Cells[fr]
				maxC := tw
				if len(row) < maxC {
					maxC = len(row)
				}
				for col := 0; col < maxC; col++ {
					c.SetCell(tx+col, ty+r, row[col])
				}
			}
		}
		a.applySelectionHighlight(c, tx, ty, tw, height)
		c.SetCursor(0, 0, false)
		return
	}

	if a.frame != nil {
		maxR := height
		if len(a.frame.Cells) < maxR {
			maxR = len(a.frame.Cells)
		}
		for r := 0; r < maxR; r++ {
			row := a.frame.Cells[r]
			maxC := tw
			if len(row) < maxC {
				maxC = len(row)
			}
			for col := 0; col < maxC; col++ {
				c.SetCell(tx+col, ty+r, row[col])
			}
		}
		a.applySelectionHighlight(c, tx, ty, tw, height)
		if a.mode == ModeTerminal && a.frame.CursorVisible && a.scrollOffset == 0 {
			cx := tx + a.frame.CursorX
			cy := ty + a.frame.CursorY
			if cx >= tx && cx < tx+tw && cy >= ty && cy < ty+height {
				c.SetCursor(cx, cy, true)
				return
			}
		}
	}
	c.SetCursor(0, 0, false)
}

func (a *App) applySelectionHighlight(c *Canvas, tx, ty, tw, th int) {
	if !a.selActive || tw <= 0 || th <= 0 {
		return
	}
	sx, sy, ex, ey := a.normalizedSelection(tw, th)
	for r := sy; r <= ey && r < th; r++ {
		cStart := 0
		if r == sy {
			cStart = sx
		}
		cEnd := tw - 1
		if r == ey {
			cEnd = ex
		}
		for col := cStart; col <= cEnd && col < tw; col++ {
			c.InvertCell(tx+col, ty+r)
		}
	}
}

func (a *App) renderEmptyState(c *Canvas, tx, ty, tw, th int) {
	theme := a.activeTheme()
	c.FillRect(tx, ty, tw, th, theme.Canvas)

	items := [][2]string{
		{"i / Ctrl-B i", "Capture & import live/recent Claude sessions"},
		{"/ / Ctrl-B /", "Search all active & past sessions"},
		{"k / Ctrl-B k", "Open Command Palette (actions, themes, jump)"},
		{"p / Ctrl-B p", "Add a collapsible project section"},
		{"n / Ctrl-B n", "Spawn a session in the active project"},
		{"t / Ctrl-B t", "Open ◈ Teammates Manager (.claude/agents/*.md)"},
		{"o / Ctrl-B o", "Open Tools & Skills Organizer (.claude/)"},
		{"c / Ctrl-B c", "Cycle theme (Obsidian · Amber · Nord · Paper)"},
		{"! / Ctrl-B !", "Jump to next session needing response"},
		{"? / Ctrl-B ?", "Show all keybindings   (q detach)"},
	}

	cardW := minInt(tw-4, 72)
	cardH := len(items) + 4
	if cardW < 34 || cardH > th-4 {
		startY := ty + maxInt(1, (th-len(items)-2)/3)
		c.DrawText(tx+2, startY, tw-4, "◈ muster — Claude Code & Agent Multiplexer", vt.Style{FG: theme.PaneHeaderBold.FG, BG: theme.CanvasBG, Attr: vt.AttrBold})
		for i, item := range items {
			if startY+2+i >= ty+th {
				break
			}
			c.DrawText(tx+2, startY+2+i, tw-4, fmt.Sprintf("%-13s  %s", item[0], item[1]), theme.Canvas)
		}
		return
	}

	bannerY := ty + maxInt(1, (th-cardH-5)/2)
	title := "◈  m u s t e r"
	sub := "Terminal-native Claude Code & agent multiplexer"
	if bannerY < ty+th {
		c.DrawText(tx+maxInt(1, (tw-textDisplayWidth(title))/2), bannerY, tw-2, title, vt.Style{FG: theme.PaneHeaderBold.FG, BG: theme.CanvasBG, Attr: vt.AttrBold})
	}
	if bannerY+1 < ty+th {
		c.DrawText(tx+maxInt(1, (tw-textDisplayWidth(sub))/2), bannerY+1, tw-2, sub, vt.Style{FG: theme.SidebarDim.FG, BG: theme.CanvasBG})
	}

	cardX := tx + maxInt(2, (tw-cardW)/2)
	cardY := bannerY + 3
	c.DrawShadow(cardX, cardY, cardW, cardH, theme.Shadow)
	c.DrawBox(cardX, cardY, cardW, cardH, "Quick Start", theme.CardBorder, theme.CardTitle, theme.Modal)

	for i, item := range items {
		ry := cardY + 2 + i
		if ry >= cardY+cardH-1 {
			break
		}
		keyLabel := " " + item[0] + " "
		c.FillRect(cardX+2, ry, len(keyLabel), 1, theme.KeyCap)
		c.DrawText(cardX+2, ry, len(keyLabel), keyLabel, theme.KeyCap)
		descX := cardX + 2 + len(keyLabel) + 2
		descW := cardX + cardW - 2 - descX
		c.DrawText(descX, ry, descW, TruncateEllipsis(item[1], descW), theme.Modal)
	}

	stripY := cardY + cardH + 2
	if stripY < ty+th {
		enabledSkills, totalSkills := 0, 0
		if a.inventory != nil {
			totalSkills = len(a.inventory.Skills)
			for _, sk := range a.inventory.Skills {
				if sk.Enabled {
					enabledSkills++
				}
			}
		}
		telemetry := fmt.Sprintf("Projects %d · Sessions %d · Teammates %d · Skills %d/%d · Theme %s",
			len(a.projects), len(a.sessions), len(a.teammateList), enabledSkills, totalSkills, theme.DisplayName)
		c.DrawText(tx+maxInt(1, (tw-textDisplayWidth(telemetry))/2), stripY, tw-2, telemetry, vt.Style{FG: theme.SidebarDim.FG, BG: theme.CanvasBG})
	}
}

func (a *App) renderStatusBar(c *Canvas) {
	th := a.activeTheme()
	y := a.rows - 1
	if a.prefixArmed {
		c.FillRect(0, y, a.cols, 1, th.PrefixBar)
		c.DrawText(1, y, a.cols-2, "PREFIX: [k] palette  [/] search  [i] import  [!] blocked  [c] theme  [1-9] jump  [s] sidebar  [z] zoom  [p] project  [n] spawn  [t] teammates  [o] organizer  [d] detach", th.PrefixBar)
		return
	}
	c.FillRect(0, y, a.cols, 1, th.StatusBar)

	modeLabel := " TERMINAL "
	modeSt := th.ModePill
	switch a.mode {
	case ModeSidebar:
		modeLabel = " SIDEBAR "
		modeSt = th.ModePillAlt
	case ModeScrollback:
		modeLabel = fmt.Sprintf(" SCROLLBACK -%d ", a.scrollOffset)
		modeSt = th.ModePillAlt
	case ModePalette:
		modeLabel = " PALETTE "
		modeSt = th.ModePill
	default:
		if !a.mouseEnabled {
			modeLabel = " MOUSE OFF "
			modeSt = th.AlertBadge
		}
	}
	cur := 0
	mw := textDisplayWidth(modeLabel)
	c.FillRect(cur, y, mw, 1, modeSt)
	c.DrawText(cur, y, mw, modeLabel, modeSt)
	cur += mw + 1

	themeBadge := "◈ " + th.DisplayName
	rightLimit := a.cols - textDisplayWidth(themeBadge) - 2
	if rightLimit < cur+12 {
		rightLimit = a.cols - 1
	}

	if a.statusBanner != "" && cur < rightLimit {
		toast := " " + TruncateEllipsis(a.statusBanner, maxInt(10, (rightLimit-cur)/2)) + " "
		tw := textDisplayWidth(toast)
		c.FillRect(cur, y, tw, 1, th.ToastPill)
		c.DrawText(cur, y, tw, toast, th.ToastPill)
		cur += tw + 2
	}

	var hints [][2]string
	switch {
	case a.mode == ModeTerminal && a.focusSessionID == "":
		hints = [][2]string{{"i", "import"}, {"/", "search"}, {"k", "palette"}, {"c", "theme"}, {"p", "project"}, {"n", "spawn"}, {"?", "help"}, {"q", "detach"}}
	case a.mode == ModeSidebar:
		hints = [][2]string{{"j/k", "move"}, {"Enter", "open"}, {":", "palette"}, {"e", "rename"}, {"c", "theme"}, {"i", "import"}, {"Tab", "pane"}}
	case a.mode == ModeScrollback:
		hints = [][2]string{{"j/k", "line"}, {"PgUp/Dn", "page"}, {"g/G", "bounds"}, {"q/Esc", "exit"}}
	default:
		hints = [][2]string{{"Ctrl-B k", "palette"}, {"/", "search"}, {"i", "import"}, {"!", "blocked"}, {"c", "theme"}, {"1-9", "jump"}, {"?", "help"}}
	}
	if cur < rightLimit {
		c.DrawKeyHints(cur, y, rightLimit-cur, th.StatusBarKey, th.StatusBar, th.StatusBarSep, hints)
	}
	if a.cols-len(themeBadge)-1 > cur+4 {
		c.DrawText(a.cols-len(themeBadge)-1, y, len(themeBadge), themeBadge, th.StatusBar)
	}
}

func (a *App) renderTeammatesModal(c *Canvas) {
	th := a.activeTheme()
	c.DimBackdrop(th.BackdropDimFG, th.BackdropDimBG)

	w := minInt(a.cols-6, 96)
	h := minInt(a.rows-4, 24)
	x := (a.cols - w) / 2
	y := (a.rows - h) / 2
	c.DrawShadow(x, y, w, h, th.Shadow)
	c.DrawBox(x, y, w, h, "◈ Teammates (.claude/agents/*.md)", th.ModalBorder, th.ModalTitle, th.Modal)

	listW := w / 3
	if listW < 24 {
		listW = 24
	}
	for row := y + 1; row < y+h-2; row++ {
		c.SetCell(x+listW, row, vt.Cell{Rune: '│', Width: 1, Style: th.ModalBorder})
	}

	if len(a.teammateList) == 0 {
		c.DrawText(x+2, y+2, listW-3, "No teammates found.", th.ModalDim)
		c.DrawText(x+2, y+3, listW-3, "Press 'c' to create.", th.ModalDim)
	} else {
		for i, tm := range a.teammateList {
			if i >= h-4 {
				break
			}
			st := th.Modal
			if i == a.tmCursor {
				c.FillRect(x+1, y+1+i, listW-1, 1, th.ModalSelected)
				st = th.ModalSelected
			}
			c.DrawText(x+2, y+1+i, listW-3, TruncateEllipsis(fmt.Sprintf("◈ %-12s [%s]", tm.Name, tm.Scope), listW-3), st)
		}

		if a.tmCursor >= 0 && a.tmCursor < len(a.teammateList) {
			tm := a.teammateList[a.tmCursor]
			dx := x + listW + 2
			dw := w - listW - 4
			c.DrawText(dx, y+1, dw, fmt.Sprintf("%s (%s)", tm.Name, tm.Scope), th.ModalTitle)
			c.DrawText(dx, y+2, dw, fmt.Sprintf("Harness: %s  Model: %s", tm.Harness, nonEmptyStr(tm.Model, "default")), th.Modal)
			c.DrawText(dx, y+3, dw, TruncateEllipsis("Desc: "+nonEmptyStr(tm.Description, "-"), dw), th.ModalDim)
			c.DrawText(dx, y+4, dw, TruncateEllipsis("Tools: "+nonEmptyStr(strings.Join(tm.Tools, ", "), "inherited"), dw), th.ModalDim)
			c.DrawText(dx, y+5, dw, TruncateEllipsis("Skills: "+nonEmptyStr(strings.Join(tm.Skills, ", "), "none"), dw), th.ModalDim)
			c.DrawText(dx, y+6, dw, TruncateEllipsis("File: "+tm.FilePath, dw), th.ModalDim)
			if tm.PromptBody != "" {
				c.DrawText(dx, y+8, dw, "Prompt:", th.Modal)
				c.DrawText(dx, y+9, dw, TruncateEllipsis(tm.PromptBody, dw), th.ModalDim)
			}
		}
	}
	c.DrawText(x+2, y+h-2, w-4, "Enter launch in active project · c create · d delete · Esc close", th.ModalDim)
}

func (a *App) renderOrganizerModal(c *Canvas) {
	th := a.activeTheme()
	c.DimBackdrop(th.BackdropDimFG, th.BackdropDimBG)

	w := minInt(a.cols-4, 104)
	h := minInt(a.rows-4, 26)
	x := (a.cols - w) / 2
	y := (a.rows - h) / 2
	c.DrawShadow(x, y, w, h, th.Shadow)
	c.DrawBox(x, y, w, h, "Tools & Skills Organizer (.claude/)", th.ModalBorder, th.ModalTitle, th.Modal)

	tabs := []string{"[1] Skills", "[2] MCP Tools", "[3] Hooks"}
	tx := x + 2
	for idx, label := range tabs {
		pill := " " + label + " "
		st := th.TabIdle
		if idx == a.orgTab {
			st = th.TabActive
		}
		c.FillRect(tx, y+1, len(pill), 1, st)
		c.DrawText(tx, y+1, len(pill), pill, st)
		tx += len(pill) + 1
	}
	c.DrawText(x+w-22, y+1, 20, "Scope: "+a.orgScope+" [g]", th.ModalDim)

	listW := w / 2
	for row := y + 2; row < y+h-2; row++ {
		c.SetCell(x+listW, row, vt.Cell{Rune: '│', Width: 1, Style: th.ModalBorder})
	}

	dx := x + listW + 2
	dw := w - listW - 4

	switch a.orgTab {
	case 0:
		skills := a.filteredSkills()
		for i, sk := range skills {
			if i >= h-5 {
				break
			}
			mark := "[ ]"
			if sk.Enabled {
				mark = "[x]"
			}
			st := th.Modal
			if i == a.orgCursor {
				c.FillRect(x+1, y+2+i, listW-1, 1, th.ModalSelected)
				st = th.ModalSelected
			}
			c.DrawText(x+2, y+2+i, listW-3, TruncateEllipsis(fmt.Sprintf("%s %-16s (%s/%s)", mark, sk.Slug, sk.Scope, sk.SourceKind), listW-3), st)
		}
		if a.orgCursor >= 0 && a.orgCursor < len(skills) {
			sk := skills[a.orgCursor]
			c.DrawText(dx, y+2, dw, sk.Name, th.ModalTitle)
			c.DrawText(dx, y+3, dw, TruncateEllipsis("Desc: "+nonEmptyStr(sk.Description, "-"), dw), th.Modal)
			c.DrawText(dx, y+4, dw, TruncateEllipsis("Path: "+sk.Path, dw), th.ModalDim)
			if sk.IsSymlink {
				c.DrawText(dx, y+5, dw, TruncateEllipsis("Symlink -> "+sk.SymlinkTarget, dw), th.ModalDim)
			}
			if sk.Preview != "" {
				c.DrawText(dx, y+7, dw, TruncateEllipsis(sk.Preview, dw), th.ModalDim)
			}
		}
		c.DrawText(x+2, y+h-2, w-4, "Space toggle · c create skill · a assign to teammate · g scope · R rescan · Esc close", th.ModalDim)

	case 1:
		mcps := a.filteredMCPs()
		for i, m := range mcps {
			if i >= h-5 {
				break
			}
			mark := "[ ]"
			if m.Enabled {
				mark = "[x]"
			}
			st := th.Modal
			if i == a.orgCursor {
				c.FillRect(x+1, y+2+i, listW-1, 1, th.ModalSelected)
				st = th.ModalSelected
			}
			c.DrawText(x+2, y+2+i, listW-3, TruncateEllipsis(fmt.Sprintf("%s %-16s (%s)", mark, m.Name, m.Source), listW-3), st)
		}
		if a.orgCursor >= 0 && a.orgCursor < len(mcps) {
			m := mcps[a.orgCursor]
			c.DrawText(dx, y+2, dw, m.Name, th.ModalTitle)
			c.DrawText(dx, y+3, dw, fmt.Sprintf("Type: %s  Source: %s", m.Type, m.Source), th.Modal)
			if m.Command != "" {
				c.DrawText(dx, y+4, dw, TruncateEllipsis("Cmd: "+m.Command+" "+strings.Join(m.Args, " "), dw), th.ModalDim)
			}
			if m.URL != "" {
				c.DrawText(dx, y+4, dw, TruncateEllipsis("URL: "+m.URL, dw), th.ModalDim)
			}
			row := y + 6
			for k, v := range m.RedactedEnv {
				if row >= y+h-3 {
					break
				}
				c.DrawText(dx, row, dw, fmt.Sprintf("env %s=%s", k, v), th.ModalDim)
				row++
			}
		}
		c.DrawText(x+2, y+h-2, w-4, "Space toggle (.mcp.json via settings.local.json) · g scope · R rescan · Esc close", th.ModalDim)

	case 2:
		if a.inventory != nil {
			for i, hk := range a.inventory.Hooks {
				if i >= h-5 {
					break
				}
				st := th.Modal
				if i == a.orgCursor {
					c.FillRect(x+1, y+2+i, listW-1, 1, th.ModalSelected)
					st = th.ModalSelected
				}
				tag := "user"
				if hk.IsMuster {
					tag = "muster"
				}
				c.DrawText(x+2, y+2+i, listW-3, fmt.Sprintf("%-16s [%s/%s]", hk.Event, hk.Scope, tag), st)
			}
			c.DrawText(dx, y+2, dw, "Claude Code Lifecycle Hooks", th.ModalTitle)
			globalState := "not installed"
			if a.inventory.MusterHooksGlobal {
				globalState = "installed"
			}
			c.DrawText(dx, y+3, dw, "Global ~/.claude/settings.json: "+globalState, th.Modal)
			if a.orgCursor >= 0 && a.orgCursor < len(a.inventory.Hooks) {
				hk := a.inventory.Hooks[a.orgCursor]
				c.DrawText(dx, y+5, dw, TruncateEllipsis("Command: "+hk.Command, dw), th.ModalDim)
				c.DrawText(dx, y+6, dw, TruncateEllipsis("File: "+hk.SettingsPath, dw), th.ModalDim)
			}
		}
		c.DrawText(x+2, y+h-2, w-4, "h install/uninstall muster hooks globally · R rescan · Esc close", th.ModalDim)
	}
}

func (a *App) renderFormModal(c *Canvas, title, hint string) {
	th := a.activeTheme()
	c.DimBackdrop(th.BackdropDimFG, th.BackdropDimBG)

	w := minInt(a.cols-8, 68)
	h := len(a.formFields)*2 + 6
	if h > a.rows-2 {
		h = a.rows - 2
	}
	x := (a.cols - w) / 2
	y := (a.rows - h) / 2
	c.DrawShadow(x, y, w, h, th.Shadow)
	c.DrawBox(x, y, w, h, title, th.ModalBorder, th.ModalTitle, th.Modal)

	for i, f := range a.formFields {
		row := y + 2 + i*2
		if row >= y+h-2 {
			break
		}
		c.DrawText(x+2, row, 14, f.label+":", th.Modal)
		val := f.value
		if len(f.choices) > 0 {
			val = "< " + val + " >"
		}
		st := th.InputIdle
		if i == a.formFocus {
			st = th.InputActive
		}
		c.FillRect(x+16, row, w-19, 1, st)
		c.DrawText(x+16, row, w-19, val, st)
	}
	if a.formErr != "" {
		c.DrawText(x+2, y+h-3, w-4, "Error: "+a.formErr, th.BadgeExited)
	}
	c.DrawText(x+2, y+h-2, w-4, hint, th.ModalDim)
}

func (a *App) renderAssignSkillModal(c *Canvas) {
	th := a.activeTheme()
	c.DimBackdrop(th.BackdropDimFG, th.BackdropDimBG)

	w := minInt(a.cols-8, 56)
	h := minInt(len(a.teammateList)+6, a.rows-4)
	x := (a.cols - w) / 2
	y := (a.rows - h) / 2
	c.DrawShadow(x, y, w, h, th.Shadow)
	c.DrawBox(x, y, w, h, "Assign skill: "+a.assignSkillSlug, th.ModalBorder, th.ModalTitle, th.Modal)

	for i, tm := range a.teammateList {
		if i >= h-4 {
			break
		}
		has := "[ ]"
		for _, sk := range tm.Skills {
			if sk == a.assignSkillSlug {
				has = "[x]"
				break
			}
		}
		st := th.Modal
		if i == a.assignCursor {
			c.FillRect(x+1, y+2+i, w-2, 1, th.ModalSelected)
			st = th.ModalSelected
		}
		c.DrawText(x+2, y+2+i, w-4, fmt.Sprintf("%s %s (%s)", has, tm.Name, tm.Scope), st)
	}
	c.DrawText(x+2, y+h-2, w-4, "Enter toggle skill on teammate · Esc back", th.ModalDim)
}

func (a *App) renderPaletteModal(c *Canvas) {
	th := a.activeTheme()
	c.DimBackdrop(th.BackdropDimFG, th.BackdropDimBG)

	w := minInt(a.cols-6, 78)
	h := minInt(a.rows-4, 22)
	x := (a.cols - w) / 2
	y := (a.rows - h) / 2
	c.DrawShadow(x, y, w, h, th.Shadow)
	c.DrawBox(x, y, w, h, "Command Palette", th.ModalBorder, th.ModalTitle, th.Modal)

	items := a.filteredPaletteItems()
	countTag := fmt.Sprintf("%d/%d", minInt(a.paletteCursor+1, len(items)), len(items))
	if len(items) == 0 {
		countTag = "0/0"
	}

	c.DrawText(x+2, y+1, 2, ">", th.ModalTitle)
	inputW := maxInt(12, w-len(countTag)-7)
	c.FillRect(x+4, y+1, inputW, 1, th.InputActive)
	c.DrawText(x+4, y+1, inputW, a.paletteQuery+"_", th.InputActive)
	c.DrawText(x+w-len(countTag)-2, y+1, len(countTag), countTag, th.ModalDim)

	for col := x + 1; col < x+w-1; col++ {
		c.SetCell(col, y+2, vt.Cell{Rune: '─', Width: 1, Style: th.Border})
	}

	listRows := h - 5
	startIdx := 0
	if a.paletteCursor >= listRows && listRows > 0 {
		startIdx = a.paletteCursor - listRows + 1
	}

	if len(items) == 0 {
		c.DrawText(x+2, y+4, w-4, "No matching commands, themes, or sessions.", th.ModalDim)
	} else {
		for row := 0; row < listRows && startIdx+row < len(items); row++ {
			idx := startIdx + row
			it := items[idx]
			ry := y + 3 + row
			rowSt := th.Modal
			catSt := th.TabIdle
			if idx == a.paletteCursor {
				c.FillRect(x+1, ry, w-2, 1, th.ModalSelected)
				c.DrawText(x+1, ry, 1, "▎", th.SidebarAccent)
				rowSt = th.ModalSelected
				catSt = th.TabActive
			}
			badge := fmt.Sprintf(" %-7s ", strings.ToUpper(it.category))
			c.FillRect(x+2, ry, len(badge), 1, catSt)
			c.DrawText(x+2, ry, len(badge), badge, catSt)

			rightW := len(it.shortcut) + 2
			titleX := x + 2 + len(badge) + 1
			titleMax := w - (titleX - x) - rightW - 2
			if titleMax < 8 {
				titleMax = 8
			}
			line := it.title
			if it.detail != "" && len(line)+len(it.detail)+3 <= titleMax {
				line += " · " + it.detail
			}
			c.DrawText(titleX, ry, titleMax, TruncateEllipsis(line, titleMax), rowSt)

			if it.shortcut != "" && x+w-len(it.shortcut)-2 > titleX+4 {
				scX := x + w - len(it.shortcut) - 2
				c.DrawText(scX, ry, len(it.shortcut), it.shortcut, rowSt)
			}
		}
	}
	c.DrawText(x+2, y+h-2, w-4, "Type to filter · Enter execute · ↑/↓ move · Esc close", th.ModalDim)
}

func (a *App) renderHelpModal(c *Canvas) {
	th := a.activeTheme()
	c.DimBackdrop(th.BackdropDimFG, th.BackdropDimBG)

	lines := []string{
		"Prefix keys work with Ctrl-B OR Ctrl-Space.",
		"On the welcome screen or in Sidebar, press the key alone:",
		"Ctrl-B k        Open Command Palette (actions, themes, sessions)",
		"Ctrl-B c        Cycle theme (Obsidian · Amber · Nord · Paper)",
		"Ctrl-B 1..9     Jump directly to session #1–#9",
		"Ctrl-B /        Search all active, live & past sessions",
		"Ctrl-B i        Capture & import external Claude sessions",
		"Ctrl-B !        Jump to next session needing response",
		"Ctrl-B s        Toggle sidebar focus",
		"Ctrl-B z        Collapse / expand sidebar",
		"Ctrl-B ,        Rename session or move to another project",
		"Drag session    Drop session onto a project in sidebar",
		"Drag │ / < >    Resize left sidebar width",
		"Ctrl-B p / n    Add project section / Spawn new session",
		"Ctrl-B t / o    Open ◈ Teammates / Tools & Skills Organizer",
		"Ctrl-B [        Scrollback mode   (Shift+PgUp/Dn also scrolls)",
		"Drag in pane    Highlight & copy to clipboard",
		"Ctrl-B y / v    Copy selection/pane · Paste clipboard",
		"Ctrl-B m        Toggle mouse capture (for native Cmd-C)",
		"Ctrl-B r / x    Respawn / Kill focused session",
		"Ctrl-B d        Detach TUI (daemon keeps running)",
		"Ctrl-B Ctrl-B   Send literal Ctrl-B to PTY  ·  Ctrl-S submit form",
	}
	w := minInt(a.cols-4, 68)
	h := minInt(a.rows-2, len(lines)+5)
	x := (a.cols - w) / 2
	y := (a.rows - h) / 2
	c.DrawShadow(x, y, w, h, th.Shadow)
	c.DrawBox(x, y, w, h, "muster Keybindings", th.ModalBorder, th.ModalTitle, th.Modal)
	for i, l := range lines {
		if y+2+i >= y+h-2 {
			break
		}
		c.DrawText(x+2, y+2+i, w-4, l, th.Modal)
	}
	c.DrawText(x+2, y+h-2, w-4, "Press Esc or Enter to close", th.ModalDim)
}

func (a *App) renderImportModal(c *Canvas) {
	th := a.activeTheme()
	c.DimBackdrop(th.BackdropDimFG, th.BackdropDimBG)

	w := minInt(a.cols-4, 110)
	h := minInt(a.rows-3, 28)
	x := (a.cols - w) / 2
	y := (a.rows - h) / 2
	c.DrawShadow(x, y, w, h, th.Shadow)
	c.DrawBox(x, y, w, h, "Search & Import Sessions (Active + Live + Past)", th.ModalBorder, th.ModalTitle, th.Modal)

	searchSt := th.InputIdle
	cursorMark := ""
	if a.importSearching {
		searchSt = th.InputActive
		cursorMark = "_"
	}
	searchW := maxInt(20, w-34)
	c.DrawText(x+2, y+1, 12, "Search [/]:", th.Modal)
	c.FillRect(x+14, y+1, searchW, 1, searchSt)
	c.DrawText(x+14, y+1, searchW, a.importQuery+cursorMark, searchSt)

	modeBadge := fmt.Sprintf("Mode [m]: %s", a.importMode)
	c.DrawText(x+w-len(modeBadge)-2, y+1, len(modeBadge), modeBadge, th.ModalTitle)

	tabs := []string{"[1] All", "[2] Live", "[3] Past", "[4] In Muster"}
	tx := x + 2
	for idx, label := range tabs {
		pill := " " + label + " "
		st := th.TabIdle
		if idx == a.importTab {
			st = th.TabActive
		}
		c.FillRect(tx, y+2, len(pill), 1, st)
		c.DrawText(tx, y+2, len(pill), pill, st)
		tx += len(pill) + 1
	}

	entries := a.unifiedSearchEntries()
	countTag := fmt.Sprintf("%d match(es)", len(entries))
	if tx+len(countTag)+2 < x+w {
		c.DrawText(x+w-len(countTag)-2, y+2, len(countTag), countTag, th.ModalDim)
	}

	listW := (w * 55) / 100
	if listW < 34 {
		listW = 34
	}
	for row := y + 3; row < y+h-2; row++ {
		c.SetCell(x+listW, row, vt.Cell{Rune: '│', Width: 1, Style: th.ModalBorder})
	}

	listRows := h - 5
	startIdx := 0
	if a.importCursor >= listRows && listRows > 0 {
		startIdx = a.importCursor - listRows + 1
	}

	if len(entries) == 0 {
		if a.importErr != "" {
			c.DrawText(x+2, y+4, listW-3, "Discover error: "+a.importErr, th.BadgeBlocked)
			c.DrawText(x+2, y+5, listW-3, "Press 'R' to retry or check daemon.", th.ModalDim)
		} else {
			c.DrawText(x+2, y+4, listW-3, "No matching sessions found.", th.ModalDim)
			c.DrawText(x+2, y+5, listW-3, "Press 'R' to rescan or '/' to search.", th.ModalDim)
		}
	} else {
		for row := 0; row < listRows && startIdx+row < len(entries); row++ {
			idx := startIdx + row
			ent := entries[idx]
			ry := y + 3 + row
			st := th.Modal
			if idx == a.importCursor {
				c.FillRect(x+1, ry, listW-1, 1, th.ModalSelected)
				c.DrawText(x+1, ry, 1, "▎", th.SidebarAccent)
				st = th.ModalSelected
			}
			c.DrawText(x+2, ry, listW-3, TruncateEllipsis(a.formatSearchRow(ent), listW-3), st)
		}

		if a.importCursor >= 0 && a.importCursor < len(entries) {
			a.renderImportDetail(c, x+listW+2, y+3, w-listW-4, h-5, entries[a.importCursor])
		}
	}

	hint := "Enter open/import · Space check · a all live · m mode · / search · 1-4 tabs · R rescan · Esc close"
	if a.importSearching {
		hint = "TYPING SEARCH: type filter text · Up/Down move · Enter done typing · Esc clear/exit"
	}
	c.DrawText(x+2, y+h-2, w-4, hint, th.ModalDim)
}

func (a *App) formatSearchRow(ent searchEntry) string {
	switch ent.kind {
	case entryMuster:
		s := ent.muster
		glyph, _ := a.statusGlyphStyle(s.Status, false)
		tm := ""
		if s.Teammate != "" {
			tm = "◈ "
		}
		return fmt.Sprintf("[MUSTER] %s %s%s/%s", glyph, tm, s.ProjectID, s.Label)
	case entryLive:
		cand := ent.cand
		chk := "[ ]"
		if a.importSelected[cand.ID] {
			chk = "[x]"
		}
		name := nonEmptyStr(cand.MatchedProjectID, cand.SuggestedProjectName)
		summary := nonEmptyStr(cand.Summary, cand.FirstPrompt)
		if summary == "" {
			summary = fmt.Sprintf("pid %d", cand.PID)
		}
		return fmt.Sprintf("%s [LIVE] %s · %s", chk, name, summary)
	default:
		cand := ent.cand
		chk := "[ ]"
		if a.importSelected[cand.ID] {
			chk = "[x]"
		}
		name := nonEmptyStr(cand.MatchedProjectID, cand.SuggestedProjectName)
		summary := nonEmptyStr(cand.Summary, cand.FirstPrompt)
		if summary == "" {
			summary = cand.SessionID
		}
		return fmt.Sprintf("%s [PAST] %s · %s", chk, name, summary)
	}
}

func (a *App) renderImportDetail(c *Canvas, dx, dy, dw, dh int, ent searchEntry) {
	th := a.activeTheme()
	if ent.kind == entryMuster {
		s := ent.muster
		c.DrawText(dx, dy, dw, "Active Muster Session", th.ModalTitle)
		c.DrawText(dx, dy+1, dw, "Project: "+s.ProjectID, th.Modal)
		c.DrawText(dx, dy+2, dw, "Label:   "+s.Label, th.Modal)
		c.DrawText(dx, dy+3, dw, "Status:  "+statusPillText(s.Status)+" "+s.StatusDetail, th.Modal)
		if s.Teammate != "" {
			c.DrawText(dx, dy+4, dw, "Teammate: ◈ "+s.Teammate, th.Modal)
		}
		c.DrawText(dx, dy+5, dw, TruncateEllipsis("CWD:     "+s.CWD, dw), th.ModalDim)
		if s.ClaudeSessionID != "" {
			c.DrawText(dx, dy+6, dw, "Claude:  "+s.ClaudeSessionID, th.ModalDim)
		}
		c.DrawText(dx, dy+8, dw, "Press Enter to jump straight to this session.", th.ModalDim)
		return
	}

	cand := ent.cand
	title := "Recent Transcript (Resumable)"
	if cand.Live {
		title = fmt.Sprintf("Live External Session (PID %d)", cand.PID)
	}
	c.DrawText(dx, dy, dw, title, th.ModalTitle)
	c.DrawText(dx, dy+1, dw, "Session ID: "+nonEmptyStr(cand.SessionID, "(unresolved)"), th.Modal)
	c.DrawText(dx, dy+2, dw, "Confidence: "+cand.Confidence, th.Modal)
	targetProj := cand.MatchedProjectID
	if targetProj == "" {
		targetProj = cand.SuggestedProjectName + " (auto-create)"
	}
	c.DrawText(dx, dy+3, dw, "Project:    "+targetProj, th.Modal)
	c.DrawText(dx, dy+4, dw, TruncateEllipsis("CWD:        "+nonEmptyStr(cand.CWD, "-"), dw), th.ModalDim)
	if cand.TTY != "" || cand.HostApp != "" {
		c.DrawText(dx, dy+5, dw, fmt.Sprintf("Origin:     %s (%s)", nonEmptyStr(cand.HostApp, "terminal"), nonEmptyStr(cand.TTY, "no tty")), th.ModalDim)
	}
	if cand.GitBranch != "" {
		c.DrawText(dx, dy+6, dw, "Branch:     "+cand.GitBranch, th.ModalDim)
	}
	if summary := nonEmptyStr(cand.Summary, cand.FirstPrompt); summary != "" && dy+8 < dy+dh {
		c.DrawText(dx, dy+8, dw, TruncateEllipsis("Context:    "+summary, dw), th.ModalDim)
	}
	if cand.Live && dy+10 < dy+dh {
		desc := "Handoff: stop external -> resume -> show \"I've moved to muster\""
		switch a.importMode {
		case adopt.ModeClose:
			desc = "Handoff: stop external -> resume -> banner + close old tab"
		case adopt.ModeCopy:
			desc = "Handoff: keep external running -> resume copy in muster"
		}
		c.DrawText(dx, dy+10, dw, TruncateEllipsis(desc, dw), th.Modal)
	}
}

func (a *App) animatedStatusPillText(status string) string {
	if status == protocol.StatusWorking && a.animTick > 0 {
		return fmt.Sprintf("%s BUSY", workingSpinner(a.animTick))
	}
	return statusPillText(status)
}

func statusPillText(status string) string {
	switch status {
	case protocol.StatusWorking:
		return "● BUSY"
	case protocol.StatusBlocked:
		return "! NEEDS RESPONSE"
	case protocol.StatusDone:
		return "✓ COMPLETED"
	case protocol.StatusExited:
		return "× EXITED"
	default:
		return "○ IDLE"
	}
}

func (a *App) statusPillStyle(status string) vt.Style {
	th := a.activeTheme()
	switch status {
	case protocol.StatusWorking:
		return th.PillWorking
	case protocol.StatusBlocked:
		return th.PillBlocked
	case protocol.StatusDone:
		return th.PillDone
	case protocol.StatusExited:
		return th.PillExited
	default:
		return th.PillIdle
	}
}

func (a *App) statusGlyphStyle(status string, animate bool) (string, vt.Style) {
	th := a.activeTheme()
	switch status {
	case protocol.StatusWorking:
		glyph := "●"
		if animate && a.animTick > 0 {
			glyph = workingSpinner(a.animTick)
		}
		return glyph, th.BadgeWorking
	case protocol.StatusBlocked:
		return "!", th.BadgeBlocked
	case protocol.StatusDone:
		return "✓", th.BadgeDone
	case protocol.StatusExited:
		return "×", th.BadgeExited
	default:
		return "○", th.BadgeIdle
	}
}

func formatElapsed(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	if d < time.Minute {
		return fmt.Sprintf("%ds", maxInt(0, int(d.Seconds())))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh", int(d.Hours()))
}

func findProjectByID(projects []config.Project, id string) *config.Project {
	for i := range projects {
		if projects[i].ID == id {
			return &projects[i]
		}
	}
	return nil
}

func findSessionByID(sessions []protocol.SessionSummary, id string) *protocol.SessionSummary {
	for i := range sessions {
		if sessions[i].ID == id {
			return &sessions[i]
		}
	}
	return nil
}

func countProjectSessions(sessions []protocol.SessionSummary, projectID string) int {
	n := 0
	for _, s := range sessions {
		if s.ProjectID == projectID {
			n++
		}
	}
	return n
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func nonEmptyStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
