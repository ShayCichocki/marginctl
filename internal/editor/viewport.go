package editor

func (m *Model) ensureCursorVisible() {
	// With no known height yet (before the first WindowSizeMsg) there's no
	// viewport to fit the cursor into; computing an offset here would scroll past
	// the content. Leave viewOffset alone until SetSize re-runs this.
	if m.height <= 0 {
		return
	}

	displayLines := m.buildDisplayLines()
	cursorDisplayLine := m.findCursorDisplayLine(displayLines)

	if cursorDisplayLine < m.viewOffset {
		m.viewOffset = cursorDisplayLine
	}
	if cursorDisplayLine >= m.viewOffset+m.height {
		m.viewOffset = cursorDisplayLine - m.height + 1
	}
	maxOffset := max(0, len(displayLines)-m.height)
	if m.viewOffset > maxOffset {
		m.viewOffset = maxOffset
	}
	if m.viewOffset < 0 {
		m.viewOffset = 0
	}
}

// pageLines is the number of display lines a full-page scroll (Ctrl+F/Ctrl+B)
// advances by; one line of overlap is kept for context, vim-style. A floor of 1
// keeps scrolling sane on tiny or not-yet-sized viewports.
func (m *Model) pageLines() int {
	if m.height < 2 {
		return 1
	}
	return m.height - 1
}

// halfPageLines is the scroll distance for Ctrl+D/Ctrl+U.
func (m *Model) halfPageLines() int {
	if h := m.height / 2; h > 0 {
		return h
	}
	return 1
}

// displayLinesAway returns the position n display lines below (n > 0) or
// above (n < 0) row/col, stopping at the first or last display line. It lands
// on the source column whose cell holds display column want on the target
// row, or that row's end when the row is shorter; want < 0 means the starting
// position's own display column. Segment columns are raw grapheme indices (the
// row cache sanitizes each raw cluster on its own), so no coordinate
// translation is needed. j, k and the page scrolls (Ctrl+F/B/D/U) are built on
// it.
func (m *Model) displayLinesAway(row, col, n, want int) (int, int) {
	delta := 1
	if n < 0 {
		delta, n = -1, -n
	}
	displayLines := m.buildDisplayLines()
	cur := m.findDisplayLine(displayLines, row, col)
	if want < 0 {
		want = segmentDisplayColumn(displayLines[cur], col)
	}
	for ; n > 0; n-- {
		target := cur + delta
		if target < 0 || target >= len(displayLines) {
			break
		}
		cur = target
		seg := displayLines[target]
		c := segmentSourceColumn(seg, want)
		// A hard-wrapped segment with no consumed separator ends where the next
		// one starts; that column belongs to the next display line, so stay on
		// this one.
		if r := m.displayRowRanges[seg.logicalRow]; target < r.end-1 && c >= seg.endCol && c > seg.startCol {
			c = seg.endCol - 1
		}
		row = seg.logicalRow
		col = min(c, m.rowEntry(row).rawLen) // cheap safety; always true
	}
	return row, col
}

// moveDownDisplayLine and moveUpDisplayLine move the cursor one display line;
// Insert mode's arrow keys use them.
func (m *Model) moveDownDisplayLine() {
	m.cursorRow, m.cursorCol = m.displayLinesAway(m.cursorRow, m.cursorCol, 1, -1)
}

func (m *Model) moveUpDisplayLine() {
	m.cursorRow, m.cursorCol = m.displayLinesAway(m.cursorRow, m.cursorCol, -1, -1)
}
