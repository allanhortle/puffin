package main

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/allanhortle/puffin/internal/api"
)

func feedBox(m box, msgs ...tea.Msg) box {
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(box)
	}
	return m
}

func pasted(s string) tea.Msg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true} }

func TestBox(t *testing.T) {
	enter, start := tea.KeyMsg{Type: tea.KeyEnter}, api.Box{Start: true}
	fresh := func() box { return feedBox(newBox("o/r", "", ""), tea.WindowSizeMsg{Width: 60, Height: 20}) }

	// Dictation comes with no space between one lot and the next.
	m := feedBox(fresh(), pasted("Fix the login page."), pasted("Then add a test"), pasted(", please."))
	if got, want := m.area.Value(), "Fix the login page. Then add a test, please."; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if m = feedBox(m, start); m.leaving != leaveStart {
		t.Error("the deck did not start it")
	}
	if m = feedBox(fresh(), start, enter); m.leaving != leaveCancel {
		t.Error("an empty box was started")
	}

	// A line break in what is pasted is not Enter.
	m = feedBox(fresh(), tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("one")}, enter)
	if m.leaving == leaveStart || m.area.Value() != "one\n" {
		t.Errorf("left %v with %q", m.leaving, m.area.Value())
	}
	m.typedAt = time.Now().Add(-time.Second)
	if m = feedBox(m, enter); m.leaving != leaveStart {
		t.Error("Enter did not start it")
	}

	// What the daemon hears: a paste, and whether anything is there.
	m = feedBox(fresh(), pasted("hello"))
	if got := <-m.said; got != (wrote{text: true, pasted: true}) {
		t.Errorf("said %+v", got)
	}
}
