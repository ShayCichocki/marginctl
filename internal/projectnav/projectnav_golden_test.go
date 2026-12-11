package projectnav

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/project"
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
	m.SetChapters([]project.FileEntry{
		{Name: "001_opening.md", Path: "/c/001", Title: "Opening"},
		{Name: "002_the_road.md", Path: "/c/002", Title: "The Road"},
		{Name: "003_untitled.md", Path: "/c/003"},
		{Name: "010_a_very_long_chapter_title.md", Path: "/c/010", Title: "A very long chapter title that overflows"},
		{Name: "011_fin.md", Path: "/c/011", Title: "Fin"},
		{Name: "notes.md", Path: "/c/notes", Title: "Loose"},
	})
	m.SetCurrentFile("/c/002")
	m.SetSize(width, height)
	return m
}

func TestViewGolden(t *testing.T) {
	forceTrueColor(t)

	empty := New()
	empty.SetSize(24, 6)
	checkGolden(t, "empty_unfocused", empty.View())

	short := goldenModel(24, 12)
	checkGolden(t, "short_unfocused", short.View())

	focused := goldenModel(24, 12)
	focused.Focus()
	checkGolden(t, "short_focused", focused.View())

	scrolled := goldenModel(24, 5)
	scrolled.Focus()
	scrolled, _ = scrolled.Update(key("G"))
	checkGolden(t, "scrolled_focused", scrolled.View())

	mid := goldenModel(24, 5)
	mid.Focus()
	for i := 0; i < 3; i++ {
		mid, _ = mid.Update(key("j"))
	}
	checkGolden(t, "scrolled_middle", mid.View())

	tiny := goldenModel(24, 1)
	tiny.Focus()
	checkGolden(t, "height_one", tiny.View())
}
