// Package editor is the modal text buffer: Normal, Insert, and Visual modes, soft
// wrap, Markdown-tinted rendering, cursor and scroll, search, note anchors, and
// the clipboard. Cursor motions come from one motion table, and every buffer
// change goes through a begin and end edit transaction that owns undo and note
// relocation.
package editor
