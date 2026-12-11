package project

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
)

// ReplaceResult summarizes a project-wide replace.
type ReplaceResult struct {
	Chapters     int // number of chapter files changed
	Replacements int // total substitutions made
	Files        []ReplaceFileStatus
}

// ReplaceFileStatus records the transaction outcome for one chapter.
type ReplaceFileStatus struct {
	Path     string
	Read     string
	Stage    string
	Commit   string
	Rollback string
}

// ReplaceError retains the complete per-file transaction ledger. NotRestored
// lists (full paths) committed chapters the rollback left alone because they
// changed on disk after this replace wrote them: they hold someone else's
// newer text, not the original and not the replacement.
type ReplaceError struct {
	Cause       error
	Files       []ReplaceFileStatus
	NotRestored []string
}

func (e *ReplaceError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "replace failed: %v", e.Cause)
	if len(e.NotRestored) > 0 {
		names := make([]string, len(e.NotRestored))
		for i, p := range e.NotRestored {
			names[i] = filepath.Base(p)
		}
		fmt.Fprintf(&b, "; not rolled back, because they changed on disk after the replace wrote them: %s; check them by hand",
			strings.Join(names, ", "))
	}
	for _, file := range e.Files {
		fmt.Fprintf(&b, "; %s [read=%s stage=%s commit=%s rollback=%s]",
			filepath.Base(file.Path), file.Read, file.Stage, file.Commit, file.Rollback)
	}
	return b.String()
}

func (e *ReplaceError) Unwrap() error { return e.Cause }

type replaceJournalEntry struct {
	path         string
	original     []byte
	mode         os.FileMode
	fingerprint  fsutil.Fingerprint // the file as read; re-checked before commit
	staged       fsutil.StagedFile
	written      [sha256.Size]byte // hash of the replacement text; re-checked before rollback
	replacements int
	read         string
	stage        string
	commit       string
	rollback     string
}

// CountReplacements reports how many literal occurrences of old exist across all
// chapters (the preview count for :replace). old is matched case-sensitively.
func (p *Project) CountReplacements(old string) (int, error) {
	if old == "" {
		return 0, nil
	}
	total := 0
	for _, ch := range p.chapters {
		content, err := p.ReadFile(ch.Path)
		if err != nil {
			return 0, fmt.Errorf("read %s: %w", ch.Name, err)
		}
		total += strings.Count(content, old)
	}
	return total, nil
}

// ReplaceInChapters replaces every literal occurrence of old as one transaction.
// Every target is read and validated before outputs are staged; commits are
// rolled back from the in-memory journal if any later commit fails. Each
// chapter's strong fingerprint is compared again immediately before its commit,
// so a chapter edited outside marginctl after it was read is never overwritten:
// the transaction stops and rolls back instead. The rollback likewise restores
// a committed chapter only while it still holds exactly what this replace
// wrote; one edited since is left alone and named in ReplaceError.NotRestored.
// (Each check and the write after it are not atomic.)
func (p *Project) ReplaceInChapters(old, replacement string) (ReplaceResult, error) {
	var res ReplaceResult
	if old == "" {
		return res, nil
	}
	journal := make([]replaceJournalEntry, len(p.chapters))
	for i, ch := range p.chapters {
		journal[i] = replaceJournalEntry{path: ch.Path, read: "not attempted", stage: "not needed", commit: "not needed", rollback: "not needed"}
	}
	fail := func(err error) (ReplaceResult, error) {
		res.Files = replaceStatuses(journal)
		var notRestored []string
		for _, entry := range journal {
			if entry.rollback == rollbackChanged {
				notRestored = append(notRestored, entry.path)
			}
		}
		return res, &ReplaceError{Cause: err, Files: res.Files, NotRestored: notRestored}
	}
	for i, ch := range p.chapters {
		journal[i].read = "failed"
		if err := p.injectReplaceFault("read", ch.Path); err != nil {
			return fail(fmt.Errorf("read %s: %w", ch.Name, err))
		}
		path, err := fsutil.ContainedPath(p.Root, ch.Path, false)
		if err != nil {
			return fail(fmt.Errorf("read %s: %w", ch.Name, err))
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			if err == nil {
				err = fmt.Errorf("not a regular file")
			}
			return fail(fmt.Errorf("validate %s: %w", ch.Name, err))
		}
		fp, err := fsutil.FileFingerprint(path)
		if err != nil {
			return fail(fmt.Errorf("read %s: %w", ch.Name, err))
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return fail(fmt.Errorf("read %s: %w", ch.Name, err))
		}
		if !fp.Exists || sha256.Sum256(content) != fp.SHA256 {
			return fail(fmt.Errorf("read %s: %w", ch.Name, errChangedOnDisk))
		}
		journal[i].path = path
		journal[i].original = content
		journal[i].mode = info.Mode()
		journal[i].fingerprint = fp
		journal[i].read = "ok"
		n := strings.Count(string(content), old)
		journal[i].replacements = n
		if n == 0 {
			continue
		}
	}

	for i := range journal {
		entry := &journal[i]
		if entry.replacements == 0 {
			continue
		}
		if err := p.injectReplaceFault("stage", entry.path); err != nil {
			entry.stage = "failed: " + err.Error()
			cleanupReplaceStages(journal)
			return fail(fmt.Errorf("stage %s: %w", filepath.Base(entry.path), err))
		}
		next := []byte(strings.ReplaceAll(string(entry.original), old, replacement))
		entry.written = sha256.Sum256(next)
		staged, err := fsutil.StageFile(entry.path, next, entry.mode.Perm())
		if err != nil {
			entry.stage = "failed: " + err.Error()
			cleanupReplaceStages(journal)
			return fail(fmt.Errorf("stage %s: %w", filepath.Base(entry.path), err))
		}
		entry.staged = staged
		entry.stage = "ok"
		entry.commit = "not attempted"
	}

	committed := make([]int, 0, len(journal))
	for i := range journal {
		entry := &journal[i]
		if entry.replacements == 0 {
			continue
		}
		err := p.commitReplacement(entry)
		if fsutil.Renamed(err) {
			// The new text is in place (even if its directory sync failed),
			// so a rollback must restore it.
			entry.staged = fsutil.StagedFile{}
			entry.commit = "committed"
			committed = append(committed, i)
		}
		if err == nil {
			continue
		}
		cleanupReplaceStages(journal)
		if !fsutil.Renamed(err) {
			entry.commit = "failed: " + err.Error()
		}
		rollbackReplace(p, journal, committed)
		return fail(fmt.Errorf("commit %s: %w", filepath.Base(entry.path), err))
	}
	res.Chapters = len(committed)
	for _, i := range committed {
		res.Replacements += journal[i].replacements
	}
	res.Files = replaceStatuses(journal)
	return res, nil
}

func (p *Project) injectReplaceFault(phase, path string) error {
	if p.replaceFault != nil {
		return p.replaceFault(phase, path)
	}
	return nil
}

// errChangedOnDisk reports a chapter that changed between being read and being
// committed (or while it was being read).
var errChangedOnDisk = errors.New("changed on disk since it was read; nothing of it was overwritten")

// commitReplacement re-checks one staged chapter's containment and strong
// fingerprint, then renames the staged text over it. The check and the rename
// are not atomic, but nothing slower than a rename sits between them.
func (p *Project) commitReplacement(entry *replaceJournalEntry) error {
	if _, err := fsutil.ContainedPath(p.Root, entry.path, false); err != nil {
		return err
	}
	if err := p.injectReplaceFault("commit", entry.path); err != nil {
		return err
	}
	current, err := fsutil.FileFingerprint(entry.path)
	if err != nil {
		return err
	}
	if !current.Equal(entry.fingerprint) {
		return errChangedOnDisk
	}
	return entry.staged.Commit()
}

func cleanupReplaceStages(journal []replaceJournalEntry) {
	for _, entry := range journal {
		_ = entry.staged.Discard()
	}
}

// rollbackChanged is the rollback status of a committed chapter that changed
// on disk after the replace wrote it, and was therefore left alone.
const rollbackChanged = "skipped: changed on disk after the replace wrote it"

func rollbackReplace(p *Project, journal []replaceJournalEntry, committed []int) {
	for i := len(committed) - 1; i >= 0; i-- {
		entry := &journal[committed[i]]
		if err := p.injectReplaceFault("rollback", entry.path); err != nil {
			entry.rollback = "failed: " + err.Error()
			continue
		}
		if _, err := fsutil.ContainedPath(p.Root, entry.path, false); err == nil {
			// Restore only what this replace wrote. A chapter edited since
			// holds newer text than either version: leave it.
			current, fpErr := fsutil.FileFingerprint(entry.path)
			if fpErr != nil {
				entry.rollback = "failed: " + fpErr.Error()
				continue
			}
			if !current.Exists || current.SHA256 != entry.written {
				entry.rollback = rollbackChanged
				continue
			}
			err = fsutil.WriteFile(entry.path, entry.original, entry.mode)
			if err == nil {
				entry.rollback = "restored"
				continue
			}
			entry.rollback = "failed: " + err.Error()
		} else {
			entry.rollback = "failed: " + err.Error()
		}
	}
}

func replaceStatuses(journal []replaceJournalEntry) []ReplaceFileStatus {
	statuses := make([]ReplaceFileStatus, len(journal))
	for i, entry := range journal {
		statuses[i] = ReplaceFileStatus{Path: entry.path, Read: entry.read, Stage: entry.stage, Commit: entry.commit, Rollback: entry.rollback}
	}
	return statuses
}
