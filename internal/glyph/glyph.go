// Package glyph is the status icons as characters of puffin's own font, for a
// terminal to draw. See build.py for how the font is made.
package glyph

import (
	_ "embed"
	"strconv"
	"strings"
)

//go:embed glyphs.txt
var table string

var glyphs = func() map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(table), "\n") {
		code, name, _ := strings.Cut(line, " ")
		if n, err := strconv.ParseInt(code, 16, 32); err == nil {
			out[name] = string(rune(n))
		}
	}
	return out
}()

// Of is the icon for a status word, or empty if it has none.
func Of(word string) string {
	if word == "?" {
		word = "unknown"
	}
	return glyphs[word]
}

// LeadWidth is how many columns Lead takes.
const LeadWidth = 3

// Lead is a word's icon and the space before the word. The character counts
// as one column and is drawn over two, so the first space is its own.
func Lead(word string) string {
	if g := Of(word); g != "" {
		return g + "  "
	}
	return strings.Repeat(" ", LeadWidth)
}
