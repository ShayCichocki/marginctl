package statenav

import (
	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/ShayCichocki/marginctl/internal/navlist"
	"github.com/ShayCichocki/marginctl/internal/state"
	"github.com/ShayCichocki/marginctl/internal/theme"
)

// categoryInfo is everything the navigator knows about one built-in state
// category. All of it lives in builtinCategories so that switching to the
// descriptor table in internal/state is a one-place edit.
type categoryInfo struct {
	name  string          // category key (the directory name, or the file's key at the state root)
	label string          // header text for a single-file category
	typ   state.StateType // type of the entries it holds
	file  bool            // a single file at the state root, not a directory of entries
}

// builtinCategories lists the built-in categories. The directory categories
// are shown in this order, after the single-file ones, which follow the order
// their files arrive in.
var builtinCategories = []categoryInfo{
	{name: "timeline", label: "Timeline", typ: state.StateTimeline, file: true},
	{name: "threads", label: "Threads", typ: state.StateThreads, file: true},
	{name: "characters", typ: state.StateCharacter},
	{name: "locations", typ: state.StateLocation},
}

// builtinCategoryNamed returns the built-in category called name.
func builtinCategoryNamed(name string) (categoryInfo, bool) {
	for _, c := range builtinCategories {
		if c.name == name {
			return c, true
		}
	}
	return categoryInfo{}, false
}

// singleFileCategory returns the built-in single-file category holding type t.
func singleFileCategory(t state.StateType) (categoryInfo, bool) {
	for _, c := range builtinCategories {
		if c.file && c.typ == t {
			return c, true
		}
	}
	return categoryInfo{}, false
}

// StateSelectedMsg is sent when a state file is selected
type StateSelectedMsg struct {
	Path string
}

// StateCreateMsg is sent when user wants to create a new state file
type StateCreateMsg struct {
	Type     state.StateType
	Category string // For custom categories
}

// CategoryCreateMsg is sent when user wants to create a new category
type CategoryCreateMsg struct{}

// navItem represents a single item in the navigator
type navItem struct {
	stateFile *state.StateFile // nil for headers
	isHeader  bool
	label     string
	category  string // For empty category headers
}

// Model represents the state navigator component
type Model struct {
	items       []navItem
	categories  []string // All categories including empty
	currentFile string
	list        navlist.List
}

// New creates a state navigator with the default dark theme.
func New() Model {
	return NewWithStyles(theme.NewStyles(theme.Default()))
}

// NewWithStyles creates a state navigator that draws with styles.
func NewWithStyles(styles theme.Styles) Model {
	return Model{list: navlist.New(styles, "STATE", "No state files.\nRun :InitState to\ncreate structure.", "[n]ew [N]category")}
}

// SetStateFiles updates the navigator with state files
func (m *Model) SetStateFiles(files []state.StateFile) {
	m.SetStateFilesWithCategories(files, nil)
}

// SetStateFilesWithCategories updates the navigator with state files and categories
func (m *Model) SetStateFilesWithCategories(files []state.StateFile, categories []string) {
	m.items = make([]navItem, 0)
	m.categories = categories

	// Build a map of files by category
	filesByCategory := make(map[string][]state.StateFile)
	var topLevelFiles []state.StateFile

	for i := range files {
		f := &files[i]
		if f.Category == "" {
			topLevelFiles = append(topLevelFiles, *f)
		} else {
			filesByCategory[f.Category] = append(filesByCategory[f.Category], *f)
		}
	}

	// Add top-level files first (timeline, threads) - as categories
	for i := range topLevelFiles {
		f := &topLevelFiles[i]
		categoryName, label := "", f.Type.String()
		if c, ok := singleFileCategory(f.Type); ok {
			categoryName, label = c.name, c.label
		}
		m.items = append(m.items, navItem{
			isHeader: true,
			label:    label,
			category: categoryName,
		})
		m.items = append(m.items, navItem{
			stateFile: f,
			label:     f.Name,
		})
	}

	// Add categories in order: the built-in directories, then custom ones
	var orderedCategories []string
	for _, c := range builtinCategories {
		if !c.file {
			orderedCategories = append(orderedCategories, c.name)
		}
	}
	for _, cat := range categories {
		if c, builtin := builtinCategoryNamed(cat); !builtin || c.file {
			orderedCategories = append(orderedCategories, cat)
		}
	}

	for _, cat := range orderedCategories {
		// Add header
		headerLabel := cases.Title(language.English).String(cat)
		m.items = append(m.items, navItem{
			isHeader: true,
			label:    headerLabel,
			category: cat,
		})

		// Add files in this category
		if catFiles, ok := filesByCategory[cat]; ok {
			for i := range catFiles {
				f := &catFiles[i]
				m.items = append(m.items, navItem{
					stateFile: f,
					label:     f.Name,
				})
			}
		}
	}

	m.rebuild()
}

// rebuild turns the nav items into list rows. Headers are category rows (all
// selectable); files are indented under them, and the open file is emphasized.
func (m *Model) rebuild() {
	rows := make([]navlist.Item, len(m.items))
	for i, item := range m.items {
		switch {
		case item.isHeader:
			rows[i] = navlist.Item{Label: "▸ " + item.label, Kind: navlist.KindCategory}
		case item.stateFile != nil && item.stateFile.Path == m.currentFile:
			rows[i] = navlist.Item{Label: "  " + item.label, Kind: navlist.KindEmphasis}
		default:
			rows[i] = navlist.Item{Label: "  " + item.label}
		}
	}
	m.list.SetItems(rows)
}

// SetCurrentFile highlights the currently open file
func (m *Model) SetCurrentFile(path string) {
	m.currentFile = path
	m.rebuild()
	for i, item := range m.items {
		if item.stateFile != nil && item.stateFile.Path == path {
			m.list.SetCursor(i)
			break
		}
	}
}

// SetSize sets the component dimensions
func (m *Model) SetSize(width, height int) { m.list.SetSize(width, height) }

// Focus sets focus on this component
func (m *Model) Focus() { m.list.Focus() }

// Blur removes focus from this component
func (m *Model) Blur() { m.list.Blur() }

// Focused returns whether this component has focus
func (m Model) Focused() bool { return m.list.Focused() }

// Update handles input events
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
			if c := m.list.Cursor(); c < len(m.items) && !m.items[c].isHeader && m.items[c].stateFile != nil {
				item := m.items[c]
				return m, func() tea.Msg {
					return StateSelectedMsg{Path: item.stateFile.Path}
				}
			}
		case "n":
			// Context-aware: create based on current item's type
			stateType, category := m.currentStateTypeAndCategory()
			// Only create files in directory-based categories (not timeline/threads)
			if category != "" && (stateType == state.StateCharacter || stateType == state.StateLocation || stateType == state.StateCustom) {
				return m, func() tea.Msg {
					return StateCreateMsg{Type: stateType, Category: category}
				}
			}
		case "N":
			// Create new category
			return m, func() tea.Msg {
				return CategoryCreateMsg{}
			}
		}
	}

	return m, nil
}

// currentStateTypeAndCategory returns the type and category of the currently selected item
func (m Model) currentStateTypeAndCategory() (state.StateType, string) {
	if c := m.list.Cursor(); c < len(m.items) {
		item := m.items[c]
		if item.stateFile != nil {
			return item.stateFile.Type, item.stateFile.Category
		}
		// If on a header, use its category
		if item.isHeader && item.category != "" {
			if c, ok := builtinCategoryNamed(item.category); ok {
				if c.file {
					// Single files, not directories - return invalid for creation
					return state.StateTimeline, ""
				}
				return c.typ, c.name
			}
			return state.StateCustom, item.category
		}
	}
	// Default to character
	return state.StateCharacter, "characters"
}

// View renders the state navigator
func (m Model) View() string { return m.list.View() }
