package editor

import "slices"

// This file owns every write to m.lines and every change to m.revision. Code
// elsewhere in the package reads m.lines freely but changes buffer text only
// through setLine, spliceLines and replaceLines, each of which ends in
// commitText. TestBufferWritesGoThroughCommitPoint enforces this.
//
// Every edit runs between beginEdit and endEdit. beginEdit says which undo
// point the edit needs, and the first real change inside it records that
// point; endEdit, once the outermost edit closes, moves note anchors to follow
// the changed text. A primitive that would leave its rows identical changes
// nothing, so an edit that changes no text records no undo point and bumps
// neither the revision (which recovery offers, pending confirmations and LLM
// results are bound to) nor dirty state. Edits nest, so a helper that opens
// its own edit inside a caller's adds no second undo point. A text change
// outside an edit is a bug: TestEditsOwnUndoAndNotes and the
// panicOnEditOutsideEdit guard catch it.

// undoMode says which undo point an edit records at its first change.
type undoMode int

const (
	// undoNone records nothing: cursor moves, and undo and redo themselves,
	// which manage the history stacks directly.
	undoNone undoMode = iota
	// undoPush records the buffer as it was when the edit began and ends any
	// insert session's pending undo point, so the change undoes on its own.
	undoPush
	// undoInsertSession commits the snapshot armed when Insert mode began, the
	// first time the session changes text, so a whole session undoes as one.
	undoInsertSession
)

// panicOnEditOutsideEdit makes a text change outside beginEdit/endEdit panic.
// Tests set it; in production such a change still relocates notes.
var panicOnEditOutsideEdit bool

// beginEdit opens an edit. Only the outermost edit records an undo point.
func (m *Model) beginEdit(undo undoMode) {
	if m.editDepth == 0 {
		m.editStartRevision = m.revision
		m.editUndo = undo
		if undo == undoPush {
			m.editUndoSnap = m.currentSnapshot()
		}
	}
	m.editDepth++
}

// recordEditUndo records the open edit's undo point; commitText calls it at
// the edit's first change.
func (m *Model) recordEditUndo() {
	switch m.editUndo {
	case undoPush:
		m.pushUndoState(m.editUndoSnap)
		m.insertUndoArmed = false
	case undoInsertSession:
		m.commitInsertUndo()
	}
	m.editUndo, m.editUndoSnap = undoNone, snapshot{}
}

// endEdit closes an edit. When the outermost edit changed the text, notes are
// moved to follow their anchors, so the gutter markers are right on the next
// View whoever made the change (a key or the app applying a diff).
func (m *Model) endEdit() {
	m.editDepth--
	if m.editDepth > 0 {
		return
	}
	m.editUndo, m.editUndoSnap = undoNone, snapshot{} // a no-op edit records nothing
	if m.revision != m.editStartRevision && len(m.notes) > 0 {
		m.relocateNotes()
	}
}

// allRows tells commitText that rows were inserted, removed or rewritten in
// bulk, so dirty state must be recomputed against the whole saved snapshot.
const allRows = -1

// commitText is the single commit point for a change to buffer text. It bumps
// the revision, which invalidates every revision-keyed cache, and updates
// dirty tracking: incrementally for a one-row edit, or by a full comparison
// with the saved lines after a structural change.
func (m *Model) commitText(row int) {
	if m.editDepth == 0 {
		if panicOnEditOutsideEdit {
			panic("editor: buffer text changed outside beginEdit/endEdit")
		}
		m.beginEdit(undoNone)
		defer m.endEdit()
	}
	if m.revision == m.editStartRevision {
		m.recordEditUndo()
	}
	m.revision++
	if row == allRows {
		m.recomputeDirty()
		return
	}
	m.updateDirtyRow(row)
}

// setLine replaces the text of one existing row. Identical text is no change.
func (m *Model) setLine(row int, text string) {
	if m.lines[row] == text {
		return
	}
	m.lines[row] = text
	m.commitText(row)
}

// spliceLines replaces rows [start, end) with repl, which may be shorter or
// longer than the span (insert with start == end, delete with no repl). The
// result is always a freshly allocated slice and never empty. A splice that
// leaves every row as it was is no change.
func (m *Model) spliceLines(start, end int, repl ...string) {
	next := make([]string, 0, len(m.lines)-(end-start)+len(repl))
	next = append(next, m.lines[:start]...)
	next = append(next, repl...)
	next = append(next, m.lines[end:]...)
	if len(next) == 0 {
		next = append(next, "")
	}
	// Only the spliced window can differ when the row count is unchanged
	// (including deleting the last line of a one-empty-line buffer).
	if len(next) == len(m.lines) && slices.Equal(next[start:len(next)-(len(m.lines)-end)], m.lines[start:end]) {
		return
	}
	m.lines = next
	m.commitText(allRows)
}

// replaceLines swaps in a whole buffer (undo and redo). lines is copied.
// Identical lines are no change.
func (m *Model) replaceLines(lines []string) {
	if len(lines) == 0 {
		lines = []string{""}
	}
	if slices.Equal(lines, m.lines) {
		return
	}
	m.lines = append([]string(nil), lines...)
	m.commitText(allRows)
}

// loadLines starts a new document: it replaces the buffer, bumps the revision
// and makes the loaded text the saved baseline. It is a load, not an edit, so
// the buffer is clean afterwards.
func (m *Model) loadLines(lines []string) {
	m.lines = lines
	m.revision++
	m.savedLines = append([]string(nil), lines...)
	m.dirtyRows = make(map[int]struct{})
	m.Dirty = false
}

// ensureLines gives a zero-value Model its one empty line. An empty slice and
// [""] both hold the empty document, so this is not a text change.
func (m *Model) ensureLines() {
	if len(m.lines) == 0 {
		m.lines = []string{""}
	}
}

// recomputeDirty rebuilds dirty state from a full comparison against the saved
// snapshot. It is the authoritative O(n) path used after any mutation that
// changes the line count, where the incremental per-row map's indices would
// otherwise be stale: a count-changing op (dd/o/p/range replace) never populates
// dirtyRows, so without this a later single-row edit could clear Dirty while
// another row still differs from disk. When counts differ the buffer is
// unambiguously dirty; when they match, dirtyRows is rebuilt so a later edit can
// clear the flag only when every row truly matches.
func (m *Model) recomputeDirty() {
	if len(m.lines) != len(m.savedLines) {
		m.Dirty = true
		return
	}
	m.dirtyRows = make(map[int]struct{})
	for i := range m.lines {
		if m.lines[i] != m.savedLines[i] {
			m.dirtyRows[i] = struct{}{}
		}
	}
	m.Dirty = len(m.dirtyRows) != 0
}

func (m *Model) updateDirtyRow(row int) {
	if len(m.lines) != len(m.savedLines) {
		m.Dirty = true
		return
	}
	if row >= 0 && row < len(m.lines) {
		if m.lines[row] == m.savedLines[row] {
			delete(m.dirtyRows, row)
		} else {
			m.dirtyRows[row] = struct{}{}
		}
	}
	m.Dirty = len(m.dirtyRows) != 0
}
