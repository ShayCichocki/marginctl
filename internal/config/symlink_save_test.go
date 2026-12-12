package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Dotfile managers (stow, chezmoi) often make config.toml a symlink into a
// managed repository. A save must write through the link, keeping it a link
// and putting the key in the managed file.
func TestSaveSetupWritesThroughASymlinkedConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	for _, k := range []string{"MARGINCTL_LLM_PROVIDER", "MARGINCTL_LLM_API_KEY", "ANTHROPIC_API_KEY", "OPENAI_API_KEY"} {
		t.Setenv(k, "")
	}
	dotfiles := filepath.Join(t.TempDir(), "dotfiles", "marginctl")
	if err := os.MkdirAll(dotfiles, 0755); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(dotfiles, "config.toml")
	if err := os.WriteFile(managed, []byte("# managed by chezmoi\n[llm]\nprovider = \"anthropic\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(xdg, "marginctl", "config.toml")
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		t.Fatal(err)
	}
	// A relative link, as stow makes them.
	rel, err := filepath.Rel(filepath.Dir(link), managed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, link); err != nil {
		t.Fatal(err)
	}

	if _, err := SaveSetup("anthropic", "sk-test-key"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("config.toml is no longer a symlink: %v, %v", info, err)
	}
	b, err := os.ReadFile(managed)
	if err != nil || !strings.Contains(string(b), "sk-test-key") || !strings.Contains(string(b), "# managed by chezmoi") {
		t.Fatalf("managed file = %q, %v", b, err)
	}
	if st, _ := os.Stat(managed); st.Mode().Perm() != 0600 {
		t.Fatalf("managed file mode = %v, want 0600", st.Mode().Perm())
	}
	// Nothing was left beside the link.
	entries, _ := os.ReadDir(filepath.Dir(link))
	if len(entries) != 1 {
		t.Fatalf("config dir = %v", entries)
	}
}
