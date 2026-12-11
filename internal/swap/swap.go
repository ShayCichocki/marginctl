// Package swap holds the file-level rules for crash-recovery swap files:
// where they live, how generations are numbered, which slot is free, and which
// generations are offerable. It knows nothing about the editor or the root
// model; callers keep the recovery-offer state.
//
// Invariants: a swap is never overwritten or followed through a symlink (every
// slot is checked with Lstat), the live swap is never offered, the
// lowest-numbered offerable generation is offered first, and a slot freed by a
// discard is reused by the lowest-free-slot rule.
package swap

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/userdirs"
)

// MaxGenerations bounds the numbered swap files kept next to one buffer.
const MaxGenerations = 9

// Path is the base swap (generation 1) for file: ".<name>.swp" beside it. ""
// for an empty file name.
func Path(file string) string {
	if file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(file), "."+filepath.Base(file)+".swp")
}

// Generation names generation n of the swap at base. Generation 1 is the base
// path itself; later ones append ".N". A swap for file F is ".F.swp", so no
// real swap name can end in ".N".
func Generation(base string, n int) string {
	if n <= 1 {
		return base
	}
	return base + "." + strconv.Itoa(n)
}

// IsGeneration reports whether p is the base swap or one of its numbered
// generations.
func IsGeneration(p, base string) bool {
	if base == "" || p == "" {
		return false
	}
	for n := 1; n <= MaxGenerations; n++ {
		if p == Generation(base, n) {
			return true
		}
	}
	return false
}

// FirstFree returns the lowest generation (2 to MaxGenerations) at base whose
// path does not exist (by Lstat, so a dangling symlink counts as taken) and is
// not one of skip. "" means every slot is taken.
func FirstFree(base string, skip ...string) string {
	for n := 2; n <= MaxGenerations; n++ {
		p := Generation(base, n)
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

// Found is the result of scanning one buffer's swap generations.
type Found struct {
	Present bool      // an offerable generation exists
	Content string    // contents of the offered generation
	Path    string    // the offered generation
	ModTime time.Time // its modification time
	Others  int       // offerable generations besides the offered one
	Live    string    // the path autosave should write; "" when every slot is taken
}

// Scan finds the offerable swap generations of one buffer. The lowest numbered
// one is offered first. A later session reuses the lowest free slot, so that is
// not necessarily the oldest version. exclude is the live swap, which is never
// offered and never counted as free. Every slot is checked with Lstat: a swap
// must be a regular file, and a symlink planted at a slot is never followed.
// canonical is the buffer's file ("" for an unnamed buffer); a base swap older
// than that file was superseded by a save and is not offered.
func Scan(canonical, base, exclude string) Found {
	var rec Found
	if base == "" {
		return rec
	}
	free := ""
	for n := 1; n <= MaxGenerations; n++ {
		p := Generation(base, n)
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
		if rec.Present {
			rec.Others++
			continue
		}
		rec.Present, rec.Content, rec.Path, rec.ModTime = true, string(data), p, info.ModTime()
	}
	if rec.Present {
		rec.Live = free
	} else {
		rec.Live = base
	}
	return rec
}

// UnnamedPath is the swap for the unnamed buffer with the given id, under the
// user data directory. "" when there is no id or no data directory.
func UnnamedPath(id string) string {
	dir := userdirs.DataDir()
	if id == "" || dir == "" {
		return ""
	}
	return filepath.Join(dir, "recovery", "unnamed-"+id+".swp")
}

// LoadUnnamedID returns the persistent id of the unnamed buffer, creating and
// storing one on first use. "" when it cannot be read or created.
func LoadUnnamedID() string {
	dir := userdirs.DataDir()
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
