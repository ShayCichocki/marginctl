package editor

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) handleVisualMode(msg tea.KeyMsg) {
	key := msg.String()
	defer m.ensureCursorVisible()

	// Motions come from the same table as Normal mode, with counts; the cursor
	// moves and the anchor stays, so the selection extends.
	key, _ = m.takeGPrefix(key)
	if m.takeCountDigit(key) {
		return
	}
	if key == "g" {
		m.pendingG = true
		return
	}
	if m.moveByMotion(key) {
		return
	}

	m.count, m.countExplicit = 0, false
	m.wantColSet = false
	switch key {
	case "escape", "esc":
		// Exit visual mode
		m.Mode = ModeNormal

	case "y":
		// Yank the selection charwise, then return to normal mode with the
		// cursor at the start of what was selected.
		text, _, _ := m.GetSelection()
		start, _, _ := m.SelectionRange()
		m.setRegister(text, false)
		m.Mode = ModeNormal
		m.cursorRow, m.cursorCol = start.Row, start.Col

	case "d", "x":
		// Delete the selection into the register and splice it out exactly.
		text, _, _ := m.GetSelection()
		start, end, _ := m.SelectionRange()
		m.setRegister(text, false)
		m.ReplaceRange(start, end, "")

	case "c":
		// Change: delete the selection, then drop into insert mode. The delete
		// and the ensuing typing coalesce into a single undo (ReplaceRange left
		// insertUndoArmed false, so no new undo point is pushed while typing).
		text, _, _ := m.GetSelection()
		start, end, _ := m.SelectionRange()
		m.setRegister(text, false)
		m.ReplaceRange(start, end, "")
		m.Mode = ModeInsert
	}

	// Returning to Normal mode (esc, y, d/x) must leave the cursor on a real
	// character; a change (c) stays in insert mode and is left alone.
	if m.Mode == ModeNormal {
		m.clampNormalCol()
	}
}

// SetSelectionForTest puts the editor in Visual mode with the given anchor and
// cursor, so tests can create a selection without driving keystrokes.
func (m *Model) SetSelectionForTest(anchorRow, anchorCol, curRow, curCol int) {
	m.Mode = ModeVisual
	m.selectionAnchor = Position{Row: anchorRow, Col: anchorCol}
	m.cursorRow, m.cursorCol = curRow, curCol
}

// GetSelection returns the selected text and line range
// Returns empty string if no selection is active
func (m Model) GetSelection() (text string, startLine, endLine int) {
	if m.Mode != ModeVisual {
		return "", 0, 0
	}

	// Determine start and end positions (selection can go either direction)
	startPos, endPos := m.normalizeSelection()

	// Extract text
	var sb strings.Builder
	for row := startPos.Row; row <= endPos.Row; row++ {
		clusters := graphemes(m.lines[row])
		startCol := 0
		endCol := len(clusters)

		if row == startPos.Row {
			startCol = startPos.Col
		}
		if row == endPos.Row {
			endCol = endPos.Col + 1 // inclusive
			if endCol > len(clusters) {
				endCol = len(clusters)
			}
		}
		if startCol < 0 {
			startCol = 0
		}
		if startCol > len(clusters) {
			startCol = len(clusters)
		}
		if endCol < startCol {
			endCol = startCol
		}

		sb.WriteString(joinGraphemes(clusters[startCol:endCol]))
		if row < endPos.Row {
			sb.WriteString("\n")
		}
	}

	return sb.String(), startPos.Row, endPos.Row
}

// SelectionRange returns the normalized inclusive bounds of the active visual
// selection. ok is false when not in visual mode. The bounds line up with the
// text returned by GetSelection: start is the first selected character and end
// is the last one (inclusive).
func (m Model) SelectionRange() (start, end Position, ok bool) {
	if m.Mode != ModeVisual {
		return Position{}, Position{}, false
	}
	start, end = m.normalizeSelection()
	return start, end, true
}

// normalizeSelection returns start and end positions with start always before end
func (m Model) normalizeSelection() (start, end Position) {
	anchor := m.clampPosition(m.selectionAnchor)
	cursor := m.clampPosition(Position{Row: m.cursorRow, Col: m.cursorCol})

	// Compare positions
	if anchor.Row < cursor.Row || (anchor.Row == cursor.Row && anchor.Col <= cursor.Col) {
		return anchor, cursor
	}
	return cursor, anchor
}

// HasSelection returns true if there is an active selection
func (m Model) HasSelection() bool {
	return m.Mode == ModeVisual
}
