package statenav

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/state"
)

// checkGolden compares got with testdata/<name>.golden. Run with
// UPDATE_GOLDEN=1 to rewrite the files.
func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if got != string(want) {
		t.Errorf("%s View changed.\n got: %q\nwant: %q", name, got, want)
	}
}

func goldenModel(width, height int) Model {
	m := New()
	m.SetStateFilesWithCategories([]state.StateFile{
		{Name: "Timeline", Path: "/s/timeline.md", Type: state.StateTimeline},
		{Name: "Open Threads", Path: "/s/open_threads.md", Type: state.StateThreads},
		{Name: "Alice", Path: "/s/characters/alice.md", Type: state.StateCharacter, Category: "characters"},
		{Name: "Bob the Extremely Long Named Character", Path: "/s/characters/bob.md", Type: state.StateCharacter, Category: "characters"},
		{Name: "Paris", Path: "/s/locations/paris.md", Type: state.StateLocation, Category: "locations"},
		{Name: "Sword", Path: "/s/items/sword.md", Type: state.StateCustom, Category: "items"},
	}, []string{"characters", "locations", "items", "factions"})
	m.SetCurrentFile("/s/characters/alice.md")
	m.SetSize(width, height)
	return m
}

func TestViewGolden(t *testing.T) {
	forceTrueColor(t)

	empty := New()
	empty.SetSize(24, 6)
	checkGolden(t, "empty_unfocused", empty.View())

	short := goldenModel(24, 24)
	checkGolden(t, "short_unfocused", short.View())

	focused := goldenModel(24, 24)
	focused.Focus()
	checkGolden(t, "short_focused", focused.View())

	scrolled := goldenModel(24, 6)
	scrolled.Focus()
	scrolled, _ = scrolled.Update(key("G"))
	checkGolden(t, "scrolled_focused", scrolled.View())

	mid := goldenModel(24, 6)
	mid.Focus()
	for i := 0; i < 4; i++ {
		mid, _ = mid.Update(key("j"))
	}
	checkGolden(t, "scrolled_middle", mid.View())

	// Help text shows only when there is room below the list.
	roomy := goldenModel(24, 40)
	roomy.Focus()
	checkGolden(t, "roomy_focused", roomy.View())
}
