// Package project discovers and manages a novel project: the chapters/
// directory, chapter listing and lifecycle, file reads and saves, search and
// replace across chapters, and compile. A directory is a project only if it
// contains chapters/. Scaffold creates a new project (a first chapter and the
// state/ layout), and Project.Open never does.
//
// # Chapters
//
// Chapter filenames keep a zero-padded ordering prefix (%03d_). Display titles
// come from the title rule in package mdtitle, falling back to the filename.
// Chapter directory and file names pass through fsutil.SanitizeName, and every
// project-controlled path must pass fsutil containment and reject symlinks.
//
// # Renumbering
//
// Reorder, insert, and duplicate renumber chapters through normalizeOrder. It
// stages every chapter and notes sidecar under .marginctl-order-<i>-<name>
// (sidecar ..marginctl-order-<i>-<name>.notes.json), renames only with
// fsutil.RenameNoReplace, and refuses to start while staging files are left
// over. Rollback moves committed files back to their staging names before
// restoring original names. A RenumberError names any file it could not
// restore (Stranded), and callers never delete files after an incomplete
// rollback.
//
// RecoverInterruptedRenumber restores leftover staging files whose original
// name is free and unclaimed, never overwrites or deletes, and reports the rest.
// The app calls it when it opens or refreshes a project; Project.Open never
// does.
//
// # Chapter moves
//
// Archive, trash, restore, and rename share renamePair, which moves a chapter
// body and its notes sidecar together. It refuses, naming the hidden notes
// file, when a stray .<name>.notes.json already sits at the destination.
// fsutil.RenameNoReplace syncs both directories. When a rename took effect but
// a directory sync failed, the error wraps fsutil.ErrNotDurable and
// fsutil.Renamed reports true; a move that comes back with such an error has
// moved the files, and callers follow the new location and warn.
//
// # Replace
//
// ReplaceInChapters replaces text across all chapters as one transaction. It
// reads and validates every chapter before staging, compares each chapter's
// strong fingerprint again immediately before its commit (so a chapter changed
// on disk after it was read is never overwritten), and rolls back from an
// in-memory journal if a later commit fails. The rollback restores a committed
// chapter only while it still holds exactly what the replace wrote; a chapter
// changed since is left alone and named in ReplaceError.NotRestored.
//
// # Compile
//
// CompileToFileWithOverlay joins the chapters, in order, into manuscript.md.
// It replaces an existing manuscript.md only when its SHA-256 matches the
// record in .manuscript.md.compile.json, written 0600 after each compile. A
// missing, unreadable, or mismatched record refuses with CompileRefusedError
// and writes nothing, not even a .bak. A forced compile (:Compile!) overwrites
// and keeps the .bak.
package project
