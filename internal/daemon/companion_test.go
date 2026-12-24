package daemon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/allanhortle/puffin/internal/config"
	"github.com/allanhortle/puffin/internal/pr"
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

func TestBranchName(t *testing.T) {
	for head, want := range map[string]string{
		"2026-12-22/abc-202-share-validation": "share validation",
		"2026-12-22/plus_code-signup-limit":   "plus code signup limit",
		"abc-105-add-to-space":                "add to space",
		"someone:patch-1":                     "patch",
		"":                                    "The title",
	} {
		if got := branchName(pr.PR{Head: head, Title: "The title"}); got != want {
			t.Errorf("%s: %q, want %q", head, got, want)
		}
	}
}

// Every word a key can show has an icon.
func TestEveryWordHasAnIcon(t *testing.T) {
	puffins := newIconSet("")
	words := []string{"ready", "building", "waiting", "blocked", "failing", "conflict", "changes", "comments",
		"queued", "merged", "closed", "?", "review", "updated", "reviewed", "draft", "local", "here",
		"snoozed", "setup", "new", "checking", "broken", "quiet", "key-snooze", "key-wake", "key-approve", "key-mic", "key-mic-on", "key-muted", "key-ticket", "key-settings", "key-enter", "key-page", "key-page-back", "key-controls", "key-sweep", "key-new", "key-start", "key-close", "agent-working", "agent-waiting", "loading-1", "loading-2", "loading-3"}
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

// Closing takes two presses on one task, close together.
func TestCloseTakesTwoPresses(t *testing.T) {
	c, now := &companion{}, time.Unix(1000, 0)
	for _, press := range []struct {
		slug  string
		after time.Duration
		want  bool
	}{
		{"a", 0, false}, {"a", time.Second, true},
		{"a", time.Second, false}, // spent: it asks afresh
		{"b", time.Second, false}, // another task
		{"b", closeWait, false},   // lapsed
		{"b", time.Second, true},
	} {
		now = now.Add(press.after)
		if got := c.confirmClose(press.slug, now); got != press.want {
			t.Errorf("%s at %v: %v, want %v", press.slug, now.Unix(), got, press.want)
		}
	}
}

// Ten keys hold ten tasks, or nine and one that turns the page.
func TestPages(t *testing.T) {
	for n, want := range map[int]int{0: 1, 10: 1, 11: 2, 18: 2, 19: 3, 27: 3, 28: 4} {
		if got := pageCount(n, 10); got != want {
			t.Errorf("%d tasks: %d pages, want %d", n, got, want)
		}
	}
	if got := pageCount(5, 1); got != 1 {
		t.Errorf("one key: %d pages, want 1", got)
	}

	c := &companion{cfg: config.Companion{Keys: []string{"0/0", "0/1", "0/2"}}, pager: "0/2"}
	at := func(n, want int) {
		t.Helper()
		if page, _ := c.turned(n); page != want {
			t.Errorf("on page %d of %d tasks, want %d", page, n, want)
		}
	}
	at(5, 0)
	if c.turn("0/0") {
		t.Error("a task's key turned the page")
	}
	c.turn("0/2")
	at(5, 1)
	c.turn("0/2")
	at(5, 2)
	c.turn("0/2")
	at(5, 0) // round to the first
	c.turn("0/2")
	c.turn("0/2")
	at(4, 1) // the last page went
	at(3, 0)
}

// Going back presses one button of Companion's, and nothing that is not one.
func TestGoBack(t *testing.T) {
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
	}))
	defer server.Close()
	c := &companion{cfg: config.Companion{URL: server.URL + "/"}, http: server.Client()}
	for _, back := range []string{"", "2/2/4", "2/4", "../../custom-variable/puffin", "2/2/4/../5"} {
		c.goBack(t.Context(), back)
	}
	if want := []string{"POST /api/location/2/2/4/press"}; !slices.Equal(asked, want) {
		t.Errorf("asked for %v, want %v", asked, want)
	}
}

// A key pressed on the session I am in opens its pull request only if I can
// see the session, and otherwise brings it back.
func TestLooking(t *testing.T) {
	for _, c := range []struct {
		focus, front string
		want         bool
	}{
		{"Ghostty", "Ghostty", true}, {"ghostty", "Ghostty", true},
		{"Ghostty", "Google Chrome", false}, {"Ghostty", "Slack", false},
		{"Ghostty", "", true}, // no telling
		{"", "Google Chrome", true},
	} {
		if got := (&companion{cfg: config.Companion{Focus: c.focus}}).looking(c.front); got != c.want {
			t.Errorf("%q with %q in front: %v, want %v", c.focus, c.front, got, c.want)
		}
	}
}
