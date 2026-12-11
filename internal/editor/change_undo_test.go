package editor

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// keysOf turns a Vim-style key string into key messages: "<esc>" and "<c-r>"
// are Escape and Ctrl+R, every other rune is typed as itself.
func keysOf(s string) []tea.KeyMsg {
	var out []tea.KeyMsg
	for s != "" {
		switch {
		case strings.HasPrefix(s, "<esc>"):
			out, s = append(out, tea.KeyMsg{Type: tea.KeyEscape}), s[len("<esc>"):]
		case strings.HasPrefix(s, "<c-r>"):
			out, s = append(out, tea.KeyMsg{Type: tea.KeyCtrlR}), s[len("<c-r>"):]
		default:
			r := []rune(s)[0]
			out, s = append(out, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}), s[len(string(r)):]
		}
	}
	return out
}

// TestChangeThatDeletesNothingStillUndoesItsTyping: when a change (cc, cG,
// Visual c) deletes nothing, the typing that follows is still one undo step
// of its own, and it clears the redo history like any edit.
func TestChangeThatDeletesNothingStillUndoesItsTyping(t *testing.T) {
	for _, tc := range []struct {
		content, keys, typed, afterUndo string
	}{
		{"", "ccabc<esc>", "abc", ""},
		{"", "cGnew<esc>", "new", ""},
		{"one\n\ntwo", "xjccnew<esc>", "ne\nnew\ntwo", "ne\n\ntwo"},
		{"one\n\ntwo", "xjvcnew<esc>", "ne\nnew\ntwo", "ne\n\ntwo"},
		{"one\n\ntwo", "xujccnew<esc>", "one\nnew\ntwo", "one\n\ntwo"},
		{"one\n\ntwo", "xujvcnew<esc>", "one\nnew\ntwo", "one\n\ntwo"},
		{"abc", "c0X<esc>", "Xabc", "abc"},
	} {
		m := New()
		m.SetContent(tc.content)
		m = feed(m, keysOf(tc.keys)...)
		if m.Content() != tc.typed || len(m.redoStack) != 0 {
			t.Fatalf("%q on %q: %q with %d redo entries, want %q and none", tc.keys, tc.content, m.Content(), len(m.redoStack), tc.typed)
		}
		if m = feed(m, keysOf("u")...); m.Content() != tc.afterUndo {
			t.Fatalf("%q on %q then u: %q, want %q", tc.keys, tc.content, m.Content(), tc.afterUndo)
		}
		if m = feed(m, keysOf("<c-r>")...); m.Content() != tc.typed {
			t.Fatalf("%q on %q then u <c-r>: %q, want %q", tc.keys, tc.content, m.Content(), tc.typed)
		}
	}
}

// TestBackwardEmptyRangeMovesToItsStart: an operator whose backward motion
// covers no text still leaves the cursor at the motion's target, as a delete
// would, so a change types there.
func TestBackwardEmptyRangeMovesToItsStart(t *testing.T) {
	m := New()
	m.SetContent("\nabc")
	m = feed(m, keysOf("jcbX<esc>")...)
	if got, want := m.Content(), "X\nabc"; got != want {
		t.Fatalf("jcbX: %q, want %q", got, want)
	}
	for _, keys := range []string{"jdb", "jd{"} {
		m := New()
		m.SetContent("\nabc")
		m = feed(m, keysOf(keys)...)
		if m.Content() != "\nabc" || m.cursorRow != 0 || m.cursorCol != 0 {
			t.Fatalf("%s: %q cursor (%d,%d), want unchanged text and cursor (0,0)", keys, m.Content(), m.cursorRow, m.cursorCol)
		}
	}
}

// TestResizeForgetsTheRememberedColumn: the remembered j/k column is a cell
// on the wrapped row, so a rewrap drops it; a `$` (line end) survives.
func TestResizeForgetsTheRememberedColumn(t *testing.T) {
	long := func(c string) string { return strings.Repeat(c, 40) }
	m := New()
	m.SetSize(46, 10) // wraps at 42: every 40-cell line fits on one row
	m.SetContent("short\n" + long("b") + "\n" + long("c") + "\n" + long("d"))
	m = feed(m, keysOf("j30lj")...)
	if m.cursorRow != 2 || m.cursorCol != 30 {
		t.Fatalf("j30lj: cursor (%d,%d), want (2,30)", m.cursorRow, m.cursorCol)
	}
	m.SetSize(26, 10) // wraps at 22: column 30 is cell 8 of the second row
	m = feed(m, keysOf("j")...)
	if m.cursorRow != 3 || m.cursorCol != 8 {
		t.Fatalf("j after a rewrap: cursor (%d,%d), want (3,8) under the cursor's cell", m.cursorRow, m.cursorCol)
	}

	m = New()
	m.SetSize(80, 10)
	m.SetContent("abcdef\nab\nabcdefghij")
	m = feed(m, keysOf("$j")...)
	m.SetSize(60, 10)
	if m = feed(m, keysOf("j")...); m.cursorRow != 2 || m.cursorCol != 9 {
		t.Fatalf("$ j <resize> j: cursor (%d,%d), want the line end (2,9)", m.cursorRow, m.cursorCol)
	}
}

// TestHistoryInvariantsOverRandomSessions drives random keys, including undo
// and redo, and checks after every step that
//   - Dirty is exactly "text differs from the saved text";
//   - the text changes only with a revision bump, and the revision moves
//     without a text change only for a counted undo or redo;
//   - an edit that leaves the text alone leaves both history stacks alone,
//     and an edit that changes it clears the redo stack;
//
// and at the end that undoing everything returns the original text and
// redoing everything replays exactly to the final text.
func TestHistoryInvariantsOverRandomSessions(t *testing.T) {
	seeds := 40
	if testing.Short() {
		seeds = 6
	}
	for seed := int64(1); seed <= int64(seeds); seed++ {
		r := rand.New(rand.NewSource(seed))
		resetMemoryClipboard()
		m := New()
		m.SetContent(randDoc(r, 1+r.Intn(8)))
		m.SetSize(15+r.Intn(40), 6)
		orig := m.Content()
		for step := 0; step < 150; step++ {
			before, rev := m.Content(), m.Revision()
			undoDepth, redoDepth := len(m.undoStack), len(m.redoStack)
			var keys []tea.KeyMsg
			var desc string
			history := false
			switch k := r.Intn(10); {
			case k < 5:
				cmd := diffNormalKeys[r.Intn(len(diffNormalKeys))]
				keys, desc, history = keySeq(cmd), "normal "+cmd, strings.Contains(cmd, "u")
			case k < 7:
				msg := diffKeys[r.Intn(len(diffKeys))]
				keys, desc, history = []tea.KeyMsg{msg}, "key "+msg.String(), msg.Type == tea.KeyCtrlR
			case k < 9:
				text := diffPieces[r.Intn(len(diffPieces))]
				keys, desc = []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune(text)}}, fmt.Sprintf("type %q", text)
			default:
				keys, desc, history = keysOf("u"), "u", true
			}
			m = feed(m, keys...)
			ctx := fmt.Sprintf("seed=%d step=%d %s", seed, step, desc)
			after := m.Content()
			if m.Dirty != (after != orig) {
				t.Fatalf("%s: Dirty=%v but text differs from saved: %v", ctx, m.Dirty, after != orig)
			}
			if after != before && m.Revision() == rev {
				t.Fatalf("%s: text changed without a revision bump", ctx)
			}
			if history {
				continue
			}
			if after == before && (m.Revision() != rev || len(m.undoStack) != undoDepth || len(m.redoStack) != redoDepth) {
				t.Fatalf("%s: text unchanged but revision %d->%d undo %d->%d redo %d->%d",
					ctx, rev, m.Revision(), undoDepth, len(m.undoStack), redoDepth, len(m.redoStack))
			}
			if after != before && len(m.redoStack) != 0 {
				t.Fatalf("%s: an edit left %d redo entries", ctx, len(m.redoStack))
			}
		}
		m = feed(m, keysOf("<esc>")...)
		// The session may end with undone steps still on the redo stack; the
		// replay below stops where the final text was.
		final, undone := m.Content(), len(m.undoStack)
		for len(m.undoStack) > 0 {
			m = feed(m, keysOf("u")...)
		}
		if m.Content() != orig {
			t.Fatalf("seed=%d: undoing everything left %q, want the original %q", seed, m.Content(), orig)
		}
		for i := 0; i < undone; i++ {
			m = feed(m, keysOf("<c-r>")...)
		}
		if m.Content() != final {
			t.Fatalf("seed=%d: redoing everything gave %q, want %q", seed, m.Content(), final)
		}
	}
}
