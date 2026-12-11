package project

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
)

var (
	stagedBodyRe  = regexp.MustCompile(`^\.marginctl-order-(\d+)-(.+)$`)
	stagedNotesRe = regexp.MustCompile(`^\.\.marginctl-order-(\d+)-(.+)\.notes\.json$`)
)

// LeftoverFile is a staging file that RecoverInterruptedRenumber left in place.
// Name and Original are base names; Original is empty when it is unknown.
type LeftoverFile struct{ Name, Original, Reason string }

// RenumberRecovery reports what RecoverInterruptedRenumber did.
type RenumberRecovery struct {
	Restored []string // original base names put back, in scan order
	// NotSynced lists restored names whose directory sync failed: the
	// rename happened but might not survive a crash.
	NotSynced []string
	Left      []LeftoverFile // staging files left exactly as they were
	Notify    bool           // true when the app should tell the user
}

// RecoverInterruptedRenumber looks for files an interrupted renumber left under
// staging names in chapters/ (hidden, so chapter discovery skips them). A
// chapter is put back under its original name only when that name, and the name
// of its notes file, are free and no other leftover claims the same name. It
// never overwrites and never deletes; everything else stays as it is and is
// reported.
//
// It renames files, so it must run on the same goroutine that runs chapter
// lifecycle commands, never from Open or Refresh (background searches open
// projects concurrently).
func (p *Project) RecoverInterruptedRenumber() RenumberRecovery {
	var rec RenumberRecovery
	if !p.IsProject {
		return rec
	}
	dir := filepath.Join(p.Root, "chapters")
	if _, err := fsutil.ContainedPath(p.Root, dir, false); err != nil {
		rec.Left = append(rec.Left, LeftoverFile{Name: "chapters/", Reason: err.Error()})
		return p.finishRecovery(rec)
	}
	names, err := stagingLeftovers(dir)
	if err != nil {
		rec.Left = append(rec.Left, LeftoverFile{Name: "chapters/", Reason: err.Error()})
		return p.finishRecovery(rec)
	}

	// Two leftovers claiming one original name (compared case-insensitively, as
	// two names that differ only in case are one name on some filesystems).
	claims := map[string]int{}
	for _, n := range names {
		if m := stagedBodyRe.FindStringSubmatch(n); m != nil {
			claims[strings.ToLower(m[2])]++
		}
	}

	handled := map[string]bool{}
	for _, n := range names {
		m := stagedBodyRe.FindStringSubmatch(n)
		if m == nil {
			continue
		}
		orig := m[2]
		body := filepath.Join(dir, n)
		notes := chapterNotesPath(body)
		_, nerr := os.Lstat(notes)
		hasNotes := nerr == nil
		handled[n] = true
		if hasNotes {
			handled[filepath.Base(notes)] = true
		}
		leave := func(reason string) {
			rec.Left = append(rec.Left, LeftoverFile{Name: n, Original: orig, Reason: reason})
			if hasNotes {
				rec.Left = append(rec.Left, LeftoverFile{
					Name:     filepath.Base(notes),
					Original: filepath.Base(chapterNotesPath(orig)),
					Reason:   "kept with its chapter",
				})
			}
		}
		if fi, err := os.Lstat(body); err != nil || !fi.Mode().IsRegular() {
			leave("not a regular file")
			continue
		}
		if strings.HasPrefix(orig, ".") || !strings.HasSuffix(strings.ToLower(orig), ".md") || fsutil.PlainName(orig) != nil {
			leave("not a chapter file name")
			continue
		}
		if claims[strings.ToLower(orig)] > 1 {
			leave("another leftover has the same original name")
			continue
		}
		target := filepath.Join(dir, orig)
		if _, err := os.Lstat(target); err == nil {
			leave("original name " + orig + " is taken")
			continue
		}
		if hasNotes {
			if _, err := os.Lstat(chapterNotesPath(target)); err == nil {
				leave("original notes file name is taken")
				continue
			}
		}
		err := renamePair(body, target)
		if !fsutil.Renamed(err) {
			leave("rename failed: " + err.Error())
			continue
		}
		rec.Restored = append(rec.Restored, orig)
		if err != nil {
			rec.NotSynced = append(rec.NotSynced, orig)
		}
	}

	// A staged sidecar whose chapter is not staged: never guess its owner, since
	// in a partly committed renumber the original name may now hold another
	// chapter.
	for _, n := range names {
		if handled[n] {
			continue
		}
		orig := ""
		if m := stagedNotesRe.FindStringSubmatch(n); m != nil {
			orig = "." + m[2] + ".notes.json"
		}
		rec.Left = append(rec.Left, LeftoverFile{Name: n, Original: orig, Reason: "notes without their chapter"})
	}

	if len(rec.Restored) > 0 {
		_ = p.refreshChapters()
	}
	return p.finishRecovery(rec)
}

// finishRecovery decides whether the user needs to hear about rec. Restored
// chapters are always reported; the same leftovers are reported once.
func (p *Project) finishRecovery(rec RenumberRecovery) RenumberRecovery {
	key := fmt.Sprint(rec.Left)
	rec.Notify = len(rec.Restored) > 0 || (len(rec.Left) > 0 && key != p.lastLeftoverKey)
	p.lastLeftoverKey = key
	return rec
}

// Summary is a one-row message for the status bar.
func (r RenumberRecovery) Summary() string {
	if len(r.Left) > 0 {
		return fmt.Sprintf("Interrupted renumber: %d file(s) kept under temporary names (:notifications)", len(r.Left))
	}
	if len(r.NotSynced) > 0 {
		return fmt.Sprintf("Restored %d chapter(s) after an interrupted renumber, not synced to disk (:notifications)", len(r.Restored))
	}
	return fmt.Sprintf("Restored %d chapter(s) after an interrupted renumber; check the order", len(r.Restored))
}

// Details is the full multi-line explanation for :notifications.
func (r RenumberRecovery) Details() string {
	var b strings.Builder
	b.WriteString("A chapter renumber stopped before it finished.\n")
	if len(r.Restored) > 0 {
		b.WriteString("Restored to their original names:\n")
		for _, n := range r.Restored {
			b.WriteString("  " + n + "\n")
		}
	}
	if len(r.NotSynced) > 0 {
		b.WriteString("Restored, but the chapters/ directory could not be synced to disk, so these\n")
		b.WriteString("renames might not survive a crash: " + strings.Join(r.NotSynced, ", ") + "\n")
	}
	if len(r.Left) > 0 {
		b.WriteString("Left untouched in chapters/ (hidden files; their text is intact):\n")
		for _, f := range r.Left {
			b.WriteString("  " + f.Name + ": " + f.Reason + "\n")
		}
		b.WriteString("To keep a left file, rename it to a chapter name that is not in use, for example\n")
		b.WriteString("\"Chapter (recovered).md\", and rename its notes file (..marginctl-order-<n>-<name>.notes.json),\n")
		b.WriteString("if any, to \".<new name>.notes.json\". Then reopen the project.")
	}
	return strings.TrimRight(b.String(), "\n")
}
