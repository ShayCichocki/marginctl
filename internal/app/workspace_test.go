package app

import (
	"reflect"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
)

// appScoped lists the Model fields that deliberately survive a project switch.
// Everything project-scoped belongs in workspace, which OpenPath replaces whole.
var appScoped = map[string]string{
	"headerbar": "chrome", "statusbar": "chrome", "config": "user config", "llmClient": "user config",
	"persistence": "stateless", "styles": "user config",
	"focus": "reset by OpenPath through focusEditor",
	"width": "terminal", "height": "terminal", "layout": "terminal",
	"leftPaneVisible": "layout, restored per project from the session",
	"distractionFree": "layout, restored per project from the session",
	"navWidth":        "layout, restored per project from the session",
	"resultsWidth":    "layout, restored per project from the session",
	"bufferGen":       "generation: must keep counting so stale messages never match",
	"bufferLoadGen":   "generation", "outlineGen": "generation", "projectGen": "generation", "fsGen": "generation",
	"unnamedBufferID": "stable across restarts",
	"nextActionID":    "must keep counting so a late decision never matches a new action",
	"connect":         "app-wide sign-in flow", "connectDeps": "app-wide sign-in flow",
	"bottomBar":     "messages to the user, whatever project they came from",
	"notifications": "messages to the user", "prompt": "the bottom-line prompt",
}

// Every Model field is classified: the embedded workspace (project-scoped) or a
// field listed in appScoped. A new field fails here until someone decides which.
func TestModelFieldsAreClassified(t *testing.T) {
	model := reflect.TypeOf(Model{})
	for i := 0; i < model.NumField(); i++ {
		f := model.Field(i)
		if f.Name == "workspace" {
			continue
		}
		if _, ok := appScoped[f.Name]; !ok {
			t.Errorf("Model.%s is unclassified: move it into workspace (project-scoped) or list it in appScoped", f.Name)
		}
	}
	ws := reflect.TypeOf(workspace{})
	for i := 0; i < ws.NumField(); i++ {
		if _, ok := appScoped[ws.Field(i).Name]; ok {
			t.Errorf("workspace.%s is also listed as app-scoped", ws.Field(i).Name)
		}
	}
	for name := range appScoped {
		if _, ok := model.FieldByName(name); !ok {
			t.Errorf("appScoped lists %s, which Model does not have", name)
		}
	}
}

// Opening a project drops the previous project's decisions and offers.
func TestOpeningAProjectStartsAFreshWorkspace(t *testing.T) {
	m, _, _ := pendingModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 160, Height: 30})
	showTestProposals(t, &m, command.StateProposal{Category: "characters", Name: "Zed", Action: "create", Summary: "new"})
	m.proposalReviewN = 1
	m.recovery = recoveryState{present: true}
	m.pendingResultsFocus, m.pendingPaneFocus = true, true
	m.leftPaneMode = PaneModeState
	oldReq := m.llmReq.id
	root2, _, _ := newTestProject(t)
	if err := m.OpenPath(root2); err != nil {
		t.Fatal(err)
	}
	if m.pendingAction != nil || m.proposalReviewN != 0 || m.recovery.present || m.pendingResultsFocus ||
		m.pendingPaneFocus || m.leftPaneMode != PaneModeOutline || m.results.Visible() || m.llmReq.id <= oldReq {
		t.Fatalf("project-scoped state carried over: pending=%v review=%d recovery=%v focus flags=%v/%v mode=%v results=%v req=%d",
			m.pendingAction, m.proposalReviewN, m.recovery.present, m.pendingResultsFocus, m.pendingPaneFocus,
			m.leftPaneMode, m.results.Visible(), m.llmReq.id)
	}
}

// A navigator that was waiting for focus in one project (the terminal was too
// narrow to draw it) does not take focus in the next project opened.
func TestOpeningAProjectDropsPendingPaneFocus(t *testing.T) {
	m := sizedModel(t)
	m = update(m, tea.WindowSizeMsg{Width: 50, Height: 24})
	m = runColon(m, "ShowChapters")
	if !m.pendingPaneFocus {
		t.Fatal("precondition: the navigator should be waiting for focus")
	}
	root2, _, _ := newTestProject(t)
	if err := m.OpenPath(root2); err != nil {
		t.Fatal(err)
	}
	m = update(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	wantEditorFocus(t, m, "after opening another project and widening")
}
