package app

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
)

// dumpValue writes a deterministic description of v, following pointers (each
// address once), so two dumps differ when anything reachable from v changed.
func dumpValue(b *strings.Builder, v reflect.Value, seen map[uintptr]bool) {
	switch v.Kind() {
	case reflect.Invalid:
		b.WriteString("<invalid>")
	case reflect.Bool:
		fmt.Fprint(b, v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		fmt.Fprint(b, v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		fmt.Fprint(b, v.Uint())
	case reflect.Float32, reflect.Float64:
		fmt.Fprint(b, v.Float())
	case reflect.Complex64, reflect.Complex128:
		fmt.Fprint(b, v.Complex())
	case reflect.String:
		fmt.Fprintf(b, "%q", v.String())
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		fmt.Fprintf(b, "%s@%x", v.Kind(), v.Pointer())
	case reflect.Pointer:
		if v.IsNil() {
			b.WriteString("nil")
			return
		}
		p := v.Pointer()
		fmt.Fprintf(b, "&%x", p)
		if seen[p] {
			return
		}
		seen[p] = true
		dumpValue(b, v.Elem(), seen)
	case reflect.Interface:
		if v.IsNil() {
			b.WriteString("nil")
			return
		}
		b.WriteString(v.Elem().Type().String())
		dumpValue(b, v.Elem(), seen)
	case reflect.Struct:
		b.WriteString("{")
		for i := 0; i < v.NumField(); i++ {
			b.WriteString(v.Type().Field(i).Name + ":")
			dumpValue(b, v.Field(i), seen)
			b.WriteString(",")
		}
		b.WriteString("}")
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			b.WriteString("nil")
			return
		}
		b.WriteString("[")
		for i := 0; i < v.Len(); i++ {
			dumpValue(b, v.Index(i), seen)
			b.WriteString(",")
		}
		b.WriteString("]")
	case reflect.Map:
		entries := make([]string, 0, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			var e strings.Builder
			dumpValue(&e, iter.Key(), seen)
			e.WriteString(":")
			dumpValue(&e, iter.Value(), seen)
			entries = append(entries, e.String())
		}
		sort.Strings(entries)
		b.WriteString("map[" + strings.Join(entries, ",") + "]")
	default:
		fmt.Fprintf(b, "<%s>", v.Kind())
	}
}

func dumpModel(m *Model) string {
	var b strings.Builder
	dumpValue(&b, reflect.ValueOf(m).Elem(), map[uintptr]bool{})
	return b.String()
}

// View writes no state: rendering twice changes nothing reachable from the
// model and draws the same frame, with a prompt open (the cached frame and the
// hint beside the input) and without one (the recovery alert, results pane,
// and navigator).
func TestViewLeavesTheModelUnchanged(t *testing.T) {
	root, ch1, _ := recoveryProject(t)
	plantSwap(t, ch1, "OLD CRASH") // a real offer, so the header draws the alert
	m := startRecoverySession(t, root)
	m = runColon(m, "ShowOutline")
	m = update(m, tea.KeyMsg{Type: tea.KeyEscape})
	m.showResult(command.Result{Type: command.ResultText, Content: "report"})
	states := map[string]Model{"panes": m}

	p := update(m, keyRunes(":"))
	p = typeText(p, "Wor")
	p = update(p, tea.KeyMsg{Type: tea.KeyTab})
	p.setErrorNotice("prompt feedback")
	states["prompt"] = p

	for name, s := range states {
		before := dumpModel(&s)
		first, second := s.View(), s.View()
		if first != second {
			t.Fatalf("%s: two renders differ", name)
		}
		if !strings.Contains(first, "RECOVERY PENDING") || !strings.Contains(first, "report") {
			t.Fatalf("%s: the recovery alert or the results pane is not drawn:\n%s", name, first)
		}
		if after := dumpModel(&s); after != before {
			t.Fatalf("%s: rendering changed the model", name)
		}
	}
}
