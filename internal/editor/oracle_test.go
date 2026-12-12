package editor

// Test-only oracle: verbatim copies of the pre-optimization implementations
// (commit 149951f) of the cluster, edit and wrap helpers. The differential tests
// in incremental_render_test.go compare the production fast paths against these.

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/rivo/uniseg"

	"github.com/ShayCichocki/marginctl/internal/theme"
)

func oracleGraphemes(s string) []string {
	g := uniseg.NewGraphemes(s)
	var out []string
	for g.Next() {
		out = append(out, g.Str())
	}
	return out
}

func sanitizedForTest(s string) string { return theme.Sanitize(s) }

func oracleJoin(g []string) string { return strings.Join(g, "") }

func oracleRuneLen(s string) int { return len(oracleGraphemes(s)) }

func oracleInsertRunes(s string, col int, ins string) (string, int) {
	r := oracleGraphemes(s)
	if col < 0 {
		col = 0
	}
	if col > len(r) {
		col = len(r)
	}
	prefix := oracleJoin(r[:col])
	return prefix + ins + oracleJoin(r[col:]), oracleRuneLen(prefix + ins)
}

func oracleDeleteRuneAt(s string, col int) string {
	r := oracleGraphemes(s)
	if col < 0 || col >= len(r) {
		return s
	}
	return oracleJoin(append(r[:col], r[col+1:]...))
}

// oracleSplit mirrors the string work of splitLineAtCursor.
func oracleSplit(s string, col int) (before, after string) {
	r := oracleGraphemes(s)
	if col < 0 {
		col = 0
	}
	if col > len(r) {
		col = len(r)
	}
	return oracleJoin(r[:col]), oracleJoin(r[col:])
}

func oracleClusterIsSpace(s string) bool {
	for _, r := range s {
		return unicode.IsSpace(r)
	}
	return false
}

func oracleClusterDisplayWidth(s string, column int) int {
	if s == "\t" {
		return 4 - column%4
	}
	return uniseg.StringWidth(s)
}

func oracleWrapClusters(runes []string, width int) []displayLine {
	if width < 1 {
		width = wrapWidth
	}
	if len(runes) == 0 {
		return []displayLine{{text: "", clusters: runes}}
	}
	var result []displayLine
	start := 0
	for start < len(runes) {
		w := 0
		end := start
		lastSpace := -1
		for end < len(runes) {
			rw := oracleClusterDisplayWidth(runes[end], w)
			if w+rw > width && end > start {
				break
			}
			if runes[end] == " " {
				lastSpace = end
			}
			w += rw
			end++
		}

		if end >= len(runes) {
			result = append(result, displayLine{startCol: start, endCol: end, text: oracleJoin(runes[start:end]), displayWidth: w, clusters: runes[start:end]})
			break
		}

		breakAt := end
		consumeSpace := false
		if lastSpace > start {
			breakAt = lastSpace
			consumeSpace = true
		} else if end < len(runes) && oracleClusterIsSpace(runes[end]) {
			breakAt = end
			consumeSpace = true
		}
		shownWidth := 0
		for _, r := range runes[start:breakAt] {
			shownWidth += oracleClusterDisplayWidth(r, shownWidth)
		}
		seg := displayLine{startCol: start, endCol: breakAt, text: oracleJoin(runes[start:breakAt]), displayWidth: shownWidth, clusters: runes[start:breakAt]}
		start = breakAt
		if consumeSpace && start < len(runes) && oracleClusterIsSpace(runes[start]) {
			start++
			seg.endCol = start
			seg.consumedWhitespace = 1
		}
		result = append(result, seg)
	}

	if len(result) == 0 {
		result = append(result, displayLine{text: "", clusters: runes})
	}

	return result
}

// oracleBuildDisplayLines rebuilds every display line from scratch, exactly as
// the old revision-keyed buildDisplayLines did on a cache miss.
func oracleBuildDisplayLines(lines []string, width int) ([]displayLine, []displayRange) {
	var display []displayLine
	ranges := make([]displayRange, len(lines))
	for logRow := range lines {
		ranges[logRow].start = len(display)
		// Display cluster i is raw cluster i, sanitized on its own, so raw and
		// display columns share one index space. (The pre-split oracle
		// segmented theme.Sanitize(line), whose cluster count could differ
		// from the raw line's and made the cursor/selection cells drift.)
		runes := oracleGraphemes(lines[logRow])
		for i := range runes {
			runes[i] = theme.Sanitize(runes[i])
		}
		if len(runes) == 0 {
			display = append(display, displayLine{logicalRow: logRow})
			ranges[logRow].end = len(display)
			continue
		}
		for _, seg := range oracleWrapClusters(runes, width) {
			display = append(display, displayLine{
				logicalRow: logRow,
				startCol:   seg.startCol, endCol: seg.endCol, text: seg.text,
				displayWidth: seg.displayWidth, consumedWhitespace: seg.consumedWhitespace,
				clusters: seg.clusters,
			})
		}
		ranges[logRow].end = len(display)
	}
	return display, ranges
}

// TestCachedNormalEditsMatchCacheFreeTwin runs the same randomized normal-mode
// edits and ReplaceRange calls on a model with warm caches and on a twin whose
// derived caches are dropped before every operation (a from-scratch rebuild).
func TestCachedNormalEditsMatchCacheFreeTwin(t *testing.T) {
	// Hermetic: the twins must not see each other's writes through the OS clipboard.
	prevW, prevR := osClipboardWrite, osClipboardRead
	osClipboardWrite = func(string) error { return nil }
	osClipboardRead = func() (string, bool) { return "", false }
	t.Cleanup(func() { osClipboardWrite, osClipboardRead = prevW, prevR })
	ops := []string{"x", "dd", "p", "P", "J", "rz", "r\u0301", "3x", "2dd", "yy", "u", "D", "~", "dw", "%", "o", "O"}
	sessions := 40
	if testing.Short() {
		sessions = 8
	}
	for seed := int64(1); seed <= int64(sessions); seed++ {
		r := rand.New(rand.NewSource(seed))
		doc := randDoc(r, 1+r.Intn(12)) + "\n(a\n\n)\n"
		warm, cold := New(), New()
		w, h := 9+r.Intn(30), 5+r.Intn(6)
		for _, m := range []*Model{&warm, &cold} {
			m.SetContent(doc)
			m.SetSize(w, h)
		}
		for step := 0; step < 80; step++ {
			cold.rowCache, cold.displayCache, cold.displayRowRanges = nil, nil, nil
			cold.renderLines, cold.viewCacheValid, cold.searchCache = nil, false, nil
			ctx := fmt.Sprintf("seed=%d step=%d", seed, step)
			if r.Intn(5) == 0 {
				rows := len(warm.lines)
				s := Position{Row: r.Intn(rows), Col: r.Intn(5)}
				e := Position{Row: min(rows-1, s.Row+r.Intn(3)), Col: r.Intn(8)}
				if e.Row == s.Row && e.Col < s.Col {
					e.Col = s.Col
				}
				text := randText(r, 3) + "\n" + randText(r, 2)
				warm.ReplaceRange(s, e, text)
				cold.ReplaceRange(s, e, text)
				ctx += " ReplaceRange"
			} else {
				op := ops[r.Intn(len(ops))]
				if warm.Mode != ModeNormal {
					warm = press(warm, "esc")
					cold = press(cold, "esc")
				}
				for _, mp := range []*Model{&warm, &cold} {
					*mp, _ = mp.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(op)})
				}
				ctx += " " + op
			}
			if !reflect.DeepEqual(warm.lines, cold.lines) || warm.cursorRow != cold.cursorRow || warm.cursorCol != cold.cursorCol {
				t.Fatalf("%s: warm lines=%q cur=(%d,%d), cold lines=%q cur=(%d,%d)", ctx,
					warm.lines, warm.cursorRow, warm.cursorCol, cold.lines, cold.cursorRow, cold.cursorCol)
			}
			assertDisplayMatchesOracle(t, &warm, ctx)
			if got, want := warm.View(), freshView(cold); got != want {
				t.Fatalf("%s: View differs\n got: %q\nwant: %q", ctx, got, want)
			}
		}
	}
}
