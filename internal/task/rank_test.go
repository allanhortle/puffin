package task

import (
	"strings"
	"testing"

	"github.com/allanhortle/puffin/internal/glyph"
	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
)

func TestRank(t *testing.T) {
	open := func(status string) store.TaskChange {
		return store.TaskChange{Number: 1, State: "OPEN", Status: status}
	}
	merged := store.TaskChange{Number: 2, State: "MERGED", Status: pr.Merged}
	local := store.TaskChange{State: "LOCAL", Status: pr.Unknown}
	threads := open(pr.WaitingReview)
	threads.Unresolved = 2
	building := open(pr.Building)
	building.Unresolved = 2
	draft := open(pr.Ready)
	draft.IsDraft = true

	for name, c := range map[string]struct {
		changes []store.TaskChange
		state   string
		want    int
	}{
		"no branch yet":                                {nil, store.TaskOpen, Idle},
		"a branch with no pull request":                {[]store.TaskChange{local}, store.TaskOpen, Idle},
		"failing":                                      {[]store.TaskChange{open(pr.Failing)}, store.TaskOpen, Mine},
		"the worst of a stack wins":                    {[]store.TaskChange{open(pr.Building), open(pr.Conflict), merged}, store.TaskOpen, Mine},
		"threads are mine while it builds":             {[]store.TaskChange{building}, store.TaskOpen, Mine},
		"unresolved threads are mine":                  {[]store.TaskChange{threads}, store.TaskOpen, Mine},
		"ready":                                        {[]store.TaskChange{open(pr.Ready), open(pr.WaitingReview)}, store.TaskOpen, Ready},
		"a green draft waits on nobody":                {[]store.TaskChange{draft}, store.TaskOpen, Idle},
		"building":                                     {[]store.TaskChange{open(pr.Building), open(pr.WaitingReview)}, store.TaskOpen, Machine},
		"nobody asked for the review it needs":         {[]store.TaskChange{open(pr.Unasked)}, store.TaskOpen, Mine},
		"out for review":                               {[]store.TaskChange{open(pr.WaitingReview), merged}, store.TaskOpen, Reviewer},
		"all merged but not yet marked done":           {[]store.TaskChange{merged}, store.TaskOpen, Idle},
		"a leftover branch does not outrank the stack": {[]store.TaskChange{local, open(pr.Building), open(pr.Building)}, store.TaskOpen, Machine},
		"done": {[]store.TaskChange{merged}, store.TaskDone, Finished},
	} {
		if got := Rank(store.Task{State: c.state, Changes: c.changes}); got != c.want {
			t.Errorf("%s: rank %d, want %d", name, got, c.want)
		}
	}
}

func TestAgentChangesWhoseMoveItIs(t *testing.T) {
	review := []store.TaskChange{{Number: 1, State: "OPEN", Status: pr.ReviewRequested}}
	updated := []store.TaskChange{{Number: 1, State: "OPEN", Status: pr.ReviewUpdated}}
	failing := []store.TaskChange{{Number: 1, State: "OPEN", Status: pr.Failing}}
	waiting := []store.TaskChange{{Number: 1, State: "OPEN", Status: pr.WaitingReview}}
	comments := []store.TaskChange{{Number: 1, State: "OPEN", Status: pr.Commented}}
	threads := []store.TaskChange{{Number: 1, State: "OPEN", Status: pr.WaitingReview, Unresolved: 2}}
	ready := []store.TaskChange{{Number: 1, State: "OPEN", Status: pr.Ready}}
	for name, c := range map[string]struct {
		changes []store.TaskChange
		agent   string
		want    int
	}{
		"a review nobody has started":           {review, "", Mine},
		"a review an agent is doing":            {review, AgentWorking, Machine},
		"a pushed-since review an agent is on":  {updated, AgentWorking, Machine},
		"a review whose agent has finished":     {review, AgentDone, Mine},
		"a review whose agent is asking":        {review, AgentWaiting, Mine},
		"my failing pull request, agent on it":  {failing, AgentWorking, Machine},
		"comments an agent is answering":        {comments, AgentWorking, Machine},
		"comments whose agent has finished":     {comments, AgentDone, Mine},
		"threads open while an agent works":     {threads, AgentWorking, Machine},
		"ready to merge, agent or not":          {ready, AgentWorking, Ready},
		"an agent asking outranks a quiet task": {waiting, AgentWaiting, Mine},
	} {
		got := Rank(store.Task{State: store.TaskOpen, Changes: c.changes, Agent: c.agent})
		if got != c.want {
			t.Errorf("%s: rank %d, want %d", name, got, c.want)
		}
	}
}

func TestOnlyTheBottomOfAStackSpeaks(t *testing.T) {
	pull := func(number int, head, base, status string) store.TaskChange {
		return store.TaskChange{Repo: "o/r", Number: number, Head: head, Base: base, State: "OPEN", Status: status}
	}
	stack := []store.TaskChange{
		pull(3, "c", "b", pr.Failing),
		pull(1, "a", "main", pr.Building),
		pull(2, "b", "a", pr.Conflict),
	}
	task := store.Task{State: store.TaskOpen, Changes: stack}
	if got := Headline(Live(task)); got.Number != 1 {
		t.Errorf("headline is #%d, want the bottom", got.Number)
	}
	if got := Rank(task); got != Machine {
		t.Errorf("rank %d: red higher up the stack leaked through", got)
	}

	// Once the bottom merges, the next one up is the bottom.
	stack[1].State, stack[1].Status = "MERGED", pr.Merged
	if got := Headline(Live(task)); got.Number != 2 {
		t.Errorf("after the bottom merged, headline is #%d", got.Number)
	}

	// Two stacks in one task: the more pressing bottom.
	two := store.Task{State: store.TaskOpen, Changes: []store.TaskChange{
		pull(1, "a", "main", pr.WaitingReview), pull(2, "b", "a", pr.Failing),
		pull(5, "x", "main", pr.Conflict),
	}}
	if got := Headline(Live(two)); got.Number != 5 {
		t.Errorf("of two stacks, headline is #%d", got.Number)
	}

	// A restack left halfway puts the second on a graphite-base/ branch,
	// which is no reason for it to speak over the real bottom.
	halfway := store.Task{State: store.TaskOpen, Changes: []store.TaskChange{
		pull(1, "a", "main", pr.Ready), pull(2, "b", "graphite-base/2", pr.Failing), pull(3, "c", "b", pr.Ready),
	}}
	if got := Headline(Live(halfway)); got.Number != 1 {
		t.Errorf("mid-restack, headline is #%d, want the real bottom", got.Number)
	}
	// Alone in its repository it is all there is to go on.
	alone := store.Task{State: store.TaskOpen, Changes: []store.TaskChange{
		pull(2, "b", "graphite-base/2", pr.Failing), pull(3, "c", "b", pr.Ready),
	}}
	if got := Headline(Live(alone)); got.Number != 2 {
		t.Errorf("with nothing under it, headline is #%d", got.Number)
	}
}

func TestATaskInPlaceSortsUnderWhatMoves(t *testing.T) {
	here := store.Task{State: store.TaskOpen, InPlace: true}
	done := store.Task{State: store.TaskDone}
	out := store.Task{State: store.TaskOpen, Changes: []store.TaskChange{{Number: 1, State: "OPEN", Status: pr.WaitingReview}}}
	// Under what is still moving, and over what has finished, which is last.
	if !Before(out, here) || !Before(here, done) {
		t.Errorf("in place ranks %d, out for review %d, finished %d", Rank(here), Rank(out), Rank(done))
	}
	here.Agent = AgentDone
	if Rank(here) != Standing {
		t.Errorf("a finished agent moved it to %d", Rank(here))
	}
	here.Agent = AgentWaiting
	if Rank(here) != Mine {
		t.Errorf("an agent asking in place ranks %d, want it at the top", Rank(here))
	}
}

func TestStatusNamesTheAuthorOfAReview(t *testing.T) {
	review := store.Task{Changes: []store.TaskChange{
		{Head: "fix", Number: 7, State: "OPEN", Status: pr.ReviewRequested, Author: "sam"},
	}}
	if got := letter(review, false); !strings.Contains(got, "review #[fg=white]sam") {
		t.Errorf("a review does not name its author: %q", got)
	}
	mine := store.Task{Changes: []store.TaskChange{{Head: "fix", Number: 7, State: "OPEN", Status: pr.Ready}}}
	if got := letter(mine, false); strings.Contains(got, "white") {
		t.Errorf("my own pull request names an author: %q", got)
	}
}

// The list and a session's status are the same summary, so a task whose pull
// requests have all merged says so in both instead of going blank in one.
func TestSummaryOfATaskWithNothingOpen(t *testing.T) {
	done := store.Task{State: store.TaskDone, Changes: []store.TaskChange{
		{Head: "fix", Number: 7, State: "MERGED", Status: pr.Merged},
	}}
	if got := Summarise(done); got.Word != "merged" || got.Number != 7 {
		t.Errorf("a finished task: %+v", got)
	}
	if got := letter(done, false); !strings.Contains(got, "merged") || !strings.Contains(got, "range=user|7") {
		t.Errorf("its session shows %q", got)
	}
	for _, c := range []struct {
		word string
		task store.Task
	}{
		{"here", store.Task{State: store.TaskOpen, InPlace: true}},
		{"local", store.Task{State: store.TaskOpen}}, // no branch, or not yet
		{"local", store.Task{State: store.TaskOpen, Changes: []store.TaskChange{{Head: "fix", State: "LOCAL"}}}},
	} {
		if got := letter(c.task, false); !strings.Contains(got, c.word) || strings.Contains(got, "range") {
			t.Errorf("want %s with nothing to click, got %q", c.word, got)
		}
	}
}

func TestSnooze(t *testing.T) {
	asked := store.Task{State: store.TaskOpen, Changes: []store.TaskChange{
		{Repo: "o/r", Head: "a", Number: 1, State: "OPEN", Status: pr.ReviewUpdated, HeadSHA: "one"}}}
	if Rank(asked) != Mine {
		t.Fatalf("an updated review ranks %d before it is snoozed", Rank(asked))
	}
	asked.Snooze = Looks(asked)
	if Rank(asked) != Asleep {
		t.Errorf("snoozed, it ranks %d", Rank(asked))
	}
	if got := Summarise(asked).Word; got != "snoozed" {
		t.Errorf("snoozed, it says %q", got)
	}
	for name, move := range map[string]func(*store.Task){
		"another push":    func(t *store.Task) { t.Changes[0].HeadSHA = "two" },
		"a new status":    func(t *store.Task) { t.Changes[0].Status = pr.ReviewRequested },
		"a new thread":    func(t *store.Task) { t.Changes[0].Unresolved = 1 },
		"its agent stops": func(t *store.Task) { t.Agent = AgentWaiting },
	} {
		moved := asked
		moved.Changes = append([]store.TaskChange(nil), asked.Changes...)
		move(&moved)
		if Rank(moved) != Mine {
			t.Errorf("%s left it asleep, ranked %d", name, Rank(moved))
		}
		if got := Summarise(moved).Word; got == "snoozed" {
			t.Errorf("%s left it saying snoozed", name)
		}
	}
	asked.Changes[0].State, asked.Changes[0].Status = "MERGED", pr.Merged
	asked.State = store.TaskDone
	if Rank(asked) != Finished {
		t.Errorf("finished while snoozed, it ranks %d", Rank(asked))
	}
}

func TestAGroupKeepsItsWordsTogether(t *testing.T) {
	with := func(status string) store.Task {
		return store.Task{State: store.TaskOpen, Changes: []store.TaskChange{{Number: 1, State: "OPEN", Status: status}}}
	}
	waiting, reviewed := with(pr.WaitingReview), with(pr.Reviewed)
	if Rank(waiting) != Rank(reviewed) {
		t.Fatalf("waiting ranks %d, reviewed %d", Rank(waiting), Rank(reviewed))
	}
	if !Before(waiting, reviewed) || Before(reviewed, waiting) {
		t.Error("waiting is not ahead of reviewed")
	}
	// What could merge is over what is red.
	if ready, failing := with(pr.Ready), with(pr.Failing); !Before(ready, failing) || Before(failing, ready) {
		t.Error("ready is not ahead of failing")
	}
	// Red waiting is under what is broken, not over it.
	if unasked, failing := with(pr.Unasked), with(pr.Failing); !Before(failing, unasked) || Before(unasked, failing) {
		t.Error("failing is not ahead of a review nobody is asked for")
	}
	// In the merge queue is under everything but what has merged.
	queued, here, done := with(pr.Queued), store.Task{State: store.TaskOpen, InPlace: true}, store.Task{State: store.TaskDone}
	if !Before(here, queued) || !Before(queued, done) || !Before(with(pr.Building), queued) {
		t.Error("queued is not just over merged")
	}
	// An agent at work is at the back of its group, behind every word in it.
	busy := with(pr.WaitingReview)
	busy.Agent = AgentWorking
	if !Before(reviewed, busy) || Before(busy, reviewed) || !Before(busy, queued) {
		t.Error("a working agent is not at the back of its group")
	}
	if Before(waiting, waiting) {
		t.Error("a word is ahead of itself")
	}
}

// Open threads on a pull request I have reviewed are its author's to answer:
// they are shown, and do not bring it back to me.
func TestThreadsOnAReviewAreNotMine(t *testing.T) {
	reviewed := store.TaskChange{Number: 1, State: "OPEN", Status: pr.Reviewed, Unresolved: 2, Author: "someone"}
	if got := RankChange(reviewed); got != Reviewer {
		t.Errorf("a reviewed pull request with open threads ranks %d, want %d", got, Reviewer)
	}
	mine := store.TaskChange{Number: 2, State: "OPEN", Status: pr.WaitingReview, Unresolved: 2}
	if got := RankChange(mine); got != Mine {
		t.Errorf("my own with open threads ranks %d, want %d", got, Mine)
	}
}

func TestNextPassesOverWhatWasDealtWith(t *testing.T) {
	approved := store.Task{Slug: "approved", Changes: []store.TaskChange{{Repo: "o/r", Number: 1}}}
	other := store.Task{Slug: "other", Changes: []store.TaskChange{{Repo: "o/r", Number: 2}}}
	asked := pr.PR{Repo: "o/r", Number: 1}
	list := []Entry{{Review: &asked}, {Task: &approved}, {Task: &other}}
	if next, ok := Next(list, "o/r", 1); !ok || next.Task == nil || next.Task.Slug != "other" {
		t.Errorf("next is %+v, want other", next)
	}
	if _, ok := Next(list[:2], "o/r", 1); ok {
		t.Error("with nothing else on the list, there is no next")
	}
}

// A session's status shows one icon, the agent's while it works or asks, and
// the plain marks only where there is no font for that.
func TestAnAgentAtWorkTakesTheIcon(t *testing.T) {
	for state, icon := range map[string]string{
		"": "ready", AgentDone: "ready", AgentWorking: "agent-working", AgentWaiting: "agent-waiting",
	} {
		ready := store.Task{State: store.TaskOpen, Agent: state, Changes: []store.TaskChange{{Head: "fix", Number: 7, State: "OPEN", Status: pr.Ready}}}
		if got := IconOf(ready); got != icon {
			t.Errorf("agent %q shows %s, want %s", state, got, icon)
		}
		mark := StatusStyle(state)
		if got := letter(ready, true); !strings.Contains(got, glyph.Of(icon)) || mark != "" && strings.Contains(got, mark) {
			t.Errorf("agent %q with icons: %q", state, got)
		}
		if got := letter(ready, false); !strings.HasSuffix(got, mark) {
			t.Errorf("agent %q without icons: %q", state, got)
		}
	}
}
