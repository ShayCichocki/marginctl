package theme

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/rivo/uniseg"
)

var widthCorpus = []string{
	"plain ascii text that goes on for a while",
	"averyveryverylongunbrokenwordwithnospacesatallanywhere",
	"日本語のテキストを折り返す テスト 漢字かな",
	"family 👨‍👩‍👧‍👦 together 👩‍👩‍👦 at home",
	"emoji 🇵🇱 flags 🇯🇵🇺🇸🇩🇪 here",
	"skin 👍🏽 tones 🧑🏿‍🚀 mixed",
	"combining é marks à́ and ñ",
	"vs ❤️ heart ☺️ smile ✔️ check",
	"tab\tseparated\tcolumns here",
	"spaces   runs    of   spaces",
	" ́ odd space with combining mark",
	"🇵🇱🇵🇱🇵🇱🇵🇱🇵🇱🇵🇱",
	"",
}

// widest returns the width of the widest single grapheme cluster in s, the
// least a line holding it can measure.
func widest(s string) int {
	m := 0
	state := -1
	for rest := s; rest != ""; {
		var w int
		_, rest, w, state = uniseg.FirstGraphemeClusterInString(rest, state)
		m = max(m, w)
	}
	return m
}

func TestWrapAndTruncateNeverExceedWidthAsLipglossMeasures(t *testing.T) {
	for _, s := range widthCorpus {
		for width := 1; width <= 40; width++ {
			// A cluster wider than the width has to stand alone on its line.
			limit := max(width, widest(s))

			lines := Wrap(s, width)
			for _, l := range lines {
				if w := lipgloss.Width(l); w > limit {
					t.Errorf("Wrap(%q, %d) line %q is %d cells", s, width, l, w)
				}
			}
			if got := strings.Join(lines, ""); got != s {
				t.Errorf("Wrap(%q, %d) lost text: joined %q", s, width, got)
			}

			if got := Truncate(s, width); lipgloss.Width(got) > width {
				t.Errorf("Truncate(%q, %d) = %q is %d cells", s, width, got, lipgloss.Width(got))
			}
		}
	}
}

func TestWrapKeepsFlagLineWithinTenCells(t *testing.T) {
	for _, l := range Wrap("emoji 🇵🇱 flags", 10) {
		if w := lipgloss.Width(l); w > 10 {
			t.Fatalf("line %q is %d cells", l, w)
		}
	}
}
