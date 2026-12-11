package state

import (
	"os"
	"path/filepath"
	"testing"
)

// The table pins the built-in layout every consumer reads: names, paths,
// labels, navigator order, and which categories a proposal may target.
func TestCategoryTableDescribesTheBuiltinLayout(t *testing.T) {
	type row struct {
		name, path, label string
		dir               bool
		proposal          ProposalRule
	}
	want := []row{
		{"timeline", "timeline.md", "Timeline", false, ProposalWithAction},
		{"threads", "open_threads.md", "Threads", false, ProposalWithAction},
		{"characters", "characters", "Characters", true, ProposalAlways},
		{"locations", "locations", "Locations", true, ProposalAlways},
	}
	got := Categories()
	if len(got) != len(want) {
		t.Fatalf("Categories() has %d rows, want %d", len(got), len(want))
	}
	for i, w := range want {
		c := got[i]
		if c.Name != w.name || c.Path != w.path || c.Label != w.label || c.Dir != w.dir || c.Proposal != w.proposal {
			t.Errorf("row %d = %+v, want %+v", i, c, w)
		}
		if byType, ok := CategoryFor(c.Type); !ok || byType.Name != c.Name {
			t.Errorf("CategoryFor(%v) = %+v, %v", c.Type, byType, ok)
		}
		if byName, ok := CategoryNamed(" " + c.Name + " "); !ok || byName.Type != c.Type {
			t.Errorf("CategoryNamed(%q) = %+v, %v", c.Name, byName, ok)
		}
		if c.Type.String() != c.Label {
			t.Errorf("%v.String() = %q, want %q", c.Type, c.Type.String(), c.Label)
		}
		if IsBuiltinDir(c.Path) != c.Dir || HoldsEntries(c.Type) != c.Dir {
			t.Errorf("%s: IsBuiltinDir/HoldsEntries disagree with Dir=%v", c.Name, c.Dir)
		}
	}
	if c, ok := CategoryNamed("Open_Threads"); !ok || c.Type != StateThreads {
		t.Errorf("alias open_threads = %+v, %v", c, ok)
	}
	for _, name := range []string{"relationships", "style", ""} {
		if _, ok := CategoryNamed(name); ok {
			t.Errorf("CategoryNamed(%q) found a built-in", name)
		}
	}
	if _, ok := CategoryFor(StateCustom); ok || !HoldsEntries(StateCustom) {
		t.Error("StateCustom must have no table row but hold entries")
	}
	// Callers get a copy.
	got[0].Name = "changed"
	got[1].Aliases[0] = "changed"
	if c := Categories(); c[0].Name != "timeline" || c[1].Aliases[0] != "open_threads" {
		t.Fatal("Categories() exposed the table")
	}
}

func TestInitializeCreatesWhatTheTableNames(t *testing.T) {
	m := covManager(t)
	stateDir := filepath.Join(m.root, "state")
	for _, c := range Categories() {
		info, err := os.Stat(filepath.Join(stateDir, c.Path))
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if info.IsDir() != c.Dir {
			t.Fatalf("%s: dir = %v, want %v", c.Name, info.IsDir(), c.Dir)
		}
		if !c.Dir {
			if b, _ := os.ReadFile(filepath.Join(stateDir, c.Path)); string(b) != c.Seed {
				t.Fatalf("%s seed = %q", c.Name, b)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(stateDir, filepath.FromSlash(VoiceGuidePath))); err != nil {
		t.Fatal(err)
	}
	// Built-in directories are not listed again as custom categories.
	seen := map[string]int{}
	for _, c := range m.Categories() {
		seen[c]++
	}
	if seen["characters"] != 1 || seen["locations"] != 1 || seen[StyleDir] != 1 {
		t.Fatalf("categories = %v", m.Categories())
	}
}
