package results

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
)

func sizedModel() Model {
	m := New()
	m.SetSize(80, 20)
	return m
}

func TestMarkEarlierRevisionShowsNoteOnce(t *testing.T) {
	m := sizedModel()
	m.Show(command.Result{Type: command.ResultText, Content: "body text"})
	m.MarkEarlierRevision()
	m.MarkEarlierRevision()
	view := m.View()
	if n := strings.Count(view, "Note: you edited the text"); n != 1 {
		t.Fatalf("note shown %d times:\n%s", n, view)
	}
	if !strings.Contains(view, "body text") {
		t.Fatalf("body lost:\n%s", view)
	}
}

func TestMarkEarlierRevisionResetByShowAndHide(t *testing.T) {
	m := sizedModel()
	m.Show(command.Result{Type: command.ResultText, Content: "one"})
	m.MarkEarlierRevision()
	m.ShowAction(command.Result{Type: command.ResultText, Content: "two"}, 0, llmcmd.Operation{})
	if strings.Contains(m.View(), "Note: you edited") {
		t.Fatal("ShowAction kept the note")
	}
	m.MarkEarlierRevision()
	m.Hide()
	m.Show(command.Result{Type: command.ResultText, Content: "three"})
	if strings.Contains(m.View(), "Note: you edited") {
		t.Fatal("Hide kept the note")
	}
}

func TestMarkEarlierRevisionVoiceGuideAcceptContentUnchanged(t *testing.T) {
	m := sizedModel()
	op := llmcmd.Operation{RequestID: 1}
	m.ShowAction(command.Result{Type: command.ResultVoiceGuide, ProposedText: "GUIDE"}, 7, op)
	m.MarkEarlierRevision()
	if !strings.Contains(m.View(), "Note: you edited") {
		t.Fatal("note missing")
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if cmd == nil {
		t.Fatal("accept produced no command")
	}
	msg, ok := cmd().(VoiceGuideAcceptedMsg)
	if !ok || msg.Content != "GUIDE" || msg.ActionID != 7 {
		t.Fatalf("accept message = %#v", msg)
	}
}

func TestMarkEarlierRevisionKeptWhileStreaming(t *testing.T) {
	m := sizedModel()
	m.StreamText("a")
	m.MarkEarlierRevision()
	m.AppendStreamText("b\nc")
	view := m.View()
	if n := strings.Count(view, "Note: you edited"); n != 1 {
		t.Fatalf("note shown %d times:\n%s", n, view)
	}
	for _, want := range []string{"ab", "c"} {
		if !strings.Contains(view, want) {
			t.Fatalf("stream tail %q missing:\n%s", want, view)
		}
	}
	if strings.Index(view, "Note: you edited") > strings.Index(view, "ab") {
		t.Fatalf("note is not on top:\n%s", view)
	}
}

func TestMarkEarlierRevisionIgnoredForSelectableList(t *testing.T) {
	m := sizedModel()
	m.Show(command.Result{Type: command.ResultList, Items: []string{"hit one"},
		SearchTargets: []command.SearchTarget{{Path: "/x.md", Line: 1}}})
	m.MarkEarlierRevision()
	if strings.Contains(m.View(), "Note: you edited") {
		t.Fatal("selectable list got the note")
	}
}
