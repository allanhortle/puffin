package main

import (
	"strings"
	"testing"
	"time"

	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
)

func TestSinceTime(t *testing.T) {
	zone := time.FixedZone("AEDT", 11*3600)
	now := time.Date(2026, 12, 3, 15, 30, 0, 0, zone)
	for in, want := range map[string]time.Time{
		"today":      time.Date(2026, 12, 3, 0, 0, 0, 0, zone),
		"yesterday":  time.Date(2026, 12, 2, 0, 0, 0, 0, zone),
		"2026-11-30": time.Date(2026, 11, 30, 0, 0, 0, 0, zone),
		"3d":         time.Date(2026, 11, 30, 15, 30, 0, 0, zone),
		"12h":        time.Date(2026, 12, 3, 3, 30, 0, 0, zone),
	} {
		if got, err := sinceTime(in, now); err != nil || !got.Equal(want) {
			t.Errorf("%s: %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "d", "soon", "0d", "3w"} {
		if _, err := sinceTime(bad, now); err == nil {
			t.Errorf("%q was taken as a time", bad)
		}
	}
}

func TestLayOutCutsTitles(t *testing.T) {
	rows := []pickRow{{status: "s", name: "short", title: "a title that is far too long to fit"}, {status: "s", name: "a-longer-name", author: "sam", title: "ok"}}
	for _, line := range layOut(rows, statusShown+15+5+10, false) {
		_ = line
	}
	got := layOut(rows, statusShown+15+5+10, false)[0]
	if want := "s" + "short" + "          " + "     " + "a title t…"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestAge(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for at, want := range map[string]string{
		"2026-12-07T11:48:00Z": "12m",
		"2026-12-07T07:00:00Z": "5h",
		"2026-12-06T00:00:00Z": "36h",
		"2026-12-04T11:00:00Z": "3d",
		"":                     "",
	} {
		if got := age(at, now); got != want {
			t.Errorf("%q: %q, want %q", at, got, want)
		}
	}
}

func TestWith(t *testing.T) {
	colourful = false
	for name, c := range map[string]struct {
		pr   pr.PR
		want string
	}{
		"needs a review with nobody asked": {pr.PR{Status: pr.Unasked}, "nobody asked"},
		"asked of people and a team":       {pr.PR{Status: pr.WaitingReview, Asked: []string{"sam", "alex"}, AskedTeams: 1}, "asked sam, alex, 1 team"},
		"one approval, another asked":      {pr.PR{Status: pr.WaitingReview, Asked: []string{"sam"}, Approved: []string{"kim"}}, "asked sam · approved kim"},
		"ready, with nothing to say":       {pr.PR{Status: pr.Ready}, ""},
		"failing":                          {pr.PR{Status: pr.Failing, Checks: pr.Checks{Fail: 2}}, "2 checks failing"},
	} {
		if got := with(c.pr); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestEntries(t *testing.T) {
	mine := store.Task{Slug: "mine", State: store.TaskOpen, Changes: []store.TaskChange{
		{Repo: "o/r", Head: "a", Number: 1, State: "OPEN", Status: pr.Failing}}}
	out := store.Task{Slug: "out", State: store.TaskOpen, Changes: []store.TaskChange{
		{Repo: "o/r", Head: "b", Number: 2, State: "OPEN", Status: pr.WaitingReview}}}
	asked := []pr.PR{{Repo: "o/r", Number: 2}, {Repo: "o/r", Number: 3}}
	var got []string
	for _, e := range entries([]store.Task{mine, out}, asked) {
		if e.task != nil {
			got = append(got, e.task.Slug)
		} else {
			got = append(got, prKey(e.review.Repo, e.review.Number))
		}
	}
	// A review asked follows what is waiting on me, and one a task already
	// has is that task's row.
	if want := "mine o/r#3 out"; strings.Join(got, " ") != want {
		t.Errorf("%v, want %s", got, want)
	}
}

func TestShown(t *testing.T) {
	link := hyperlink("https://example.com/room/1", "\x1b[2m#12\x1b[0m")
	if got := shown("a " + link + " é"); got != 7 {
		t.Errorf("%d columns, want 7", got)
	}
}
