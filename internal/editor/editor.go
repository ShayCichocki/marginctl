package editor

import (
	"strconv"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/ShayCichocki/marginctl/internal/theme"
)

// wrapWidth is the fallback wrap column count used before the editor has been
// given a real size (SetSize). Once sized, wrapping uses the actual pane width.
const wrapWidth = 100

// minGutterWidth is the line-number column's floor (3 digits + a trailing
// space). It widens past this once the buffer reaches ≥1000 lines so 4+ digit
// numbers don't misalign the continuation-line gutter.
const minGutterWidth = 4

// gutterWidth returns the current line-number column width: enough digits for
// the highest line number, plus a trailing space, floored at minGutterWidth.
func (m Model) gutterWidth() int {
	w := len(strconv.Itoa(len(m.lines))) + 1
	if w < minGutterWidth {
		return minGutterWidth
	}
	return w
}

type Mode int

const (
	ModeNormal Mode = iota
	ModeInsert
	ModeVisual
)

func (m Mode) String() string {
	switch m {
	case ModeInsert:
		return "INSERT"
	case ModeVisual:
		return "VISUAL"
	default:
		return ""
	}
}

// Position is a buffer location. Col is a grapheme-cluster index into the
// logical line (not a byte or rune offset), so a user-perceived character such
// as e + U+0301 or a ZWJ emoji sequence counts as one column.
type Position struct {
	Row int
	Col int
}

type Model struct {
	styles          theme.Styles
	styleNoteMarker lipgloss.Style
	lines           []string
	cursorRow       int
	cursorCol       int // grapheme-cluster index into lines[cursorRow]
	viewOffset      int // display line offset for scrolling
	width           int
	height          int
	Mode            Mode
	Dirty           bool
	savedLines      []string
	dirtyRows       map[int]struct{}
	revision        uint64
	focused         bool
	pendingG        bool

	// Undo/redo history. Each entry is a full-buffer snapshot taken just before
	// a mutating op. An entire insert session coalesces into a single entry:
	// entering insert arms insertUndoSnap, and only the first real edit in the
	// session commits it (so an insert that types nothing adds no undo point).
	undoStack       []snapshot
	redoStack       []snapshot
	undoBytes       int
	redoBytes       int
	insertUndoArmed bool
	insertUndoSnap  snapshot

	// Edit transaction (buffer.go): nesting depth of beginEdit, the revision
	// when the outermost edit began, and the undo point it records at its
	// first change (editUndoSnap is the pre-edit buffer for undoPush).
	editDepth         int
	editStartRevision uint64
	editUndo          undoMode
	editUndoSnap      snapshot

	// Yank/paste register (vim "unnamed" register). registerLine marks a
	// linewise yank (yy/dd) so p/P re-insert it as whole lines. clipMirror is
	// the last text pushed to the OS clipboard, so a paste can tell an external
	// copy apart from our own yank and treat it as charwise. The register
	// deliberately survives SetContent — you can yank in one chapter and paste
	// into another.
	register     string
	registerLine bool
	clipMirror   string
	// clipQueued: the register changed and its OS clipboard write has not been
	// handed to Update's caller yet. clipSeq: the sequence number of the last
	// write handed out (clipboard.go).
	clipQueued bool
	clipSeq    uint64

	// Desired display column for j/k (motions.go desiredCol): set by a vertical
	// move or `$`, valid only while the cursor is at wantColAt and the
	// revision is unchanged, and cleared by any other key.
	wantCol         int
	wantColSet      bool
	wantColAt       Position
	wantColRevision uint64

	// pendingMsg is a report from the current key (PasteTooLargeMsg) that
	// Update returns as a command.
	pendingMsg tea.Msg

	// Operator-pending / count state for the vim motion machine.
	//   count       accumulates a numeric prefix (0 = none).
	//   pendingOp   the waiting operator: "" | "d" | "c" | "y".
	//   opCount     the count captured when the operator key was pressed.
	//   pendingReplace  true after `r`, waiting for the replacement char.
	count           int
	countExplicit   bool
	pendingOp       string
	opCount         int
	opCountExplicit bool
	pendingReplace  bool

	// Last `/` search pattern and the direction it was issued in, for n/N.
	lastSearch    string
	searchForward bool

	// Visual selection
	selectionAnchor Position // where selection started

	// Range-anchored notes. Each note sticks to its selected text (Anchor): after
	// an edit or a reload, relocateNotes re-finds the anchor near its last row, so
	// a note follows its text rather than tracking raw offsets through every
	// mutation. See Note.
	notes         []Note
	notesRevision uint64 // bumped on every note change, including relocateNotes moving or orphaning one

	// Derived-state caches. Each is a pure function of the fields in its key, so
	// a hit is never stale: buffer text changes only through the primitives in
	// buffer.go, which bump revision via commitText.
	//
	//   rowCache           Per logical row: source text, sanitized text, one display
	//                      cluster per raw grapheme, raw cluster count, wrap
	//                      segments, and word count (filled in by WordCount).
	//                      Key: the row's source string (entry i is valid
	//                      iff its src == lines[i]); segments are also keyed by wrap
	//                      width. realignRowCache keeps the unchanged leading and
	//                      trailing rows across a line insert or delete; SetContent
	//                      drops the cache.
	//   displayCache,      Every display line in order, and each row's [start, end)
	//   displayRowRanges   span in it. Key: (revision, wrap width).
	//   renderLines        Per rendered row: clusters, italic and search-match marks,
	//                      base style. Key: (revision, lastSearch); the whole map is
	//                      dropped when either changes.
	//   searchCache        Match positions of lastSearch. Key: (revision, lastSearch).
	//   wordCountCache     Word count, the sum of the rows' counts. Key: revision.
	//   viewCache          The last View() string. Key: editorViewKey, which must list
	//                      every input View reads: revision, cursor, viewOffset, size,
	//                      mode, focus, lastSearch, selection anchor, notesRevision.
	//
	// runDifferentialSession (incremental_render_test.go) checks after every step
	// that View, SearchStatus and WordCount equal a freshly built model's.
	rowCache             []rowWrap
	displayCache         []displayLine
	displayRowRanges     []displayRange
	displayCacheRevision uint64
	displayCacheWidth    int
	renderLines          map[int]renderLineState
	renderLineRevision   uint64
	renderLineQuery      string
	searchCache          []Position
	searchCacheRevision  uint64
	searchCacheQuery     string
	wordCountCache       int
	wordCountRevision    uint64
	viewCache            string
	viewCacheKey         editorViewKey
	viewCacheValid       bool
}

type editorViewKey struct {
	revision                  uint64
	cursorRow, cursorCol      int
	viewOffset, width, height int
	mode                      Mode
	focused                   bool
	search                    string
	selection                 Position
	notesRevision             uint64
}

func New() Model {
	return NewWithStyles(theme.NewStyles(theme.Default()))
}

func NewWithStyles(styles theme.Styles) Model {
	return Model{
		lines: []string{""}, Mode: ModeNormal, focused: true,
		styles: styles, styleNoteMarker: lipgloss.NewStyle().Foreground(styles.Accent).Bold(true),
	}
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m *Model) SetContent(content string) {
	lines := []string{""}
	if content != "" {
		lines = strings.Split(content, "\n")
	}
	m.rowCache = nil // release the previous document's per-row render work
	m.loadLines(lines)
	m.cursorRow = 0
	m.cursorCol = 0
	m.viewOffset = 0
	// Drop any active visual selection: its anchor refers to the old buffer and
	// could point past the end of the new one, panicking GetSelection/ReplaceRange.
	m.Mode = ModeNormal
	m.selectionAnchor = Position{}
	m.pendingG = false
	// Loading a fresh buffer starts a new edit history; undoing across a chapter
	// switch would restore text into the wrong file.
	m.undoStack = nil
	m.redoStack = nil
	m.undoBytes, m.redoBytes = 0, 0
	m.insertUndoArmed = false
}

// SetRecoveredContent loads content into the buffer while pinning the saved
// baseline to orig (the on-disk file's contents). Unlike SetContent, the buffer
// is therefore Dirty whenever the recovered content differs from what is on
// disk, so a crash-recovered swap reads as unsaved until the user saves it.
func (m *Model) SetRecoveredContent(content, orig string) {
	m.SetContent(content)
	m.savedLines = strings.Split(orig, "\n")
	if orig == "" {
		m.savedLines = []string{""}
	}
	m.recomputeDirty()
}

func (m Model) Content() string {
	return strings.Join(m.lines, "\n")
}

// Revision is incremented whenever buffer content changes. Consumers can use it
// to invalidate derived state without joining or comparing the whole document.
func (m Model) Revision() uint64 { return m.revision }

func (m *Model) MarkClean() {
	m.savedLines = append(m.savedLines[:0], m.lines...)
	m.dirtyRows = make(map[int]struct{})
	m.Dirty = false
}

// CursorPosition returns the cursor's current (row, col) as grapheme-cluster indices, for
// persisting session state.
func (m Model) CursorPosition() (row, col int) {
	return m.cursorRow, m.cursorCol
}

// CursorViewportRow returns the cursor's zero-based row in the rendered editor
// viewport. It is useful to containers that need to verify composed layout.
func (m *Model) CursorViewportRow() int {
	display := m.buildDisplayLines()
	return m.findCursorDisplayLine(display) - m.viewOffset
}

// PendingState exposes the compact Vim count/operator identity for chrome.
func (m Model) PendingState() (int, string) {
	op := m.pendingOp
	if m.pendingReplace {
		op = "r"
	}
	return m.count, op
}

// SetCursorPosition moves the cursor to (row, col), clamping into the current
// buffer so a restored position from a since-shortened file can't land out of
// bounds. It scrolls the target into view. Intended for restoring a saved
// session position right after SetContent.
func (m *Model) SetCursorPosition(row, col int) {
	m.ensureLines()
	if row < 0 {
		row = 0
	}
	if row > len(m.lines)-1 {
		row = len(m.lines) - 1
	}
	m.cursorRow = row
	if col < 0 {
		col = 0
	}
	if last := graphemeCount(m.lines[row]); col > last {
		col = last
	}
	m.cursorCol = col
	m.ensureCursorVisible()
}

func (m *Model) Focus() {
	m.focused = true
}

func (m *Model) Blur() {
	m.focused = false
}

func (m Model) Focused() bool {
	return m.focused
}

func (m *Model) WordCount() int {
	if m.wordCountRevision == m.revision {
		return m.wordCountCache
	}
	// Each row's count lives in the row cache, so after an edit only the
	// changed rows are counted again.
	count := 0
	for row := range m.lines {
		e := m.rowEntry(row)
		if e.words < 0 {
			e.words = countWords(e.src)
		}
		count += e.words
	}
	m.wordCountRevision, m.wordCountCache = m.revision, count
	return count
}

// countWords is len(strings.Fields(s)) without building the fields.
func countWords(s string) int {
	n, inWord := 0, false
	for _, r := range s {
		if unicode.IsSpace(r) {
			inWord = false
		} else if !inWord {
			inWord = true
			n++
		}
	}
	return n
}

func (m *Model) SetSize(width, height int) {
	if width == m.width && height == m.height {
		return
	}
	wrap := m.wrapColumns()
	m.width = width
	m.height = height
	// The remembered j/k column is a cell offset on the old wrapped row; after
	// a rewrap it would point somewhere else. `$` (line end) still holds.
	if m.wrapColumns() != wrap && m.wantCol != endOfLineCol {
		m.wantColSet = false
	}
	// Re-anchor the viewport around the cursor now that the real size is known.
	// Crucial at startup: OpenPath restores the cursor before the first
	// WindowSizeMsg (height still 0), so the viewport must be recomputed here or
	// a restored end-of-file cursor leaves the pane scrolled past the content.
	m.ensureCursorVisible()
}

// GoToLine moves cursor to specified logical line
func (m *Model) GoToLine(line int) {
	if line < 0 {
		line = 0
	}
	if line >= len(m.lines) {
		line = len(m.lines) - 1
	}
	m.cursorRow = line
	m.cursorCol = 0
	m.ensureCursorVisible()
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch m.Mode {
		case ModeInsert:
			m.handleInsertMode(msg)
		case ModeVisual:
			m.handleVisualMode(msg)
		default:
			m.handleNormalMode(msg)
		}
	}
	// A yank or delete mirrors the register to the OS clipboard as a command,
	// so the clipboard tool never runs inside Update. A refusal the key caused
	// (PasteTooLargeMsg) is returned as a message for the app to show.
	clip := m.takeClipboardWrite()
	var report tea.Cmd
	if msg := m.pendingMsg; msg != nil {
		m.pendingMsg = nil
		report = func() tea.Msg { return msg }
	}
	switch {
	case clip == nil:
		return m, report
	case report == nil:
		return m, clip
	}
	return m, tea.Batch(clip, report)
}
