package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/notification"
)

const autosaveInterval = 2 * time.Second

type autosaveTickMsg struct{}

// recoveryState binds an offer to the exact buffer it belongs to. Content is
// separate from presence so an intentionally emptied draft remains recoverable.
type recoveryState struct {
	present       bool
	canonicalFile string
	bufferID      string
	content       string
	swapPath      string // the offered generation
	timestamp     time.Time
	applied       bool
	base          string // generation-1 path of the buffer this lineage belongs to
	live          string // path autosave writes; "" when every slot is taken
	others        int    // offerable generations besides the offered one
	fullReported  bool   // the "no free slot" error was raised for this lineage
}

// maxSwapGenerations bounds the numbered swap files kept next to one buffer.
const maxSwapGenerations = 9

// errSwapSlotsFull is raised once per buffer lineage when an unresolved offer
// and its pending generations leave autosave nowhere to write.
var errSwapSlotsFull = errors.New("crash protection paused: too many unresolved recovery versions for this buffer — :recover or :discard them")

// swapGeneration names generation n of the swap at base. Generation 1 is the
// base path itself; later ones append ".N". A swap for file F is ".F.swp", so
// no real swap name can end in ".N".
func swapGeneration(base string, n int) string {
	if n <= 1 {
		return base
	}
	return base + "." + strconv.Itoa(n)
}

// isSwapGeneration reports whether p is the base swap or one of its numbered
// generations.
func isSwapGeneration(p, base string) bool {
	if base == "" || p == "" {
		return false
	}
	for n := 1; n <= maxSwapGenerations; n++ {
		if p == swapGeneration(base, n) {
			return true
		}
	}
	return false
}

// firstFreeGeneration returns the lowest generation (2 to max) at base whose
// path does not exist and is not one of skip. "" means every slot is taken.
func firstFreeGeneration(base string, skip ...string) string {
	for n := 2; n <= maxSwapGenerations; n++ {
		p := swapGeneration(base, n)
		taken := false
		for _, s := range skip {
			if s != "" && p == s {
				taken = true
			}
		}
		if taken {
			continue
		}
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			return p
		}
	}
	return ""
}

func autosaveTick() tea.Cmd {
	return tea.Tick(autosaveInterval, func(time.Time) tea.Msg { return autosaveTickMsg{} })
}

func swapPath(file string) string {
	if file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(file), "."+filepath.Base(file)+".swp")
}

func dataDir() string {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "marginctl")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "marginctl")
}

func loadUnnamedBufferID() string {
	dir := dataDir()
	if dir == "" {
		return ""
	}
	path := filepath.Join(dir, "unnamed-buffer-id")
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		return string(data)
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	id := hex.EncodeToString(raw[:])
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ""
	}
	if err := fsutil.WriteFilePrivate(path, []byte(id)); err != nil {
		return ""
	}
	return id
}

func unnamedSwapPath(id string) string {
	if id == "" || dataDir() == "" {
		return ""
	}
	return filepath.Join(dataDir(), "recovery", "unnamed-"+id+".swp")
}

func (m *Model) currentRecoveryIdentity() (file, id, path string) {
	if m.project != nil && m.project.CurrentFile != "" {
		// The loaded fingerprint already carries the validated canonical identity.
		// Re-hashing the entire manuscript merely to locate its swap made quit and
		// autosave latency proportional to file size.
		canonical := m.loadedFingerprint.CanonicalPath
		if canonical == "" {
			canonical = filepath.Clean(m.project.CurrentFile)
		}
		return canonical, "", swapPath(canonical)
	}
	return "", m.unnamedBufferID, unnamedSwapPath(m.unnamedBufferID)
}

// liveSwapPath is the file autosave writes for the current buffer. It is never
// the offered generation. "" means there is nowhere safe to write or delete.
func (m *Model) liveSwapPath() string {
	_, _, base := m.currentRecoveryIdentity()
	if base == "" {
		return ""
	}
	if m.recovery.base == base {
		return m.recovery.live
	}
	// The lineage is unknown (state reset or injected). With no offer the base
	// swap is the live one, as it always was; with an offer, touch nothing.
	if !m.recovery.present {
		return base
	}
	return ""
}

func (m *Model) writeSwap() {
	if m.project == nil || !m.editor.Dirty {
		return
	}
	file, id, base := m.currentRecoveryIdentity()
	if base == "" {
		return
	}
	if m.recovery.base != base {
		if m.recovery.present && m.recoveryMatchesCurrent() {
			// An offer for this very buffer without lineage bookkeeping: adopt it.
			m.recovery.base = base
			m.recovery.live = firstFreeGeneration(base, m.recovery.swapPath)
			m.recovery.others = 0
		} else {
			m.recovery = scanSwaps(file, id, base, "")
		}
		m.lastSwapContent, m.lastSwapWritten = "", false
	}
	// An unresolved crash artifact is never overwritten: while an offer is
	// pending, autosave writes to its own numbered generation instead.
	live := m.recovery.live
	if live == "" {
		if !m.recovery.fullReported {
			m.recovery.fullReported = true
			m.err = errSwapSlotsFull
		}
		return
	}
	content := m.editor.Content()
	if m.lastSwapWritten && content == m.lastSwapContent {
		return
	}
	if err := os.MkdirAll(filepath.Dir(live), 0700); err != nil {
		m.err = err
		return
	}
	if err := fsutil.WriteFilePrivate(live, []byte(content)); err != nil {
		m.err = err
		return
	}
	m.lastSwapContent = content
	m.lastSwapWritten = true
}

// offeredSwapForCurrent returns the offered generation when it belongs to the
// current buffer.
func (m *Model) offeredSwapForCurrent() string {
	if m.recovery.present && m.recoveryMatchesCurrent() {
		return m.recovery.swapPath
	}
	return ""
}

// removeFile is os.Remove; tests replace it to make a removal fail.
var removeFile = os.Remove

// removeObsolete deletes a swap or notes file that is no longer wanted. A file
// that is already gone is fine. Any other failure is pushed as a persistent
// error notification, which outranks the "Saved" notice that usually follows,
// because the file comes back: a stale swap is offered for recovery again, and
// stale notes reload with their chapter. consequence says which.
func (m *Model) removeObsolete(path, consequence string) {
	err := removeFile(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return
	}
	m.notifications.Push(notification.Notification{
		Severity:    notification.Error,
		Summary:     fmt.Sprintf("Could not remove %s; %s", filepath.Base(path), consequence),
		Details:     err.Error(),
		Operation:   "remove " + filepath.Base(path),
		Persistence: notification.UntilAcknowledged,
	})
}

// swapLeftBehind is removeObsolete's consequence for a swap file.
const swapLeftBehind = "it may be offered for recovery again (:notifications)"

// finishSwapsAfterSave deletes the swaps a save has made obsolete and rescans
// for the buffer's current identity, which after a save-as is the new path.
func (m *Model) finishSwapsAfterSave(oldLive, offered string) {
	if oldLive != "" {
		m.removeObsolete(oldLive, swapLeftBehind)
	}
	if offered != "" && offered != oldLive {
		m.removeObsolete(offered, swapLeftBehind)
	}
	m.lastSwapContent, m.lastSwapWritten = "", false
	m.rescanRecovery()
}

// removeLiveSwap is the quit path: it removes only this session's own swap and
// never an unresolved generation.
func (m *Model) removeLiveSwap() {
	live := m.liveSwapPath()
	if live != "" && live != m.recovery.swapPath {
		m.removeObsolete(live, swapLeftBehind)
	}
	m.lastSwapContent, m.lastSwapWritten = "", false
}

// rescanRecovery refreshes the offer for the current buffer, keeping the live
// swap path fixed and out of the offerable set.
func (m *Model) rescanRecovery() {
	file, id, base := m.currentRecoveryIdentity()
	if base == "" {
		m.recovery = recoveryState{}
		return
	}
	keep := ""
	if m.recovery.base == base {
		keep = m.recovery.live
	}
	next := scanSwaps(file, id, base, keep)
	if keep != "" {
		next.live = keep
	}
	m.recovery = next
}

// recoveryAlert is the persistent header text for an unresolved offer.
func (m *Model) recoveryAlert() string {
	if !m.recovery.present || m.recovery.applied || !m.recoveryMatchesCurrent() {
		return ""
	}
	alert := "RECOVERY PENDING — :recover or :discard"
	if m.recovery.others > 0 {
		alert += fmt.Sprintf(" (%d more)", m.recovery.others)
	}
	return alert
}

// scanSwaps finds the offerable swap generations of one buffer. The lowest
// numbered one is offered first. A later session reuses the lowest free slot,
// so that is not necessarily the oldest version. exclude is the live swap,
// which is never offered and never counted as free. Every slot is checked with
// Lstat: a swap must be a regular file we wrote, and a symlink planted at a
// slot is never followed.
func scanSwaps(canonical, id, base, exclude string) recoveryState {
	rec := recoveryState{canonicalFile: canonical, bufferID: id, base: base}
	if base == "" {
		return rec
	}
	free := ""
	for n := 1; n <= maxSwapGenerations; n++ {
		p := swapGeneration(base, n)
		info, err := os.Lstat(p)
		if err != nil {
			if os.IsNotExist(err) && n >= 2 && p != exclude && free == "" {
				free = p
			}
			continue
		}
		if p == exclude || !info.Mode().IsRegular() {
			continue
		}
		// Generation 1 older than the manuscript was superseded by a save.
		// Later generations only exist beside an unresolved offer, and their
		// mtime says nothing about whether they are still needed.
		if n == 1 && canonical != "" {
			if fileInfo, err := os.Stat(canonical); err == nil && info.ModTime().Before(fileInfo.ModTime()) {
				continue
			}
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if rec.present {
			rec.others++
			continue
		}
		rec.present, rec.content, rec.swapPath, rec.timestamp = true, string(data), p, info.ModTime()
	}
	if rec.present {
		rec.live = free
	} else {
		rec.live = base
	}
	return rec
}

func detectRecovery(file, id string) recoveryState {
	var base string
	canonical := ""
	if file != "" {
		fp, err := fsutil.FileFingerprint(file)
		if err != nil {
			return recoveryState{}
		}
		canonical = fp.CanonicalPath
		base = swapPath(canonical)
	} else {
		base = unnamedSwapPath(id)
	}
	if base == "" {
		return recoveryState{}
	}
	return scanSwaps(canonical, id, base, "")
}

func (m *Model) recoveryMatchesCurrent() bool {
	file, id, sp := m.currentRecoveryIdentity()
	return m.recovery.present && m.recovery.canonicalFile == file && m.recovery.bufferID == id && isSwapGeneration(m.recovery.swapPath, sp)
}

// recoverSwap restores crash-recovered swap contents into the buffer, leaving it
// dirty against the on-disk file so the user can review and :w it.
func (m *Model) recoverSwap() tea.Cmd {
	if !m.recovery.present {
		m.setErrorNotice("No recovery available")
		return nil
	}
	if !m.recoveryMatchesCurrent() {
		m.setErrorNotice("Recovery belongs to a different buffer; refusing to apply")
		return nil
	}
	if m.recovery.applied {
		m.setErrorNotice("Recovery already applied — :w to save or :discard to delete")
		return nil
	}
	// The file on disk is the baseline the recovered text is compared with.
	// A file that is gone compares as empty; one that cannot be read refuses
	// the recovery rather than pretend the file is empty.
	// Read it the way the buffer was loaded: contained in the project when
	// the buffer belongs to one, from its own path for a loose buffer, which
	// may have been saved anywhere.
	orig := ""
	if m.project.CurrentFile != "" {
		var content string
		var err error
		if m.project.IsProject {
			content, err = m.project.ReadFile(m.project.CurrentFile)
		} else {
			var res loadResult
			res, err = m.persistence.load(m.project.CurrentFile)
			content = res.content
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			m.setErrorNotice("Recovery refused: could not read " + filepath.Base(m.project.CurrentFile) + ": " + err.Error())
			return nil
		}
		orig = content
	}
	retained := false
	if m.editor.Dirty {
		// Applying the offer replaces the buffer, and the live swap would be
		// overwritten with the recovered text on the next tick. Flush the
		// current edits first and keep that file as another recovery version.
		const refused = "Recovery refused: could not keep your current unsaved edits in a swap file"
		m.writeSwap()
		if !m.lastSwapWritten || m.lastSwapContent != m.editor.Content() {
			m.setErrorNotice(refused)
			return nil
		}
		next := firstFreeGeneration(m.recovery.base, m.recovery.live, m.recovery.swapPath)
		if next == "" {
			m.setErrorNotice(refused + " (no free recovery slot)")
			return nil
		}
		m.recovery.others++
		m.recovery.live = next
		m.lastSwapContent, m.lastSwapWritten = "", false
		retained = true
	}
	m.editor.SetRecoveredContent(m.recovery.content, orig)
	m.parseOutlineNow(m.editor.Content())
	m.bufferGen++
	m.recovery.applied = true
	notice := "Recovered unsaved changes — :w to save, u to undo"
	if retained {
		notice += "; your earlier unsaved edits are kept as another recovery version"
	}
	m.setNotice(notice)
	return nil
}

// discardRecovery deletes the offered swap generation and moves on to the next.
func (m *Model) discardRecovery() tea.Cmd {
	if !m.recovery.present {
		m.setErrorNotice("No recovery available")
		return nil
	}
	if !m.recoveryMatchesCurrent() {
		m.setErrorNotice("Recovery belongs to a different buffer; refusing to discard")
		return nil
	}
	// Only the offered generation goes. The live swap holds this session's own
	// edits and stays until a save or quit.
	if err := removeFile(m.recovery.swapPath); err != nil && !os.IsNotExist(err) {
		m.err = err
		return nil
	}
	m.rescanRecovery()
	if m.recovery.present {
		m.setNotice("Discarded recovery — another recovery version is pending: :recover or :discard")
	} else {
		m.setNotice("Discarded recovery")
	}
	return nil
}
