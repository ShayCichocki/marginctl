package headerbar

import (
	"strings"
	"testing"
)

func TestViewSanitizesTitle(t *testing.T) {
	m := New()
	m.Title = "title\x1b]0;owned\x07"
	m.SetWidth(40)
	if view := m.View(); strings.ContainsAny(view, "\x1b\x07") {
		t.Fatalf("view retained terminal controls: %q", view)
	}
}

func TestViewAlertLeadsAndSurvivesTruncation(t *testing.T) {
	m := New()
	m.Alert = "RECOVERY PENDING"
	m.Project = strings.Repeat("project", 10)
	m.File = strings.Repeat("chapter", 10)
	m.SetWidth(30)
	if view := m.View(); !strings.HasPrefix(strings.TrimSpace(view), "RECOVERY PENDING") {
		t.Fatalf("alert is not leading the truncated header: %q", view)
	}
}
