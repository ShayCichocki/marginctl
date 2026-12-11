package editor

import (
	"math/rand"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestNoOpEditsLeaveHistoryAndRevisionAlone: an edit that leaves the text as
// it was records no undo step and bumps neither the revision (recovery
// offers, pending confirmations and LLM results are bound to it) nor dirty
// state.
func TestNoOpEditsLeaveHistoryAndRevisionAlone(t *testing.T) {
	bs := tea.KeyMsg{Type: tea.KeyBackspace}
	del := tea.KeyMsg{Type: tea.KeyDelete}
	for _, tc := range []struct {
		name    string
		content string
		keys    []tea.KeyMsg
	}{
		{"dd on an empty buffer", "", keySeq("dd")},
		{"vd on an empty line", "a\n\nb", keySeq("jvd")},
		{"vx on an empty line", "a\n\nb", keySeq("jvx")},
		{"vc on an empty line", "a\n\nb", keySeq("jvc")},
		{"d$ on an empty buffer", "", keySeq("d$")},
		{"c$ on an empty buffer", "", keySeq("c$")},
		{"de on an empty buffer", "", keySeq("de")},
		{"dj on an empty buffer", "", keySeq("dj")},
		{"dG on an empty buffer", "", keySeq("dG")},
		{"Backspace at 0,0", "abc", []tea.KeyMsg{key("i"), bs}},
		{"Delete at the end of the buffer", "abc", []tea.KeyMsg{key("A"), del}},
		{"rz over z", "z", keySeq("rz")},
	} {
		m := New()
		m.SetContent(tc.content)
		rev := m.Revision()
		m = feed(m, tc.keys...)
		if m.Content() != tc.content || m.Revision() != rev || len(m.undoStack) != 0 || m.Dirty {
			t.Fatalf("%s: content %q revision %d->%d undo depth %d dirty %v; want nothing changed",
				tc.name, m.Content(), rev, m.Revision(), len(m.undoStack), m.Dirty)
		}
	}

	// The no-op changes above still start an insert session whose typing is
	// one undo step that clears redo.
	for _, keys := range []string{"jvc", "jcc"} {
		m := New()
		m.SetContent("a\n\nb")
		m = feed(m, keysOf("x"+"u"+keys+"z<esc>")...)
		if m.Content() != "a\nz\nb" || len(m.redoStack) != 0 {
			t.Fatalf("x u %s z: %q with %d redo entries, want %q and none", keys, m.Content(), len(m.redoStack), "a\nz\nb")
		}
		if m = feed(m, keysOf("u")...); m.Content() != "a\n\nb" {
			t.Fatalf("%s z then u: %q, want %q", keys, m.Content(), "a\n\nb")
		}
		if m = feed(m, keysOf("<c-r>")...); m.Content() != "a\nz\nb" {
			t.Fatalf("%s z then u <c-r>: %q, want %q", keys, m.Content(), "a\nz\nb")
		}
	}

	// A no-op first key in an insert session leaves the session's undo point
	// armed: the real typing after it still undoes as one step.
	m := New()
	m.SetContent("abc")
	m = feed(m, key("i"), bs, key("x"), tea.KeyMsg{Type: tea.KeyEscape})
	if m.Content() != "xabc" || len(m.undoStack) != 1 {
		t.Fatalf("after i<BS>x: %q with %d undo steps, want %q and 1", m.Content(), len(m.undoStack), "xabc")
	}
	if m = feed(m, key("u")); m.Content() != "abc" {
		t.Fatalf("undo left %q, want %q", m.Content(), "abc")
	}
}

// TestEditsThatKeepTheTextKeepRevisionDirtyAndUndoDepth drives random key
// sequences and ReplaceRange calls (many replacing text with itself). After
// any step that leaves the text identical, the dirty flag is unchanged, and
// so are the revision and undo depth unless the step was an undo or redo.
func TestEditsThatKeepTheTextKeepRevisionDirtyAndUndoDepth(t *testing.T) {
	seeds := 30
	if testing.Short() {
		seeds = 5
	}
	for seed := int64(1); seed <= int64(seeds); seed++ {
		r := rand.New(rand.NewSource(seed))
		resetMemoryClipboard()
		m := New()
		m.SetContent(randDoc(r, 1+r.Intn(6)))
		m.SetSize(20+r.Intn(30), 6)
		for step := 0; step < 200; step++ {
			before, rev, dirty, depth := m.Content(), m.Revision(), m.Dirty, len(m.undoStack)
			var desc string
			historyStep := false
			switch k := r.Intn(10); {
			case k < 5:
				cmd := diffNormalKeys[r.Intn(len(diffNormalKeys))]
				desc = "normal " + cmd
				historyStep = strings.Contains(cmd, "u")
				m = feed(m, keySeq(cmd)...)
			case k < 7:
				msg := diffKeys[r.Intn(len(diffKeys))]
				desc = "key " + msg.String()
				historyStep = msg.Type == tea.KeyCtrlR
				m = feed(m, msg)
			case k < 8:
				text := []rune(diffPieces[r.Intn(len(diffPieces))])
				desc = "type " + string(text)
				m = feed(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: text})
			default:
				row := r.Intn(len(m.lines))
				s := Position{Row: row, Col: r.Intn(4)}
				e := Position{Row: row, Col: s.Col + r.Intn(4)}
				text := m.extractRange(s, e) // the same text back
				if r.Intn(3) == 0 {
					text = randText(r, 1)
				}
				desc = "ReplaceRange"
				m.ReplaceRange(s, e, text)
			}
			if m.Content() != before {
				continue
			}
			// A counted undo or redo (2u) can change the text and change it
			// back, so only dirty state is checked for those.
			if m.Dirty != dirty || (!historyStep && (m.Revision() != rev || len(m.undoStack) != depth)) {
				t.Fatalf("seed=%d step=%d %s: text unchanged but revision %d->%d dirty %v->%v undo depth %d->%d",
					seed, step, desc, rev, m.Revision(), dirty, m.Dirty, depth, len(m.undoStack))
			}
		}
	}
}
