package results

import "strings"

type editKind byte

const (
	equal editKind = iota
	remove
	add
)

type wordEdit struct {
	kind editKind
	text string
}

// maxLCSCells bounds the dynamic-programming table used to align two token
// sequences (4 bytes a cell, so about 16 MB). Past it the diff falls back to a
// coarser one that treats everything between the shared prefix and suffix as
// one replaced block, which is linear in time and memory.
const maxLCSCells = 4_000_000

// diffTokens aligns two token sequences and returns the edit script. Common
// leading and trailing tokens are peeled off first, so the table only covers
// the changed middle.
func diffTokens(a, b []string) []wordEdit {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	out := make([]wordEdit, 0, len(a)+len(b)-pre-suf)
	for _, t := range a[:pre] {
		out = append(out, wordEdit{equal, t})
	}
	out = append(out, diffMiddle(a[pre:len(a)-suf], b[pre:len(b)-suf])...)
	for _, t := range a[len(a)-suf:] {
		out = append(out, wordEdit{equal, t})
	}
	return out
}

func diffMiddle(a, b []string) []wordEdit {
	if len(a) == 0 || len(b) == 0 || (len(a)+1)*(len(b)+1) > maxLCSCells {
		out := make([]wordEdit, 0, len(a)+len(b))
		for _, t := range a {
			out = append(out, wordEdit{remove, t})
		}
		for _, t := range b {
			out = append(out, wordEdit{add, t})
		}
		return out
	}
	cols := len(b) + 1
	dp := make([]int32, (len(a)+1)*cols)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				dp[i*cols+j] = dp[(i+1)*cols+j+1] + 1
			case dp[(i+1)*cols+j] >= dp[i*cols+j+1]:
				dp[i*cols+j] = dp[(i+1)*cols+j]
			default:
				dp[i*cols+j] = dp[i*cols+j+1]
			}
		}
	}
	var out []wordEdit
	for i, j := 0, 0; i < len(a) || j < len(b); {
		if i < len(a) && j < len(b) && a[i] == b[j] {
			out = append(out, wordEdit{equal, a[i]})
			i++
			j++
		} else if j < len(b) && (i == len(a) || dp[i*cols+j+1] > dp[(i+1)*cols+j]) {
			out = append(out, wordEdit{add, b[j]})
			j++
		} else {
			out = append(out, wordEdit{remove, a[i]})
			i++
		}
	}
	return out
}

func wordDiff(a, b string) []wordEdit {
	return diffTokens(strings.Fields(a), strings.Fields(b))
}

// markedWords wraps each run of consecutive removed/added words in a single
// [-...-] / {+...+} marker pair, so a rewritten sentence reads as one marked
// span instead of one bracket pair per word. It works on one logical line;
// diffRows aligns multi-line text line by line first, so paragraph breaks
// survive.
func markedWords(a, b string) (string, string) {
	var old, fresh, removedRun, addedRun []string
	flush := func() {
		if len(removedRun) > 0 {
			old = append(old, "[-"+strings.Join(removedRun, " ")+"-]")
			removedRun = nil
		}
		if len(addedRun) > 0 {
			fresh = append(fresh, "{+"+strings.Join(addedRun, " ")+"+}")
			addedRun = nil
		}
	}
	for _, e := range wordDiff(a, b) {
		switch e.kind {
		case equal:
			flush()
			old = append(old, e.text)
			fresh = append(fresh, e.text)
		case remove:
			removedRun = append(removedRun, e.text)
		case add:
			addedRun = append(addedRun, e.text)
		}
	}
	flush()
	return strings.Join(old, " "), strings.Join(fresh, " ")
}

// rowKind says how a displayed diff row is coloured.
type rowKind byte

const (
	rowContext rowKind = iota
	rowRemoved
	rowAdded
	rowHeader
)

// diffRow is one aligned pair of logical lines. Context rows carry the same
// text on both sides; a removed or added line has no counterpart on the other.
type diffRow struct {
	left, right         string
	leftKind, rightKind rowKind
	hasLeft, hasRight   bool
}

// diffRows aligns the original and proposed text line by line (a real LCS, so
// an inserted line does not shift every later pairing) and marks the changed
// words in each paired replacement. Blank lines are kept as context rows.
func diffRows(a, b string) []diffRow {
	var rows []diffRow
	var removed, added []string
	flush := func() {
		n := max(len(removed), len(added))
		for i := 0; i < n; i++ {
			var r diffRow
			switch {
			case i < len(removed) && i < len(added):
				r.left, r.right = markLines(removed[i], added[i])
			case i < len(removed):
				r.left, _ = markLines(removed[i], "")
			default:
				_, r.right = markLines("", added[i])
			}
			if i < len(removed) {
				r.hasLeft, r.leftKind = true, rowRemoved
			}
			if i < len(added) {
				r.hasRight, r.rightKind = true, rowAdded
			}
			rows = append(rows, r)
		}
		removed, added = nil, nil
	}
	for _, e := range diffTokens(strings.Split(a, "\n"), strings.Split(b, "\n")) {
		switch e.kind {
		case equal:
			flush()
			rows = append(rows, diffRow{left: e.text, right: e.text, hasLeft: true, hasRight: true})
		case remove:
			removed = append(removed, e.text)
		case add:
			added = append(added, e.text)
		}
	}
	flush()
	return rows
}

// whitespaceOnlyNote is appended to both sides of a paired line whose words are
// identical but whose spacing differs.
const whitespaceOnlyNote = " [whitespace only]"

func leadingSpace(s string) string {
	return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
}

// visibleSpace makes spaces, tabs, and carriage returns visible.
func visibleSpace(s string) string {
	return strings.NewReplacer(" ", "·", "\t", "␉", "\r", "␍").Replace(s)
}

// markLines marks the word edits between two paired lines and keeps their
// indentation. When only the whitespace differs, both sides show the raw line
// with visible spaces and say so.
func markLines(a, b string) (string, string) {
	if a != b && strings.Join(strings.Fields(a), " ") == strings.Join(strings.Fields(b), " ") {
		return visibleSpace(a) + whitespaceOnlyNote, visibleSpace(b) + whitespaceOnlyNote
	}
	old, fresh := markedWords(a, b)
	if a != "" {
		old = leadingSpace(a) + old
	}
	if b != "" {
		fresh = leadingSpace(b) + fresh
	}
	return old, fresh
}
