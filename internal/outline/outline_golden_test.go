package outline

import (
	"os"
	"path/filepath"
	"testing"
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
	m.ParseContent("# Part One\n## Arrival\n### Dock\n## Departure\n# Part Two\n## Return\n## Epilogue\n# Afterword\n")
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
	for i := 0; i < 5; i++ {
		mid, _ = mid.Update(key("j"))
	}
	checkGolden(t, "scrolled_middle", mid.View())

	narrow := goldenModel(10, 12)
	narrow.Focus()
	checkGolden(t, "narrow_focused", narrow.View())
}
