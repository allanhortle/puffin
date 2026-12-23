package task

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/allanhortle/puffin/internal/glyph"
	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
)

// Whose move a task is, most pressing first. It is the order of the picker,
// and Mine is what the picker marks.
const (
	Mine     = iota // something of mine is red: failing, conflicted, sent back, or waiting on me
	Ready           // a pull request could merge
	Idle            // nothing is waiting on anyone: no pull request yet
	Machine         // checks are running, or it is in the merge queue
	Reviewer        // out for review
	Asleep          // snoozed: put down here by hand until something about it moves
	Watching        // a routine with nothing new to say
	Standing        // lives in a directory of its own with nothing to follow
	Finished        // every pull request merged or closed; ready to sweep, and always last
)

// Before says whether one task comes ahead of another in the list: by whose
// move it is, then by its word, so that within a group the rows that say the
// same thing sit together. A task whose agent is working is at the back of
// its group, whatever its word: it is not asking for a look yet.
func Before(a, b store.Task) bool {
	wa, wb := Summarise(a).Word, Summarise(b).Word
	if pa, pb := place(Rank(a), wa), place(Rank(b), wb); pa != pb {
		return pa < pb
	}
	if a, b := a.Agent == AgentWorking, b.Agent == AgentWorking; a != b {
		return b
	}
	return wordOrder(Rank(a), wa) < wordOrder(Rank(b), wb)
}

// place is where a task sits in the list, from its rank and its word. It is
// the ranks in order, with two moved. What could merge is at the very top: it
// is one key from done. And what is in the merge queue is as good as merged,
// so it is just over what has. Which of a task's stacks speaks for it still
// goes by rank, where red outranks ready.
func place(rank int, word string) int {
	switch {
	case rank == Ready:
		return 2*Mine - 1
	case rank == Machine && word == "queued":
		return 2*Finished - 1
	}
	return 2 * rank
}

// wordOrder puts the words of a group in order: by the alphabet, but for
// what is still waiting on its first review, which is ahead of what has had
// one. A red waiting, which nobody has been asked to review, is among mine and
// has no such claim over what is broken there.
func wordOrder(rank int, word string) string {
	if rank == Reviewer && word == "waiting" {
		return ""
	}
	return word
}

// RankChange is how pressing one pull request, or branch, is.
func RankChange(c store.TaskChange) int {
	switch {
	case c.State == "MERGED" || c.State == "CLOSED":
		return Finished
	case c.Status == pr.Queued:
		return Machine
	// Ahead of a build: they can be answered while it runs. Only on my own. On one I am reviewing the open threads are the
	// author's to answer, and whose move it is is in its status.
	case c.Unresolved > 0 && c.Author == "":
		return Mine
	}
	switch c.Status {
	case pr.Failing, pr.Conflict, pr.ChangesRequested, pr.Commented, pr.WaitingMe, pr.Unasked, pr.ReviewRequested, pr.ReviewUpdated:
		return Mine
	case pr.Reviewed:
		return Reviewer // back with its author, as my own is when out for review
	case pr.Ready:
		// A draft that is green is waiting on nobody until I say it is ready.
		if c.IsDraft {
			return Idle
		}
		return Ready
	case pr.Building:
		return Machine
	case pr.WaitingReview:
		return Reviewer
	}
	return Idle
}

// Live is what a task is still waiting on: its pull requests that have not
// merged or closed. A branch with no pull request counts only when there is
// nothing else, because next to real pull requests it is usually the branch
// the task started on, left behind once the work was split into a stack.
func Live(t store.Task) []store.TaskChange {
	var prs, local []store.TaskChange
	for _, c := range t.Changes {
		switch {
		case c.State == "MERGED" || c.State == "CLOSED":
		case c.Number == 0:
			local = append(local, c)
		default:
			prs = append(prs, c)
		}
	}
	if len(prs) > 0 {
		return prs
	}
	return local
}

// bottoms is the foot of each stack among a task's live changes: the ones not
// based on another of them.
//
// One based on a graphite-base/ branch is not a foot while there is another
// in its repository. Graphite puts a branch on one of those while it
// restacks, and leaves it there when a restack stops halfway, so it is really
// stacked on something of the task's that the name does not say.
func bottoms(live []store.TaskChange) []store.TaskChange {
	heads := map[string]bool{}
	for _, c := range live {
		heads[c.Repo+"#"+c.Head] = true
	}
	var out []store.TaskChange
	firm := map[string]bool{}
	for _, c := range live {
		if !heads[c.Repo+"#"+c.Base] {
			out = append(out, c)
			if !restacking(c) {
				firm[c.Repo] = true
			}
		}
	}
	if len(out) == 0 {
		return live // bases that chase each other in a circle have no foot
	}
	feet := out[:0:0]
	for _, c := range out {
		if !restacking(c) || !firm[c.Repo] {
			feet = append(feet, c)
		}
	}
	return feet
}

func restacking(c store.TaskChange) bool { return strings.HasPrefix(c.Base, "graphite-base/") }

// Headline is the change that speaks for a task: the one that decides where
// it sorts, and the one worth a letter. It is the bottom of the stack, and
// nothing above it. Nothing higher can merge until the bottom does, so the
// bottom is the next thing to act on, and a letter that might be describing
// something three levels up cannot be read. A task with more than one stack
// takes the most pressing of their bottoms.
func Headline(live []store.TaskChange) store.TaskChange {
	live = bottoms(live)
	first := live[0]
	for _, c := range live[1:] {
		if RankChange(c) < RankChange(first) {
			first = c
		}
	}
	return first
}

// Looks is everything about a task that, changing, makes it worth another
// look: each pull request's status, open threads and commit, and what its
// agent is doing.
func Looks(t store.Task) string {
	parts := []string{"agent=" + t.Agent}
	for _, c := range t.Changes {
		parts = append(parts, fmt.Sprintf("%s#%s:%s:%s:%d:%s", c.Repo, c.Head, c.State, c.Status, c.Unresolved, c.HeadSHA))
	}
	return strings.Join(parts, " ")
}

// Snoozed says whether a task was snoozed and nothing about it has moved
// since.
func Snoozed(t store.Task) bool {
	return t.Snooze != "" && t.Snooze == Looks(t)
}

// ErrRoutineSnooze is the answer to snoozing a routine.
var ErrRoutineSnooze = errors.New("a routine is not snoozed: opening it reads its news, and it is quiet until a check finds more")

// Snooze puts a task to the bottom of the list until something about it
// moves, or with wake brings it back now.
func (m *Manager) Snooze(ctx context.Context, slug string, wake bool) (store.Task, error) {
	tasks, err := m.Tasks(ctx)
	if err != nil {
		return store.Task{}, err
	}
	t, ok := store.Find(tasks, slug)
	if !ok {
		return store.Task{}, store.ErrNoTask
	}
	// A routine is not put to sleep. Going to it reads its news, and it
	// comes back by itself when a check finds more.
	if t.Routine != nil {
		return t, ErrRoutineSnooze
	}
	t.Snooze = ""
	if !wake {
		t.Snooze = Looks(t)
	}
	return t, m.store.SetSnooze(ctx, t.ID, t.Snooze)
}

// Rank is how pressing a task is.
func Rank(t store.Task) int {
	if t.State != store.TaskOpen {
		return Finished
	}
	if t.Routine != nil {
		return RankRoutine(t)
	}
	if Snoozed(t) {
		return Asleep
	}
	// An agent that has stopped to ask something is waiting on me, whatever
	// the pull requests say.
	if t.Agent == AgentWaiting {
		return Mine
	}
	// A task that lives in place is somewhere to go back to, not a piece of
	// work that moves. It sits beneath everything that is still moving.
	if t.InPlace {
		return Standing
	}
	live := Live(t)
	if len(live) == 0 {
		return Idle // no branch yet, or open with more to do than what has merged
	}
	rank := RankChange(Headline(live))
	// Whatever is red, an agent in the middle of its turn has the move: a
	// review it is doing, comments it is answering, a build it is fixing. It
	// comes back to me when the agent stops.
	if rank == Mine && t.Agent == AgentWorking {
		return Machine
	}
	return rank
}

// What an agent can report itself to be.
const (
	AgentWorking = "working"
	AgentWaiting = "waiting" // stopped to ask for permission, or a question
	AgentDone    = "done"    // finished its turn
)

// Icon is an agent's state as a character any font has, for where there is no
// font for IconOf: ~ working, ? waiting on me, • finished its turn.
type Icon struct{ Glyph, Colour string }

var Icons = map[string]Icon{
	AgentWorking: {"~", "colour242"},
	AgentWaiting: {"?", "red"},
	AgentDone:    {"•", "colour242"},
}

// agentIcons are the states that have an icon of their own.
var agentIcons = map[string]string{AgentWorking: "agent-working", AgentWaiting: "agent-waiting"}

// IconOf names the one icon a task shows, on a key, in the list and in its
// session's status alike. An agent at work, or stopped to ask me something,
// takes the place of the status: the pull request's state only matters once
// it has stopped.
func IconOf(t store.Task) string {
	if icon, ok := agentIcons[t.Agent]; ok {
		return icon
	}
	return Summarise(t).Word
}

// StatusStyle is a state as a session's status option holds it, styled for
// the status bar. No state is no text.
func StatusStyle(state string) string {
	icon, ok := Icons[state]
	if !ok {
		return ""
	}
	return "#[fg=" + icon.Colour + "]" + icon.Glyph + "#[default]"
}

// Summary is where a task stands, in the few words there is room for. The
// list and a session's status both draw it, so they cannot disagree.
type Summary struct {
	Word   string
	Colour string // a tmux colour name
	// Of the pull request that speaks for the task, when there is one.
	Repo       string
	Number     int
	Unresolved int
	Author     string
	StatusAt   string // when it took that status
	More       int    // its other pull requests, which say nothing here
}

// Numbers is a summary's counts in one short run: •4 is four threads nobody
// has resolved, +6 a stack of six pull requests. Either is left out when
// there is nothing to count.
func (s Summary) Numbers() string {
	out := ""
	if s.Unresolved > 0 {
		out += "•" + strconv.Itoa(s.Unresolved)
	}
	if s.More > 0 {
		out += "+" + strconv.Itoa(s.More+1)
	}
	return out
}

// Summarise is the word for a task: the status of the pull request that
// speaks for it, and for a finished task how it ended. With no pull request
// there is still something to say: that the task lives in a directory as it
// is, that it has not got as far as one.
//
// A task I have snoozed says so in grey, in place of its status, for as
// long as it is asleep.
func Summarise(t store.Task) Summary {
	if t.Routine != nil && t.State == store.TaskOpen {
		return summariseRoutine(*t.Routine)
	}
	out := summarise(t)
	if t.State == store.TaskOpen && Snoozed(t) {
		out.Word, out.Colour = "snoozed", "colour242"
	}
	return out
}

func summarise(t store.Task) Summary {
	live := Live(t)
	if t.State != store.TaskOpen {
		live = t.Changes // a finished task shows how it ended
	}
	// Work that has not got as far as a pull request is yellow, as a draft
	// is. Grey is for what is not moving: here, and a task that has ended.
	out := Summary{Word: "local", Colour: "yellow"}
	if t.InPlace {
		out.Word, out.Colour = "here", "colour242"
	}
	if t.State != store.TaskOpen {
		out.Colour = "colour242"
	}
	if len(live) == 0 {
		return out
	}
	first := Headline(live)
	out.Word, out.More = "local", len(live)-1
	if first.Number != 0 {
		label := pr.PR{Status: first.Status, IsDraft: first.IsDraft}.Label()
		out.Word, out.Colour = label.Word, label.Colour
		out.Number, out.Unresolved, out.Author = first.Number, first.Unresolved, first.Author
		out.Repo, out.StatusAt = first.Repo, first.StatusAt
	}
	return out
}

// letter is a task's summary as its session shows it: the word, its numbers,
// and whose pull request it is when it is one I review. The task's icon goes
// before the word when there is a font to draw it, and its agent's mark after
// everything when there is not. Clicking it is a click on that pull request.
func letter(t store.Task, icons bool) string {
	s := Summarise(t)
	out := "#[fg=" + s.Colour + "]"
	if icons {
		// One space, where the list has two: there is no column to keep here,
		// and the icon has air of its own on either side.
		if g := glyph.Of(IconOf(t)); g != "" {
			out += g + " "
		}
	}
	out += s.Word
	if numbers := s.Numbers(); numbers != "" {
		out += " " + numbers
	}
	if s.Author != "" {
		out += " #[fg=white]" + s.Author
	}
	if s.Number != 0 {
		out = "#[range=user|" + strconv.Itoa(s.Number) + "]" + out + "#[norange]"
	}
	out += "#[default]"
	if !icons {
		out += StatusStyle(t.Agent)
	}
	return out
}

// SyncStatus makes every session show, in front of its name, where its task's
// pull request stands and what its agents are doing. A session that is not a
// task shows its agents alone.
func (m *Manager) SyncStatus(ctx context.Context) error {
	agents, err := m.tmux.Agents(ctx)
	if err != nil {
		return err
	}
	shown, err := m.tmux.Statuses(ctx)
	if err != nil {
		return err
	}
	tasks, err := m.store.Tasks(ctx)
	if err != nil {
		return err
	}
	letters := map[string]string{}
	for _, t := range tasks {
		if t.Routine != nil {
			t.Routine.Checking = m.isChecking(t.ID)
		}
		t.Agent = Foremost(agents[t.Slug])
		letters[t.Slug] = letter(t, m.cfg.IconFont)
	}
	for session, have := range shown {
		want, isTask := letters[session]
		if !isTask {
			want = agentAlone(Foremost(agents[session]), m.cfg.IconFont)
		}
		if want != have {
			if err := m.tmux.SetStatus(ctx, session, want); err != nil {
				return err
			}
		}
	}
	return nil
}

// agentAlone is what a session that is not a task shows.
func agentAlone(state string, icons bool) string {
	if icon, ok := agentIcons[state]; ok && icons {
		return "#[fg=" + Icons[state].Colour + "]" + strings.TrimSuffix(glyph.Lead(icon), " ") + "#[default]"
	}
	return StatusStyle(state)
}

// Foremost is the agent state that speaks for several: one that needs me,
// then one still working, then one that has finished.
func Foremost(states []string) string {
	for _, want := range []string{AgentWaiting, AgentWorking, AgentDone} {
		for _, state := range states {
			if state == want {
				return state
			}
		}
	}
	return ""
}

// Tasks is every live task, with what its agents are doing.
func (m *Manager) Tasks(ctx context.Context) ([]store.Task, error) {
	tasks, err := m.store.Tasks(ctx)
	if err != nil {
		return nil, err
	}
	return m.withAgents(ctx, tasks), nil
}

// TasksSince is every task something has happened to since then, finished
// and swept ones among them.
func (m *Manager) TasksSince(ctx context.Context, since time.Time) ([]store.Task, error) {
	tasks, err := m.store.TasksSince(ctx, since)
	if err != nil {
		return nil, err
	}
	return m.withAgents(ctx, tasks), nil
}

// withAgents says what each open task's agents are doing. A finished task
// has none, and its name may since have gone to another.
func (m *Manager) withAgents(ctx context.Context, tasks []store.Task) []store.Task {
	for i := range tasks {
		if r := tasks[i].Routine; r != nil {
			r.Checking = m.isChecking(tasks[i].ID)
		}
	}
	agents, err := m.tmux.Agents(ctx)
	if err != nil {
		return tasks // the list is still worth having without them
	}
	for i := range tasks {
		if tasks[i].State == store.TaskOpen {
			tasks[i].Agent = Foremost(agents[tasks[i].Slug])
		}
	}
	return tasks
}
