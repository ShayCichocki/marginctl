package input

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/rivo/uniseg"
)

const (
	family = "👨‍👩‍👧"
	flag   = "🇫🇷"
	thumb  = "👍🏽"
	eAcute = "é"
)

var samples = map[string]string{
	"ascii": "abc",
	"cjk":   "日本語",
	"zwj":   "a" + family + "b",
	"flag":  "a" + flag + "b",
	"skin":  "a" + thumb + "b",
	"comb":  "a" + eAcute + "b",
}

func clusterN(s string) int { return len(segment(s)) }

func checkView(t *testing.T, m Model, label string) {
	t.Helper()
	if w := uniseg.StringWidth(m.View()); w > m.width {
		t.Fatalf("%s: view %q width %d exceeds %d", label, m.View(), w, m.width)
	}
	if m.width >= 2 && m.View() == "" {
		t.Fatalf("%s: empty view for width %d", label, m.width)
	}
}

func joinFrom(g []string, i int) string { return strings.Join(g[i:], "") }

func TestGraphemeEditingKeys(t *testing.T) {
	for name, text := range samples {
		n := clusterN(text)
		mid := segment(text)
		t.Run(name, func(t *testing.T) {
			m := New()
			m.SetWidth(20)
			m.SetValue(text)
			if m.Cursor() != n {
				t.Fatalf("cursor=%d want %d", m.Cursor(), n)
			}
			m.Update(keyType(tea.KeyLeft))
			if m.Cursor() != n-1 {
				t.Fatalf("left: cursor=%d", m.Cursor())
			}
			m.Update(keyType(tea.KeyRight))
			if m.Cursor() != n {
				t.Fatalf("right: cursor=%d", m.Cursor())
			}
			m.Update(keyType(tea.KeyBackspace))
			want := text[:len(text)-len(mid[n-1])]
			if m.Value() != want || m.Cursor() != n-1 {
				t.Fatalf("backspace: %q cursor %d, want %q", m.Value(), m.Cursor(), want)
			}
			checkView(t, m, "backspace")

			m.SetValue(text)
			m.Update(keyType(tea.KeyHome))
			m.Update(keyType(tea.KeyRight))
			m.Update(keyType(tea.KeyDelete))
			want = mid[0] + joinFrom(mid, 2)
			if m.Value() != want || m.Cursor() != 1 {
				t.Fatalf("delete: %q cursor %d, want %q", m.Value(), m.Cursor(), want)
			}
			checkView(t, m, "delete")

			m.Update(keyType(tea.KeyCtrlE))
			if m.Cursor() != clusterN(m.Value()) {
				t.Fatalf("end: %d", m.Cursor())
			}
			m.Update(keyType(tea.KeyCtrlA))
			if m.Cursor() != 0 {
				t.Fatalf("home: %d", m.Cursor())
			}

			m.SetValue(text)
			m.Update(keyType(tea.KeyHome))
			m.Update(keyType(tea.KeyRight))
			m.Update(keyRunes("X"))
			if m.Value() != mid[0]+"X"+joinFrom(mid, 1) || m.Cursor() != 2 {
				t.Fatalf("insert: %q cursor %d", m.Value(), m.Cursor())
			}
			checkView(t, m, "insert")
		})
	}
}

func TestWordDeleteOverClusters(t *testing.T) {
	for name, text := range samples {
		t.Run(name, func(t *testing.T) {
			m := New()
			m.SetWidth(30)
			m.SetValue("one " + text + "  ")
			m.Update(tea.KeyMsg{Type: tea.KeyCtrlW})
			if m.Value() != "one " {
				t.Fatalf("ctrl+w: %q", m.Value())
			}
			m.SetValue("x " + text)
			m.Update(tea.KeyMsg{Type: tea.KeyBackspace, Alt: true})
			if m.Value() != "x " {
				t.Fatalf("alt+backspace: %q", m.Value())
			}
		})
	}
}

func TestCombiningMarkTypedSeparatelyJoinsCluster(t *testing.T) {
	m := New()
	m.SetWidth(10)
	m.Update(keyRunes("e"))
	m.Update(keyRunes("́"))
	if m.Cursor() != 1 || clusterN(m.Value()) != 1 {
		t.Fatalf("cursor=%d value=%q", m.Cursor(), m.Value())
	}
	m.Update(keyType(tea.KeyBackspace))
	if m.Value() != "" {
		t.Fatalf("backspace left %q", m.Value())
	}
}

func TestGraphemeViewScrollsWithinWidth(t *testing.T) {
	for name, text := range samples {
		for width := 1; width <= 9; width++ {
			m := New()
			m.SetWidth(width)
			m.Update(keyRunes(text + text + text))
			checkView(t, m, name+" end")
			m.Update(keyType(tea.KeyHome))
			checkView(t, m, name+" home")
			for i := 0; i < clusterN(text)*3; i++ {
				m.Update(keyType(tea.KeyRight))
				checkView(t, m, name+" right")
			}
		}
	}
}

func TestViewCaretShowsWholeCluster(t *testing.T) {
	m := New()
	m.SetWidth(10)
	m.SetValue("a" + family + "b")
	m.Update(keyType(tea.KeyHome))
	m.Update(keyType(tea.KeyRight))
	v := m.View()
	for _, p := range []string{"a", family, "b"} {
		if !strings.Contains(v, p) {
			t.Fatalf("view %q lost %q", v, p)
		}
	}
	m.SetMasked(true)
	m.SetValue("a" + family)
	if v := m.View(); uniseg.StringWidth(v) != 3 {
		t.Fatalf("masked view %q", v)
	}
}

func TestSetValueStripsControlsAndEmptyEdits(t *testing.T) {
	m := New()
	m.SetValue("a\nb\x00c")
	if m.Value() != "abc" {
		t.Fatalf("%q", m.Value())
	}
	if m.Update(keyType(tea.KeyLeft)) {
		t.Fatal("left reported change")
	}
	m.Update(keyType(tea.KeyBackspace))
	if m.Value() != "ac" {
		t.Fatalf("%q", m.Value())
	}
	m.Reset()
	if m.Value() != "" || m.Cursor() != 0 {
		t.Fatal("reset")
	}
	if m.Update(keyType(tea.KeyBackspace)) || m.Update(keyType(tea.KeyDelete)) {
		t.Fatal("empty edits reported change")
	}
	m.Update(keyType(tea.KeySpace))
	if m.Value() != " " {
		t.Fatalf("%q", m.Value())
	}
}

func TestHistoryRecallAndCommit(t *testing.T) {
	m := New()
	m.SetWidth(10)
	m.Update(keyRunes("draft"))
	m.SetHistory([]string{"one", "two"})
	m.Update(keyType(tea.KeyUp))
	m.Update(keyType(tea.KeyUp))
	if m.Value() != "one" {
		t.Fatalf("%q", m.Value())
	}
	m.Update(keyType(tea.KeyUp))
	if m.Value() != "one" {
		t.Fatalf("clamp: %q", m.Value())
	}
	m.Update(keyType(tea.KeyDown))
	m.Update(keyType(tea.KeyDown))
	if m.Value() != "draft" {
		t.Fatalf("draft: %q", m.Value())
	}
	m.SetValue("two")
	m.CommitHistory()
	m.SetValue("new")
	m.CommitHistory()
	m.CommitHistory()
	if h := m.History(); len(h) != 3 || h[2] != "new" {
		t.Fatalf("history %v", h)
	}
}

func TestCompleteBackwardAndEmpty(t *testing.T) {
	m := New()
	if m.Complete(nil, false) {
		t.Fatal("empty candidates completed")
	}
	c := []string{"a", "b", "c"}
	m.Complete(c, true)
	if m.Value() != "c" {
		t.Fatalf("%q", m.Value())
	}
	m.Complete(c, true)
	if m.Value() != "b" {
		t.Fatalf("%q", m.Value())
	}
}

type fakeEntry struct {
	name string
	dir  bool
}

func (e fakeEntry) Name() string               { return e.name }
func (e fakeEntry) IsDir() bool                { return e.dir }
func (e fakeEntry) Type() fs.FileMode          { return 0 }
func (e fakeEntry) Info() (fs.FileInfo, error) { return nil, errors.New("unused") }

func fakeFS(dirs map[string][]fakeEntry) func(string) ([]fs.DirEntry, error) {
	return func(d string) ([]fs.DirEntry, error) {
		es, ok := dirs[filepath.Clean(d)]
		if !ok {
			return nil, fs.ErrNotExist
		}
		out := make([]fs.DirEntry, len(es))
		for i, e := range es {
			out[i] = e
		}
		return out, nil
	}
}

func TestCompletePathInjectedReader(t *testing.T) {
	sep := string(filepath.Separator)
	root := sep + "w"
	read := fakeFS(map[string][]fakeEntry{
		root: {{"alpha.md", false}, {"beta.md", false}, {"betty.md", false}, {"notes", true}, {"café.md", false}},
	})
	cases := []struct {
		name, in, want string
		ok             bool
	}{
		{"unique", root + sep + "al", root + sep + "alpha.md", true},
		{"several first", root + sep + "be", root + sep + "beta.md", true},
		{"directory", root + sep + "no", root + sep + "notes" + sep, true},
		{"cluster name", root + sep + "caf", root + sep + "café.md", true},
		{"missing dir", sep + "nope" + sep + "x", sep + "nope" + sep + "x", false},
		{"no match", root + sep + "zzz", root + sep + "zzz", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := New()
			m.SetReadDir(read)
			m.SetValue(c.in)
			if got := m.CompletePath(); got != c.ok || m.Value() != c.want {
				t.Fatalf("got %v %q, want %v %q", got, m.Value(), c.ok, c.want)
			}
		})
	}
	m := New()
	m.SetReadDir(read)
	m.SetReadDir(nil)
	if m.readDir == nil {
		t.Fatal("nil reader not restored")
	}
}
