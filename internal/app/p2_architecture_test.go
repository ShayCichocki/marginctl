package app

import (
	"os"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/projectnav"
)

func TestCommandSideEffectsAreTypedIntents(t *testing.T) {
	cmd := command.NewRegistry()
	cmd.RegisterDefaults()
	var result command.Result
	for _, c := range cmd.All() {
		if c.ID == "chapter.list" {
			result = c.Execute(&command.Context{IsProject: true})
		}
	}
	if result.Intent != (command.PaneIntent{Pane: command.PaneProject}) {
		t.Fatalf("pane command bypassed intent boundary: %#v", result)
	}
}

func TestStaleFilesystemResultCannotReplaceBuffer(t *testing.T) {
	m, _, ch2 := openTestModel(t)
	before := m.editor.Content()
	next, cmd := m.Update(projectnav.ChapterSelectedMsg{Path: ch2})
	m = asModel(next)
	stale := cmd()
	m.fsGen++
	m = update(m, stale)
	if m.editor.Content() != before {
		t.Fatal("stale filesystem result replaced current buffer")
	}
	if _, err := os.Stat(ch2); err != nil {
		t.Fatal(err)
	}
}

func TestRootUpdateDynamicTypeIsStablePointer(t *testing.T) {
	m := New()
	next, _ := m.Update(nil)
	if _, ok := next.(*Model); !ok {
		t.Fatalf("Update returned %T, want *app.Model", next)
	}
}
