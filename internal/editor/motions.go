package editor

import (
	"math"
	"strings"
	"unicode"
)

// charClass groups runes the way vim's word motions do: whitespace, "word"
// characters (letters/digits/underscore), and everything else as punctuation.
// A `w`/`b`/`e` motion steps between runs of the same non-space class.
type charClass int

const (
	classSpace charClass = iota
	classWord
	classPunct
)

func classOf(r rune) charClass {
	if r == ' ' || r == '\t' {
		return classSpace
	}
	if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
		return classWord
	}
	return classPunct
}

func classOfCluster(s string) charClass {
	for _, r := range s {
		return classOf(r)
	}
	return classSpace
}

// motion is the resolved target of a movement command. inclusive marks whether
// an operator range should include the target character; linewise marks a
// whole-line motion (j/k under an operator, G, gg). valid is false when the
// motion found no target. keepCol marks a cursor move that sets the desired
// display column (wantCol) for the next j/k instead of clearing it.
type motion struct {
	row       int
	col       int
	inclusive bool
	linewise  bool
	valid     bool
	keepCol   bool
	wantCol   int
}

// endOfLineCol is the desired column after `$`: later j/k land on the last
// character of each row, as in Vim.
const endOfLineCol = math.MaxInt

// desiredCol returns the display column j/k should aim for: the one remembered
// by the previous vertical move or `$`, while the cursor and text are still
// where that move left them; otherwise the cursor's own display column. The
// column is a cell offset on the wrapped row, never a source index.
func (m *Model) desiredCol() int {
	if m.wantColSet && m.wantColRevision == m.revision && m.wantColAt == (Position{Row: m.cursorRow, Col: m.cursorCol}) {
		return m.wantCol
	}
	return segmentDisplayColumn(m.cursorSegment(), m.cursorCol)
}

// takeCountExplicit returns the effective repeat count (at least 1) and
// whether one was typed, and clears the pending numeric prefix.
func (m *Model) takeCountExplicit() (int, bool) {
	c := m.count
	explicit := m.countExplicit
	m.count, m.countExplicit = 0, false
	if c < 1 {
		return 1, explicit
	}
	return c, explicit
}

func (m Model) lineClusters(row int) []string {
	if row < 0 || row >= len(m.lines) {
		return nil
	}
	return graphemes(m.lines[row])
}

// nextWordStart returns the position of the next word start (vim `w`), stepping
// across lines and treating a blank line as its own word.
func (m Model) nextWordStart(row, col int) (int, int) {
	r := m.lineClusters(row)
	if col < len(r) {
		c := classOfCluster(r[col])
		if c != classSpace {
			for col < len(r) && classOfCluster(r[col]) == c {
				col++
			}
		}
	}
	for {
		r = m.lineClusters(row)
		for col < len(r) && classOfCluster(r[col]) == classSpace {
			col++
		}
		if col < len(r) {
			return row, col
		}
		if row >= len(m.lines)-1 {
			return row, len(r)
		}
		row++
		col = 0
		if len(m.lines[row]) == 0 {
			return row, 0
		}
	}
}

// nextWordEnd returns the position of the next word end (vim `e`, inclusive).
func (m Model) nextWordEnd(row, col int) (int, int) {
	col++
	for {
		r := m.lineClusters(row)
		for col < len(r) && classOfCluster(r[col]) == classSpace {
			col++
		}
		if col >= len(r) {
			if row >= len(m.lines)-1 {
				if len(r) > 0 {
					return row, len(r) - 1
				}
				return row, 0
			}
			row++
			col = 0
			continue
		}
		c := classOfCluster(r[col])
		for col+1 < len(r) && classOfCluster(r[col+1]) == c {
			col++
		}
		return row, col
	}
}

// prevWordStart returns the position of the previous word start (vim `b`).
func (m Model) prevWordStart(row, col int) (int, int) {
	col--
	for {
		if col < 0 {
			if row == 0 {
				return 0, 0
			}
			row--
			col = len(m.lineClusters(row)) - 1
			if col < 0 {
				return row, 0 // blank line is a stop
			}
			continue
		}
		r := m.lineClusters(row)
		if col >= len(r) {
			col = len(r) - 1
			if col < 0 {
				return row, 0
			}
		}
		if classOfCluster(r[col]) == classSpace {
			col--
			continue
		}
		c := classOfCluster(r[col])
		for col-1 >= 0 && classOfCluster(r[col-1]) == c {
			col--
		}
		return row, col
	}
}

// nextParagraph returns the row of the next blank line at or after row+1, or the
// last row.
func (m Model) nextParagraph(row int) int {
	for r := row + 1; r < len(m.lines); r++ {
		if strings.TrimSpace(m.lines[r]) == "" {
			return r
		}
	}
	return len(m.lines) - 1
}

// prevParagraph returns the row of the previous blank line at or before row-1,
// or the first row.
func (m Model) prevParagraph(row int) int {
	for r := row - 1; r >= 0; r-- {
		if strings.TrimSpace(m.lines[r]) == "" {
			return r
		}
	}
	return 0
}

var bracketPairs = map[rune]struct {
	match   rune
	forward bool
}{
	'(': {')', true},
	'[': {']', true},
	'{': {'}', true},
	')': {'(', false},
	']': {'[', false},
	'}': {'{', false},
}

// matchBracket implements `%`: from the first bracket at or after the cursor on
// the current line, find its matching partner (scanning across lines) honoring
// nesting. ok is false when there is no bracket to match.
func (m Model) matchBracket(row, col int) (int, int, bool) {
	r := m.lineClusters(row)
	// Find the first bracket at or after the cursor on this line.
	start := col
	for start < len(r) {
		if _, isBracket := bracketPairs[firstRune(r[start])]; isBracket {
			break
		}
		start++
	}
	if start >= len(r) {
		return 0, 0, false
	}

	open := firstRune(r[start])
	info := bracketPairs[open]
	depth := 0
	cr, cc := row, start
	for {
		rr := m.lineClusters(cr)
		switch firstRune(rr[cc]) {
		case open:
			depth++
		case info.match:
			depth--
			if depth == 0 {
				return cr, cc, true
			}
		}
		if info.forward {
			cc++
			for cc >= len(rr) {
				cr++
				if cr >= len(m.lines) {
					return 0, 0, false
				}
				rr = m.lineClusters(cr)
				cc = 0 // an empty line leaves cc >= len(rr), so keep advancing
			}
		} else {
			cc--
			for cc < 0 {
				cr--
				if cr < 0 {
					return 0, 0, false
				}
				rr = m.lineClusters(cr)
				cc = len(rr) - 1
			}
		}
	}
}

// motionArgs is what a motion needs besides the model: the repeat count (at
// least 1), whether the user typed one, and whether an operator is waiting for
// a range rather than the cursor moving.
type motionArgs struct {
	count    int
	explicit bool
	operator bool
}

type motionFunc func(m *Model, a motionArgs) motion

// motionTable is the one definition of every cursor motion. Normal mode moves
// the cursor to the target, Visual mode extends the selection to it (the
// anchor stays put), and d/c/y act on the range from the cursor to it, using
// the inclusive and linewise flags. A motion typed after a `g` prefix is stored
// under its two-key name ("gg", "g0", "g$"). Adding a motion here makes it work
// in all three places; Normal and Visual mode then confine the cursor to a real
// character.
//
// Text objects (iw, ap, ...) would be a second table of the same shape, keyed
// by the two-key sequence and returning a start as well as an end, consulted
// only while an operator is pending and in Visual mode.
var motionTable = map[string]motionFunc{
	"h": motionLeft, "left": motionLeft,
	"l": motionRight, "right": motionRight,
	"j": motionDown, "down": motionDown,
	"k": motionUp, "up": motionUp,
	"w":  motionWordStart,
	"b":  motionWordBack,
	"e":  motionWordEnd,
	"0":  motionLineStart,
	"$":  motionLineEnd,
	"g0": motionScreenLineStart,
	"g$": motionScreenLineEnd,
	"{":  motionParagraphBack,
	"}":  motionParagraphForward,
	"%":  motionMatchBracket,
	"G":  motionGotoLine(false),
	"gg": motionGotoLine(true),

	"ctrl+f": motionScroll(func(m *Model) int { return m.pageLines() }),
	"ctrl+b": motionScroll(func(m *Model) int { return -m.pageLines() }),
	"ctrl+d": motionScroll(func(m *Model) int { return m.halfPageLines() }),
	"ctrl+u": motionScroll(func(m *Model) int { return -m.halfPageLines() }),
}

// takeGPrefix combines a pending `g` with key. It returns the two-key motion
// name ("gg", "g0", "g$") when key completes one; otherwise the `g` is dropped
// and key is returned unchanged, with cancelled set so the caller can abandon
// whatever the `g` was part of.
func (m *Model) takeGPrefix(key string) (name string, cancelled bool) {
	if !m.pendingG {
		return key, false
	}
	m.pendingG = false
	if _, ok := motionTable["g"+key]; ok {
		return "g" + key, false
	}
	return key, true
}

// takeCountDigit adds key to the count prefix when it is a digit. `0` is the
// line-start motion unless a count is already building.
func (m *Model) takeCountDigit(key string) bool {
	if len(key) != 1 || key[0] < '0' || key[0] > '9' || (key == "0" && m.count == 0) {
		return false
	}
	m.count = min(m.count*10+int(key[0]-'0'), 100000)
	m.countExplicit = true
	return true
}

// resolveMotion evaluates the motion named key from the cursor. ok is false
// when key is not a motion.
func (m *Model) resolveMotion(key string, a motionArgs) (motion, bool) {
	f, ok := motionTable[key]
	if !ok {
		return motion{}, false
	}
	a.count = max(a.count, 1)
	return f(m, a), true
}

// moveByMotion moves the cursor for a motion key in Normal or Visual mode,
// consuming the count. It reports whether key was a motion.
func (m *Model) moveByMotion(key string) bool {
	if _, ok := motionTable[key]; !ok {
		return false
	}
	count, explicit := m.takeCountExplicit()
	mo, _ := m.resolveMotion(key, motionArgs{count: count, explicit: explicit})
	if mo.valid {
		m.cursorRow, m.cursorCol = mo.row, mo.col
	}
	m.clampNormalCol()
	// j, k, the page scrolls and $ remember a display column for the next
	// vertical move; any other motion forgets it.
	m.wantColSet = mo.valid && mo.keepCol
	if m.wantColSet {
		m.wantCol, m.wantColRevision = mo.wantCol, m.revision
		m.wantColAt = Position{Row: m.cursorRow, Col: m.cursorCol}
	}
	return true
}

// motionLeft fails at the start of a line, as in Vim, so `ch` there does not
// start Insert mode.
func motionLeft(m *Model, a motionArgs) motion {
	if m.cursorCol <= 0 {
		return motion{}
	}
	return motion{row: m.cursorRow, col: max(m.cursorCol-a.count, 0), valid: true}
}

// motionRight may target one past the last character so that `dl` and `x` on
// the last character include it; a cursor move is confined afterwards.
func motionRight(m *Model, a motionArgs) motion {
	col := min(m.cursorCol+a.count, graphemeCount(m.lines[m.cursorRow]))
	return motion{row: m.cursorRow, col: col, valid: true}
}

// motionDown and motionUp move the cursor by display lines, so they follow soft
// wrap, but an operator acts on whole logical lines (dj deletes two lines).
func motionDown(m *Model, a motionArgs) motion { return m.verticalMotion(a, a.count) }
func motionUp(m *Model, a motionArgs) motion   { return m.verticalMotion(a, -a.count) }

func (m *Model) verticalMotion(a motionArgs, n int) motion {
	if a.operator {
		row := min(max(m.cursorRow+n, 0), len(m.lines)-1)
		return motion{row: row, col: m.cursorCol, linewise: true, valid: true}
	}
	want := m.desiredCol()
	row, col := m.displayLinesAway(m.cursorRow, m.cursorCol, n, want)
	return motion{row: row, col: col, valid: true, keepCol: true, wantCol: want}
}

func motionWordStart(m *Model, a motionArgs) motion {
	row, col := m.cursorRow, m.cursorCol
	for i := 0; i < a.count; i++ {
		row, col = m.nextWordStart(row, col)
	}
	return motion{row: row, col: col, valid: true}
}

// motionWordBack fails at the start of the buffer, as in Vim, so `cb` there
// does not start Insert mode.
func motionWordBack(m *Model, a motionArgs) motion {
	row, col := m.cursorRow, m.cursorCol
	if row == 0 && col <= 0 {
		return motion{}
	}
	for i := 0; i < a.count; i++ {
		row, col = m.prevWordStart(row, col)
	}
	return motion{row: row, col: col, valid: true}
}

func motionWordEnd(m *Model, a motionArgs) motion {
	row, col := m.cursorRow, m.cursorCol
	for i := 0; i < a.count; i++ {
		row, col = m.nextWordEnd(row, col)
	}
	return motion{row: row, col: col, inclusive: true, valid: true}
}

func motionLineStart(m *Model, _ motionArgs) motion {
	return motion{row: m.cursorRow, col: 0, valid: true}
}

// motionLineEnd is `$`: the last character of the logical line, count-1 lines
// down.
func motionLineEnd(m *Model, a motionArgs) motion {
	row := min(m.cursorRow+a.count-1, len(m.lines)-1)
	last := max(graphemeCount(m.lines[row])-1, 0)
	return motion{row: row, col: last, inclusive: true, valid: true, keepCol: true, wantCol: endOfLineCol}
}

// motionScreenLineStart and motionScreenLineEnd are g0 and g$: the first and
// last character of the wrapped row on screen. They read the segment's source
// range, never its rendered text.
func motionScreenLineStart(m *Model, _ motionArgs) motion {
	seg := m.cursorSegment()
	return motion{row: m.cursorRow, col: seg.startCol, valid: true}
}

func motionScreenLineEnd(m *Model, _ motionArgs) motion {
	seg := m.cursorSegment()
	end := seg.endCol - seg.consumedWhitespace
	return motion{row: m.cursorRow, col: max(end-1, seg.startCol), inclusive: true, valid: true}
}

// cursorSegment returns the display line (wrap segment) holding the cursor.
func (m *Model) cursorSegment() displayLine {
	displayLines := m.buildDisplayLines()
	return displayLines[m.findCursorDisplayLine(displayLines)]
}

func motionParagraphBack(m *Model, a motionArgs) motion {
	row := m.cursorRow
	for i := 0; i < a.count; i++ {
		row = m.prevParagraph(row)
	}
	return motion{row: row, col: 0, valid: true}
}

func motionParagraphForward(m *Model, a motionArgs) motion {
	row := m.cursorRow
	for i := 0; i < a.count; i++ {
		row = m.nextParagraph(row)
	}
	return motion{row: row, col: 0, valid: true}
}

func motionMatchBracket(m *Model, _ motionArgs) motion {
	if tr, tc, ok := m.matchBracket(m.cursorRow, m.cursorCol); ok {
		return motion{row: tr, col: tc, inclusive: true, valid: true}
	}
	return motion{}
}

// motionGotoLine is G (top false) and gg (top true): line N when a count was
// typed, otherwise the last or the first line, landing on the first non-blank
// character.
func motionGotoLine(top bool) motionFunc {
	return func(m *Model, a motionArgs) motion {
		row := len(m.lines) - 1
		if top {
			row = 0
		}
		if a.explicit {
			row = a.count - 1 // a count means "go to line N" (1-based)
		}
		row = min(max(row, 0), len(m.lines)-1)
		return motion{row: row, col: firstNonBlank(m.lines[row]), linewise: true, valid: true}
	}
}

// motionScroll moves the cursor a page or half page of display lines, and the
// viewport follows the cursor. It ignores the count and is not an operator
// range.
func motionScroll(lines func(*Model) int) motionFunc {
	return func(m *Model, a motionArgs) motion {
		if a.operator {
			return motion{}
		}
		want := m.desiredCol()
		row, col := m.displayLinesAway(m.cursorRow, m.cursorCol, lines(m), want)
		return motion{row: row, col: col, valid: true, keepCol: true, wantCol: want}
	}
}
