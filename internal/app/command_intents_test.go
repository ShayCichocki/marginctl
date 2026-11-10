package app

import (
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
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
