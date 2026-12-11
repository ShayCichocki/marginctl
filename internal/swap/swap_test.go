package swap

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ShayCichocki/marginctl/internal/testenv"
)

func TestMain(m *testing.M) {
	cleanup, err := testenv.Isolate()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	cleanup()
	os.Exit(code)
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (dir, file, base string) {
	t.Helper()
	dir = t.TempDir()
	file = filepath.Join(dir, "ch.md")
	return dir, file, Path(file)
}

func TestPathAndGenerationNaming(t *testing.T) {
	if got := Path(""); got != "" {
		t.Fatalf("Path(empty) = %q", got)
	}
	base := Path("/a/b/ch.md")
	if want := filepath.Join("/a/b", ".ch.md.swp"); base != want {
		t.Fatalf("Path = %q, want %q", base, want)
	}
	if Generation(base, 0) != base || Generation(base, 1) != base {
		t.Fatal("generation 1 must be the base path")
	}
	if got := Generation(base, 3); got != base+".3" {
		t.Fatalf("Generation 3 = %q", got)
	}
	if !IsGeneration(base, base) || !IsGeneration(base+".9", base) {
		t.Fatal("base and .9 must be generations")
	}
	for _, p := range []string{"", base + ".10", base + ".1", base + "x", "/other"} {
		if IsGeneration(p, base) {
			t.Fatalf("IsGeneration(%q) = true", p)
		}
	}
	if IsGeneration(base, "") {
		t.Fatal("empty base matches nothing")
	}
}

func TestFirstFreeReturnsLowestFreeGenerationWithGaps(t *testing.T) {
	_, _, base := setup(t)
	if got := FirstFree(base); got != Generation(base, 2) {
		t.Fatalf("empty dir: %q", got)
	}
	writeFile(t, Generation(base, 2), "x")
	writeFile(t, Generation(base, 4), "x")
	if got := FirstFree(base); got != Generation(base, 3) {
		t.Fatalf("gap at 3: got %q", got)
	}
	if got := FirstFree(base, Generation(base, 3)); got != Generation(base, 5) {
		t.Fatalf("skip 3: got %q", got)
	}
}

func TestFirstFreeReusesSlotFreedByDiscard(t *testing.T) {
	_, _, base := setup(t)
	for n := 2; n <= 5; n++ {
		writeFile(t, Generation(base, n), "x")
	}
	if got := FirstFree(base); got != Generation(base, 6) {
		t.Fatalf("got %q", got)
	}
	if err := os.Remove(Generation(base, 3)); err != nil {
		t.Fatal(err)
	}
	if got := FirstFree(base); got != Generation(base, 3) {
		t.Fatalf("freed slot not reused: %q", got)
	}
}

func TestFirstFreeReportsFullWhenEverySlotTaken(t *testing.T) {
	_, _, base := setup(t)
	for n := 2; n <= MaxGenerations; n++ {
		writeFile(t, Generation(base, n), "x")
	}
	if got := FirstFree(base); got != "" {
		t.Fatalf("got %q, want none", got)
	}
}

func TestFirstFreeTreatsSymlinkSlotAsTaken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	dir, _, base := setup(t)
	// Dangling link: Stat would call it free, Lstat must not.
	if err := os.Symlink(filepath.Join(dir, "nowhere"), Generation(base, 2)); err != nil {
		t.Fatal(err)
	}
	if got := FirstFree(base); got != Generation(base, 3) {
		t.Fatalf("got %q, want generation 3", got)
	}
}

func TestScanOffersLowestGenerationFirstAndCountsOthers(t *testing.T) {
	_, _, base := setup(t)
	writeFile(t, base, "one")
	writeFile(t, Generation(base, 3), "three")
	writeFile(t, Generation(base, 2), "two")
	got := Scan("", base, "")
	if !got.Present || got.Content != "one" || got.Path != base || got.Others != 2 {
		t.Fatalf("Scan = %+v", got)
	}
	if got.Live != Generation(base, 4) {
		t.Fatalf("Live = %q, want generation 4", got.Live)
	}
}

func TestScanWithoutOfferLivesAtBase(t *testing.T) {
	_, _, base := setup(t)
	got := Scan("", base, "")
	if got.Present || got.Live != base {
		t.Fatalf("Scan = %+v", got)
	}
	if empty := Scan("", "", ""); empty != (Found{}) {
		t.Fatalf("empty base: %+v", empty)
	}
}

func TestScanNeverOffersTheLiveSwapOrCountsItFree(t *testing.T) {
	_, _, base := setup(t)
	live := Generation(base, 2)
	writeFile(t, base, "offered")
	writeFile(t, live, "mine")
	got := Scan("", base, live)
	if got.Path != base || got.Others != 0 {
		t.Fatalf("Scan = %+v", got)
	}
	if got.Live != Generation(base, 3) {
		t.Fatalf("Live = %q", got.Live)
	}
	// A missing excluded slot is not offered as free either.
	_ = os.Remove(live)
	if got := Scan("", base, live); got.Live != Generation(base, 3) {
		t.Fatalf("excluded slot reported free: %+v", got)
	}
}

func TestScanIgnoresSymlinkedGenerationAndNeverFollowsIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	dir, _, base := setup(t)
	secret := filepath.Join(dir, "secret.txt")
	writeFile(t, secret, "do not read")
	if err := os.Symlink(secret, base); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, Generation(base, 2)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, Generation(base, 3), "real")
	got := Scan("", base, "")
	if got.Content != "real" || got.Path != Generation(base, 3) || got.Others != 0 {
		t.Fatalf("Scan = %+v", got)
	}
	if b, _ := os.ReadFile(secret); string(b) != "do not read" {
		t.Fatal("symlink target was modified")
	}
}

func TestScanSkipsBaseSwapOlderThanSavedFileButNotLaterGenerations(t *testing.T) {
	_, file, base := setup(t)
	writeFile(t, base, "stale")
	writeFile(t, Generation(base, 2), "kept")
	writeFile(t, file, "saved")
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{base, Generation(base, 2)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	got := Scan(file, base, "")
	if got.Path != Generation(base, 2) || got.Content != "kept" || got.Others != 0 {
		t.Fatalf("Scan = %+v", got)
	}
}

func TestScanDoesNotModifyExistingGenerations(t *testing.T) {
	_, _, base := setup(t)
	writeFile(t, base, "a")
	writeFile(t, Generation(base, 2), "b")
	Scan("", base, "")
	FirstFree(base)
	for p, want := range map[string]string{base: "a", Generation(base, 2): "b"} {
		if b, _ := os.ReadFile(p); string(b) != want {
			t.Fatalf("%s = %q", p, b)
		}
	}
}

func TestUnnamedPathAndIDUseTheDataDirectory(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	if UnnamedPath("") != "" {
		t.Fatal("empty id must give no path")
	}
	if got, want := UnnamedPath("abc"), filepath.Join(data, "marginctl", "recovery", "unnamed-abc.swp"); got != want {
		t.Fatalf("UnnamedPath = %q, want %q", got, want)
	}
	id := LoadUnnamedID()
	if id == "" {
		t.Fatal("no id created")
	}
	if again := LoadUnnamedID(); again != id {
		t.Fatalf("id not stable: %q vs %q", again, id)
	}
}
