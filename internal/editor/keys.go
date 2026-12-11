package editor

import (
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) handleInsertMode(msg tea.KeyMsg) {
	// The first buffer-mutating key in an insert session commits the armed
	// pre-insert snapshot; movement/escape leave the session undo-neutral.
	undo := undoNone
	switch msg.Type {
	case tea.KeyBackspace, tea.KeyDelete, tea.KeyEnter, tea.KeySpace, tea.KeyTab, tea.KeyRunes:
		undo = undoInsertSession
	}
	m.beginEdit(undo)
	m.wantColSet = false
	defer m.endEdit()

	switch msg.Type {
	case tea.KeyEscape:
		m.Mode = ModeNormal
		m.insertUndoArmed = false
		if m.cursorCol > 0 {
			m.cursorCol--
		}
		m.clampNormalCol()

	case tea.KeyBackspace:
		if m.cursorCol > 0 {
			m.setLine(m.cursorRow, deleteClusterAt(m.lines[m.cursorRow], m.cursorCol-1))
			m.cursorCol--
		} else if m.cursorRow > 0 {
			prevLen := graphemeCount(m.lines[m.cursorRow-1])
			m.spliceLines(m.cursorRow-1, m.cursorRow+1, m.lines[m.cursorRow-1]+m.lines[m.cursorRow])
			m.cursorCol = prevLen
			m.cursorRow--
		}

	case tea.KeyDelete:
		if m.cursorCol < graphemeCount(m.lines[m.cursorRow]) {
			m.setLine(m.cursorRow, deleteClusterAt(m.lines[m.cursorRow], m.cursorCol))
		} else if m.cursorRow < len(m.lines)-1 {
			m.spliceLines(m.cursorRow, m.cursorRow+2, m.lines[m.cursorRow]+m.lines[m.cursorRow+1])
		}

	case tea.KeyEnter:
		m.splitLineAtCursor()

	case tea.KeyLeft:
		if m.cursorCol > 0 {
			m.cursorCol--
		}

	case tea.KeyRight:
		if m.cursorCol < graphemeCount(m.lines[m.cursorRow]) {
			m.cursorCol++
		}

	case tea.KeyUp:
		m.moveUpDisplayLine()

	case tea.KeyDown:
		m.moveDownDisplayLine()

	case tea.KeySpace:
		m.insertInLine(" ")

	case tea.KeyTab:
		m.insertInLine("    ")

	case tea.KeyRunes:
		for _, r := range msg.Runes {
			switch {
			case r == '\r':
				// Drop carriage returns from a paste; the \n handles the break.
				continue
			case r == '\n':
				// A multi-line paste arrives as runes with embedded newlines;
				// split the line at the cursor instead of storing a literal \n.
				m.splitLineAtCursor()
			case unicode.IsControl(r):
				continue
			default:
				m.insertInLine(string(r))
			}
		}
	}

	m.ensureCursorVisible()
}

// insertInLine types text at the cursor on the current row and advances the
// cursor past it.
func (m *Model) insertInLine(text string) {
	line, col := insertAtCluster(m.lines[m.cursorRow], m.cursorCol, text)
	m.cursorCol = col
	m.setLine(m.cursorRow, line)
}

func (m *Model) handleNormalMode(msg tea.KeyMsg) {
	key := msg.String()
	// Every Normal-mode key leaves the cursor on a real character, never past
	// the end, and in view.
	defer func() {
		if m.Mode == ModeNormal {
			m.clampNormalCol()
		}
		m.ensureCursorVisible()
	}()

	// `r<char>`: the next key supplies the replacement character.
	if m.pendingReplace {
		m.pendingReplace = false
		n := max(m.opCount, 1)
		m.opCount = 0
		if repl, ok := replacementRune(msg); ok {
			m.applyReplace(repl, n)
		}
		return
	}

	// Second half of a `g`-prefixed motion (gg, g0, g$). A lone `g` followed by
	// anything else is dropped, along with any operator waiting for it.
	key, cancelled := m.takeGPrefix(key)
	if cancelled {
		m.pendingOp, m.opCount, m.opCountExplicit = "", 0, false
	}

	if m.takeCountDigit(key) {
		return
	}
	if key == "g" {
		m.pendingG = true // keeps the count and any pending operator
		return
	}

	// Operator pending (d/c/y): a doubled operator or a motion completes it.
	if m.pendingOp != "" {
		m.finishOperator(key)
		return
	}

	if m.moveByMotion(key) {
		return
	}

	// Commands that take a count consume it; every other key drops it.
	count, explicit := m.takeCountExplicit()
	m.wantColSet = false
	switch key {
	case "i", "a", "A", "I":
		m.armInsertUndo()
		m.Mode = ModeInsert
		switch key {
		case "a":
			m.cursorCol = min(m.cursorCol+1, graphemeCount(m.lines[m.cursorRow]))
		case "A":
			m.cursorCol = graphemeCount(m.lines[m.cursorRow])
		case "I":
			m.cursorCol = firstNonBlank(m.lines[m.cursorRow])
		}

	case "o", "O":
		// The new line is itself an edit with its own undo point; the typing
		// that follows coalesces into it.
		m.beginEdit(undoPush)
		if key == "o" {
			m.cursorRow++
		}
		m.spliceLines(m.cursorRow, m.cursorRow, "")
		m.endEdit()
		m.cursorCol = 0
		m.Mode = ModeInsert

	case "r":
		m.opCount = count
		m.pendingReplace = true

	case "x":
		m.runOperator("d", "l", count, explicit)

	case "d", "c", "y":
		m.opCount, m.opCountExplicit = count, explicit
		m.pendingOp = key

	case "p", "P":
		m.paste(key == "p", count)

	case "u":
		for i := 0; i < count; i++ {
			m.undo()
		}

	case "ctrl+r":
		for i := 0; i < count; i++ {
			m.redo()
		}

	case "n":
		m.SearchNext()

	case "N":
		m.SearchPrev()

	case "v":
		m.Mode = ModeVisual
		m.selectionAnchor = Position{Row: m.cursorRow, Col: m.cursorCol}
	}
}

// finishOperator completes a pending d/c/y with key: the same key again (dd,
// cc, yy) acts linewise on count lines, a motion acts on the range it covers,
// and anything else cancels the operator.
func (m *Model) finishOperator(key string) {
	op := m.pendingOp
	motionCount, motionExplicit := m.takeCountExplicit()
	count := max(m.opCount, 1) * motionCount
	explicit := m.opCountExplicit || motionExplicit
	m.pendingOp, m.opCount, m.opCountExplicit = "", 0, false
	if key == op {
		m.applyLineOperator(op, m.cursorRow+count-1)
		return
	}
	m.runOperator(op, key, count, explicit)
}

// replacementRune extracts the single replacement rune for `r` from a key
// message (a printable rune or space); ok is false for anything else.
func replacementRune(msg tea.KeyMsg) (rune, bool) {
	switch msg.Type {
	case tea.KeySpace:
		return ' ', true
	case tea.KeyRunes:
		if len(msg.Runes) == 1 {
			return msg.Runes[0], true
		}
	}
	return 0, false
}
