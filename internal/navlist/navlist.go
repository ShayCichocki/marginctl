// Package navlist is the scrolling, selectable list the left-pane navigators
// share: a cursor, a scroll window, j/k/g/G handling, and rendering inside the
// pane frame. A navigator builds Items and translates the selection into its
// own typed message; navlist knows nothing about chapters, headings, or state.
// It imports only theme, so it stays a leaf.
package navlist

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/ShayCichocki/marginctl/internal/theme"
)

// Kind picks the style an unselected item is drawn with.
type Kind int

const (
	// KindPlain is an ordinary row.
	KindPlain Kind = iota
	// KindEmphasis is a bold row (a top-level heading, the open file).
	KindEmphasis
	// KindCategory is a category header row.
	KindCategory
)

// Item is one row. Label is sanitized and truncated to the pane width when
// drawn, so callers pass the raw text, indentation included.
type Item struct {
	Label string
	Kind  Kind
}

// List is the shared navigator state. Build one with New.
type List struct {
	items   []Item
	cursor  int
	width   int
	height  int
	focused bool
	styles  theme.Styles
	title   string
	empty   string
	help    string
}

// New builds a list. title is the header label ("OUTLINE"), empty is the
// message shown when there are no items, and help, when non-empty, is a hint
// line drawn at the bottom of the pane if there is room under the rows.
func New(styles theme.Styles, title, empty, help string) List {
	return List{styles: styles, title: title, empty: empty, help: help}
}

// SetItems replaces the rows and clamps the cursor into range.
func (l *List) SetItems(items []Item) {
	l.items = items
	if l.cursor >= len(l.items) {
		l.cursor = len(l.items) - 1
	}
	if l.cursor < 0 {
		l.cursor = 0
	}
}

// Len is the number of rows.
func (l List) Len() int { return len(l.items) }

// Cursor is the selected row index (0 when the list is empty).
func (l List) Cursor() int { return l.cursor }

// SetCursor selects row i, clamped into range.
func (l *List) SetCursor(i int) {
	if i >= len(l.items) {
		i = len(l.items) - 1
	}
	if i < 0 {
		i = 0
	}
	l.cursor = i
}

// SetSize sets the content size (inside the border).
func (l *List) SetSize(width, height int) {
	l.width = width
	l.height = height
}

// Focus gives the list the keyboard.
func (l *List) Focus() { l.focused = true }

// Blur takes the keyboard away.
func (l *List) Blur() { l.focused = false }

// Focused reports whether the list has the keyboard.
func (l List) Focused() bool { return l.focused }

// HandleKey applies the shared motions (j/down, k/up, g, G) and reports
// whether key was one of them. Motion only moves the selection.
func (l *List) HandleKey(key string) bool {
	switch key {
	case "j", "down":
		if l.cursor < len(l.items)-1 {
			l.cursor++
		}
	case "k", "up":
		if l.cursor > 0 {
			l.cursor--
		}
	case "g":
		l.cursor = 0
	case "G":
		l.SetCursor(len(l.items) - 1)
	default:
		return false
	}
	return true
}

// View draws the pane, or "" before the first SetSize.
func (l List) View() string {
	if l.width == 0 {
		return ""
	}
	contentWidth := l.width
	contentHeight := l.height

	if len(l.items) == 0 {
		return l.container().Render(l.styles.NavEmpty.Width(contentWidth).Render(l.empty))
	}

	visibleHeight := contentHeight - 1
	if visibleHeight < 1 {
		visibleHeight = 1
	}
	start := 0
	if l.cursor >= visibleHeight {
		start = l.cursor - visibleHeight + 1
	}
	end := start + visibleHeight
	if end > len(l.items) {
		end = len(l.items)
	}

	var lines []string
	for i := start; i < end; i++ {
		item := l.items[i]
		text := theme.Truncate(theme.Sanitize(item.Label), contentWidth)
		lines = append(lines, l.rowStyle(item.Kind, i == l.cursor).Width(contentWidth).Render(text))
	}

	marker := "  " + l.title
	if l.focused {
		marker = "> " + l.title
	}
	content := lipgloss.JoinVertical(lipgloss.Left, l.styles.NavTitle.Width(contentWidth).Render(marker), lipgloss.JoinVertical(lipgloss.Left, lines...))

	if l.help != "" && contentHeight > len(lines)+2 {
		padding := strings.Repeat("\n", contentHeight-len(lines)-1)
		content += padding + l.styles.NavEmpty.Width(contentWidth).Render(l.help)
	}
	return l.container().Render(content)
}

func (l List) rowStyle(kind Kind, selected bool) lipgloss.Style {
	switch {
	case kind == KindCategory && selected:
		return l.styles.FileNavCategorySelected
	case kind == KindCategory:
		return l.styles.FileNavCategory
	case selected:
		return l.styles.FileNavSelected
	case kind == KindEmphasis:
		return l.styles.FileNavDir
	default:
		return l.styles.FileNavItem
	}
}

func (l List) container() lipgloss.Style {
	style := l.styles.FileNavPane
	if l.focused {
		style = l.styles.Focused
	}
	// MaxHeight bounds the whole box; the border is added outside Height, so it
	// must be height+2 or the bottom border and last row get clipped.
	return style.Width(l.width).Height(l.height).MaxHeight(l.height + 2)
}
