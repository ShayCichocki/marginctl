package editor

import (
	"math/rand"
	"strings"
	"testing"
)

// refMatchBracket is an independent `%` reference over grapheme slices.
func refMatchBracket(lines []string, row, col int) (int, int, bool) {
	type pos struct{ r, c int }
	var flat []pos
	var syms []string
	for r, l := range lines {
		for c, g := range graphemes(l) {
			flat = append(flat, pos{r, c})
			syms = append(syms, g)
		}
	}
	idx := -1
	for i, p := range flat {
		if p.r == row && p.c >= col {
			if _, ok := bracketPairs[firstRune(syms[i])]; ok {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		return 0, 0, false
	}
	open := firstRune(syms[idx])
	info := bracketPairs[open]
	step := -1
	if info.forward {
		step = 1
	}
	depth := 0
	for i := idx; i >= 0 && i < len(flat); i += step {
		switch firstRune(syms[i]) {
		case open:
			depth++
		case info.match:
			depth--
			if depth == 0 {
				return flat[i].r, flat[i].c, true
			}
		}
	}
	return 0, 0, false
}

func TestMatchBracketForwardAcrossEmptyLineDoesNotPanic(t *testing.T) {
	// Minimized crash: "(" followed by an empty line before its partner.
	m := New()
	m.SetSize(40, 10)
	m.SetContent("(\n\n)")
	m = press(m, "%")
	if m.cursorRow != 2 || m.cursorCol != 0 {
		t.Fatalf("%% from '(' = (%d,%d), want (2,0)", m.cursorRow, m.cursorCol)
	}
	m = press(m, "%")
	if m.cursorRow != 0 || m.cursorCol != 0 {
		t.Fatalf("%% back from ')' = (%d,%d), want (0,0)", m.cursorRow, m.cursorCol)
	}
	// Trailing empty lines and no partner: must report no match, not panic.
	m.SetContent("(\n\n\n")
	_ = press(m, "%")
}

func TestMatchBracketMatchesReference(t *testing.T) {
	pieces := []string{"(", ")", "[", "]", "{", "}", "a", " ", "e\u0301", "(\u0301", "\U0001f468\u200d\U0001f469", "世", ""}
	r := rand.New(rand.NewSource(7))
	iters := 20000
	if testing.Short() {
		iters = 4000
	}
	for i := 0; i < iters; i++ {
		nl := 1 + r.Intn(5)
		lines := make([]string, nl)
		for j := range lines {
			var b strings.Builder
			for k := r.Intn(6); k > 0; k-- {
				b.WriteString(pieces[r.Intn(len(pieces))])
			}
			lines[j] = b.String()
		}
		m := New()
		m.SetSize(40, 10)
		m.SetContent(strings.Join(lines, "\n"))
		row := r.Intn(nl)
		col := r.Intn(len(graphemes(lines[row])) + 2)
		gr, gc, gok := m.matchBracket(row, col)
		wr, wc, wok := refMatchBracket(lines, row, col)
		if gok != wok || (gok && (gr != wr || gc != wc)) {
			t.Fatalf("matchBracket(%q,%d,%d) = (%d,%d,%v), want (%d,%d,%v)", lines, row, col, gr, gc, gok, wr, wc, wok)
		}
	}
}
