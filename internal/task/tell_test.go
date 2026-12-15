package task

import (
	"testing"

	"github.com/allanhortle/puffin/internal/config"
	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
)

func TestUntold(t *testing.T) {
	m := &Manager{cfg: config.Config{FailingPrompt: config.DefaultFailingPrompt, ConflictPrompt: config.DefaultConflictPrompt}}
	red := store.TaskChange{Repo: "o/r", Head: "a", Base: "main", Number: 7, State: "OPEN", Status: pr.Failing,
		HeadSHA: "abc", Failing: []string{"lint", "unit"}}
	with := func(change func(*store.Task)) store.Task {
		task := store.Task{State: store.TaskOpen, Changes: []store.TaskChange{red}}
		change(&task)
		return task
	}
	for name, c := range map[string]struct {
		task store.Task
		want int
	}{
		"a red build":             {with(func(*store.Task) {}), 1},
		"a conflict":              {with(func(t *store.Task) { t.Changes[0].Status = pr.Conflict }), 1},
		"told of this commit":     {with(func(t *store.Task) { t.Changes[0].Told = "FAILING:abc" }), 0},
		"told of the last commit": {with(func(t *store.Task) { t.Changes[0].Told = "FAILING:old" }), 1},
		"told too often":          {with(func(t *store.Task) { t.Tells = tellBudget }), 0},
		"still building":          {with(func(t *store.Task) { t.Changes[0].Status = pr.Building }), 0},
		"one I am reviewing":      {with(func(t *store.Task) { t.Changes[0].Author = "someone" }), 0},
		"a routine":               {with(func(t *store.Task) { t.Routine = &store.Routine{} }), 0},
		"above another in its stack": {with(func(t *store.Task) {
			t.Changes = append(t.Changes, store.TaskChange{Repo: "o/r", Head: "b", Base: "a", Number: 8,
				State: "OPEN", Status: pr.Conflict, HeadSHA: "def"})
		}), 1},
		"a finished task": {with(func(t *store.Task) { t.State = store.TaskDone }), 0},
	} {
		if got := len(m.untold(c.task, openHeads([]store.Task{c.task}))); got != c.want {
			t.Errorf("%s: %d to tell, want %d", name, got, c.want)
		}
	}

	// The bottom of the stack may be another task's.
	below := store.Task{State: store.TaskOpen, Changes: []store.TaskChange{{Repo: "o/r", Head: "main-fix", Number: 6, State: "OPEN"}}}
	above := with(func(t *store.Task) { t.Changes[0].Base = "main-fix" })
	if len(m.untold(above, openHeads([]store.Task{below, above}))) != 0 {
		t.Error("told of a pull request stacked on another task's")
	}

	m.cfg.FailingPrompt = ""
	if len(m.untold(with(func(*store.Task) {}), nil)) != 0 {
		t.Error("told of a red build with no prompt for one")
	}
}

func TestTelling(t *testing.T) {
	m := &Manager{cfg: config.Config{FailingPrompt: "<pr> is red: <checks>.", ConflictPrompt: "<pr> conflicts with <base>."}}
	news := []store.TaskChange{
		{Repo: "o/r", Number: 7, Status: pr.Failing, Failing: []string{"lint", "unit"}},
		{Repo: "o/r", Number: 8, Status: pr.Conflict, Base: "main"},
		{Repo: "o/r", Number: 9, Status: pr.Failing},
	}
	want := "#7 is red: lint, unit. #8 conflicts with main. #9 is red: its checks."
	if got := m.telling(store.Task{}, news); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	several := store.Task{Worktrees: []store.Worktree{{}, {}}}
	if got, want := m.telling(several, news[:1]), "#7 in o/r is red: lint, unit."; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
