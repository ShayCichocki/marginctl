package app

import (
	"errors"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/state"
)

// persistenceCoordinator is the only app-level gateway for durable document
// reads and writes. It centralizes canonical identity, optimistic conflicts,
// backups, and fingerprints; root result handling owns buffer synchronization,
// notes, recovery, swaps, and notifications.
type persistenceCoordinator struct{}

// writeExternalDocument applies a non-editor write while preserving the open
// buffer contract. A dirty buffer targeting the same file is a hard conflict;
// a clean one is reloaded and receives the new fingerprint.
func (m *Model) writeExternalDocument(path, content string, expected fsutil.Fingerprint) error {
	return m.writeExternal(path, content, expected, false)
}

// writeExternal is writeExternalDocument with a choice of whether the previous
// content is kept as a .bak. A one-line append passes noBackup so it never
// replaces a backup the user may care about.
func (m *Model) writeExternal(path, content string, expected fsutil.Fingerprint, noBackup bool) error {
	canonical, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	// Every caller writes state documents (LLM state proposals, the voice
	// guide, timeline appends), so confine writes to <root>/state: a crafted
	// target must not reach chapters or anything else in the project.
	// state.ResolvePath checks every component from the project root (state/
	// included) for symlinks and refuses state/ itself.
	if m.project != nil && m.project.Root != "" {
		contained, cerr := state.ResolvePath(m.project.Root, canonical, true)
		if cerr != nil {
			return cerr
		}
		canonical = contained
	}
	current, _ := filepath.Abs(m.project.CurrentFile)
	if canonical == current && m.editor.Dirty {
		return errors.New("unsaved changes conflict with state update; save or discard first")
	}
	res, err := m.persistence.save(saveRequest{path: canonical, content: content, expected: expected, create: !expected.Exists, noBackup: noBackup})
	if err != nil {
		return err
	}
	if canonical == current {
		m.editor.SetContent(content)
		m.loadedFingerprint = res.fingerprint
		m.bufferGen++
	}
	return nil
}

type loadResult struct {
	path        string
	content     string
	fingerprint fsutil.Fingerprint
}

type saveRequest struct {
	path, content string
	force, create bool
	noBackup      bool // overwrite without keeping a .bak
	expected      fsutil.Fingerprint
}

type saveResult struct {
	fingerprint fsutil.Fingerprint
}

func (p persistenceCoordinator) load(path string) (loadResult, error) {
	canonical, err := filepath.Abs(path)
	if err != nil {
		return loadResult{}, err
	}
	data, err := os.ReadFile(canonical)
	if err != nil {
		return loadResult{}, err
	}
	fp, err := fsutil.FileFingerprint(canonical)
	return loadResult{path: canonical, content: string(data), fingerprint: fp}, err
}

func (p persistenceCoordinator) save(req saveRequest) (saveResult, error) {
	canonical, err := filepath.Abs(req.path)
	if err != nil {
		return saveResult{}, err
	}
	if !req.force {
		current, fpErr := fsutil.FileFingerprint(canonical)
		if req.create {
			if fpErr == nil && current.Exists {
				return saveResult{}, errSaveAsExists
			}
			if fpErr != nil && !errors.Is(fpErr, os.ErrNotExist) {
				return saveResult{}, fpErr
			}
		} else if fpErr != nil || !current.Equal(req.expected) {
			return saveResult{}, errExternalChange
		}
	}
	write := fsutil.WriteFileWithBackup
	if req.noBackup {
		write = fsutil.WriteFile
	}
	if err := write(canonical, []byte(req.content), 0644); err != nil {
		return saveResult{}, err
	}
	fp, err := fsutil.FileFingerprint(canonical)
	return saveResult{fingerprint: fp}, err
}

type fsResultMsg struct {
	projectGen uint64
	fsGen      uint64
	kind       string
	value      any
	err        error
}

func (m *Model) nextFSGeneration() (uint64, uint64) {
	m.fsGen++
	return m.projectGen, m.fsGen
}

func fsCommand(projectGen, fsGen uint64, kind string, work func() (any, error)) tea.Cmd {
	return func() tea.Msg {
		value, err := work()
		return fsResultMsg{projectGen: projectGen, fsGen: fsGen, kind: kind, value: value, err: err}
	}
}

// saveCommand implements :w and :wq. An explicit path argument acts as save-as;
// otherwise the current file is used. When there is no target at all (unnamed
// buffer), it opens the save-as prompt rather than silently doing nothing — so
// :wq can never quit while discarding unsaved content.
func (m *Model) saveCommand(arg string, quit, force bool) tea.Cmd {
	target := arg
	if target == "" {
		target = m.project.CurrentFile
	}

	if target == "" {
		// Nothing named yet — prompt for a path, deferring the write (and any
		// quit) until the user supplies one.
		m.openPrompt(promptPath, promptContext{path: pathPrompt{purpose: pathSaveAs, quit: quit, force: force}})
		return nil
	}

	if err := m.saveBufferTo(target, force); err != nil {
		m.err = err
		return nil
	}
	if quit {
		m.saveSession()
		return tea.Quit
	}
	return nil
}

// saveBufferTo writes the live buffer to path, then makes path the current file
// so the buffer/CurrentFile invariant holds and a later :w targets the same
// file. Used by :w, :wq, and the save-as prompt.
func (m *Model) saveBufferTo(path string, force bool) error {
	oldLive := m.liveSwapPath()
	offered := m.offeredSwapForCurrent()
	// Preserve the project's no-symlink policy by validating the path exactly as
	// entered before canonical identity classification can resolve an alias.
	if m.project.IsProject {
		if _, err := fsutil.ContainedPath(m.project.Root, path, true); err != nil {
			return err
		}
	}

	target, err := fsutil.FileFingerprint(path)
	if err != nil {
		return err
	}
	current := target.CanonicalPath == m.loadedFingerprint.CanonicalPath || target.SameFile(m.loadedFingerprint)
	if !force {
		switch {
		case current && !target.Equal(m.loadedFingerprint):
			return errExternalChange
		case !current && target.Exists:
			return errSaveAsExists
		}
	}
	if !current && m.recovery.canonicalFile != "" {
		// Saving a copy elsewhere does not save the file the offer belongs to, so its
		// crash artifact stays until that file is saved, recovered, or discarded.
		offered = ""
	}
	if current {
		// Write the loaded pathname, not a symlink/hardlink alias supplied to :w.
		path = m.loadedFingerprint.CanonicalPath
	} else {
		path = target.CanonicalPath
	}

	if m.project.IsProject {
		err = m.project.SaveFile(path, m.editor.Content())
	} else {
		// Loose and unnamed buffers may be saved anywhere; project saves remain
		// constrained to the canonical project root by Project.SaveFile.
		err = fsutil.WriteFileWithBackup(path, []byte(m.editor.Content()), 0644)
	}
	if err != nil {
		return err
	}
	writtenFingerprint, err := fsutil.FileFingerprint(path)
	if err != nil {
		return err
	}
	m.project.SetCurrentFile(path)
	var refreshErr error
	if m.project.IsProject && !current {
		// A save-as to a new path can create a new chapter; rediscover chapters
		// (through the same containment and symlink rules) so compile/word count
		// see it. A plain save of the open file changes no chapter list.
		refreshErr = m.tryRefreshProjectNav()
	}
	m.markCurrentChapter(path)
	m.editor.MarkClean()
	m.loadedFingerprint = writtenFingerprint
	// The buffer is now safely on disk — drop the live swap and the offered
	// generation so they can't trigger a spurious recovery prompt next time,
	// then look for any other pending generation.
	m.finishSwapsAfterSave(oldLive, offered)
	// Persist notes with the file so their (possibly shifted) anchors are saved.
	m.saveNotes()
	m.setNotice("Saved " + m.project.RelativePath(path))
	if refreshErr != nil {
		// The write succeeded; only the chapter list is stale.
		m.setNotice("Saved " + m.project.RelativePath(path) + " (chapter list not refreshed: " + refreshErr.Error() + ")")
	}
	return nil
}
