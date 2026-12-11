package editor

// pushUndo records the current buffer state, for tests that fill the history
// directly. Production edits record undo points through beginEdit.
func (m *Model) pushUndo() { m.pushUndoState(m.currentSnapshot()) }
