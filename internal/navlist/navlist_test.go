package navlist

import (
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/theme"
)

func newList(labels ...string) List {
	l := New(theme.NewStyles(theme.Default()), "TITLE", "nothing here", "")
	items := make([]Item, len(labels))
	for i, s := range labels {
		items[i] = Item{Label: s}
	}
	l.SetItems(items)
	l.SetSize(20, 6)
	return l
}

func TestHandleKeyMovesAndClamps(t *testing.T) {
	l := newList("a", "b", "c")
	for _, k := range []string{"k", "up"} {
		l.HandleKey(k)
	}
	if l.Cursor() != 0 {
		t.Fatalf("moved above the first row: %d", l.Cursor())
	}
	for _, k := range []string{"j", "down", "j", "j"} {
		l.HandleKey(k)
	}
	if l.Cursor() != 2 {
		t.Fatalf("moved past the last row: %d", l.Cursor())
	}
	l.HandleKey("g")
	if l.Cursor() != 0 {
		t.Fatalf("g -> %d", l.Cursor())
	}
	l.HandleKey("G")
	if l.Cursor() != 2 {
		t.Fatalf("G -> %d", l.Cursor())
	}
	if l.HandleKey("x") || l.HandleKey("enter") {
		t.Fatal("unrelated keys must not be claimed")
	}
}

func TestEmptyListKeepsCursorAtZero(t *testing.T) {
	l := newList()
	for _, k := range []string{"j", "k", "G", "g", "down", "up"} {
		l.HandleKey(k)
		if l.Cursor() != 0 {
			t.Fatalf("%q moved an empty list to %d", k, l.Cursor())
		}
	}
	if !strings.Contains(l.View(), "nothing here") {
		t.Fatalf("empty message missing:\n%s", l.View())
	}
}

func TestSetItemsClampsCursor(t *testing.T) {
	l := newList("a", "b", "c")
	l.SetCursor(2)
	l.SetItems([]Item{{Label: "a"}})
	if l.Cursor() != 0 {
		t.Fatalf("cursor = %d after the list shrank", l.Cursor())
	}
}

func TestViewScrollsToKeepCursorVisible(t *testing.T) {
	l := newList("one", "two", "three", "four", "five", "six", "seven")
	l.SetSize(20, 4)
	l.HandleKey("G")
	view := l.View()
	if !strings.Contains(view, "seven") || strings.Contains(view, "one") {
		t.Fatalf("window did not follow the cursor:\n%s", view)
	}
}

func TestViewBeforeSizeIsEmpty(t *testing.T) {
	l := New(theme.NewStyles(theme.Default()), "T", "e", "")
	if l.View() != "" {
		t.Fatal("unsized list should render nothing")
	}
}

func TestHelpShownOnlyWithRoom(t *testing.T) {
	l := New(theme.NewStyles(theme.Default()), "T", "e", "HELPLINE")
	l.SetItems([]Item{{Label: "a"}})
	l.SetSize(20, 3)
	if strings.Contains(l.View(), "HELPLINE") {
		t.Fatal("help drawn with no spare row")
	}
	l.SetSize(20, 8)
	if !strings.Contains(l.View(), "HELPLINE") {
		t.Fatal("help missing despite spare rows")
	}
}
