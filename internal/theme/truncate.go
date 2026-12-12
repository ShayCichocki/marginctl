package theme

import "github.com/rivo/uniseg"

// Truncate shortens s so it fits within maxWidth terminal cells, appending an
// ellipsis ("…") when it has to cut. It measures and cuts by grapheme cluster
// (the same rules the editor uses), so it never slices through a multibyte
// rune, a combining sequence, a ZWJ family or a flag, and it accounts for wide
// clusters (CJK/emoji occupy two cells). A non-positive maxWidth yields the
// empty string.
func Truncate(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if uniseg.StringWidth(s) <= maxWidth {
		return s
	}
	// Reserve one cell for the ellipsis; below that there's no room for even a
	// single content cell, so render the ellipsis alone.
	if maxWidth == 1 {
		return "…"
	}
	budget := maxWidth - 1
	width, end := 0, 0
	state := -1
	for rest := s; rest != ""; {
		var c string
		var w int
		c, rest, w, state = uniseg.FirstGraphemeClusterInString(rest, state)
		if width+w > budget {
			break
		}
		width += w
		end += len(c)
	}
	return s[:end] + "…"
}
