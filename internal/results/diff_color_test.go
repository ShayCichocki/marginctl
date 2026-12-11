package results

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/ShayCichocki/marginctl/internal/command"
)

const (
	ansiRed   = "38;2;239;68;68"
	ansiGreen = "38;2;16;185;129"
)

func trueColor(t *testing.T) {
	t.Helper()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })
}

// bodyRows returns the rendered body rows (no header or footer) of a view.
func bodyRows(view string) []string {
	rows := strings.Split(view, "\n")
	return rows[1 : len(rows)-1]
}

func plain(s string) string { return resultANSI.ReplaceAllString(s, "") }

func TestSideBySideDiffColoursEachColumnByKind(t *testing.T) {
	trueColor(t)
	m := New()
	m.SetSize(100, 14)
	m.Show(command.Result{
		Type:         command.ResultDiff,
		OriginalText: "keep this line\nthe old sentence here\nkeep the last",
		ProposedText: "keep this line\nthe new sentence here\nkeep the last",
	})
	var changed, context int
	for _, row := range bodyRows(m.View()) {
		p := plain(row)
		switch {
		case strings.Contains(p, "[-old-]"):
			changed++
			if !strings.Contains(row, ansiRed) || !strings.Contains(row, ansiGreen) {
				t.Fatalf("changed row must have a red left and a green right column: %q", row)
			}
		case strings.Contains(p, "keep this line"), strings.Contains(p, "keep the last"):
			context++
			if strings.Contains(row, ansiRed) || strings.Contains(row, ansiGreen) {
				t.Fatalf("unchanged row must not be coloured as a change: %q", row)
			}
		}
	}
	if changed != 1 || context != 2 {
		t.Fatalf("changed=%d context=%d\n%s", changed, context, plain(m.View()))
	}
}

func TestSideBySideWrappedChangeKeepsColourOnEveryRow(t *testing.T) {
	trueColor(t)
	m := New()
	m.SetSize(80, 14)
	long := strings.Repeat("word ", 30)
	m.Show(command.Result{Type: command.ResultDiff, OriginalText: long + "old", ProposedText: long + "new"})
	n := 0
	for _, row := range bodyRows(m.View()) {
		if strings.Contains(plain(row), "word") {
			n++
			if !strings.Contains(row, ansiRed) || !strings.Contains(row, ansiGreen) {
				t.Fatalf("wrapped continuation lost its colour: %q", row)
			}
		}
	}
	if n < 2 {
		t.Fatalf("expected the change to wrap, got %d rows", n)
	}
}

func TestDiffContextLineStartingWithDashIsNotRed(t *testing.T) {
	trueColor(t)
	for _, width := range []int{12, 100} {
		m := New()
		m.SetSize(width, 14)
		m.Show(command.Result{
			Type:         command.ResultDiff,
			OriginalText: "alpha - dash first\n+ plus second\nchanged old",
			ProposedText: "alpha - dash first\n+ plus second\nchanged new",
		})
		for _, row := range bodyRows(m.View()) {
			p := plain(row)
			if (strings.Contains(p, "dash") || strings.Contains(p, "plus")) &&
				(strings.Contains(row, ansiRed) || strings.Contains(row, ansiGreen)) {
				t.Fatalf("width %d: context line coloured as a change: %q", width, row)
			}
		}
	}
}

func TestUnifiedDiffColoursRemovedAndAddedRows(t *testing.T) {
	trueColor(t)
	m := New()
	m.SetSize(40, 14)
	m.Show(command.Result{Type: command.ResultDiff, OriginalText: "same\nold words", ProposedText: "same\nnew words"})
	var red, green bool
	for _, row := range bodyRows(m.View()) {
		p := plain(row)
		if strings.HasPrefix(p, "- ") {
			red = strings.Contains(row, ansiRed)
		}
		if strings.HasPrefix(p, "+ ") {
			green = strings.Contains(row, ansiGreen)
		}
	}
	if !red || !green {
		t.Fatalf("red=%v green=%v\n%s", red, green, plain(m.View()))
	}
}
