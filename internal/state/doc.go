// Package state discovers and creates the contained state/ directory: the
// category table, entry slugs, fixed files such as timeline.md, and the writers
// for new entries and appends. Paths resolve through ResolvePath, which keeps
// them inside state/ and rejects symlinks.
package state
