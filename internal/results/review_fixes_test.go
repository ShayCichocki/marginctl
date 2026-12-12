package results

import (
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
)

func TestEarlierRevisionNoteDoesNotShiftDiffColours(t *testing.T) {
	trueColor(t)
	m := New()
	m.SetSize(60, 16)
	m.Show(command.Result{Type: command.ResultDiff, OriginalText: "same\nold words", ProposedText: "same\nnew words"})
	m.MarkEarlierRevision()
	var sawRemoved, sawAdded bool
	for _, row := range bodyRows(m.View()) {
		p := plain(row)
		switch {
		case strings.HasPrefix(p, "- "):
			sawRemoved = true
			if !strings.Contains(row, ansiRed) {
				t.Fatalf("removed row lost its colour: %q", row)
			}
		case strings.HasPrefix(p, "+ "):
			sawAdded = true
			if !strings.Contains(row, ansiGreen) {
				t.Fatalf("added row lost its colour: %q", row)
			}
		case strings.Contains(p, "Note:") || strings.Contains(p, "reflects"):
			if strings.Contains(row, ansiRed) || strings.Contains(row, ansiGreen) {
				t.Fatalf("note painted as a change: %q", row)
			}
		}
	}
	if !sawRemoved || !sawAdded {
		t.Fatalf("diff rows not visible:\n%s", plain(m.View()))
	}
}

func TestDiffLinesAndMetaStayInLockstep(t *testing.T) {
	m := New()
	check := func(step string) {
		t.Helper()
		if len(m.lines) != len(m.meta) {
			t.Fatalf("%s: lines=%d meta=%d", step, len(m.lines), len(m.meta))
		}
	}
	res := command.Result{Type: command.ResultDiff, OriginalText: "same\nold words here", ProposedText: "same\nnew words here\nextra"}
	m.SetSize(60, 12)
	m.ShowAction(res, 1, command.Operation{})
	check("show")
	for _, w := range []int{10, 40, 71, 72, 120, 30} {
		m.SetSize(w, 12)
		check("resize")
	}
	m.MarkEarlierRevision()
	check("earlier")
	for _, w := range []int{20, 100} {
		m.SetSize(w, 12)
		check("resize after earlier")
	}
	m.MarkStale()
	check("stale")
	m.Hide()
	if len(m.lines) != len(m.meta) {
		t.Fatal("hide")
	}
	m.ShowAction(res, 2, command.Operation{RequestID: 3})
	check("reshow")
}

func TestWhitespaceOnlyChangesAreVisible(t *testing.T) {
	for _, tc := range []struct{ name, a, b, wantOld, wantNew string }{
		{"indent", "    indented code", "  indented code", "····indented", "··indented"},
		{"crlf", "a\r\nb", "a\nb", "a␍", "a "},
		{"spaces", "a  b", "a b", "a··b", "a·b"},
		{"tab", "\tx", "  x", "␉x", "··x"},
	} {
		for _, width := range []int{40, 100} {
			m := New()
			m.SetSize(width, 12)
			m.Show(command.Result{Type: command.ResultDiff, OriginalText: tc.a, ProposedText: tc.b})
			v := plain(m.View())
			if !strings.Contains(v, tc.wantOld) || !strings.Contains(v, tc.wantNew) || !strings.Contains(v, "whitespace only") {
				t.Fatalf("%s width %d: whitespace change not shown:\n%s", tc.name, width, v)
			}
		}
	}
}

func TestChangedRowsKeepIndentation(t *testing.T) {
	m := New()
	m.SetSize(40, 12)
	m.Show(command.Result{Type: command.ResultDiff, OriginalText: "    old code", ProposedText: "    new code"})
	v := plain(m.View())
	if !strings.Contains(v, "-     [-old-] code") || !strings.Contains(v, "+     {+new+} code") {
		t.Fatalf("indentation lost:\n%s", v)
	}
}

func TestViewNeverExceedsHeight(t *testing.T) {
	for _, res := range []command.Result{
		{Type: command.ResultText, Content: "a\nb\nc"},
		{Type: command.ResultDiff, OriginalText: "a", ProposedText: "b"},
	} {
		for h := 0; h <= 4; h++ {
			m := New()
			m.SetSize(30, h)
			m.Show(res)
			v := m.View()
			rows := 0
			if v != "" {
				rows = strings.Count(v, "\n") + 1
			}
			if rows > h {
				t.Fatalf("height %d rendered %d rows:\n%q", h, rows, v)
			}
		}
	}
}
