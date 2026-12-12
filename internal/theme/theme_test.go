package theme

import (
	"testing"

	"github.com/charmbracelet/lipgloss"
)

// NewStyles switches the concrete colors, presets differ from the default, and
// an override on top of a preset takes effect in derived styles.
func TestNewStylesPresetsAndOverrides(t *testing.T) {
	dark := NewStyles(Default())
	light := NewStyles(Light())
	if light.Text == dark.Text {
		t.Fatal("light preset should change the Text color")
	}
	if light.BgDark != lipgloss.Color(Light().BgDark) {
		t.Fatalf("BgDark = %v, want %v", light.BgDark, Light().BgDark)
	}

	p := Default()
	p.Primary = "#123456"
	p.Heading1 = "#123456"
	s := NewStyles(p)
	if s.Primary != lipgloss.Color("#123456") {
		t.Fatalf("Primary override not applied: %v", s.Primary)
	}
	if s.EditorH1.GetForeground() != lipgloss.Color("#123456") {
		t.Fatalf("EditorH1 not rebuilt from override: %v", s.EditorH1.GetForeground())
	}
	if NewStyles(Default()).Primary == s.Primary {
		t.Fatal("building a second Styles must not change the first")
	}
}

func TestPresetSelectionContrast(t *testing.T) {
	for _, p := range []Palette{Default(), Light()} {
		if got := ContrastRatio(p.OnPrimary, p.Primary); got < 4.5 {
			t.Fatalf("primary contrast %.2f", got)
		}
		if got := ContrastRatio(p.OnAccent, p.Accent); got < 4.5 {
			t.Fatalf("accent contrast %.2f", got)
		}
	}
}

func TestPresetSelection(t *testing.T) {
	if Preset("light").BgDark != Light().BgDark {
		t.Fatal(`Preset("light") should return the Light palette`)
	}
	if Preset("dark").BgDark != Default().BgDark || Preset("").BgDark != Default().BgDark {
		t.Fatal("unknown/empty preset should fall back to Default")
	}
}
