package state

import (
	"os"
	"path/filepath"
	"testing"
)

// Initialize writes the starter voice guide. Later voice-guide writes go
// through the app's fingerprint-checked coordinator, not this package.
func TestInitializeWritesTheDefaultVoiceGuide(t *testing.T) {
	m := covManager(t)
	got, err := os.ReadFile(filepath.Join(m.root, "state", "style", "voice.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != DefaultVoiceGuideContent() {
		t.Fatalf("initialized voice guide differs from default content")
	}
}
