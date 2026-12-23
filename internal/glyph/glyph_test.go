package glyph

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// Every icon has a character of its own, and every character an icon.
func TestEveryIconHasACharacter(t *testing.T) {
	files, err := os.ReadDir("../daemon/icons")
	if err != nil {
		t.Fatal(err)
	}
	icons, seen := 0, map[string]string{}
	for _, f := range files {
		name, isIcon := strings.CutSuffix(f.Name(), ".png")
		if !isIcon {
			continue
		}
		icons++
		g := Of(name)
		if g == "" {
			t.Errorf("%s is not in glyphs.txt", name)
		} else if other := seen[g]; other != "" {
			t.Errorf("%s and %s share a character", name, other)
		}
		seen[g] = name
	}
	if len(glyphs) != icons {
		t.Errorf("%d characters for %d icons", len(glyphs), icons)
	}
}

func TestLead(t *testing.T) {
	for _, word := range []string{"ready", "?", "no such word"} {
		if n := utf8.RuneCountInString(Lead(word)); n != LeadWidth {
			t.Errorf("%q leads with %d columns, want %d", word, n, LeadWidth)
		}
	}
}
