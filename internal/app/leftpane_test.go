package app

import (
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
)

// Every left-pane mode has one distinct label that round-trips, and a
// PaneIntent for it shows and focuses exactly its navigator.
func TestEveryLeftPaneModeIsOneTableEntry(t *testing.T) {
	titles := map[LeftPaneMode]string{PaneModeOutline: "OUTLINE", PaneModeProject: "CHAPTERS", PaneModeState: "STATE"}
	if len(titles) != len(leftPanes) {
		t.Fatalf("%d modes in the table, %d known to this test", len(leftPanes), len(titles))
	}
	seen := map[string]bool{}
	for i, p := range leftPanes {
		mode := LeftPaneMode(i)
		if p.label == "" || seen[p.label] {
			t.Fatalf("mode %d: label %q empty or repeated", i, p.label)
		}
		seen[p.label] = true
		if back, ok := leftPaneFromLabel(leftPaneLabel(mode)); !ok || back != mode {
			t.Fatalf("mode %d: label %q does not round-trip", i, p.label)
		}

		m := sizedModel(t)
		next, _ := m.handleCommandIntent(command.PaneIntent{Pane: mode})
		m = asModel(next)
		v := m.View()
		for other, title := range titles {
			if focused := strings.Contains(v, "> "+title); focused != (other == mode) {
				t.Fatalf("PaneIntent %d: %q focused=%v\n%s", i, title, focused, v)
			}
		}
		if m.leftPaneMode != mode || m.statusbar.LeftPaneMode != p.label {
			t.Fatalf("PaneIntent %d: mode=%v status label=%q", i, m.leftPaneMode, m.statusbar.LeftPaneMode)
		}
	}
	if label := leftPaneLabel(LeftPaneMode(len(leftPanes))); label != "outline" {
		t.Fatalf("an unknown mode reads as %q", label)
	}
}
