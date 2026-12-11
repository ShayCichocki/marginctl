package editor

import (
	"strings"
	"unicode"
)

// insertAtCluster returns s with ins spliced in at cluster index col, along with
// the cluster column immediately after the inserted text.
func insertAtCluster(s string, col int, ins string) (string, int) {
	if col < 0 {
		col = 0
	}
	off, n, lastStart := graphemeOffset(s, col)
	// New column = cluster count of prefix+ins, not col+clusters(ins): a combining
	// mark or ZWJ in ins can merge into the preceding cluster (NFD paste, a typed
	// accent), so the count must come from segmenting the junction. Only the last
	// cluster of the prefix can merge with ins (boundaries before it were decided
	// by text to their left, which is unchanged), so resegment from there rather
	// than materializing every cluster of the line. Precondition: s and ins are
	// valid UTF-8 (invalid bytes segment one-per-cluster and an ins starting with
	// a continuation byte could fuse earlier invalid clusters); callers guarantee it.
	newCol := graphemeCount(ins)
	if n > 0 {
		newCol = n - 1 + graphemeCount(s[lastStart:off]+ins)
	}
	return s[:off] + ins + s[off:], newCol
}

// deleteClusterAt returns s with the single grapheme cluster at index col removed. If col is
// out of range s is returned unchanged.
func deleteClusterAt(s string, col int) string {
	if col < 0 {
		return s
	}
	off, n, _ := graphemeOffset(s, col)
	if n != col || off >= len(s) {
		return s
	}
	return s[:off] + s[off+graphemeLen(s[off:]):]
}

// setRegister stores yanked/deleted text in the unnamed register and queues a
// best-effort mirror to the OS clipboard, which Update returns as a command.
// linewise marks a whole-line yank.
func (m *Model) setRegister(text string, linewise bool) {
	m.register = text
	m.registerLine = linewise
	m.clipMirror = text
	m.clipQueued = true
}

// effectiveRegister returns the text to paste and whether it is linewise.
// If the OS clipboard holds something we did not put there (an external copy),
// that text wins as a charwise paste; otherwise the unnamed register is used so
// linewise yy/dd behavior is preserved. Until our own last write has landed the
// clipboard can only hold older text, so it is not read at all.
func (m Model) effectiveRegister() (string, bool) {
	if m.clipboardBehindRegister() {
		return m.register, m.registerLine
	}
	if s, ok := osClipboardRead(); ok && s != "" && s != m.clipMirror {
		return sanitizeClipboard(s), false
	}
	return m.register, m.registerLine
}

// sanitizeClipboard cleans text from the OS clipboard (an external copy) before
// it enters the buffer: it normalizes CRLF/CR line endings to LF and drops other
// control characters, which would otherwise land as stray runes in the
// manuscript and desync cluster indices. Tab and newline are preserved.
func sanitizeClipboard(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// maxPasteBytes caps the text one counted paste may insert (register size
// times count). Above it the paste is refused rather than building a
// gigabyte-scale string.
const maxPasteBytes = 32 << 20

// PasteTooLargeMsg is returned (as a command from Update) when a counted paste
// is refused because it would insert more than Limit bytes. The buffer is
// unchanged.
type PasteTooLargeMsg struct {
	Bytes int // what the paste would have inserted
	Limit int
}

// paste inserts the register count times at the cursor, as one undoable
// change. after chooses p (after) vs P (before) placement. The clipboard is
// read once, however large the count.
func (m *Model) paste(after bool, count int) {
	text, linewise := m.effectiveRegister()
	if text == "" {
		return
	}
	count = max(count, 1)
	if total := len(text) * count; total > maxPasteBytes {
		m.pendingMsg = PasteTooLargeMsg{Bytes: total, Limit: maxPasteBytes}
		return
	}
	m.beginEdit(undoPush)
	defer m.endEdit()

	if linewise {
		// Register text for a linewise yank has no trailing newline; split it
		// back into its constituent lines and splice them in whole, count
		// copies one after another.
		one := strings.Split(text, "\n")
		newLines := make([]string, 0, len(one)*count)
		for i := 0; i < count; i++ {
			newLines = append(newLines, one...)
		}
		at := m.cursorRow
		if after {
			at = m.cursorRow + 1
		}
		m.spliceLines(at, at, newLines...)
		m.cursorRow = at
		m.cursorCol = firstNonBlank(m.lines[m.cursorRow])
	} else {
		col := m.cursorCol
		// p inserts after the cursor character (unless the line is empty).
		if after && graphemeCount(m.lines[m.cursorRow]) > 0 {
			col++
		}
		endRow, endCol := m.insertCharwise(m.cursorRow, col, strings.Repeat(text, count))
		// Leave the cursor on the last inserted character, vim-style.
		m.cursorRow = endRow
		if endCol > col {
			m.cursorCol = endCol - 1
		} else {
			m.cursorCol = col
		}
		if m.cursorCol > graphemeCount(m.lines[m.cursorRow]) {
			m.cursorCol = graphemeCount(m.lines[m.cursorRow])
		}
	}

	m.Mode = ModeNormal
	m.ensureCursorVisible()
}

// insertCharwise splices text (which may contain newlines) into row at cluster
// column col, without deleting anything. It returns the position immediately
// after the inserted text.
func (m *Model) insertCharwise(row, col int, text string) (endRow, endCol int) {
	r := graphemes(m.lines[row])
	if col < 0 {
		col = 0
	}
	if col > len(r) {
		col = len(r)
	}
	before := joinGraphemes(r[:col])
	after := joinGraphemes(r[col:])
	segs := strings.Split(before+text+after, "\n")

	endRow = row + len(segs) - 1
	if len(segs) == 1 {
		endCol = col + graphemeCount(text)
	} else {
		endCol = graphemeCount(segs[len(segs)-1]) - graphemeCount(after)
	}

	m.spliceLines(row, row+1, segs...)
	return endRow, endCol
}

// clampNormalCol confines the cursor to a valid Normal-mode column: on a
// non-empty line the last landing spot is the last character (len-1), never one
// past it. Applied after every Normal-mode motion and on exit from insert/visual
// so `x` at end-of-line, after `w`/`$`, or after `v$<esc>` still deletes a char.
func (m *Model) clampNormalCol() {
	if m.cursorRow < 0 || m.cursorRow >= len(m.lines) {
		return
	}
	// cursorCol is a raw-line grapheme index (what every edit uses), so bound it by
	// the raw line, not the sanitized display clusters: the two counts differ for
	// control/format characters.
	last := max(graphemeCount(m.lines[m.cursorRow])-1, 0)
	if m.cursorCol > last {
		m.cursorCol = last
	}
	if m.cursorCol < 0 {
		m.cursorCol = 0
	}
}

// splitLineAtCursor breaks the current line at the cursor into two lines,
// leaving the cursor at the start of the new line. Shared by Enter and by
// newline runes in a multi-line paste.
func (m *Model) splitLineAtCursor() {
	line := m.lines[m.cursorRow]
	off, _, _ := graphemeOffset(line, max(m.cursorCol, 0))
	before, after := line[:off], line[off:]
	m.spliceLines(m.cursorRow, m.cursorRow+1, before, after)
	m.cursorRow++
	m.cursorCol = 0
}

// ReplaceRange replaces the inclusive character range [start, end] with text,
// splicing exactly that span so characters on the boundary lines outside the
// range are preserved. Columns are grapheme-cluster indices. text may contain
// newlines.
// Unlike SetContent, this does not reset the buffer's saved state: Dirty is
// recomputed against the saved lines, so an applied LLM edit correctly reads as
// unsaved until it is written. The cursor is left at the start of the
// replacement and visual mode is cleared.
func (m *Model) ReplaceRange(start, end Position, text string) {
	m.ensureLines()

	// Record an undo point so an applied LLM edit can be reverted like any
	// other; closing the edit moves notes onto the rows their text now has.
	m.beginEdit(undoPush)
	defer m.endEdit()

	// Clamp rows into range, keeping start <= end.
	if start.Row < 0 {
		start.Row = 0
	}
	if start.Row > len(m.lines)-1 {
		start.Row = len(m.lines) - 1
	}
	if end.Row < start.Row {
		end.Row = start.Row
	}
	if end.Row > len(m.lines)-1 {
		end.Row = len(m.lines) - 1
	}

	startClusters := graphemes(m.lines[start.Row])
	endClusters := graphemes(m.lines[end.Row])

	// Clamp columns. end.Col is inclusive, so the splice point after the
	// selection is end.Col+1.
	sc := start.Col
	if sc < 0 {
		sc = 0
	}
	if sc > len(startClusters) {
		sc = len(startClusters)
	}
	ec := end.Col + 1
	if ec < 0 {
		ec = 0
	}
	if ec > len(endClusters) {
		ec = len(endClusters)
	}
	if start.Row == end.Row && ec < sc {
		ec = sc
	}

	prefix := joinGraphemes(startClusters[:sc])
	suffix := joinGraphemes(endClusters[ec:])
	spliced := strings.Split(prefix+text+suffix, "\n")

	m.spliceLines(start.Row, end.Row+1, spliced...)

	// Leave the cursor at the start of the replacement, and drop any stale
	// visual selection so it can't linger over now-shifted text.
	m.Mode = ModeNormal
	m.selectionAnchor = Position{}
	m.cursorRow = start.Row
	m.cursorCol = sc
	if m.cursorCol > graphemeCount(m.lines[m.cursorRow]) {
		m.cursorCol = graphemeCount(m.lines[m.cursorRow])
	}
	// spliceLines already bumped the revision and recomputed dirty state, and
	// the edit relocates notes, which also covers ReplaceRange calls from
	// outside Update (the app applying an accepted diff).
	m.ensureCursorVisible()
}

// clampPosition confines p to a valid location in the current buffer. The
// selection anchor is not moved when the buffer shrinks under it, so every
// consumer of a stored Position must clamp before indexing m.lines.
func (m Model) clampPosition(p Position) Position {
	if len(m.lines) == 0 {
		return Position{}
	}
	if p.Row < 0 {
		p.Row = 0
	}
	if p.Row >= len(m.lines) {
		p.Row = len(m.lines) - 1
	}
	if p.Col < 0 {
		p.Col = 0
	}
	if p.Col > graphemeCount(m.lines[p.Row]) {
		p.Col = graphemeCount(m.lines[p.Row])
	}
	return p
}
