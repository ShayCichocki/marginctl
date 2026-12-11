package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
)

// ChapterMove describes a durable chapter identity change, including its notes
// sidecar. Callers use it to update open buffers, sessions, and navigators.
type ChapterMove struct{ OldPath, NewPath string }

func chapterNotesPath(path string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".notes.json")
}

func (p *Project) chapter(path string) (FileEntry, int, error) {
	canonical, err := fsutil.ContainedPath(p.Root, path, false)
	if err != nil {
		return FileEntry{}, -1, err
	}
	for i, ch := range p.chapters {
		if samePath(ch.Path, canonical) {
			return ch, i, nil
		}
	}
	return FileEntry{}, -1, os.ErrNotExist
}

func cleanChapterTitle(name string) (string, error) {
	name, err := fsutil.SanitizeName(name)
	if err != nil {
		return "", err
	}
	name = chapterPrefixRe.ReplaceAllString(strings.TrimSuffix(strings.TrimSuffix(name, ".md"), ".MD"), "")
	if name == "" {
		return "", errors.New("empty chapter title")
	}
	return name, nil
}

// RenameChapter changes a chapter title without changing its ordering slot.
func (p *Project) RenameChapter(path, name string) (ChapterMove, error) {
	ch, idx, err := p.chapter(path)
	if err != nil {
		return ChapterMove{}, err
	}
	title, err := cleanChapterTitle(name)
	if err != nil {
		return ChapterMove{}, err
	}
	prefix := fmt.Sprintf("%03d_", idx+1)
	if match := chapterPrefixRe.FindString(ch.Name); match != "" {
		prefix = match
	}
	return p.moveChapter(ch.Path, filepath.Join(filepath.Dir(ch.Path), prefix+title+".md"))
}

// requireFreeChapterName returns os.ErrExist when the chapter body or its notes
// sidecar already exists at path. An orphan sidecar (one whose body is gone)
// would otherwise be adopted by, overwritten for, or deleted with the new
// chapter.
func requireFreeChapterName(path string) error {
	for _, candidate := range []string{path, chapterNotesPath(path)} {
		if _, err := os.Lstat(candidate); err == nil {
			return os.ErrExist
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// DuplicateChapter copies a chapter and its notes immediately after the source,
// then normalizes ordering prefixes transactionally. It returns every rename
// performed (the duplicate plus any renumbered existing chapters).
func (p *Project) DuplicateChapter(path, name string) ([]ChapterMove, error) {
	ch, idx, err := p.chapter(path)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		name = strings.TrimSuffix(chapterPrefixRe.ReplaceAllString(ch.Name, ""), ".md") + " copy"
	}
	title, err := cleanChapterTitle(name)
	if err != nil {
		return nil, err
	}
	tmp := filepath.Join(filepath.Dir(ch.Path), title+".md")
	// Never overwrite an existing file (for example an unprefixed chapter added
	// by hand): the failure cleanup below would otherwise delete it too.
	if err = requireFreeChapterName(tmp); err != nil {
		return nil, err
	}
	data, err := fsutil.ReadFileUnderRoot(p.Root, ch.Path)
	if err != nil {
		return nil, err
	}
	if err = fsutil.WriteFileUnderRoot(p.Root, tmp, data, 0644, false); err != nil {
		return nil, err
	}
	// Copy the notes sidecar only when it is a regular file we wrote; never
	// follow a planted symlink at the sidecar path into an arbitrary file.
	notesSrc := chapterNotesPath(ch.Path)
	if fi, lerr := os.Lstat(notesSrc); lerr == nil && fi.Mode().IsRegular() {
		if notes, readErr := os.ReadFile(notesSrc); readErr == nil {
			if err = fsutil.WriteFilePrivate(chapterNotesPath(tmp), notes); err != nil {
				_ = os.Remove(tmp)
				return nil, err
			}
		}
	}
	p.chapters = append(p.chapters, FileEntry{})
	copy(p.chapters[idx+2:], p.chapters[idx+1:])
	p.chapters[idx+1] = FileEntry{Name: filepath.Base(tmp), Path: tmp}
	moves, err := p.normalizeOrder()
	if err != nil {
		if !renumberLeftFiles(err) {
			_ = os.Remove(tmp)
			_ = os.Remove(chapterNotesPath(tmp))
		}
		p.resyncChapters()
		return nil, err
	}
	for _, move := range moves {
		if samePath(move.OldPath, tmp) {
			return moves, nil
		}
	}
	return nil, errors.New("duplicate ordering failed")
}

// InsertChapter creates a chapter at the zero-based position. It returns every
// rename performed (the new file plus any renumbered existing chapters).
func (p *Project) InsertChapter(index int, name string) ([]ChapterMove, error) {
	title, err := cleanChapterTitle(name)
	if err != nil {
		return nil, err
	}
	if index < 0 {
		index = 0
	}
	if index > len(p.chapters) {
		index = len(p.chapters)
	}
	tmp := filepath.Join(p.Root, "chapters", title+".md")
	if err = requireFreeChapterName(tmp); err != nil {
		return nil, err
	}
	if err = fsutil.WriteFileUnderRoot(p.Root, tmp, []byte("# "+title+"\n\n"), 0644, false); err != nil {
		return nil, err
	}
	p.chapters = append(p.chapters, FileEntry{})
	copy(p.chapters[index+1:], p.chapters[index:])
	p.chapters[index] = FileEntry{Name: filepath.Base(tmp), Path: tmp}
	moves, err := p.normalizeOrder()
	if err != nil {
		if !renumberLeftFiles(err) {
			_ = os.Remove(tmp)
		}
		p.resyncChapters()
		return nil, err
	}
	for _, move := range moves {
		if samePath(move.OldPath, tmp) {
			// Report every rename (existing chapters shift too), including the new file's.
			return moves, nil
		}
	}
	return nil, errors.New("insert ordering failed")
}

// ReorderChapter moves a chapter to a zero-based position and rewrites ordering
// prefixes as one rollback-safe rename transaction.
func (p *Project) ReorderChapter(path string, index int) ([]ChapterMove, error) {
	_, old, err := p.chapter(path)
	if err != nil {
		return nil, err
	}
	if index < 0 {
		index = 0
	}
	if index >= len(p.chapters) {
		index = len(p.chapters) - 1
	}
	ch := p.chapters[old]
	p.chapters = append(p.chapters[:old], p.chapters[old+1:]...)
	p.chapters = append(p.chapters, FileEntry{})
	copy(p.chapters[index+1:], p.chapters[index:])
	p.chapters[index] = ch
	moves, err := p.normalizeOrder()
	if err != nil {
		p.resyncChapters()
		return nil, err
	}
	return moves, nil
}

// resyncChapters rebuilds the in-memory chapter list from disk after a failed
// transaction so it cannot keep an unapplied order or a removed temp chapter.
// Best effort: if the directory is unreadable the failure is already being
// reported to the caller.
func (p *Project) resyncChapters() { _ = p.refreshChapters() }

// stagingPrefix starts the temporary names a renumber gives chapter bodies.
// A notes sidecar staged with a body gets the extra leading dot that
// chapterNotesPath adds.
const stagingPrefix = ".marginctl-order-"

// RenumberError reports a failed renumber. Stranded lists files the rollback
// could not return to their original names; when it is empty, every file is
// back where it started.
type RenumberError struct {
	Cause        error
	Stranded     []StrandedFile
	RollbackErrs []error
}

// StrandedFile is a file left under a name other than its original one. Both
// fields are full paths; Error prints base names.
type StrandedFile struct{ Current, Original string }

func (e *RenumberError) Error() string {
	if len(e.Stranded) == 0 {
		return "chapter renumber failed and was undone: " + e.Cause.Error()
	}
	parts := make([]string, len(e.Stranded))
	var staged, other []string
	for i, s := range e.Stranded {
		parts[i] = fmt.Sprintf("%s (originally %s)", filepath.Base(s.Current), filepath.Base(s.Original))
		// Reopening restores only files still under a staging name, and only
		// once their original name is free.
		if base := filepath.Base(s.Current); isStagingName(base) {
			staged = append(staged, base)
		} else {
			other = append(other, filepath.Base(s.Current))
		}
	}
	advice := "rename them by hand"
	switch {
	case len(staged) > 0 && len(other) == 0:
		advice = "reopen the project to restore them, or rename them by hand"
	case len(staged) > 0:
		advice = fmt.Sprintf("rename %s by hand first, then reopen the project to restore %s", strings.Join(other, ", "), strings.Join(staged, ", "))
	}
	msg := fmt.Sprintf("chapter renumber failed: %v; could not move back %s; their text is intact: %s",
		e.Cause, strings.Join(parts, ", "), advice)
	if len(e.RollbackErrs) > 0 {
		errs := make([]string, len(e.RollbackErrs))
		for i, re := range e.RollbackErrs {
			errs[i] = re.Error()
		}
		msg += "; rollback errors: " + strings.Join(errs, "; ")
	}
	return strings.ReplaceAll(msg, "\n", " ")
}

func (e *RenumberError) Unwrap() error { return e.Cause }

// renumberLeftFiles reports whether err says a rollback left files under
// staging names. Callers must not delete anything in that case.
func renumberLeftFiles(err error) bool {
	var re *RenumberError
	return errors.As(err, &re) && len(re.Stranded) > 0
}

// isStagingName reports whether name is one a renumber stages files under,
// for a chapter or its hidden notes sidecar.
func isStagingName(name string) bool {
	return strings.HasPrefix(name, stagingPrefix) || strings.HasPrefix(name, "."+stagingPrefix)
}

// stagingLeftovers returns, sorted, every name in dir that a renumber staged
// and never committed or rolled back.
func stagingLeftovers(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if isStagingName(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// renameNoReplace is fsutil.RenameNoReplace: it refuses to replace an existing
// path and syncs the directories involved. When it returns an error,
// fsutil.Renamed(err) says whether the file moved anyway.
func renameNoReplace(from, to string) error { return fsutil.RenameNoReplace(from, to) }

func (p *Project) renumberRename(phase, from, to string) error {
	if p.renameFault != nil {
		if err := p.renameFault(phase, from, to); err != nil {
			return err
		}
	}
	return renameNoReplace(from, to)
}

// renumberFile is one file in a renumber: a chapter body or its notes sidecar.
// at is where the file is now (old, tmp, or final).
type renumberFile struct{ old, tmp, final, at string }

// normalizeOrder renames every chapter (and its notes sidecar) to the
// %03d_title.md name for its position. Each file is staged under a temporary
// name first, then committed to its final name. Every rename refuses to replace
// an existing path, and a failure moves committed files back to their staging
// names before returning everything to the original names, so no step can land
// on a path that holds another file.
func (p *Project) normalizeOrder() ([]ChapterMove, error) {
	dir := filepath.Join(p.Root, "chapters")
	left, err := stagingLeftovers(dir)
	if err != nil {
		return nil, err
	}
	if len(left) > 0 {
		return nil, fmt.Errorf("chapters/ still holds files from an interrupted renumber (%s); reopen the project to restore them, or rename them by hand", strings.Join(left, ", "))
	}
	var files []renumberFile
	moves := make([]ChapterMove, len(p.chapters))
	for i, ch := range p.chapters {
		title := chapterPrefixRe.ReplaceAllString(strings.TrimSuffix(ch.Name, ".md"), "")
		d := filepath.Dir(ch.Path)
		tmp := filepath.Join(d, fmt.Sprintf("%s%d-%s", stagingPrefix, i, ch.Name))
		final := filepath.Join(d, fmt.Sprintf("%03d_%s.md", i+1, title))
		moves[i] = ChapterMove{ch.Path, final}
		// A final name that is not one of our chapters is somebody else's file.
		if _, err := os.Lstat(final); err == nil && !p.isChapterPath(final) {
			return nil, fmt.Errorf("%w: %s", os.ErrExist, filepath.Base(final))
		}
		finalNotes := chapterNotesPath(final)
		if _, err := os.Lstat(finalNotes); err == nil && !p.isChapterNotesPath(finalNotes) {
			return nil, fmt.Errorf("%w: %s", os.ErrExist, filepath.Base(finalNotes))
		}
		files = append(files, renumberFile{ch.Path, tmp, final, ch.Path})
		if _, err := os.Lstat(chapterNotesPath(ch.Path)); err == nil {
			files = append(files, renumberFile{chapterNotesPath(ch.Path), chapterNotesPath(tmp), finalNotes, chapterNotesPath(ch.Path)})
		}
	}
	rollback := func(cause error) error {
		var errs []error
		// Phase A: committed files go back to their staging names, which were
		// vacated at commit and cannot equal any final name.
		for k := len(files) - 1; k >= 0; k-- {
			f := &files[k]
			if f.at != f.final {
				continue
			}
			err := p.renumberRename("rollback", f.final, f.tmp)
			if fsutil.Renamed(err) {
				f.at = f.tmp
			}
			if err != nil {
				errs = append(errs, err)
			}
		}
		// Phase B: every original name was vacated at staging, and no file of
		// ours sits on a final name any more.
		for k := len(files) - 1; k >= 0; k-- {
			f := &files[k]
			if f.at != f.tmp {
				continue
			}
			err := p.renumberRename("rollback", f.tmp, f.old)
			if fsutil.Renamed(err) {
				f.at = f.old
			}
			if err != nil {
				errs = append(errs, err)
			}
		}
		re := &RenumberError{Cause: cause, RollbackErrs: errs}
		for _, f := range files {
			if f.at != f.old {
				re.Stranded = append(re.Stranded, StrandedFile{Current: f.at, Original: f.old})
			}
		}
		return re
	}
	// A rename that happened but could not be synced still moved the file:
	// record where it is, then undo the whole renumber.
	for k := range files {
		f := &files[k]
		err := p.renumberRename("stage", f.old, f.tmp)
		if fsutil.Renamed(err) {
			f.at = f.tmp
		}
		if err != nil {
			return nil, rollback(err)
		}
	}
	for k := range files {
		f := &files[k]
		err := p.renumberRename("commit", f.tmp, f.final)
		if fsutil.Renamed(err) {
			f.at = f.final
		}
		if err != nil {
			return nil, rollback(err)
		}
	}
	_ = p.refreshChapters()
	return moves, nil
}

func (p *Project) isChapterPath(path string) bool {
	for _, x := range p.chapters {
		if samePath(x.Path, path) {
			return true
		}
	}
	return false
}

func (p *Project) isChapterNotesPath(path string) bool {
	for _, x := range p.chapters {
		if samePath(chapterNotesPath(x.Path), path) {
			return true
		}
	}
	return false
}

// renamePair moves a chapter body and its notes sidecar together. When the
// error it returns still satisfies fsutil.Renamed, both files moved and only
// syncing a directory failed.
func renamePair(old, next string) error {
	bodyErr := renameNoReplace(old, next)
	if !fsutil.Renamed(bodyErr) {
		return bodyErr
	}
	oldNotes, nextNotes := chapterNotesPath(old), chapterNotesPath(next)
	if _, err := os.Lstat(oldNotes); err == nil {
		notesErr := renameNoReplace(oldNotes, nextNotes)
		if !fsutil.Renamed(notesErr) {
			err = notesErr
			if errors.Is(err, os.ErrExist) {
				// Name the hidden file: the navigator does not show it.
				err = fmt.Errorf("%w: hidden notes file %s", os.ErrExist, filepath.Base(nextNotes))
			}
			if rbErr := renameNoReplace(next, old); !fsutil.Renamed(rbErr) {
				// The chapter body is now split from its sidecar; say so.
				return errors.Join(err, fmt.Errorf("rollback of %s failed: %w", filepath.Base(next), rbErr))
			} else if rbErr != nil {
				// The body is back, unsynced. %v, not %w: the pair did not
				// move, so the result must not satisfy fsutil.Renamed.
				return errors.Join(err, fmt.Errorf("rollback of %s not synced: %v", filepath.Base(next), rbErr))
			}
			return err
		}
		return errors.Join(bodyErr, notesErr)
	}
	return bodyErr
}

// moveChapter moves a chapter and its notes to next, creating next's directory
// under the project root. A non-empty ChapterMove that comes back with an
// error (wrapping fsutil.ErrNotDurable) means the files did move but a
// directory sync failed.
func (p *Project) moveChapter(old, next string) (ChapterMove, error) {
	if _, err := fsutil.ContainedPath(p.Root, next, true); err != nil {
		return ChapterMove{}, err
	}
	if _, err := os.Lstat(next); err == nil {
		return ChapterMove{}, os.ErrExist
	}
	if err := fsutil.MkdirAllUnderRoot(p.Root, filepath.Dir(next), 0755); err != nil {
		return ChapterMove{}, err
	}
	err := renamePair(old, next)
	if !fsutil.Renamed(err) {
		return ChapterMove{}, err
	}
	_ = p.refreshChapters()
	return ChapterMove{old, next}, err
}

func (p *Project) ArchiveChapter(path string) (ChapterMove, error) {
	ch, _, e := p.chapter(path)
	if e != nil {
		return ChapterMove{}, e
	}
	return p.moveChapter(ch.Path, filepath.Join(p.Root, "archive", ch.Name))
}
func (p *Project) TrashChapter(path string) (ChapterMove, error) {
	ch, _, e := p.chapter(path)
	if e != nil {
		return ChapterMove{}, e
	}
	return p.moveChapter(ch.Path, filepath.Join(p.Root, ".trash", "chapters", ch.Name))
}
func (p *Project) RestoreChapter(path string) (ChapterMove, error) {
	canonical, err := fsutil.ContainedPath(p.Root, path, false)
	if err != nil {
		return ChapterMove{}, err
	}
	if !strings.HasPrefix(canonical+string(os.PathSeparator), filepath.Join(p.Root, "archive")+string(os.PathSeparator)) && !strings.HasPrefix(canonical+string(os.PathSeparator), filepath.Join(p.Root, ".trash", "chapters")+string(os.PathSeparator)) {
		return ChapterMove{}, errors.New("chapter is not archived or trashed")
	}
	return p.moveChapter(canonical, filepath.Join(p.Root, "chapters", filepath.Base(canonical)))
}
