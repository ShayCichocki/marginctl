package project

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func recoveryRoot(t *testing.T) (root, dir string) {
	t.Helper()
	root = t.TempDir()
	dir = filepath.Join(root, "chapters")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	return root, dir
}

func openRecoveryProject(t *testing.T, root string) *Project {
	t.Helper()
	p := New()
	if err := p.Open(root); err != nil {
		t.Fatal(err)
	}
	return p
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRecoverRestoresCleanInterruptedRenumber(t *testing.T) {
	root, dir := recoveryRoot(t)
	covWrite(t, filepath.Join(dir, ".marginctl-order-0-001_A.md"), "AAA\n", 0644)
	covWrite(t, filepath.Join(dir, "..marginctl-order-0-001_A.md.notes.json"), `["a"]`, 0600)
	covWrite(t, filepath.Join(dir, ".marginctl-order-1-002_B.md"), "BBB\n", 0644)

	p := openRecoveryProject(t, root)
	if n := len(p.ListChapters()); n != 0 {
		t.Fatalf("after Open chapters = %d, want 0 (the interrupted state hides them)", n)
	}

	rec := p.RecoverInterruptedRenumber()
	if want := []string{"001_A.md", "002_B.md"}; !reflect.DeepEqual(rec.Restored, want) {
		t.Fatalf("Restored = %v, want %v", rec.Restored, want)
	}
	if len(rec.Left) != 0 {
		t.Fatalf("Left = %v, want none", rec.Left)
	}
	if !rec.Notify {
		t.Fatal("Notify = false, want true: the user must hear about a restore")
	}
	covAssertNames(t, p, []string{"001_A.md", "002_B.md"})
	if got := readFile(t, filepath.Join(dir, "001_A.md")); got != "AAA\n" {
		t.Fatalf("001_A.md = %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "002_B.md")); got != "BBB\n" {
		t.Fatalf("002_B.md = %q", got)
	}
	notes := filepath.Join(dir, ".001_A.md.notes.json")
	if got := readFile(t, notes); got != `["a"]` {
		t.Fatalf("notes = %q", got)
	}
	if left, _ := stagingLeftovers(dir); len(left) != 0 {
		t.Fatalf("staging names remain: %v", left)
	}
	if !strings.Contains(rec.Summary(), "Restored 2 chapter") {
		t.Fatalf("Summary = %q", rec.Summary())
	}
}

func TestRecoverLeavesConflictUntouched(t *testing.T) {
	root, dir := recoveryRoot(t)
	covWrite(t, filepath.Join(dir, "001_A.md"), "NEW", 0644)
	covWrite(t, filepath.Join(dir, ".marginctl-order-0-001_A.md"), "OLD", 0644)
	covWrite(t, filepath.Join(dir, "..marginctl-order-0-001_A.md.notes.json"), `["old"]`, 0600)

	p := openRecoveryProject(t, root)
	before := covSnapshot(t, root)
	rec := p.RecoverInterruptedRenumber()
	covAssertUnchanged(t, root, before)

	if len(rec.Restored) != 0 {
		t.Fatalf("Restored = %v, want none", rec.Restored)
	}
	var names []string
	for _, f := range rec.Left {
		names = append(names, f.Name)
	}
	want := []string{".marginctl-order-0-001_A.md", "..marginctl-order-0-001_A.md.notes.json"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("Left names = %v, want %v", names, want)
	}
	if !strings.Contains(rec.Left[0].Reason, "taken") {
		t.Fatalf("reason = %q, want it to say the name is taken", rec.Left[0].Reason)
	}
	if !rec.Notify {
		t.Fatal("Notify = false, want true")
	}
	d := rec.Details()
	if !strings.Contains(d, ".marginctl-order-0-001_A.md") || !strings.Contains(d, "rename") {
		t.Fatalf("Details = %q, want the file name and what to do", d)
	}
	if strings.Contains(rec.Summary(), "\n") {
		t.Fatalf("Summary has a newline: %q", rec.Summary())
	}
	covAssertNames(t, p, []string{"001_A.md"})

	if again := p.RecoverInterruptedRenumber(); again.Notify {
		t.Fatal("second recovery of the same leftovers notifies again, want it quiet")
	}
	covAssertUnchanged(t, root, before)
}

func TestRecoverPartiallyCommittedRenumber(t *testing.T) {
	root, dir := recoveryRoot(t)
	covWrite(t, filepath.Join(dir, "002_Interlude.md"), "AAA", 0644)
	covWrite(t, filepath.Join(dir, ".marginctl-order-1-002_Interlude.md"), "BBB", 0644)
	covWrite(t, filepath.Join(dir, ".marginctl-order-2-003_X.md"), "CCC", 0644)
	covWrite(t, filepath.Join(dir, "..marginctl-order-2-003_X.md.notes.json"), `["x"]`, 0600)
	covWrite(t, filepath.Join(dir, "..marginctl-order-5-009_Z.md.notes.json"), `["z"]`, 0600)

	p := openRecoveryProject(t, root)
	rec := p.RecoverInterruptedRenumber()

	if want := []string{"003_X.md"}; !reflect.DeepEqual(rec.Restored, want) {
		t.Fatalf("Restored = %v, want %v", rec.Restored, want)
	}
	reasons := map[string]string{}
	for _, f := range rec.Left {
		reasons[f.Name] = f.Reason
	}
	if !strings.Contains(reasons[".marginctl-order-1-002_Interlude.md"], "taken") {
		t.Fatalf("BBB reason = %q", reasons[".marginctl-order-1-002_Interlude.md"])
	}
	if !strings.Contains(reasons["..marginctl-order-5-009_Z.md.notes.json"], "without their chapter") {
		t.Fatalf("orphan notes reason = %q", reasons["..marginctl-order-5-009_Z.md.notes.json"])
	}
	for path, want := range map[string]string{
		filepath.Join(dir, "002_Interlude.md"):                        "AAA",
		filepath.Join(dir, ".marginctl-order-1-002_Interlude.md"):     "BBB",
		filepath.Join(dir, "003_X.md"):                                "CCC",
		filepath.Join(dir, ".003_X.md.notes.json"):                    `["x"]`,
		filepath.Join(dir, "..marginctl-order-5-009_Z.md.notes.json"): `["z"]`,
	} {
		if got := readFile(t, path); got != want {
			t.Fatalf("%s = %q, want %q", filepath.Base(path), got, want)
		}
	}
	covAssertNames(t, p, []string{"002_Interlude.md", "003_X.md"})
}

func TestRecoverRefusesDuplicateClaims(t *testing.T) {
	root, dir := recoveryRoot(t)
	covWrite(t, filepath.Join(dir, ".marginctl-order-0-001_A.md"), "ONE", 0644)
	covWrite(t, filepath.Join(dir, ".marginctl-order-3-001_A.md"), "TWO", 0644)

	p := openRecoveryProject(t, root)
	before := covSnapshot(t, root)
	rec := p.RecoverInterruptedRenumber()
	covAssertUnchanged(t, root, before)
	if len(rec.Restored) != 0 || len(rec.Left) != 2 {
		t.Fatalf("Restored = %v, Left = %v; want nothing restored and both left", rec.Restored, rec.Left)
	}
	for _, f := range rec.Left {
		if !strings.Contains(f.Reason, "same original name") {
			t.Fatalf("reason = %q", f.Reason)
		}
	}
}

func TestRecoverIgnoresNonRegularLeftovers(t *testing.T) {
	root, dir := recoveryRoot(t)
	if err := os.Mkdir(filepath.Join(dir, ".marginctl-order-0-001_Dir.md"), 0755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		target := filepath.Join(root, "outside.md")
		covWrite(t, target, "OUTSIDE", 0644)
		if err := os.Symlink(target, filepath.Join(dir, ".marginctl-order-1-002_Link.md")); err != nil {
			t.Fatal(err)
		}
	}
	p := openRecoveryProject(t, root)
	before := covSnapshot(t, root)
	rec := p.RecoverInterruptedRenumber()
	covAssertUnchanged(t, root, before)
	if len(rec.Restored) != 0 {
		t.Fatalf("Restored = %v, want none", rec.Restored)
	}
	for _, f := range rec.Left {
		if f.Reason != "not a regular file" {
			t.Fatalf("%s reason = %q", f.Name, f.Reason)
		}
	}
	if len(rec.Left) == 0 || !rec.Notify {
		t.Fatalf("Left = %v, Notify = %v; want them reported", rec.Left, rec.Notify)
	}
}

func TestRecoverOutsideProjectIsNoop(t *testing.T) {
	root := t.TempDir()
	covWrite(t, filepath.Join(root, ".marginctl-order-0-001_A.md"), "AAA", 0644)
	p := openRecoveryProject(t, root)
	before := covSnapshot(t, root)
	rec := p.RecoverInterruptedRenumber()
	if !reflect.DeepEqual(rec, RenumberRecovery{}) {
		t.Fatalf("recovery = %+v, want zero value", rec)
	}
	covAssertUnchanged(t, root, before)
}

func TestRecoverRestoresNothingWhenNoLeftovers(t *testing.T) {
	root, dir := recoveryRoot(t)
	covWrite(t, filepath.Join(dir, "001_A.md"), "AAA", 0644)
	p := openRecoveryProject(t, root)
	if rec := p.RecoverInterruptedRenumber(); rec.Notify || len(rec.Restored) != 0 || len(rec.Left) != 0 {
		t.Fatalf("recovery = %+v, want nothing", rec)
	}
}
