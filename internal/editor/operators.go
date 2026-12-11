package editor

import "strings"

// extractRange returns the text in the inclusive [start, end] range.
func (m Model) extractRange(start, end Position) string {
	if end.Row < start.Row || (end.Row == start.Row && end.Col < start.Col) {
		start, end = end, start
	}
	var sb strings.Builder
	for row := start.Row; row <= end.Row; row++ {
		r := m.lineClusters(row)
		sc, ec := 0, len(r)
		if row == start.Row {
			sc = start.Col
		}
		if row == end.Row {
			ec = end.Col + 1
		}
		if sc < 0 {
			sc = 0
		}
		if sc > len(r) {
			sc = len(r)
		}
		if ec > len(r) {
			ec = len(r)
		}
		if ec < sc {
			ec = sc
		}
		sb.WriteString(joinGraphemes(r[sc:ec]))
		if row < end.Row {
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

// prevPosition returns the position one grapheme cluster before p, crossing to the end of
// the previous line when needed.
func (m Model) prevPosition(p Position) Position {
	if p.Col > 0 {
		return Position{Row: p.Row, Col: p.Col - 1}
	}
	if p.Row > 0 {
		return Position{Row: p.Row - 1, Col: graphemeCount(m.lines[p.Row-1])}
	}
	return Position{Row: 0, Col: 0}
}

func posLess(a, b Position) bool {
	return a.Row < b.Row || (a.Row == b.Row && a.Col < b.Col)
}

// runOperator applies op (d, c or y) over the range of the motion named key,
// evaluated from the cursor with count. A key that is not a motion, or a
// motion that finds no target, does nothing.
func (m *Model) runOperator(op, key string, count int, explicit bool) {
	// vim quirk: `cw` on a word acts like `ce` — it changes to the end of the
	// word without swallowing the trailing whitespace.
	if op == "c" && key == "w" && m.cursorCol < graphemeCount(m.lines[m.cursorRow]) {
		key = "e"
	}
	mo, ok := m.resolveMotion(key, motionArgs{count: count, explicit: explicit, operator: true})
	if !ok || !mo.valid {
		return
	}
	if mo.linewise {
		m.applyLineOperator(op, mo.row)
		return
	}
	m.applyCharOperator(op, Position{Row: mo.row, Col: mo.col}, mo.inclusive)
}

// applyCharOperator deletes/yanks/changes the charwise range from the cursor to
// target. inclusive controls whether target's character is part of the range.
func (m *Model) applyCharOperator(op string, target Position, inclusive bool) {
	cur := Position{Row: m.cursorRow, Col: m.cursorCol}
	start, end := cur, target
	if posLess(end, start) {
		// Backward motion: delete [target, cursor) — exclusive of the cursor.
		start, end = end, cur
		inclusive = false
	}

	delEnd := end
	empty := false
	if !inclusive {
		// An exclusive motion that did not move covers nothing.
		empty = !posLess(start, end)
		if !empty {
			delEnd = m.prevPosition(end)
			empty = posLess(delEnd, start)
		}
	}
	var text string
	if !empty {
		text = m.extractRange(start, delEnd)
		empty = text == "" // an inclusive motion on an empty line
	}
	if empty {
		// Nothing to yank or delete: the register, the text and the history are
		// left alone, and the cursor goes to the start of the (empty) range as
		// it would after a delete. A change still starts Insert mode, as in Vim
		// (c0 at the start of a line, cw on an empty line), so what the user
		// types next is text, not Normal-mode commands.
		m.cursorRow, m.cursorCol = start.Row, start.Col
		if op == "c" {
			m.startInsertAfterChange(m.revision)
		}
		return
	}

	m.setRegister(text, false)

	switch op {
	case "y":
		m.cursorRow, m.cursorCol = start.Row, start.Col
		m.Mode = ModeNormal
		m.clampNormalCol()
	case "d":
		m.ReplaceRange(start, delEnd, "")
	case "c":
		rev := m.revision
		m.ReplaceRange(start, delEnd, "")
		m.startInsertAfterChange(rev)
	}
}

// startInsertAfterChange enters Insert mode at the end of a change (c with a
// motion, cc, Visual c). rev is the revision before the change deleted
// anything. When the delete changed text, its undo point also covers the
// typing that follows. When it changed nothing (an empty range, cc on an
// empty line), the insert session arms its own undo point, so the typing still
// undoes as one step and clears redo. Every change ends here;
// TestInsertModeEntryPoints keeps it that way.
func (m *Model) startInsertAfterChange(rev uint64) {
	if m.revision == rev {
		m.armInsertUndo()
	}
	m.Mode = ModeInsert
}

// applyLineOperator runs a linewise operator over the logical lines between the
// cursor row and endRow (inclusive).
func (m *Model) applyLineOperator(op string, endRow int) {
	startRow := m.cursorRow
	if endRow < startRow {
		startRow, endRow = endRow, startRow
	}
	if startRow < 0 {
		startRow = 0
	}
	if endRow > len(m.lines)-1 {
		endRow = len(m.lines) - 1
	}

	text := strings.Join(m.lines[startRow:endRow+1], "\n")
	m.setRegister(text, true)

	if op == "y" {
		m.cursorRow = startRow
		m.cursorCol = firstNonBlank(m.lines[startRow])
		m.Mode = ModeNormal
		m.ensureCursorVisible()
		return
	}

	rev := m.revision
	m.beginEdit(undoPush)
	defer m.endEdit()
	if op == "c" {
		// cc: clear the line(s) to a single empty line and enter insert.
		m.spliceLines(startRow, endRow+1, "")
	} else {
		m.spliceLines(startRow, endRow+1)
	}

	m.cursorRow = startRow
	if m.cursorRow > len(m.lines)-1 {
		m.cursorRow = len(m.lines) - 1
	}
	if op == "c" {
		m.cursorCol = 0
		m.startInsertAfterChange(rev)
	} else {
		m.cursorCol = firstNonBlank(m.lines[m.cursorRow])
		m.Mode = ModeNormal
	}
	m.ensureCursorVisible()
}

// applyReplace implements `r`: replace count characters under the cursor with
// repl, staying on the current line. A no-op if count exceeds the characters
// remaining on the line.
func (m *Model) applyReplace(repl rune, count int) {
	r := graphemes(m.lines[m.cursorRow])
	if m.cursorCol+count > len(r) {
		return
	}
	m.beginEdit(undoPush)
	defer m.endEdit()
	for i := 0; i < count; i++ {
		r[m.cursorCol+i] = string(repl)
	}
	m.setLine(m.cursorRow, joinGraphemes(r))
	m.cursorCol += count - 1
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}
