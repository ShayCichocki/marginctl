package editor

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// motionKeyMsgs turns a motion name from motionTable into the key messages a
// user would type for it.
func motionKeyMsgs(name string) []tea.KeyMsg {
	switch name {
	case "left":
		return []tea.KeyMsg{{Type: tea.KeyLeft}}
	case "right":
		return []tea.KeyMsg{{Type: tea.KeyRight}}
	case "up":
		return []tea.KeyMsg{{Type: tea.KeyUp}}
	case "down":
		return []tea.KeyMsg{{Type: tea.KeyDown}}
	case "ctrl+f":
		return []tea.KeyMsg{{Type: tea.KeyCtrlF}}
	case "ctrl+b":
		return []tea.KeyMsg{{Type: tea.KeyCtrlB}}
	case "ctrl+d":
		return []tea.KeyMsg{{Type: tea.KeyCtrlD}}
	case "ctrl+u":
		return []tea.KeyMsg{{Type: tea.KeyCtrlU}}
	}
	return keySeq(name)
}

const motionDoc = "  alpha beta (gamma delta epsilon zeta eta theta\n\n" +
	"iota) kappa lambda mu nu xi omicron pi rho sigma tau\n  upsilon phi\nchi psi omega"

// TestMotionsMoveTheSameInNormalAndVisual pins that Normal and Visual mode
// share one definition of every motion: from the same position, with and
// without a count, the cursor lands on the same spot, and the Visual anchor
// stays where the selection began.
func TestMotionsMoveTheSameInNormalAndVisual(t *testing.T) {
	names := make([]string, 0, len(motionTable))
	for name := range motionTable {
		names = append(names, name)
	}
	sort.Strings(names)
	starts := []Position{{0, 0}, {0, 14}, {0, 40}, {2, 3}, {2, 30}, {3, 4}, {4, 6}}
	for _, name := range names {
		for _, count := range []string{"", "2", "3"} {
			if name == "0" && count != "" {
				continue // after a count, 0 is another digit
			}
			for _, start := range starts {
				ctx := fmt.Sprintf("%s%s from %v", count, name, start)
				normal, visual := New(), New()
				for _, m := range []*Model{&normal, &visual} {
					m.SetContent(motionDoc)
					m.SetSize(24, 4)
					m.SetCursorPosition(start.Row, start.Col)
				}
				visual = press(visual, "v")
				for _, msg := range append(keySeq(count), motionKeyMsgs(name)...) {
					normal, _ = normal.Update(msg)
					visual, _ = visual.Update(msg)
				}
				if visual.Mode != ModeVisual || visual.selectionAnchor != start {
					t.Fatalf("%s: Visual mode=%v anchor=%v, want Visual anchored at %v", ctx, visual.Mode, visual.selectionAnchor, start)
				}
				if normal.cursorRow != visual.cursorRow || normal.cursorCol != visual.cursorCol {
					t.Fatalf("%s: Normal cursor (%d,%d), Visual cursor (%d,%d)", ctx,
						normal.cursorRow, normal.cursorCol, visual.cursorRow, visual.cursorCol)
				}
				if c, _ := normal.PendingState(); c != 0 || normal.pendingG || visual.pendingG {
					t.Fatalf("%s: count or g prefix left pending", ctx)
				}
			}
		}
	}
}

func TestVisualMotionsTakeCounts(t *testing.T) {
	for _, tc := range []struct {
		keys    []string
		row     int
		col     int
		content string
	}{
		{[]string{"v", "3", "j"}, 3, 0, "l0\nl1\nl2\nl3\nl4"},
		{[]string{"v", "2", "w"}, 0, 8, "one two six ten"},
		{[]string{"v", "2", "e"}, 0, 6, "one two six ten"},
		{[]string{"v", "$", "2", "b"}, 0, 8, "one two six ten"},
		{[]string{"v", "3", "l"}, 0, 3, "one two six ten"},
		{[]string{"v", "2", "}"}, 3, 0, "a\n\nb\n\nc"},
	} {
		m := New()
		m.SetSize(80, 10)
		m.SetContent(tc.content)
		m = press(m, tc.keys...)
		if m.cursorRow != tc.row || m.cursorCol != tc.col {
			t.Errorf("%v: cursor (%d,%d), want (%d,%d)", tc.keys, m.cursorRow, m.cursorCol, tc.row, tc.col)
		}
	}
}

// TestDollarIsTheLogicalLineEndInEveryMode: `$` is the last character of the
// whole line, not of the wrapped row on screen, whether it moves the cursor,
// extends a selection or bounds an operator, and a count reaches count-1 lines
// down. g$ and g0 keep the screen-row versions.
func TestDollarIsTheLogicalLineEndInEveryMode(t *testing.T) {
	const doc = "alpha beta gamma delta epsilon\nzeta eta"
	newModel := func() Model {
		m := New()
		m.SetSize(14, 10) // the first line wraps across several screen rows
		m.SetContent(doc)
		return m
	}

	m := press(newModel(), "$")
	if m.cursorRow != 0 || m.cursorCol != 29 {
		t.Fatalf("$ cursor (%d,%d), want (0,29)", m.cursorRow, m.cursorCol)
	}
	m = press(newModel(), "2", "$")
	if m.cursorRow != 1 || m.cursorCol != 7 {
		t.Fatalf("2$ cursor (%d,%d), want (1,7)", m.cursorRow, m.cursorCol)
	}
	m = press(newModel(), "v", "$")
	if m.cursorCol != 29 {
		t.Fatalf("v$ cursor col %d, want 29 (on the last character, not past it)", m.cursorCol)
	}
	if text, _, _ := m.GetSelection(); text != strings.Split(doc, "\n")[0] {
		t.Fatalf("v$ selected %q, want the whole first line", text)
	}
	m = press(newModel(), "y", "$")
	if m.register != strings.Split(doc, "\n")[0] {
		t.Fatalf("y$ yanked %q, want the whole first line", m.register)
	}

	m = press(newModel(), "g", "$")
	if m.cursorRow != 0 || m.cursorCol >= 29 {
		t.Fatalf("g$ cursor (%d,%d), want the end of the first screen row", m.cursorRow, m.cursorCol)
	}
	end := m.cursorCol
	if seg := m.cursorSegment(); end != seg.endCol-seg.consumedWhitespace-1 {
		t.Fatalf("g$ col %d, screen row covers [%d,%d)", end, seg.startCol, seg.endCol)
	}
	m = press(m, "l", "l", "g", "0")
	if seg := m.cursorSegment(); m.cursorCol != seg.startCol || seg.startCol == 0 {
		t.Fatalf("g0 on the second screen row: col %d, row starts at %d", m.cursorCol, seg.startCol)
	}
	m = press(m, "0")
	if m.cursorCol != 0 {
		t.Fatalf("0 col %d, want 0 (start of the whole line)", m.cursorCol)
	}
}

// TestGotoLineLandsOnFirstNonBlankInVisualMode: G and gg are the same motion
// in Visual mode as in Normal mode, counts included.
func TestGotoLineLandsOnFirstNonBlankInVisualMode(t *testing.T) {
	for _, tc := range []struct {
		keys     []string
		row, col int
	}{
		{[]string{"v", "G"}, 2, 2},
		{[]string{"v", "2", "G"}, 1, 4},
		{[]string{"j", "v", "g", "g"}, 0, 1},
		{[]string{"v", "3", "g", "g"}, 2, 2},
	} {
		m := New()
		m.SetSize(80, 10)
		m.SetContent(" l0\n    l1\n  l2 end")
		m = press(m, tc.keys...)
		if m.Mode != ModeVisual || m.cursorRow != tc.row || m.cursorCol != tc.col {
			t.Errorf("%v: mode %v cursor (%d,%d), want Visual (%d,%d)", tc.keys, m.Mode, m.cursorRow, m.cursorCol, tc.row, tc.col)
		}
	}
}

func TestOperatorGotoTopTakesCount(t *testing.T) {
	for _, keys := range [][]string{{"d", "2", "g", "g"}, {"2", "d", "g", "g"}} {
		m := New()
		m.SetContent("l0\nl1\nl2\nl3\nl4")
		m.GoToLine(3)
		m = press(m, keys...)
		if got, want := m.Content(), "l0\nl4"; got != want {
			t.Fatalf("%v: content %q, want %q (lines 2..4 deleted)", keys, got, want)
		}
	}
}

// TestExclusiveMotionThatDoesNotMoveDeletesNothing: `dh` and `d0` at the very
// start of the buffer cover no text, so they must not delete the first
// character or touch the register.
func TestExclusiveMotionThatDoesNotMoveDeletesNothing(t *testing.T) {
	for _, op := range [][]string{{"d", "h"}, {"d", "0"}, {"d", "b"}, {"c", "h", "esc"}} {
		m := New()
		m.SetContent("abc\ndef")
		m.register = "kept"
		m = press(m, op...)
		if got := m.Content(); got != "abc\ndef" {
			t.Fatalf("%v at the start of the buffer changed it to %q", op, got)
		}
		if m.register != "kept" {
			t.Fatalf("%v at the start of the buffer set the register to %q", op, m.register)
		}
	}
}

// TestVerticalMotionRemembersTheColumn: consecutive j/k aim for the display
// column they started from, so passing through a short line, a wrapped row or
// wide characters does not lose it; `$` makes them keep to line ends; any
// other motion or an edit resets it.
func TestVerticalMotionRemembersTheColumn(t *testing.T) {
	for _, tc := range []struct {
		name     string
		content  string
		width    int
		start    Position
		keys     []string
		row, col int
	}{
		{"through a short line", "abcdefgh\nab\nabcdefgh", 80, Position{0, 6}, []string{"j", "j"}, 2, 6},
		{"down and back up", "abcdefgh\nab\nabcdefgh", 80, Position{0, 6}, []string{"j", "j", "k", "k"}, 0, 6},
		{"counted", "abcdefgh\n\nab\nabcdefgh", 80, Position{0, 5}, []string{"3", "j"}, 3, 5},
		{"in Visual mode", "abcdefgh\nab\nabcdefgh", 80, Position{0, 6}, []string{"v", "j", "j"}, 2, 6},
		{"h resets it", "abcdefgh\nab\nabcdefgh", 80, Position{0, 6}, []string{"j", "h", "j"}, 2, 0},
		{"an edit resets it", "abcdefgh\nab\nabcdefgh", 80, Position{0, 6}, []string{"j", "x", "j"}, 2, 0},
		{"$ keeps to line ends", "abcdefgh\nab\nabcdefghij", 80, Position{0, 2}, []string{"$", "j", "j"}, 2, 9},
		{"$ then k", "abcdefghij\nab\nabc", 80, Position{2, 0}, []string{"$", "k", "k"}, 0, 9},
		// Wide characters: display column 4 is the third 世.
		{"wide to narrow and back", "世界世界\nab\nabcdefgh", 80, Position{0, 2}, []string{"j", "j"}, 2, 4},
		{"narrow into a wide cell", "世界世界\nab\nabcdefgh", 80, Position{2, 3}, []string{"k", "k"}, 0, 1},
		{"narrow, wide, narrow", "abcdefgh\n世界世界\nabcdefgh", 80, Position{0, 3}, []string{"j", "j"}, 2, 3},
		// Wrapped rows: at width 14 the first line wraps after "aaaa bbbb ".
		{"across wrapped rows", "aaaa bbbb cccc dddd\nx\naaaaaaaaa", 14, Position{0, 7}, []string{"j", "j", "j"}, 2, 7},
		{"back up across wrapped rows", "aaaa bbbb cccc dddd\nx\naaaaaaaaa", 14, Position{0, 7}, []string{"j", "j", "k", "k"}, 0, 7},
	} {
		m := New()
		m.SetSize(tc.width, 10)
		m.SetContent(tc.content)
		m.SetCursorPosition(tc.start.Row, tc.start.Col)
		m = press(m, tc.keys...)
		if m.cursorRow != tc.row || m.cursorCol != tc.col {
			t.Errorf("%s: %v from %v: cursor (%d,%d), want (%d,%d)", tc.name, tc.keys, tc.start, m.cursorRow, m.cursorCol, tc.row, tc.col)
		}
	}
}

// TestChangeOverAnEmptyRangeStartsInsert: a change whose motion succeeds but
// covers no text starts Insert mode without touching the text, the register
// or the history, so what the user types next is text. A change whose motion
// fails (h at the start of a line, b at the start of the buffer) does nothing,
// as in Vim.
func TestChangeOverAnEmptyRangeStartsInsert(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		row     int
		keys    []string
		insert  bool
	}{
		{"c0 at the start of a line", "abc", 0, []string{"c", "0"}, true},
		{"5cl on an empty line", "abc\n", 1, []string{"5", "c", "l"}, true},
		{"cw on an empty last line", "abc\n", 1, []string{"c", "w"}, true},
		{"c$ on an empty line", "abc\n\nd", 1, []string{"c", "$"}, true},
		{"c} on the last line at col 0", "abc\n\nd", 2, []string{"c", "}"}, true},
		{"ch at the start of a line", "abc\ndef", 1, []string{"c", "h"}, false},
		{"cb at the start of the buffer", "abc", 0, []string{"c", "b"}, false},
	} {
		m := New()
		m.SetContent(tc.content)
		m.GoToLine(tc.row)
		m.register = "kept"
		m = press(m, tc.keys...)
		wantMode := ModeNormal
		if tc.insert {
			wantMode = ModeInsert
		}
		if m.Mode != wantMode || m.Content() != tc.content || m.register != "kept" || len(m.undoStack) != 0 || m.Dirty {
			t.Fatalf("%s: mode %v content %q register %q undo depth %d dirty %v; want mode %v, text and register untouched, no undo step",
				tc.name, m.Mode, m.Content(), m.register, len(m.undoStack), m.Dirty, wantMode)
		}
		if !tc.insert {
			continue
		}
		m = press(m, "x", "y", "esc")
		if m.Content() == tc.content || len(m.undoStack) != 1 {
			t.Fatalf("%s: typing after the change gave %q with %d undo steps, want the typed text and one step", tc.name, m.Content(), len(m.undoStack))
		}
		if m = press(m, "u"); m.Content() != tc.content {
			t.Fatalf("%s: undo left %q, want %q", tc.name, m.Content(), tc.content)
		}
	}
}

// TestCountedPasteIsOneChangeAndReadsClipboardOnce: 3p inserts three copies in
// order (a multi-line linewise register repeats whole), undoes in one step,
// and reads the OS clipboard once.
func TestCountedPasteIsOneChangeAndReadsClipboardOnce(t *testing.T) {
	prevW, prevR := osClipboardWrite, osClipboardRead
	t.Cleanup(func() { osClipboardWrite, osClipboardRead = prevW, prevR })
	var clip string
	reads := 0
	osClipboardWrite = func(s string) error { clip = s; return nil }
	osClipboardRead = func() (string, bool) { reads++; return clip, true }

	m := New()
	m.SetContent("a\nb\nend")
	m = pressRunningCmds(m, "2", "y", "y", "G") // the yank's clipboard write lands
	reads = 0
	m = press(m, "3", "p")
	if got, want := m.Content(), "a\nb\nend\na\nb\na\nb\na\nb"; got != want {
		t.Fatalf("3p content %q, want %q", got, want)
	}
	if reads != 1 {
		t.Fatalf("3p read the clipboard %d times, want 1", reads)
	}
	m = press(m, "u")
	if got := m.Content(); got != "a\nb\nend" {
		t.Fatalf("one undo after 3p left %q, want the original", got)
	}

	m.SetContent("xy")
	m.setRegister("ab", false)
	m = press(m, "3", "p")
	if got := m.Content(); got != "xabababy" {
		t.Fatalf("charwise 3p content %q, want %q", got, "xabababy")
	}
}
