package task

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/allanhortle/puffin/internal/store"
)

func TestRankRoutine(t *testing.T) {
	ready := store.Routine{ReadyAt: "2026-12-01T00:00:00Z", CheckedAt: "2026-12-01T00:00:00Z"}
	with := func(change func(*store.Routine)) store.Routine {
		r := ready
		change(&r)
		return r
	}
	news := func(r *store.Routine) { r.NewsAt = "2026-12-02T00:00:00Z" }
	for name, c := range map[string]struct {
		routine store.Routine
		agent   string
		rank    int
		word    string
	}{
		"being set up":                 {store.Routine{}, AgentWorking, Idle, "setup"},
		"its agent asking":             {store.Routine{}, AgentWaiting, Mine, "setup"},
		"nothing new":                  {ready, "", Watching, "quiet"},
		"news":                         {with(news), "", Mine, "new"},
		"news I have read":             {with(func(r *store.Routine) { news(r); r.SeenAt = "2026-12-03T00:00:00Z" }), "", Watching, "quiet"},
		"news since I last read":       {with(func(r *store.Routine) { news(r); r.SeenAt = "2026-12-01T12:00:00Z" }), "", Mine, "new"},
		"being read":                   {with(func(r *store.Routine) { r.Checking = true }), "", Machine, "checking"},
		"unread news while being read": {with(func(r *store.Routine) { news(r); r.Checking = true }), "", Mine, "new"},
		"broken":                       {with(func(r *store.Routine) { r.Error = "no" }), "", Mine, "broken"},
		"broken, and being read again": {with(func(r *store.Routine) { r.Error = "no"; r.Checking = true }), "", Machine, "checking"},
	} {
		r := c.routine
		task := store.Task{State: store.TaskOpen, Agent: c.agent, Routine: &r}
		if got := Rank(task); got != c.rank {
			t.Errorf("%s: rank %d, want %d", name, got, c.rank)
		}
		if got := Summarise(task).Word; got != c.word {
			t.Errorf("%s: word %q, want %q", name, got, c.word)
		}
	}
	// A quiet routine sits under a snoozed task and over a finished one.
	if !(Asleep < Watching && Watching < Finished) {
		t.Error("a quiet routine is out of place")
	}
}

func TestParseTTL(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"30m": 30 * time.Minute, "4h": 4 * time.Hour, "1d": 24 * time.Hour, "1.5d": 36 * time.Hour, "1h30m": 90 * time.Minute,
	} {
		if got, err := ParseTTL(in); err != nil || got != want {
			t.Errorf("%s: %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "soon", "10s", "0d", "-1h", "d"} {
		if got, err := ParseTTL(in); err == nil {
			t.Errorf("%q was read as %v", in, got)
		}
	}
}

func TestParseReading(t *testing.T) {
	r, err := parseReading([]byte(`{"is_error":false,"result":"x","structured_output":{"changed":true,"headline":"90 this week\nmore","report":"down"},"permission_denials":[]}`), "", nil)
	if err != nil || !r.Changed || r.Headline != "90 this week" || r.Report != "down" {
		t.Errorf("a reading: %+v, %v", r, err)
	}
	for name, c := range map[string]struct{ out, stderr, want string }{
		"refused a tool":    {`{"structured_output":{"changed":false,"headline":"?","report":""},"permission_denials":[{"tool_name":"mcp__x__Query"},{"tool_name":"mcp__x__Query"}]}`, "", "not allowed mcp__x__Query:"},
		"the agent's error": {`{"is_error":true,"result":"No conversation found"}`, "", "No conversation found"},
		"no reading in it":  {`{"is_error":false,"result":"all fine"}`, "", "all fine"},
		"not an answer":     {``, "sh: claude: command not found\n", "command not found"},
	} {
		_, err := parseReading([]byte(c.out), c.stderr, errors.New("exit status 127"))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPanePrompt(t *testing.T) {
	got := panePrompt("Check again.\n\nAnswer with:\n- changed: whether it is news", "signups")
	if strings.ContainsAny(got, "\n\r") {
		t.Errorf("a newline would send the message early: %q", got)
	}
	for _, want := range []string{"Check again. Answer with: - changed:", "puffin routine --report --task signups ", "--news"} {
		if !strings.Contains(got, want) {
			t.Errorf("the message lacks %q: %q", want, got)
		}
	}
}
