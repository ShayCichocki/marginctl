package editor

import (
	"strings"
	"testing"
)

// longParagraphs are 5 KB-class lines: the size of a real prose paragraph,
// where a per-call cluster slice costs tens of kilobytes.
func longParagraphs() map[string]string {
	ascii := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 120)
	mixed := strings.Repeat("The quick brown fox jumps over the lazy dog. café ", 100)
	return map[string]string{"ascii": ascii, "mixed": mixed}
}

func TestGraphemeCountMatchesGraphemesWithoutAllocating(t *testing.T) {
	for _, s := range []string{"", "plain ascii", "a\tb\x01c", "éx", "👨‍👩‍👧 family", "line\r\nbreak", "日本語\t語", longParagraphs()["ascii"], longParagraphs()["mixed"]} {
		if got, want := graphemeCount(s), len(graphemes(s)); got != want {
			t.Errorf("graphemeCount(%.40q) = %d, want %d", s, got, want)
		}
		if a := testing.AllocsPerRun(10, func() { _ = graphemeCount(s) }); a != 0 {
			t.Errorf("graphemeCount(%.40q) allocates %v", s, a)
		}
	}
}

func TestRowEntryRawLenCountsRawGraphemes(t *testing.T) {
	m := New()
	m.SetContent("a\tb́\x01c\n")
	if got, want := m.rowEntry(0).rawLen, len(graphemes(m.lines[0])); got != want {
		t.Fatalf("rawLen = %d, want %d", got, want)
	}
}

// TestCursorClampOnLongLineDoesNotAllocate pins that clamping the cursor on a
// long paragraph counts clusters without building a slice of them: Down and
// every Normal-mode edit clamp once per key.
func TestCursorClampOnLongLineDoesNotAllocate(t *testing.T) {
	for name, line := range longParagraphs() {
		t.Run(name, func(t *testing.T) {
			m := New()
			m.SetContent(line)
			m.cursorCol = graphemeCount(line)
			if a := testing.AllocsPerRun(50, m.clampNormalCol); a != 0 {
				t.Errorf("clampNormalCol allocates %v per call", a)
			}
			if got, want := m.cursorCol, graphemeCount(line)-1; got != want {
				t.Errorf("clampNormalCol left cursorCol = %d, want %d", got, want)
			}
			if a := testing.AllocsPerRun(50, func() { _ = m.clampPosition(Position{Row: 0, Col: 1 << 20}) }); a != 0 {
				t.Errorf("clampPosition allocates %v per call", a)
			}
			if got, want := m.clampPosition(Position{Row: 0, Col: 1 << 20}), (Position{Row: 0, Col: graphemeCount(line)}); got != want {
				t.Errorf("clampPosition = %+v, want %+v", got, want)
			}
		})
	}
}
