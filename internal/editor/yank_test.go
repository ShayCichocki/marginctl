package editor

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// withStubClipboard isolates a test from the real OS clipboard: writes are
// captured in-memory and reads return that captured value, so paste behaves
// deterministically regardless of the host.
func withStubClipboard(t *testing.T) {
	t.Helper()
	prevW, prevR := osClipboardWrite, osClipboardRead
	var buf string
	osClipboardWrite = func(s string) error { buf = s; return nil }
	osClipboardRead = func() (string, bool) { return buf, true }
	t.Cleanup(func() {
		osClipboardWrite = prevW
		osClipboardRead = prevR
	})
}

func enterVisual(m Model, anchorCol, cursorCol int) Model {
	m.Mode = ModeVisual
	m.selectionAnchor = Position{Row: 0, Col: anchorCol}
	m.cursorRow, m.cursorCol = 0, cursorCol
	return m
}

func TestVisualYankAndPasteCharwise(t *testing.T) {
	withStubClipboard(t)
	m := New()
	m.SetSize(80, 10)
	m.SetContent("The quick brown fox")

	// Select "quick" (cols 4..8) and yank.
	m = enterVisual(m, 4, 8)
	m = feed(m, key("y"))
	if m.Mode != ModeNormal {
		t.Fatalf("visual y should return to normal mode, got %v", m.Mode)
	}
	if m.register != "quick" || m.registerLine {
		t.Fatalf("register = %q linewise=%v, want %q charwise", m.register, m.registerLine, "quick")
	}
	// Cursor returns to the start of the selection.
	if m.cursorCol != 4 {
		t.Fatalf("cursorCol after yank = %d, want 4", m.cursorCol)
	}

	// Move to end and paste after: "quick" gets inserted after the last char.
	m = feed(m, key("$"), key("p"))
	if got, want := m.Content(), "The quick brown foxquick"; got != want {
		t.Fatalf("after p content = %q, want %q", got, want)
	}
}

func TestVisualDeleteSplicesExactly(t *testing.T) {
	withStubClipboard(t)
	m := New()
	m.SetSize(80, 10)
	m.SetContent("The quick brown fox")

	// Select "quick " (cols 4..9) and delete it.
	m = enterVisual(m, 4, 9)
	m = feed(m, key("d"))

	if got, want := m.Content(), "The brown fox"; got != want {
		t.Fatalf("after visual d content = %q, want %q", got, want)
	}
	if m.register != "quick " {
		t.Fatalf("register = %q, want %q", m.register, "quick ")
	}
	if m.Mode != ModeNormal {
		t.Fatalf("mode after d = %v, want normal", m.Mode)
	}
}

func TestVisualChangeEntersInsertAndUndoesAsOne(t *testing.T) {
	withStubClipboard(t)
	m := New()
	m.SetSize(80, 10)
	m.SetContent("The quick brown fox")

	m = enterVisual(m, 4, 8) // "quick"
	m = feed(m, key("c"))
	if m.Mode != ModeInsert {
		t.Fatalf("visual c should enter insert mode, got %v", m.Mode)
	}
	m = feed(m, key("s"), key("l"), key("o"), key("w"))
	m = feed(m, tea.KeyMsg{Type: tea.KeyEscape})
	if got, want := m.Content(), "The slow brown fox"; got != want {
		t.Fatalf("after change content = %q, want %q", got, want)
	}

	// A single undo restores the original text (delete + typing = one unit).
	m = feed(m, key("u"))
	if got, want := m.Content(), "The quick brown fox"; got != want {
		t.Fatalf("after undo content = %q, want %q (change must undo as one step)", got, want)
	}
}

func TestYankLineAndPasteLinewise(t *testing.T) {
	withStubClipboard(t)
	m := New()
	m.SetSize(80, 10)
	m.SetContent("line one\nline two\nline three")

	// yy on line 0, then p pastes a copy on a new line below.
	m = feed(m, key("y"), key("y"))
	if !m.registerLine || m.register != "line one" {
		t.Fatalf("register = %q linewise=%v, want %q linewise", m.register, m.registerLine, "line one")
	}
	m = feed(m, key("p"))
	if got, want := m.Content(), "line one\nline one\nline two\nline three"; got != want {
		t.Fatalf("after yy p content = %q, want %q", got, want)
	}
	// Cursor lands on the pasted line (row 1).
	if m.cursorRow != 1 {
		t.Fatalf("cursorRow after linewise paste = %d, want 1", m.cursorRow)
	}
}

func TestDeleteLineLinewiseAndPasteAbove(t *testing.T) {
	withStubClipboard(t)
	m := New()
	m.SetSize(80, 10)
	m.SetContent("alpha\nbravo\ncharlie")

	// dd on line 1 removes "bravo" and yanks it linewise.
	m = feed(m, key("j"), key("d"), key("d"))
	if got, want := m.Content(), "alpha\ncharlie"; got != want {
		t.Fatalf("after dd content = %q, want %q", got, want)
	}
	if !m.registerLine || m.register != "bravo" {
		t.Fatalf("register = %q linewise=%v, want %q linewise", m.register, m.registerLine, "bravo")
	}

	// P pastes it back above the current line.
	m = feed(m, key("P"))
	if got, want := m.Content(), "alpha\nbravo\ncharlie"; got != want {
		t.Fatalf("after P content = %q, want %q", got, want)
	}
}

func TestDeleteLastRemainingLineLeavesEmptyBuffer(t *testing.T) {
	withStubClipboard(t)
	m := New()
	m.SetSize(80, 10)
	m.SetContent("only line")

	m = feed(m, key("d"), key("d"))
	if got, want := m.Content(), ""; got != want {
		t.Fatalf("after dd on sole line content = %q, want empty", got)
	}
	if len(m.lines) != 1 {
		t.Fatalf("buffer must keep one (empty) line, got %d", len(m.lines))
	}
}

func TestExternalClipboardPasteIsCharwise(t *testing.T) {
	// Simulate an external copy: the clipboard holds text we never yanked.
	prevW, prevR := osClipboardWrite, osClipboardRead
	osClipboardWrite = func(string) error { return nil }
	osClipboardRead = func() (string, bool) { return "EXTERNAL", true }
	t.Cleanup(func() { osClipboardWrite, osClipboardRead = prevW, prevR })

	m := New()
	m.SetSize(80, 10)
	m.SetContent("ab")

	// clipMirror is empty, so the external clipboard text wins as a charwise paste.
	m = feed(m, key("p"))
	if got, want := m.Content(), "aEXTERNALb"; got != want {
		t.Fatalf("external paste content = %q, want %q", got, want)
	}
}

func TestPasteMultilineCharwise(t *testing.T) {
	withStubClipboard(t)
	m := New()
	m.SetSize(80, 10)
	m.SetContent("start end")
	// Manually seed a charwise multi-line register.
	m.setRegister("X\nY", false)

	// Cursor at col 0 ('s'); p inserts after it, splitting the line.
	m = feed(m, key("p"))
	if got, want := m.Content(), "sX\nYtart end"; got != want {
		t.Fatalf("multiline charwise paste content = %q, want %q", got, want)
	}
}

// pressRunningCmds is press, but it runs each command Update returns, as the
// Bubbletea runtime would, before the next key.
func pressRunningCmds(m Model, keys ...string) Model {
	for _, k := range keys {
		var cmd tea.Cmd
		m, cmd = m.Update(key(k))
		if cmd != nil {
			cmd()
		}
	}
	return m
}

// TestYankWritesClipboardOffTheUpdatePath: a yank does not call the clipboard
// tool inside Update; Update returns the write as a command.
func TestYankWritesClipboardOffTheUpdatePath(t *testing.T) {
	prevW, prevR := osClipboardWrite, osClipboardRead
	t.Cleanup(func() { osClipboardWrite, osClipboardRead = prevW, prevR })
	var writes []string
	osClipboardWrite = func(s string) error { writes = append(writes, s); return nil }
	osClipboardRead = func() (string, bool) { return "", false }

	m := New()
	m.SetContent("alpha\nbeta")
	var cmd tea.Cmd
	for _, k := range []string{"y", "y"} {
		m, cmd = m.Update(key(k))
	}
	if len(writes) != 0 {
		t.Fatalf("yy wrote the clipboard inside Update: %q", writes)
	}
	if cmd == nil {
		t.Fatal("yy returned no command to write the clipboard")
	}
	cmd()
	if len(writes) != 1 || writes[0] != "alpha" {
		t.Fatalf("clipboard writes after running the command: %q, want [alpha]", writes)
	}
	if _, cmd = m.Update(key("j")); cmd != nil {
		t.Fatal("a motion returned a clipboard write")
	}
}

// TestPasteRightAfterYankUsesTheYank: until the yank's clipboard write has
// landed, the OS clipboard can only hold something older (here an earlier
// external copy), so p pastes the yank. Once the write lands, a later
// external copy wins again.
func TestPasteRightAfterYankUsesTheYank(t *testing.T) {
	prevW, prevR := osClipboardWrite, osClipboardRead
	t.Cleanup(func() { osClipboardWrite, osClipboardRead = prevW, prevR })
	clip := "EARLIER"
	osClipboardWrite = func(s string) error { clip = s; return nil }
	osClipboardRead = func() (string, bool) { return clip, true }

	m := New()
	m.SetContent("alpha\nbeta")
	var pending []tea.Cmd
	for _, k := range []string{"y", "y", "p"} {
		var cmd tea.Cmd
		m, cmd = m.Update(key(k))
		if cmd != nil {
			pending = append(pending, cmd)
		}
	}
	if got, want := m.Content(), "alpha\nalpha\nbeta"; got != want {
		t.Fatalf("p before the write landed: %q, want %q", got, want)
	}
	for _, cmd := range pending {
		cmd()
	}
	if clip != "alpha" {
		t.Fatalf("clipboard %q after the write, want %q", clip, "alpha")
	}
	clip = "LATER"
	m = press(m, "p")
	if got, want := m.Content(), "alpha\naLATERlpha\nbeta"; got != want {
		t.Fatalf("p after an external copy: %q, want %q", got, want)
	}
}

// TestClipboardWritesLandInRequestOrder: if an older write runs after a newer
// one, it is skipped, so the clipboard ends with the newest yank.
func TestClipboardWritesLandInRequestOrder(t *testing.T) {
	prevW, prevR := osClipboardWrite, osClipboardRead
	t.Cleanup(func() { osClipboardWrite, osClipboardRead = prevW, prevR })
	clip := ""
	osClipboardWrite = func(s string) error { clip = s; return nil }
	osClipboardRead = func() (string, bool) { return clip, true }

	m := New()
	m.SetContent("first\nsecond")
	m, _ = m.Update(key("y"))
	m, older := m.Update(key("y"))
	m, _ = m.Update(key("j"))
	m, _ = m.Update(key("y"))
	m, newer := m.Update(key("y"))
	newer()
	older()
	if clip != "second" {
		t.Fatalf("clipboard %q, want the newer yank %q", clip, "second")
	}
	m = press(m, "P")
	if got, want := m.Content(), "first\nsecond\nsecond"; got != want {
		t.Fatalf("P after both writes: %q, want %q", got, want)
	}
}

// TestFailedClipboardWriteKeepsTheRegisterAuthoritative: when the write that
// mirrors a yank fails, the clipboard still holds older text, so p pastes the
// yank. A later external copy, or a later successful write, ends that.
func TestFailedClipboardWriteKeepsTheRegisterAuthoritative(t *testing.T) {
	prevW, prevR := osClipboardWrite, osClipboardRead
	t.Cleanup(func() { osClipboardWrite, osClipboardRead = prevW, prevR })
	clip, failing := "STALE", true
	osClipboardWrite = func(s string) error {
		if failing {
			return errors.New("clipboard tool failed")
		}
		clip = s
		return nil
	}
	osClipboardRead = func() (string, bool) { return clip, true }

	m := New()
	m.SetContent("alpha\nbeta")
	m = pressRunningCmds(m, "y", "y", "p")
	if got, want := m.Content(), "alpha\nalpha\nbeta"; got != want {
		t.Fatalf("p after a failed write: %q, want %q (the yank, not the stale clipboard)", got, want)
	}
	m = pressRunningCmds(m, "u")

	clip = "EXTERNAL" // copied in another app after the failure
	m = pressRunningCmds(m, "p")
	if got, want := m.Content(), "aEXTERNALlpha\nbeta"; got != want {
		t.Fatalf("p after an external copy: %q, want %q", got, want)
	}
	m = pressRunningCmds(m, "u")

	// A failure with an unreadable clipboard keeps the register until a write
	// succeeds.
	osClipboardRead = func() (string, bool) { return "", false }
	m = pressRunningCmds(m, "j", "y", "y")
	osClipboardRead = func() (string, bool) { return clip, true }
	m = pressRunningCmds(m, "p")
	if got, want := m.Content(), "alpha\nbeta\nbeta"; got != want {
		t.Fatalf("p after a failure with no readable clipboard: %q, want %q", got, want)
	}
	m = pressRunningCmds(m, "u")

	failing = false
	m = pressRunningCmds(m, "k", "y", "y")
	clip = "NEWER"
	m = pressRunningCmds(m, "p")
	if got, want := m.Content(), "aNEWERlpha\nbeta"; got != want {
		t.Fatalf("p after a successful write and an external copy: %q, want %q", got, want)
	}
}

// TestOversizedCountedPasteIsRefused: a count that would make the paste insert
// more than maxPasteBytes leaves the buffer alone and reports
// PasteTooLargeMsg; a paste under the limit still works.
func TestOversizedCountedPasteIsRefused(t *testing.T) {
	withStubClipboard(t)
	m := New()
	m.SetContent("start")
	reg := strings.Repeat("x", 1024)
	m.setRegister(reg, false) // its clipboard write goes out with the first key
	rev := m.Revision()

	var cmd tea.Cmd
	for _, k := range []string{"1", "0", "0", "0", "0", "0", "p"} {
		m, cmd = m.Update(key(k))
	}
	if m.Content() != "start" || m.Revision() != rev || len(m.undoStack) != 0 {
		t.Fatalf("refused paste changed the buffer: %d bytes, revision %d->%d", len(m.Content()), rev, m.Revision())
	}
	if cmd == nil {
		t.Fatal("refused paste returned no report")
	}
	msg, ok := cmd().(PasteTooLargeMsg)
	if !ok || msg.Bytes != 100000*len(reg) || msg.Limit != maxPasteBytes {
		t.Fatalf("report = %#v, want PasteTooLargeMsg{Bytes: %d, Limit: %d}", msg, 100000*len(reg), maxPasteBytes)
	}

	m = press(m, "3", "p")
	if got, want := len(m.Content()), len("start")+3*len(reg); got != want {
		t.Fatalf("3p inserted %d bytes in all, want %d", got, want)
	}
}

func TestSanitizeClipboard(t *testing.T) {
	if got := sanitizeClipboard("a\r\nb\rc\x00\td"); got != "a\nb\nc\td" {
		t.Fatalf("sanitizeClipboard = %q, want %q", got, "a\nb\nc\td")
	}
}
