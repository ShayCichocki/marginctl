package projectnav

import (
	"regexp"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/navlist"
	"github.com/ShayCichocki/marginctl/internal/project"
	"github.com/ShayCichocki/marginctl/internal/theme"
)

type ChapterSelectedMsg struct {
	Path string
}

type ChapterCreateMsg struct{}

type Model struct {
	chapters    []project.FileEntry
	currentFile string
	list        navlist.List
}

// New builds a navigator with the default dark theme.
func New() Model {
	return NewWithStyles(theme.NewStyles(theme.Default()))
}

// NewWithStyles builds a navigator that draws with styles.
func NewWithStyles(styles theme.Styles) Model {
	return Model{list: navlist.New(styles, "CHAPTERS", "No chapters found.\nAdd .md files to\nchapters/ folder.", "")}
}

func (m *Model) SetChapters(chapters []project.FileEntry) {
	m.chapters = append([]project.FileEntry(nil), chapters...)
	m.rebuild()
}

// SetChapterTitle replaces the title shown for the chapter at path, so an
// edited heading appears without re-listing the project. The navigator reads
// nothing from disk itself.
func (m *Model) SetChapterTitle(path, title string) {
	for i := range m.chapters {
		if m.chapters[i].Path == path {
			m.chapters[i].Title = title
		}
	}
	m.rebuild()
}

func (m *Model) SetCurrentFile(path string) {
	m.currentFile = path
	m.rebuild()
	// Move cursor to current file
	for i, ch := range m.chapters {
		if ch.Path == path {
			m.list.SetCursor(i)
			break
		}
	}
}

// rebuild turns the chapter list into rows, highlighting the current file.
func (m *Model) rebuild() {
	items := make([]navlist.Item, len(m.chapters))
	for i, c := range m.chapters {
		kind := navlist.KindPlain
		if c.Path == m.currentFile {
			kind = navlist.KindEmphasis
		}
		items[i] = navlist.Item{Label: chapterLabel(c), Kind: kind}
	}
	m.list.SetItems(items)
}

func (m *Model) SetSize(width, height int) { m.list.SetSize(width, height) }

func (m *Model) Focus() { m.list.Focus() }

func (m *Model) Blur() { m.list.Blur() }

func (m Model) Focused() bool { return m.list.Focused() }

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	if !m.list.Focused() {
		return m, nil
	}

	if msg, ok := msg.(tea.KeyMsg); ok {
		if m.list.HandleKey(msg.String()) {
			return m, nil
		}
		switch msg.String() {
		case "enter":
			if c := m.list.Cursor(); c < len(m.chapters) {
				chapter := m.chapters[c]
				return m, func() tea.Msg {
					return ChapterSelectedMsg{Path: chapter.Path}
				}
			}
		case "n":
			return m, func() tea.Msg {
				return ChapterCreateMsg{}
			}
		}
	}

	return m, nil
}

var orderPrefixRe = regexp.MustCompile(`^(\d+)_`)

// chapterLabel is the navigator text for a chapter: "N  Title" when the file
// has a title heading (N from the filename's ordering prefix, leading zeros
// dropped), else the filename without its .md extension.
func chapterLabel(c project.FileEntry) string {
	title := strings.TrimSpace(theme.Sanitize(c.Title))
	if title == "" {
		return strings.TrimSuffix(c.Name, ".md")
	}
	if mt := orderPrefixRe.FindStringSubmatch(c.Name); mt != nil {
		n := strings.TrimLeft(mt[1], "0")
		if n == "" {
			n = "0"
		}
		return n + "  " + title
	}
	return title
}

func (m Model) View() string { return m.list.View() }
