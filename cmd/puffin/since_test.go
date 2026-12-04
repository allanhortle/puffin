package main

import (
	"testing"
	"time"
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
	for _, line := range layOut(rows, statusShown+15+5+10) {
		_ = line
	}
	got := layOut(rows, statusShown+15+5+10)[0]
	if want := "s" + "short" + "          " + "     " + "a title t…"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}
