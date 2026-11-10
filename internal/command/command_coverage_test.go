package command

import (
	"strings"
	"testing"
)

func defaultRegistry() *Registry {
	r := NewRegistry()
	r.RegisterDefaults()
	return r
}

// getCommand finds a registered command by ID (nil if none).
func getCommand(r *Registry, id string) *Command {
	for i := range r.commands {
		if r.commands[i].ID == id {
			return &r.commands[i]
		}
	}
	return nil
}

func TestRegistryDefaultsUniqueAndComplete(t *testing.T) {
	r := defaultRegistry()
	seen := map[string]bool{}
	for _, c := range r.All() {
		if c.ID == "" || c.Verb == "" || c.Name == "" || c.Execute == nil || c.Category == "" {
			t.Errorf("incomplete command %+v", c.ID)
		}
		if seen[c.ID] {
			t.Errorf("duplicate id %s", c.ID)
		}
		seen[c.ID] = true
		if getCommand(r, c.ID) == nil {
			t.Errorf("Get(%s) nil", c.ID)
		}
	}
	if getCommand(r, "nope") != nil {
		t.Error("Get of unknown id must be nil")
	}
	if len(seen) < 10 {
		t.Errorf("suspiciously few commands: %d", len(seen))
	}
}

func TestRegistryExecuteNeverPanicsAcrossContexts(t *testing.T) {
	r := defaultRegistry()
	ctxs := map[string]Context{
		"empty":   {},
		"project": {IsProject: true},
		"full":    {IsProject: true, HasState: true, HasSelection: true, SelectedText: "x", CurrentFile: "a.md", EditorDirty: true},
	}
	for _, c := range r.All() {
		for name, ctx := range ctxs {
			ctx := ctx
			res := c.Execute(&ctx)
			if res.Type == ResultError && res.Content == "" {
				t.Errorf("%s/%s: error without message", c.ID, name)
			}
			if res.Type != ResultError && res.Intent == nil {
				t.Errorf("%s/%s: neither error nor intent: %+v", c.ID, name, res)
			}
		}
	}
}

func TestProjectOnlyCommandsGuardIsProject(t *testing.T) {
	r := defaultRegistry()
	for _, id := range []string{"chapter.new", "chapter.list", "manuscript.wordcount", "manuscript.compile", "manuscript.compile-force", "state.init", "state.show"} {
		res := getCommand(r, id).Execute(&Context{HasState: true})
		if res.Type != ResultError || !strings.Contains(res.Content, "project") {
			t.Errorf("%s outside project = %+v", id, res)
		}
	}
	if res := getCommand(r, "state.show").Execute(&Context{IsProject: true}); res.Type != ResultError {
		t.Errorf("state.show without state = %+v", res)
	}
	if res := getCommand(r, "state.show").Execute(&Context{IsProject: true, HasState: true}); res.Intent != (PaneIntent{Pane: PaneState}) {
		t.Errorf("state.show = %+v", res)
	}
}

func TestSelectionCommandsRequireNonEmptySelection(t *testing.T) {
	r := defaultRegistry()
	for _, id := range []string{"state.add-character", "state.add-location", "state.add-timeline"} {
		c := getCommand(r, id)
		for _, ctx := range []Context{
			{HasState: true},
			{HasState: true, HasSelection: true, SelectedText: ""},
			{HasState: true, HasSelection: true, SelectedText: "  \n\t"},
			{HasSelection: true, SelectedText: "Ann"},
		} {
			ctx := ctx
			if res := c.Execute(&ctx); res.Type != ResultError || res.Intent != nil {
				t.Errorf("%s %+v => %+v", id, ctx, res)
			}
		}
		if res := c.Execute(&Context{HasState: true, HasSelection: true, SelectedText: "Ann"}); res.Intent == nil {
			t.Errorf("%s valid selection gave no intent", id)
		}
	}
}

func TestDirtyGuards(t *testing.T) {
	r := defaultRegistry()
	for _, id := range []string{"project.new", "project.open", "file.close"} {
		if res := getCommand(r, id).Execute(&Context{EditorDirty: true}); res.Type != ResultError {
			t.Errorf("%s dirty = %+v", id, res)
		}
		if res := getCommand(r, id).Execute(&Context{}); res.Intent == nil {
			t.Errorf("%s clean = %+v", id, res)
		}
	}
	if res := getCommand(r, "chapter.new").Execute(&Context{IsProject: true, EditorDirty: true}); res.Type != ResultError {
		t.Errorf("chapter.new dirty = %+v", res)
	}
}

func TestRegisterGetValidAfterGrowth(t *testing.T) {
	r := NewRegistry()
	for i := 0; i < 50; i++ {
		r.Register(Command{Info: Info{ID: string(rune('a'+i%26)) + string(rune('A'+i/26))}})
	}
	if getCommand(r, "aA") == nil || getCommand(r, "bB") == nil {
		t.Error("Get lost entries after growth")
	}
}
