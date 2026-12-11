// Package input provides the single-line editor used by every bottom-bar prompt.
package input

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/rivo/uniseg"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
)

// Model is a single-line editor. Text is edited as extended grapheme clusters
// (the same segmentation the editor uses, via uniseg): the cursor, deletion and
// word motions never split a cluster, and widths are display cells.
type Model struct {
	clusters    []string
	cursor      int // grapheme index in 0..len(clusters)
	offset      int // first visible grapheme index
	width       int
	masked      bool
	history     []string
	historyPos  int
	draft       string
	completions []string
	completePos int
	readDir     func(string) ([]os.DirEntry, error)
}

func New() Model { return Model{historyPos: -1, readDir: os.ReadDir} }

// segment splits s into extended grapheme clusters.
func segment(s string) []string {
	var out []string
	state := -1
	for rest := s; rest != ""; {
		var c string
		c, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		out = append(out, c)
	}
	return out
}

func clusterWidth(c string) int { return uniseg.StringWidth(c) }

func (m Model) widthRange(from, to int) int {
	w := 0
	for _, c := range m.clusters[from:to] {
		w += m.cellWidth(c)
	}
	return w
}

// cellWidth is the width a cluster occupies as drawn (masked text is one cell
// per cluster). Every cluster takes at least one cell so the caret is visible.
func (m Model) cellWidth(c string) int {
	if m.masked {
		return 1
	}
	return max(1, clusterWidth(c))
}

func (m *Model) SetWidth(width int) {
	m.width = width
	m.keepCursorVisible()
}
func (m *Model) SetMasked(masked bool) { m.masked = masked; m.keepCursorVisible() }
func (m Model) Value() string          { return strings.Join(m.clusters, "") }

// Cursor is the caret position as a grapheme-cluster index (0..Len).
func (m Model) Cursor() int { return m.cursor }

func (m *Model) SetValue(value string) {
	m.clusters = segment(cleanString(value))
	m.cursor = len(m.clusters)
	m.offset = 0
	m.resetCompletion()
	m.keepCursorVisible()
}
func (m *Model) Reset() { m.SetValue(""); m.historyPos = -1; m.draft = "" }

// SetReadDir replaces the directory reader used by CompletePath (nil restores os.ReadDir).
func (m *Model) SetReadDir(fn func(string) ([]os.DirEntry, error)) {
	if fn == nil {
		fn = os.ReadDir
	}
	m.readDir = fn
}

func (m *Model) SetHistory(history []string) {
	m.history = append([]string(nil), history...)
	m.historyPos = -1
}
func (m *Model) CommitHistory() {
	v := m.Value()
	if v != "" && (len(m.history) == 0 || m.history[len(m.history)-1] != v) {
		m.history = append(m.history, v)
	}
	m.historyPos = -1
}
func (m Model) History() []string { return append([]string(nil), m.history...) }

func cleanString(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func (m *Model) insert(s string) {
	before := strings.Join(m.clusters[:m.cursor], "") + s
	all := before + strings.Join(m.clusters[m.cursor:], "")
	m.clusters = segment(all)
	// Cursor lands after the cluster containing the end of the inserted text.
	pos, n := 0, 0
	for n < len(m.clusters) && pos < len(before) {
		pos += len(m.clusters[n])
		n++
	}
	m.cursor = n
}

func (m *Model) deleteRange(from, to int) {
	before := strings.Join(m.clusters[:from], "")
	m.clusters = segment(before + strings.Join(m.clusters[to:], ""))
	// The join may merge clusters (a flag split by a deleted letter); land the
	// cursor after the cluster that contains the end of the kept prefix.
	pos, n := 0, 0
	for n < len(m.clusters) && pos < len(before) {
		pos += len(m.clusters[n])
		n++
	}
	m.cursor = n
}

func isSpaceCluster(c string) bool {
	r, _ := utf8.DecodeRuneInString(c)
	return unicode.IsSpace(r)
}

func (m *Model) Update(msg tea.KeyMsg) bool {
	changed := false
	switch msg.String() {
	case "left":
		if m.cursor > 0 {
			m.cursor--
		}
	case "right":
		if m.cursor < len(m.clusters) {
			m.cursor++
		}
	case "home", "ctrl+a":
		m.cursor = 0
	case "end", "ctrl+e":
		m.cursor = len(m.clusters)
	case "backspace":
		if m.cursor > 0 {
			m.deleteRange(m.cursor-1, m.cursor)
			changed = true
		}
	case "delete", "ctrl+d":
		if m.cursor < len(m.clusters) {
			m.deleteRange(m.cursor, m.cursor+1)
			changed = true
		}
	case "ctrl+w", "alt+backspace":
		start := m.cursor
		for start > 0 && isSpaceCluster(m.clusters[start-1]) {
			start--
		}
		for start > 0 && !isSpaceCluster(m.clusters[start-1]) {
			start--
		}
		if start != m.cursor {
			m.deleteRange(start, m.cursor)
			changed = true
		}
	case "up":
		m.historyMove(-1)
	case "down":
		m.historyMove(1)
	default:
		if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
			text := cleanString(string(msg.Runes))
			if msg.Type == tea.KeySpace {
				text = " "
			}
			if text != "" {
				m.insert(text)
				changed = true
			}
		}
	}
	if changed {
		m.historyPos = -1
		m.resetCompletion()
	}
	if changed {
		m.fillWindow()
	}
	m.keepCursorVisible()
	return changed
}

func (m *Model) historyMove(delta int) {
	if len(m.history) == 0 {
		return
	}
	if m.historyPos < 0 {
		m.draft = m.Value()
		m.historyPos = len(m.history)
	}
	m.historyPos += delta
	if m.historyPos < 0 {
		m.historyPos = 0
	}
	if m.historyPos >= len(m.history) {
		m.historyPos = -1
		m.SetValue(m.draft)
		return
	}
	m.SetValue(m.history[m.historyPos])
}

func (m *Model) Complete(candidates []string, backward bool) bool {
	if len(candidates) == 0 {
		return false
	}
	if !sameStrings(m.completions, candidates) {
		m.completions = append([]string(nil), candidates...)
		m.completePos = 0
		if backward {
			m.completePos = len(candidates) - 1
		}
	} else if backward {
		m.completePos = (m.completePos - 1 + len(candidates)) % len(candidates)
	} else {
		m.completePos = (m.completePos + 1) % len(candidates)
	}
	pos := m.completePos
	m.SetValue(m.completions[pos])
	// SetValue resets completion, so restore the active cycle and position.
	m.completions = append([]string(nil), candidates...)
	m.completePos = pos
	return true
}

// CompletePath completes the value as a filesystem path; repeated calls cycle
// through the matches until the text is edited.
func (m *Model) CompletePath() bool { return m.CompletePathDirection(false) }

// CompletePathDirection is CompletePath with a choice of cycling direction.
func (m *Model) CompletePathDirection(backward bool) bool {
	// A lone match is not a cycle: Tab on a completed directory descends into it.
	if len(m.completions) > 1 && m.completePos < len(m.completions) &&
		m.Value() == m.completions[m.completePos] {
		return m.Complete(append([]string(nil), m.completions...), backward)
	}
	v := m.Value()
	expanded, err := fsutil.ExpandHome(v)
	if err != nil {
		return false
	}
	// ExpandHome (via filepath.Join) drops a trailing separator; keep it so
	// "~/" lists the home directory instead of matching its basename in its parent.
	if v == "~" || (strings.HasSuffix(v, "/") || strings.HasSuffix(v, string(filepath.Separator))) &&
		!strings.HasSuffix(expanded, string(filepath.Separator)) {
		expanded += string(filepath.Separator)
	}
	dir, prefix := filepath.Split(expanded)
	if dir == "" {
		dir = "."
	}
	read := m.readDir
	if read == nil {
		read = os.ReadDir
	}
	entries, err := read(dir)
	if err != nil {
		return false
	}
	var matches []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			candidate := filepath.Join(dir, e.Name())
			if dir == "." {
				candidate = e.Name()
			}
			if e.IsDir() {
				candidate += string(filepath.Separator)
			}
			matches = append(matches, candidate)
		}
	}
	sort.Strings(matches)
	return m.Complete(matches, backward)
}

func (m Model) display(c string) string {
	if m.masked {
		return "•"
	}
	return c
}

// View draws the visible window with the caret on the cluster at the cursor.
// The result never exceeds the width in display cells.
func (m Model) View() string {
	if m.width <= 0 {
		return ""
	}
	start := min(m.offset, len(m.clusters))
	var b strings.Builder
	used := 0
	for _, c := range m.clusters[start:min(m.cursor, len(m.clusters))] {
		w := m.cellWidth(c)
		if used+w > m.width {
			return b.String()
		}
		b.WriteString(m.display(c))
		used += w
	}
	caret, caretW := " ", 1
	if m.cursor < len(m.clusters) {
		caret = m.display(m.clusters[m.cursor])
		caretW = m.cellWidth(m.clusters[m.cursor])
	}
	if used+caretW > m.width {
		return b.String()
	}
	b.WriteString(lipgloss.NewStyle().Reverse(true).Render(caret))
	used += caretW
	if m.cursor < len(m.clusters) {
		for _, c := range m.clusters[m.cursor+1:] {
			w := m.cellWidth(c)
			if used+w > m.width {
				break
			}
			b.WriteString(m.display(c))
			used += w
		}
	}
	return b.String()
}

// fillWindow restores left context after an edit that shrank the text. Without
// it, backspacing in a scrolled line leaves the offset at the caret and the
// view shows nothing but the caret. It only lowers the offset while less than
// half the window sits left of the caret, so a nearly full window is untouched
// (the long-input scroll rows in internal/app depend on that).
func (m *Model) fillWindow() {
	if m.width < 2 {
		return
	}
	caretW := 1
	if m.cursor < len(m.clusters) {
		caretW = m.cellWidth(m.clusters[m.cursor])
	}
	m.offset = min(m.offset, m.cursor)
	for m.offset > 0 && m.widthRange(m.offset, m.cursor) < (m.width-1)/2 &&
		m.widthRange(m.offset-1, m.cursor)+caretW < m.width {
		m.offset--
	}
}

// keepCursorVisible scrolls so the caret cluster fits inside the width with one
// spare column to its right.
func (m *Model) keepCursorVisible() {
	m.offset = min(m.offset, len(m.clusters))
	if m.width < 2 {
		m.offset = m.cursor
		return
	}
	if m.cursor < m.offset || m.widthRange(0, len(m.clusters))+1 <= m.width {
		m.offset = min(m.offset, m.cursor)
		if m.widthRange(0, len(m.clusters))+1 <= m.width {
			m.offset = 0
		}
	}
	caretW := 1
	if m.cursor < len(m.clusters) {
		caretW = m.cellWidth(m.clusters[m.cursor])
	}
	for m.offset < m.cursor && m.widthRange(m.offset, m.cursor)+caretW >= m.width {
		m.offset++
	}
}
func (m *Model) resetCompletion() { m.completions = nil; m.completePos = 0 }
func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
