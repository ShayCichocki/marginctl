package project

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
)

// Compile concatenates all chapters (in order) into a single Markdown document,
// each separated by a blank line.
func (p *Project) Compile() (string, error) {
	return p.CompileWithOverlay("", "")
}

// CompileWithOverlay is Compile with an optional in-memory chapter overlay.
func (p *Project) CompileWithOverlay(overlayPath, overlayContent string) (string, error) {
	var b strings.Builder
	for i, ch := range p.chapters {
		content := overlayContent
		if overlayPath == "" || !samePath(ch.Path, overlayPath) {
			var err error
			content, err = p.ReadFile(ch.Path)
			if err != nil {
				return "", fmt.Errorf("read %s: %w", ch.Name, err)
			}
		}
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(strings.TrimRight(content, "\n"))
		b.WriteString("\n")
	}
	return b.String(), nil
}

// CompiledPath is where CompileToFile writes the combined manuscript. It lives in
// the project root (not chapters/), so recompiling never reads its own output.
func (p *Project) CompiledPath() string {
	return filepath.Join(p.Root, "manuscript.md")
}

// CompileToFile compiles all chapters and writes them to CompiledPath, keeping a
// .bak of any prior compile, and returns the path written. It refuses to replace
// a manuscript.md that the last compile did not write (see CompileRefusedError).
func (p *Project) CompileToFile() (string, error) {
	return p.CompileToFileWithOverlay("", "", false)
}

// compileRecordPath is the hidden sidecar that holds the hash of the bytes the
// last compile wrote to manuscript.md. The compiled text carries no marker.
func (p *Project) compileRecordPath() string {
	return filepath.Join(p.Root, ".manuscript.md.compile.json")
}

// CompileRefusal says why a compile declined to replace manuscript.md.
type CompileRefusal int

const (
	// CompileNotRecorded means there is no usable record of a compile having
	// written the existing manuscript.md: it may be the author's own file, or it
	// may predate the record.
	CompileNotRecorded CompileRefusal = iota
	// CompileChanged means manuscript.md differs from what the last compile wrote.
	CompileChanged
)

// CompileRefusedError reports that CompileToFileWithOverlay left an existing
// manuscript.md alone. Nothing was written, not even a .bak.
type CompileRefusedError struct {
	Path   string
	Reason CompileRefusal
}

func (e *CompileRefusedError) Error() string {
	name := filepath.Base(e.Path)
	if e.Reason == CompileChanged {
		return "Not compiled: " + name + " was edited; rename it or :Compile! (keeps .bak)"
	}
	return "Not compiled: no record for " + name + "; rename it or :Compile! (keeps .bak)"
}

type compileRecord struct {
	SHA256 string `json:"sha256"`
}

func compileHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// readCompileRecord returns the recorded hash, or "" when the record is
// missing, unreadable, not contained in the project, or malformed.
func (p *Project) readCompileRecord() string {
	data, err := fsutil.ReadFileUnderRoot(p.Root, p.compileRecordPath())
	if err != nil {
		return ""
	}
	var rec compileRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return ""
	}
	if len(rec.SHA256) != sha256.Size*2 || rec.SHA256 != strings.ToLower(rec.SHA256) {
		return ""
	}
	if _, err := hex.DecodeString(rec.SHA256); err != nil {
		return ""
	}
	return rec.SHA256
}

func (p *Project) writeCompileRecord(text []byte) error {
	path, err := fsutil.ContainedPath(p.Root, p.compileRecordPath(), true)
	if err != nil {
		return err
	}
	data, err := json.Marshal(compileRecord{SHA256: compileHash(text)})
	if err != nil {
		return err
	}
	return fsutil.WriteFilePrivate(path, append(data, '\n'))
}

// CompileToFileWithOverlay is CompileToFile with an in-memory chapter overlay.
// An existing manuscript.md is replaced only when its hash matches the record
// of the last compile, or when force is set; otherwise a *CompileRefusedError
// comes back and nothing is written.
func (p *Project) CompileToFileWithOverlay(overlayPath, overlayContent string, force bool) (string, error) {
	text, err := p.CompileWithOverlay(overlayPath, overlayContent)
	if err != nil {
		return "", err
	}
	path := p.CompiledPath()
	existing, err := fsutil.ReadFileUnderRoot(p.Root, path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// First compile: nothing to protect.
	case err != nil:
		return "", err
	case !force:
		recorded := p.readCompileRecord()
		if recorded == "" {
			return "", &CompileRefusedError{Path: path, Reason: CompileNotRecorded}
		}
		if recorded != compileHash(existing) {
			return "", &CompileRefusedError{Path: path, Reason: CompileChanged}
		}
	}
	if err := fsutil.WriteFileUnderRoot(p.Root, path, []byte(text), 0644, true); err != nil {
		return "", err
	}
	if err := p.writeCompileRecord([]byte(text)); err != nil {
		return path, fmt.Errorf("compiled %s but could not record it, so the next :Compile will ask for :Compile!: %w", filepath.Base(path), err)
	}
	return path, nil
}
