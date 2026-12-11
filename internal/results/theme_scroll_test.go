package results

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/theme"
)

func key(s string) tea.KeyMsg {
	switch s {
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func press(m Model, keys ...string) Model {
	for _, k := range keys {
		m, _ = m.Update(key(k))
	}
	return m
}

func TestLightPaletteChangesRenderedResults(t *testing.T) {
	trueColor(t)
	res := command.Result{Type: command.ResultDiff, OriginalText: "same\nold words", ProposedText: "same\nnew words"}
	dark := New()
	dark.SetSize(40, 10)
	dark.Show(res)
	light := NewWithStyles(theme.NewStyles(theme.Light()))
	light.SetSize(40, 10)
	light.Show(res)

	dv, lv := dark.View(), light.View()
	if dv == lv {
		t.Fatal("light palette did not change the rendered output")
	}
	// Light panel background #F3F4F6 and removed colour #B91C1C.
	if !strings.Contains(lv, "48;2;243;243;246") || !strings.Contains(lv, "38;2;185;28;28") {
		t.Fatalf("light view lacks the light palette colours: %q", lv)
	}
	if strings.Contains(lv, "48;2;31;40;55") || strings.Contains(lv, ansiRed) {
		t.Fatalf("light view still uses the default palette: %q", lv)
	}
}

func searchResult(n int) command.Result {
	r := command.Result{Type: command.ResultList}
	for i := 0; i < n; i++ {
		r.Items = append(r.Items, fmt.Sprintf("c.md:%d  hit number %d", i+1, i))
		r.SearchTargets = append(r.SearchTargets, command.SearchTarget{Path: "c.md", Line: i + 1})
	}
	return r
}

func TestSearchSelectionScrollsWithJAndK(t *testing.T) {
	m := New()
	m.SetSize(40, 6) // 4 body rows
	m.Show(searchResult(20))
	if v := plain(m.View()); !strings.Contains(v, "hit number 0") {
		t.Fatalf("first hit not shown:\n%s", v)
	}
	m = press(m, "j", "j", "j", "j", "j", "j")
	v := plain(m.View())
	if !strings.Contains(v, "hit number 6") || strings.Contains(v, "hit number 0\n") {
		t.Fatalf("view did not follow selection down:\n%s", v)
	}
	if m.selIdx != 6 || m.scrollPos != 3 {
		t.Fatalf("selIdx=%d scrollPos=%d", m.selIdx, m.scrollPos)
	}
	m = press(m, "k", "k", "k", "k", "k", "k")
	v = plain(m.View())
	if !strings.Contains(v, "hit number 0") || m.scrollPos != 0 {
		t.Fatalf("view did not follow selection up (scrollPos=%d):\n%s", m.scrollPos, v)
	}
	m = press(m, "down", "down", "up")
	if m.selIdx != 1 {
		t.Fatalf("arrow keys: selIdx=%d", m.selIdx)
	}
}

func TestSearchEnterOpensSelectedMatch(t *testing.T) {
	m := New()
	m.SetSize(40, 6)
	m.Show(searchResult(5))
	m = press(m, "j", "j")
	next, cmd := m.Update(key("enter"))
	msg, ok := cmd().(OpenMatchMsg)
	if !ok || msg.Path != "c.md" || msg.Line != 3 {
		t.Fatalf("enter produced %#v", msg)
	}
	if next.Visible() {
		t.Fatal("pane should close after opening a match")
	}
}

func TestTextScrollKeysMoveTheVisibleWindow(t *testing.T) {
	var lines []string
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	m := New()
	m.SetSize(30, 6)
	m.Show(command.Result{Type: command.ResultText, Content: strings.Join(lines, "\n")})
	m = press(m, "j", "j")
	if v := plain(m.View()); !strings.Contains(v, "line 2") || strings.Contains(v, "line 0\n") {
		t.Fatalf("j did not scroll:\n%s", v)
	}
	m = press(m, "k")
	if v := plain(m.View()); !strings.Contains(v, "line 1") {
		t.Fatalf("k did not scroll back:\n%s", v)
	}
	m = press(m, "G")
	if v := plain(m.View()); !strings.Contains(v, "line 19") {
		t.Fatalf("G did not jump to the end:\n%s", v)
	}
	m = press(m, "j") // past the end stays put
	if m.scrollPos != len(m.lines)-m.bodyHeight() {
		t.Fatalf("scrolled past the end: %d", m.scrollPos)
	}
	m = press(m, "g")
	if v := plain(m.View()); !strings.Contains(v, "line 0") {
		t.Fatalf("g did not return to the top:\n%s", v)
	}
}

func TestEscAndQCloseThePane(t *testing.T) {
	for _, k := range []string{"esc", "q"} {
		m := New()
		m.SetSize(30, 6)
		m.Show(command.Result{Type: command.ResultText, Content: "x"})
		next, cmd := m.Update(key(k))
		if next.Visible() || next.View() != "" {
			t.Fatalf("%s did not close the pane", k)
		}
		if _, ok := cmd().(ResultsClosedMsg); !ok {
			t.Fatalf("%s did not emit ResultsClosedMsg", k)
		}
	}
}

func TestAcceptRejectKeysOnProposals(t *testing.T) {
	diff := command.Result{Type: command.ResultDiff, OriginalText: "a", ProposedText: "b", StartLine: 2}
	m := New()
	m.SetSize(40, 8)
	m.ShowAction(diff, 7, command.Operation{})
	_, cmd := m.Update(key("y"))
	if acc, ok := cmd().(DiffAcceptedMsg); !ok || acc.ActionID != 7 || acc.ProposedText != "b" || acc.StartLine != 2 {
		t.Fatalf("accept = %#v", acc)
	}
	m.ShowAction(diff, 7, command.Operation{})
	_, cmd = m.Update(key("n"))
	if rej, ok := cmd().(DiffRejectedMsg); !ok || rej.ActionID != 7 {
		t.Fatalf("reject = %#v", rej)
	}
	m.ShowAction(command.Result{Type: command.ResultVoiceGuide, ProposedText: "voice"}, 9, command.Operation{})
	_, cmd = m.Update(key("y"))
	if vg, ok := cmd().(VoiceGuideAcceptedMsg); !ok || vg.Content != "voice" || vg.ActionID != 9 {
		t.Fatalf("voice accept = %#v", vg)
	}
}

func TestStaleAndReviewOnlyIgnoreDecisionKeys(t *testing.T) {
	m := New()
	m.SetSize(40, 8)
	m.ShowAction(command.Result{Type: command.ResultText, Content: "report"}, 1, command.Operation{RequestID: 1})
	m.MarkStale()
	if !strings.Contains(plain(m.View()), "STALE") {
		t.Fatalf("stale footer missing:\n%s", plain(m.View()))
	}
	if _, cmd := m.Update(key("y")); cmd != nil {
		t.Fatal("y must be ignored on a stale result")
	}

	r := New()
	r.SetSize(40, 8)
	r.Show(command.Result{Type: command.ResultDiff, OriginalText: "a", ProposedText: "b", ReviewOnly: true})
	for _, k := range []string{"y", "n", "q"} {
		next, cmd := r.Update(key(k))
		if cmd != nil || !next.Visible() {
			t.Fatalf("%s must be left to the app on a review-only result", k)
		}
	}
}

func TestUnfocusedOrHiddenPaneIgnoresKeys(t *testing.T) {
	m := New()
	m.SetSize(30, 6)
	if _, cmd := m.Update(key("q")); cmd != nil {
		t.Fatal("hidden pane handled a key")
	}
	m.Show(command.Result{Type: command.ResultText, Content: "x"})
	m.Blur()
	if next, cmd := m.Update(key("q")); cmd != nil || !next.Visible() {
		t.Fatal("blurred pane handled a key")
	}
}
