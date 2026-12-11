package editor

// snapshot captures enough state to restore the buffer for undo/redo.
type snapshot struct {
	lines     []string
	cursorRow int
	cursorCol int
	cost      int // bytes charged to its stack's budget; see snapshotCost
}

// maxHistory caps the undo/redo stacks so a long editing session can't grow
// memory without bound.
const maxHistory = 500

const maxHistoryBytes = 16 << 20

// currentSnapshot copies the mutable buffer state for the history stacks.
func (m Model) currentSnapshot() snapshot {
	return snapshot{
		lines:     append([]string(nil), m.lines...),
		cursorRow: m.cursorRow,
		cursorCol: m.cursorCol,
	}
}

// pushUndo records the current buffer state so the next mutation can be undone,
// and discards any redo history (a new edit forks the timeline). Call this
// immediately before a mutating op; during an insert session only the entry
// into insert mode pushes, so one undo reverts the whole session.
func (m *Model) pushUndo() {
	m.pushUndoSnapshot(m.currentSnapshot())
	m.clearRedo()
}

// snapshotCost estimates the memory lines adds to a history stack on top of
// base, the snapshot beneath it (nil for the bottom one). A snapshot copies the
// line slice, one string header per line, but shares the strings themselves
// with the buffer and its neighbours, so only the lines that differ from base
// are charged in full: an edit to one paragraph of a long chapter costs that
// paragraph, not the chapter. The unchanged lines are found as the common
// prefix and suffix, the same way realignRowCache matches rows.
func snapshotCost(lines, base []string) int {
	n := 16 + 16*len(lines)
	p := 0
	for p < len(lines) && p < len(base) && lines[p] == base[p] {
		p++
	}
	k := 0
	for k < len(lines)-p && k < len(base)-p && lines[len(lines)-1-k] == base[len(base)-1-k] {
		k++
	}
	for _, line := range lines[p : len(lines)-k] {
		n += len(line)
	}
	return n
}

// pushBounded pushes s and evicts the oldest entries until the stack is within
// maxHistory entries and maxHistoryBytes. The new bottom entry is recharged
// for all of its text, since what it shared with the evicted one is now its
// alone.
func pushBounded(stack []snapshot, used *int, s snapshot) []snapshot {
	if snapshotCost(s.lines, nil) > maxHistoryBytes {
		return stack
	}
	var base []string
	if len(stack) > 0 {
		base = stack[len(stack)-1].lines
	}
	s.cost = snapshotCost(s.lines, base)
	stack = append(stack, s)
	*used += s.cost
	for len(stack) > maxHistory || *used > maxHistoryBytes {
		*used -= stack[0].cost
		stack = stack[1:]
		if len(stack) == 0 {
			break // unreachable: s alone fits, checked above
		}
		full := snapshotCost(stack[0].lines, nil)
		*used += full - stack[0].cost
		stack[0].cost = full
	}
	return stack
}

func (m *Model) pushUndoSnapshot(s snapshot) {
	m.undoStack = pushBounded(m.undoStack, &m.undoBytes, s)
}

func (m *Model) pushRedoSnapshot(s snapshot) {
	m.redoStack = pushBounded(m.redoStack, &m.redoBytes, s)
}

func (m *Model) clearRedo() { m.redoStack, m.redoBytes = nil, 0 }

// armInsertUndo records the pre-insert state so the coming insert session can
// be undone as one unit. The snapshot is not committed until the first edit.
func (m *Model) armInsertUndo() {
	m.insertUndoSnap = m.currentSnapshot()
	m.insertUndoArmed = true
}

// commitInsertUndo pushes the armed pre-insert snapshot onto the undo stack the
// first time a real edit happens in an insert session, coalescing the rest of
// the session into that single entry.
func (m *Model) commitInsertUndo() {
	if !m.insertUndoArmed {
		return
	}
	m.pushUndoSnapshot(m.insertUndoSnap)
	m.clearRedo()
	m.insertUndoArmed = false
}

// restore replaces the buffer with s and clamps the cursor into it.
func (m *Model) restore(s snapshot) {
	m.beginEdit(undoNone) // the caller has already moved the history stacks
	m.replaceLines(s.lines)
	m.endEdit()
	m.cursorRow = s.cursorRow
	if m.cursorRow < 0 {
		m.cursorRow = 0
	}
	if m.cursorRow > len(m.lines)-1 {
		m.cursorRow = len(m.lines) - 1
	}
	m.cursorCol = s.cursorCol
	if m.cursorCol < 0 {
		m.cursorCol = 0
	}
	if m.cursorCol > graphemeCount(m.lines[m.cursorRow]) {
		m.cursorCol = graphemeCount(m.lines[m.cursorRow])
	}
	m.Mode = ModeNormal
	m.pendingG = false
	m.insertUndoArmed = false
	// replaceLines recomputed dirty state against the saved lines: an undo that
	// restores several rows at an unchanged line count would otherwise leave
	// stale dirtyRows entries and report false-dirty.
	m.ensureCursorVisible()
}

// undo reverts the most recent change, pushing the pre-undo state onto the redo
// stack so it can be re-applied.
func (m *Model) undo() {
	if len(m.undoStack) == 0 {
		return
	}
	m.pushRedoSnapshot(m.currentSnapshot())
	last := m.undoStack[len(m.undoStack)-1]
	m.undoBytes -= last.cost
	m.undoStack = m.undoStack[:len(m.undoStack)-1]
	m.restore(last)
}

// redo re-applies the most recently undone change.
func (m *Model) redo() {
	if len(m.redoStack) == 0 {
		return
	}
	m.pushUndoSnapshot(m.currentSnapshot())
	last := m.redoStack[len(m.redoStack)-1]
	m.redoBytes -= last.cost
	m.redoStack = m.redoStack[:len(m.redoStack)-1]
	m.restore(last)
}
