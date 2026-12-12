package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// :help names the auth store's location on each platform.
func TestHelpNamesTheAuthStorePaths(t *testing.T) {
	help := (&Model{}).helpText()
	for _, line := range []string{
		"  Auth store path is auth.json under the platform data directory.\n",
		"  Unix: ${XDG_DATA_HOME:-~/.local/share}/marginctl/auth.json\n",
		"  macOS: ~/Library/Application Support/marginctl/auth.json\n",
		`  Windows: %AppData%\marginctl\auth.json` + "\n",
	} {
		if !strings.Contains(help, line) {
			t.Errorf(":help lacks %q", line)
		}
	}
}

// An unreadable voice guide does not stop a command; the user is told the
// command ran without it.
func TestUnreadableVoiceGuideIsReported(t *testing.T) {
	m := sizedModel(t)
	if err := m.state.Initialize(); err != nil {
		t.Fatal(err)
	}
	voice := filepath.Join(m.project.Root, "state", "style", "voice.md")
	if err := os.WriteFile(voice, []byte("# Voice\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.state.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(voice, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(voice, 0o644) })
	if _, err := os.ReadFile(voice); err == nil {
		t.Skip("the voice guide is still readable (running as root?)")
	}
	// The snapshot itself changes nothing; it hands the warning back.
	before := m.notice
	if ctx, warning := m.commandContext(); ctx.VoiceGuide != "" || !strings.Contains(warning, "Voice guide unreadable") || m.notice != before {
		t.Fatalf("commandContext: guide=%q warning=%q notice %q -> %q", ctx.VoiceGuide, warning, before, m.notice)
	}
	m = runColon(m, "WordCount")
	if !m.results.Visible() || !strings.Contains(m.View(), "Voice guide unreadable, proceeding without it") {
		t.Fatalf("no unreadable-voice-guide notice:\n%s", m.View())
	}
}
