package project

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func compileGuardProject(t *testing.T) *Project {
	t.Helper()
	return projectWithChapters(t, map[string]string{
		"001_a.md": "chapter a\n",
		"002_b.md": "chapter b\n",
	})
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s should not exist, Lstat err = %v", path, err)
	}
}

func assertRefusal(t *testing.T, err error, want CompileRefusal) {
	t.Helper()
	var refused *CompileRefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v, want *CompileRefusedError", err)
	}
	if refused.Reason != want {
		t.Fatalf("refusal reason = %v, want %v (%v)", refused.Reason, want, err)
	}
}

func TestCompileFirstRunWritesManuscriptAndRecord(t *testing.T) {
	p := compileGuardProject(t)
	want, err := p.CompileWithOverlay("", "")
	if err != nil {
		t.Fatal(err)
	}
	path, err := p.CompileToFileWithOverlay("", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, path); got != want {
		t.Fatalf("manuscript = %q, want exactly the compiled text %q", got, want)
	}
	rec := filepath.Join(p.Root, ".manuscript.md.compile.json")
	info, err := os.Stat(rec)
	if err != nil {
		t.Fatalf("record missing: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("record mode = %v, want 0600", info.Mode().Perm())
	}
	sum := sha256.Sum256([]byte(want))
	if got := p.readCompileRecord(); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("recorded hash = %q, want %x", got, sum)
	}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	for _, e := range p.ListFiles() {
		if e.Name == ".manuscript.md.compile.json" {
			t.Fatal("record must stay out of the project listing")
		}
	}
}

func TestCompileRecompilesItsOwnOutputWithoutForce(t *testing.T) {
	p := compileGuardProject(t)
	path, err := p.CompileToFileWithOverlay("", "", false)
	if err != nil {
		t.Fatal(err)
	}
	first := mustRead(t, path)
	if err := os.WriteFile(filepath.Join(p.Root, "chapters", "001_a.md"), []byte("rewritten\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want, err := p.CompileWithOverlay("", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.CompileToFileWithOverlay("", "", false); err != nil {
		t.Fatalf("recompiling unmodified output refused: %v", err)
	}
	if got := mustRead(t, path); got == first || got != want {
		t.Fatalf("manuscript after recompile = %q", got)
	}
	if got := mustRead(t, path+".bak"); got != first {
		t.Fatalf(".bak = %q, want first compile %q", got, first)
	}
}

func TestCompileRefusesHandWrittenManuscript(t *testing.T) {
	p := compileGuardProject(t)
	path := p.CompiledPath()
	if err := os.WriteFile(path, []byte("MINE"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		_, err := p.CompileToFileWithOverlay("", "", false)
		assertRefusal(t, err, CompileNotRecorded)
		if got := mustRead(t, path); got != "MINE" {
			t.Fatalf("run %d: manuscript = %q, want MINE", i+1, got)
		}
		assertAbsent(t, path+".bak")
		assertAbsent(t, p.compileRecordPath())
	}
}

func TestCompileRefusalTellsTheUserWhatToDo(t *testing.T) {
	for _, reason := range []CompileRefusal{CompileNotRecorded, CompileChanged} {
		msg := (&CompileRefusedError{Path: "/x/manuscript.md", Reason: reason}).Error()
		for _, want := range []string{"manuscript.md", "rename", ":Compile!", ".bak"} {
			if !strings.Contains(msg, want) {
				t.Errorf("reason %v message %q lacks %q", reason, msg, want)
			}
		}
		// The status bar is one row and clips; the remedy must fit in 80 columns.
		if n := utf8.RuneCountInString(msg); n > 78 {
			t.Errorf("reason %v message is %d columns, want at most 78: %q", reason, n, msg)
		}
		if !strings.HasPrefix(msg, "Not compiled:") {
			t.Errorf("reason %v message %q does not say nothing was compiled", reason, msg)
		}
	}
}

func TestCompileRefusesManuscriptChangedSinceCompile(t *testing.T) {
	p := compileGuardProject(t)
	path, err := p.CompileToFileWithOverlay("", "", false)
	if err != nil {
		t.Fatal(err)
	}
	edited := mustRead(t, path) + "my own paragraph\n"
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = p.CompileToFileWithOverlay("", "", false)
	assertRefusal(t, err, CompileChanged)
	if got := mustRead(t, path); got != edited {
		t.Fatalf("edited manuscript changed: %q", got)
	}
	assertAbsent(t, path+".bak")
}

func TestCompileTreatsMissingOrBadRecordAsNotOurs(t *testing.T) {
	cases := map[string]func(t *testing.T, p *Project, rec, good string){
		"deleted": func(t *testing.T, p *Project, rec, good string) {
			if err := os.Remove(rec); err != nil {
				t.Fatal(err)
			}
		},
		"garbage": func(t *testing.T, p *Project, rec, good string) {
			if err := os.WriteFile(rec, []byte("garbage"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"short hash": func(t *testing.T, p *Project, rec, good string) {
			if err := os.WriteFile(rec, []byte(`{"sha256":"abc"}`), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"uppercase hash": func(t *testing.T, p *Project, rec, good string) {
			data := `{"sha256":"` + upper(good) + `"}`
			if err := os.WriteFile(rec, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"directory": func(t *testing.T, p *Project, rec, good string) {
			if err := os.Remove(rec); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(rec, 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"symlink": func(t *testing.T, p *Project, rec, good string) {
			if runtime.GOOS == "windows" {
				t.Skip("symlinks need privileges on Windows")
			}
			target := filepath.Join(t.TempDir(), "elsewhere.json")
			if err := os.WriteFile(target, []byte(`{"sha256":"`+good+`"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(rec); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, rec); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			p := compileGuardProject(t)
			path, err := p.CompileToFileWithOverlay("", "", false)
			if err != nil {
				t.Fatal(err)
			}
			before := mustRead(t, path)
			sum := sha256.Sum256([]byte(before))
			damage(t, p, p.compileRecordPath(), hex.EncodeToString(sum[:]))
			_, err = p.CompileToFileWithOverlay("", "", false)
			assertRefusal(t, err, CompileNotRecorded)
			if got := mustRead(t, path); got != before {
				t.Fatalf("manuscript changed to %q", got)
			}
			assertAbsent(t, path+".bak")
		})
	}
}

func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'f' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

func TestCompileForceReplacesKeepingBak(t *testing.T) {
	p := compileGuardProject(t)
	path := p.CompiledPath()
	if err := os.WriteFile(path, []byte("MINE"), 0o644); err != nil {
		t.Fatal(err)
	}
	want, err := p.CompileWithOverlay("", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.CompileToFileWithOverlay("", "", true); err != nil {
		t.Fatalf("forced compile failed: %v", err)
	}
	if got := mustRead(t, path); got != want {
		t.Fatalf("manuscript = %q, want %q", got, want)
	}
	if got := mustRead(t, path+".bak"); got != "MINE" {
		t.Fatalf(".bak = %q, want MINE", got)
	}
	sum := sha256.Sum256([]byte(want))
	if got := p.readCompileRecord(); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("recorded hash = %q", got)
	}
	if _, err := p.CompileToFileWithOverlay("", "", false); err != nil {
		t.Fatalf("compile after force refused: %v", err)
	}
}
