package daemon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestKeyName(t *testing.T) {
	for slug, want := range map[string]string{
		"prod-7860-firestore-leaks-outside-repos":     "firestore leaks outside repos",
		"review-10115-windows-app":                    "windows app",
		"p-prod-499-shared-documents-search":          "shared documents search",
		"enforce-slop-invariants":                     "enforce slop invariants",
		"puffin":                                      "puffin",
		"2026-plans":                                  "plans",
		"install-typescript-7-1-rc":                   "install typescript 7 1 rc",
		"track-rollout-success-p-prod-478":            "track rollout success",
		"review-10199-claude-can":                     "claude can",
		"prod-511-fix-no-meetings-calendar-analytics": "fix no meetings calendar analytics",
	} {
		if got := keyName(slug); got != want {
			t.Errorf("%s: %q, want %q", slug, got, want)
		}
	}
}

func TestNewestCompanionDatabase(t *testing.T) {
	if !versionLess("/c/v5.1/db.sqlite", "/c/v5.10/db.sqlite") || versionLess("/c/v6.0/db.sqlite", "/c/v5.9/db.sqlite") {
		t.Error("versions ordered as text")
	}
}

// Every word a key can show has an icon.
func TestEveryWordHasAnIcon(t *testing.T) {
	puffins := newIconSet("")
	words := []string{"ready", "building", "waiting", "blocked", "failing", "conflict", "changes", "comments",
		"queued", "merged", "closed", "?", "review", "updated", "reviewed", "draft", "local", "explore", "here",
		"snoozed", "setup", "new", "checking", "broken", "quiet", "key-snooze", "key-wake", "key-approve", "key-mic", "key-mic-on", "key-settings", "key-enter", "agent-working", "agent-waiting"}
	for _, w := range words {
		if icon := puffins.of(w, "#be2a29"); len(icon) < 100 || puffins.of(w, "") == icon {
			t.Errorf("%s has no icon", w)
		}
	}
}

// A 1-bit sprite is cropped to its drawing, scaled by whole pixels, its
// white fill coloured and its black lines left clear.
func TestDrawPixelIcon(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	src.Set(2, 3, color.White) // fill
	src.Set(5, 3, color.White) // fill: a drawing 4 wide, 1 high
	src.Set(3, 3, color.Black) // line
	raw := &bytes.Buffer{}
	_ = png.Encode(raw, src)
	out, err := drawIcon(raw.Bytes(), "#ff0000")
	if err != nil {
		t.Fatal(err)
	}
	img, _ := png.Decode(bytes.NewReader(out))
	if b := img.Bounds(); b.Dx() != 96 || b.Dy() != 96 {
		t.Fatalf("size %v, want 96 square: 4 pixels at 24 each", b)
	}
	at := func(x, y int) color.NRGBA { return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA) }
	if c := at(0, 36); c != (color.NRGBA{255, 0, 0, 255}) {
		t.Errorf("fill is %v, want red", c)
	}
	if c := at(30, 36); c.A != 0 {
		t.Errorf("line is %v, want clear", c)
	}
}
