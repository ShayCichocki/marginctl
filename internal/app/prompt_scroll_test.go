package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/ShayCichocki/marginctl/internal/projectnav"
)

// drawnRow applies msg and returns the bottom row as the terminal shows it:
// Bubbletea renders after every Update, so the test does too.
func drawnRow(m Model, msg tea.Msg) (Model, string) {
	m = update(m, msg)
	return m, ansi.Strip(lastRow(m.View()))
}

func keyTypes(types ...tea.KeyType) []tea.Msg {
	var ks []tea.Msg
	for _, t := range types {
		ks = append(ks, tea.KeyMsg{Type: t})
	}
	return ks
}

func typedKeys(s string) []tea.Msg {
	var ks []tea.Msg
	for _, r := range s {
		ks = append(ks, keyRunes(string(r)))
	}
	return ks
}

// TestLongPromptInputScrollsAsBefore pins the row the terminal shows after every
// key of a long input: the scroll offset depends on the width the input was last
// drawn at, so these rows change if an edit scrolls at a different width.
func TestLongPromptInputScrollsAsBefore(t *testing.T) {
	const long = "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	moves := keyTypes(tea.KeyHome, tea.KeyRight, tea.KeyRight, tea.KeyRight, tea.KeyEnd, tea.KeyBackspace)
	sized := func(t *testing.T) Model {
		m, _ := promptModel(t)
		return update(m, tea.WindowSizeMsg{Width: 60, Height: 20})
	}
	cases := []struct {
		name string
		open func(t *testing.T) Model
		keys []tea.Msg
		want []string
	}{
		{
			name: "chapter",
			open: func(t *testing.T) Model { return update(sized(t), projectnav.ChapterCreateMsg{}) },
			keys: append(typedKeys(long[:40]), moves...),
			want: chapterRows,
		},
		{
			name: "command",
			open: func(t *testing.T) Model { return update(sized(t), keyRunes(":")) },
			keys: append(typedKeys(long), append(moves, append(keyTypes(tea.KeyHome, tea.KeyEnd), keyTypes(tea.KeyCtrlA)...)...)...),
			want: commandRows,
		},
		{
			name: "setup key",
			open: func(t *testing.T) Model {
				m := typeText(update(sized(t), keyRunes(":")), "setup")
				m = update(pressEnter(m), keyRunes("1"))
				// The empty Enter draws the "API key required" hint beside the input.
				return pressEnter(pressEnter(m))
			},
			keys: append(typedKeys(long[:12]), moves...),
			want: setupRows,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.open(t)
			var got []string
			for _, k := range tc.keys {
				var row string
				m, row = drawnRow(m, k)
				got = append(got, row)
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("rows changed.\ngot:\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
}

// Rows recorded from the unmodified implementation (one per key).
var (
	chapterRows = []string{
		"New chapter: a",
		"New chapter: ab",
		"New chapter: abc",
		"New chapter: abcd",
		"New chapter: abcde",
		"New chapter: abcdef",
		"New chapter: abcdefg",
		"New chapter: abcdefgh",
		"New chapter: abcdefghi",
		"New chapter: abcdefghij",
		"New chapter: abcdefghijk",
		"New chapter: abcdefghijkl",
		"New chapter: abcdefghijklm",
		"New chapter: abcdefghijklmn",
		"New chapter: abcdefghijklmno",
		"New chapter: abcdefghijklmnop",
		"New chapter: abcdefghijklmnopq",
		"New chapter: abcdefghijklmnopqr",
		"New chapter: abcdefghijklmnopqrs",
		"New chapter: abcdefghijklmnopqrst",
		"New chapter: abcdefghijklmnopqrstu",
		"New chapter: abcdefghijklmnopqrstuv",
		"New chapter: abcdefghijklmnopqrstuvw",
		"New chapter: abcdefghijklmnopqrstuvwx",
		"New chapter: abcdefghijklmnopqrstuvwxy",
		"New chapter: abcdefghijklmnopqrstuvwxyz",
		"New chapter: abcdefghijklmnopqrstuvwxyz0",
		"New chapter: abcdefghijklmnopqrstuvwxyz01",
		"New chapter: abcdefghijklmnopqrstuvwxyz012",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123",
		"New chapter: abcdefghijklmnopqrstuvwxyz01234",
		"New chapter: abcdefghijklmnopqrstuvwxyz012345",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456",
		"New chapter: abcdefghijklmnopqrstuvwxyz01234567",
		"New chapter: abcdefghijklmnopqrstuvwxyz012345678",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789A",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789AB",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789ABC",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789ABCD",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789ABCD",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789ABCD",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789ABCD",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789ABCD",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789ABCD",
		"New chapter: abcdefghijklmnopqrstuvwxyz0123456789ABC",
	}
	commandRows = []string{
		":a",
		":ab",
		":abc",
		":abcd",
		":abcde",
		":abcdef",
		":abcdefg",
		":abcdefgh",
		":abcdefghi",
		":abcdefghij",
		":abcdefghijk",
		":abcdefghijkl",
		":abcdefghijklm",
		":abcdefghijklmn",
		":abcdefghijklmno",
		":abcdefghijklmnop",
		":abcdefghijklmnopq",
		":abcdefghijklmnopqr",
		":abcdefghijklmnopqrs",
		":abcdefghijklmnopqrst",
		":abcdefghijklmnopqrstu",
		":abcdefghijklmnopqrstuv",
		":abcdefghijklmnopqrstuvw",
		":abcdefghijklmnopqrstuvwx",
		":abcdefghijklmnopqrstuvwxy",
		":abcdefghijklmnopqrstuvwxyz",
		":abcdefghijklmnopqrstuvwxyz0",
		":abcdefghijklmnopqrstuvwxyz01",
		":abcdefghijklmnopqrstuvwxyz012",
		":abcdefghijklmnopqrstuvwxyz0123",
		":abcdefghijklmnopqrstuvwxyz01234",
		":abcdefghijklmnopqrstuvwxyz012345",
		":abcdefghijklmnopqrstuvwxyz0123456",
		":abcdefghijklmnopqrstuvwxyz01234567",
		":abcdefghijklmnopqrstuvwxyz012345678",
		":abcdefghijklmnopqrstuvwxyz0123456789",
		":abcdefghijklmnopqrstuvwxyz0123456789A",
		":abcdefghijklmnopqrstuvwxyz0123456789AB",
		":abcdefghijklmnopqrstuvwxyz0123456789ABC",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCD",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDE",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGH",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHI",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJ",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJK",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKL",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLM",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMN",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNO",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOP",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQ",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQR",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRS",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRST",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTU",
		":bcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUV",
		":cdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVW",
		":defghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWX",
		":efghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXY",
		":fghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ",
		":ghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0",
		":hijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ01",
		":ijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ012",
		":jklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0123",
		":klmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ01234",
		":lmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ012345",
		":mnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456",
		":nopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ01234567",
		":opqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ012345678",
		":pqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTU",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTU",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTU",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTU",
		":pqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789",
		":pqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ012345678",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTU",
		":opqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ012345678",
		":abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTU",
	}
	setupRows = []string{
		"anthropic API key (enter to save / esc to cancel): •",
		"anthropic API key (enter to save / esc to cancel): ••",
		"anthropic API key (enter to save / esc to cancel): •••",
		"anthropic API key (enter to save / esc to cancel): ••••",
		"anthropic API key (enter to save / esc to cancel): •••••",
		"anthropic API key (enter to save / esc to cancel): ••••••",
		"anthropic API key (enter to save / esc to cancel): •••••••",
		"anthropic API key (enter to save / esc to cancel):",
		"anthropic API key (enter to save / esc to cancel):",
		"anthropic API key (enter to save / esc to cancel):",
		"anthropic API key (enter to save / esc to cancel):",
		"anthropic API key (enter to save / esc to cancel):",
		"anthropic API key (enter to save / esc to cancel):",
		"anthropic API key (enter to save / esc to cancel):",
		"anthropic API key (enter to save / esc to cancel):",
		"anthropic API key (enter to save / esc to cancel):",
		"anthropic API key (enter to save / esc to cancel):",
		"anthropic API key (enter to save / esc to cancel):",
	}
)
