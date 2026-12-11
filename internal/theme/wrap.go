package theme

import (
	"strings"

	"github.com/rivo/uniseg"
)

// Wrap soft-wraps a single logical line (which must not itself contain newlines)
// to at most maxWidth terminal cells per output line, returning one or more
// lines. It is rune- and display-width-aware: it prefers to break at spaces, but
// falls back to breaking inside a word that is itself wider than maxWidth (e.g. a
// long URL or an unbroken JSON error body) so nothing overflows the pane. A
// non-positive maxWidth returns the input unchanged as a single line. An empty
// input yields a single empty line, so blank paragraph separators survive.
func Wrap(s string, maxWidth int) []string {
	if maxWidth <= 0 {
		return []string{s}
	}
	if uniseg.StringWidth(s) <= maxWidth {
		return []string{s}
	}

	var lines []string
	var line strings.Builder
	lineWidth := 0

	flush := func() {
		lines = append(lines, line.String())
		line.Reset()
		lineWidth = 0
	}

	// Split on spaces but keep the ability to hard-break over-long words.
	for _, word := range splitPreservingSpaces(s, maxWidth) {
		w := uniseg.StringWidth(word)
		if lineWidth > 0 && lineWidth+w > maxWidth {
			flush()
		}
		line.WriteString(word)
		lineWidth += w
	}
	if line.Len() > 0 || len(lines) == 0 {
		flush()
	}
	return lines
}

// splitPreservingSpaces breaks s into tokens no wider than maxWidth. Runs of
// text are split at spaces (the space stays attached to the preceding token so
// wrapping collapses it at line ends), and any single token still wider than
// maxWidth is hard-split at a cell boundary.
func splitPreservingSpaces(s string, maxWidth int) []string {
	var tokens []string
	for _, field := range splitAfterSpace(s) {
		if uniseg.StringWidth(field) <= maxWidth {
			tokens = append(tokens, field)
			continue
		}
		tokens = append(tokens, hardSplit(field, maxWidth)...)
	}
	return tokens
}

// splitAfterSpace splits s into tokens, keeping each trailing space attached to
// its token (so "a b " -> ["a ", "b "]). It walks grapheme clusters, so a space
// that carries a combining mark is not separated from it.
func splitAfterSpace(s string) []string {
	var tokens []string
	start := 0
	pos := 0
	state := -1
	for rest := s; rest != ""; {
		var c string
		c, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		pos += len(c)
		if c == " " {
			tokens = append(tokens, s[start:pos])
			start = pos
		}
	}
	if start < len(s) {
		tokens = append(tokens, s[start:])
	}
	return tokens
}

// hardSplit breaks a single over-long token into chunks of at most maxWidth
// cells, never slicing through a grapheme cluster. A cluster wider than
// maxWidth on its own still gets a chunk of its own, since splitting it would
// lose or corrupt text.
func hardSplit(s string, maxWidth int) []string {
	var chunks []string
	start := 0
	pos := 0
	curWidth := 0
	state := -1
	for rest := s; rest != ""; {
		var c string
		var w int
		c, rest, w, state = uniseg.FirstGraphemeClusterInString(rest, state)
		if curWidth+w > maxWidth && pos > start {
			chunks = append(chunks, s[start:pos])
			start = pos
			curWidth = 0
		}
		pos += len(c)
		curWidth += w
	}
	if start < len(s) {
		chunks = append(chunks, s[start:])
	}
	return chunks
}
