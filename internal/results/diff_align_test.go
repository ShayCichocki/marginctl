package results

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ShayCichocki/marginctl/internal/command"
)

func TestDiffKeepsParagraphBreaksInBothModes(t *testing.T) {
	orig := "First paragraph here.\n\nSecond paragraph old."
	prop := "First paragraph here.\n\nSecond paragraph new."
	for _, width := range []int{40, 100} {
		m := New()
		m.SetSize(width, 14)
		m.Show(command.Result{Type: command.ResultDiff, OriginalText: orig, ProposedText: prop})
		rows := bodyRows(m.View())
		first, second := -1, -1
		for i, r := range rows {
			p := plain(r)
			if strings.Contains(p, "First paragraph") {
				first = i
			}
			if strings.Contains(p, "Second paragraph") && second < 0 {
				second = i
			}
		}
		if first < 0 || second-first != 2 {
			t.Fatalf("width %d: blank line between paragraphs lost (first=%d second=%d)\n%s", width, first, second, plain(m.View()))
		}
	}
}

func TestInsertedLineDoesNotMarkLaterLinesChanged(t *testing.T) {
	rows := diffRows("one\ntwo\nthree\nfour", "one\nINSERTED\ntwo\nthree\nfour")
	var changed []diffRow
	for _, r := range rows {
		if r.leftKind != rowContext || r.rightKind != rowContext {
			changed = append(changed, r)
		}
	}
	if len(changed) != 1 || changed[0].hasLeft || changed[0].right != "{+INSERTED+}" {
		t.Fatalf("want exactly the inserted line changed, got %+v", changed)
	}

	m := New()
	m.SetSize(40, 14)
	m.Show(command.Result{Type: command.ResultDiff, OriginalText: "one\ntwo\nthree\nfour", ProposedText: "one\nINSERTED\ntwo\nthree\nfour"})
	view := plain(m.View())
	if strings.Contains(view, "- two") || strings.Contains(view, "- three") || !strings.Contains(view, "  three") {
		t.Fatalf("later lines shown as changed:\n%s", view)
	}
}

func TestDiffRowsPairReplacedLines(t *testing.T) {
	rows := diffRows("a\nb c\nz", "a\nb d\nz")
	if len(rows) != 3 || rows[1].left != "b [-c-]" || rows[1].right != "b {+d+}" {
		t.Fatalf("rows = %+v", rows)
	}
}

func bigText(n int, tag string) string {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteByte(' ')
		}
		fmt.Fprintf(&sb, "%s%d", tag, i)
	}
	return sb.String()
}

func TestWordDiffHugeInputsStayBounded(t *testing.T) {
	a, b := bigText(20000, "a"), bigText(20000, "b")
	start := time.Now()
	edits := wordDiff(a, b)
	if time.Since(start) > 5*time.Second {
		t.Fatalf("wordDiff on 20000x20000 words took %v", time.Since(start))
	}
	var removed, added int
	for _, e := range edits {
		switch e.kind {
		case remove:
			removed++
		case add:
			added++
		}
	}
	if removed != 20000 || added != 20000 {
		t.Fatalf("removed=%d added=%d", removed, added)
	}
}

func TestWordDiffFallbackStillKeepsSharedEnds(t *testing.T) {
	a := "start " + bigText(5000, "a") + " end"
	b := "start " + bigText(5000, "b") + " end"
	edits := wordDiff(a, b)
	if edits[0] != (wordEdit{equal, "start"}) || edits[len(edits)-1] != (wordEdit{equal, "end"}) {
		t.Fatalf("shared prefix/suffix lost: first=%v last=%v", edits[0], edits[len(edits)-1])
	}
}

func TestResizeDoesNotRecomputeDiff(t *testing.T) {
	m := New()
	m.SetSize(100, 14)
	m.Show(command.Result{Type: command.ResultDiff, OriginalText: "a b\nc", ProposedText: "a x\nc"})
	before := &m.diff[0]
	m.SetSize(50, 14)
	m.SetSize(120, 14)
	m.MarkEarlierRevision()
	if &m.diff[0] != before {
		t.Fatal("diff was recomputed on rebuild")
	}
}

func BenchmarkWordDiff(b *testing.B) {
	x, y := bigText(2000, "a")+" "+bigText(500, "c"), bigText(2000, "b")+" "+bigText(500, "c")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		wordDiff(x, y)
	}
}

func BenchmarkWordDiffSmallEdit(b *testing.B) {
	x := bigText(3000, "w")
	y := strings.Replace(x, "w1500", "changed", 1)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		wordDiff(x, y)
	}
}
