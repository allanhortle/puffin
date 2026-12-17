package task

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/allanhortle/puffin/internal/git"
	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
)

// How many times a task's agent is told something before I have to go to the
// task for it to be told anything more. An agent that cannot fix a build
// would otherwise be sent at it for as long as it stayed red.
const tellBudget = 3

// told is what is remembered of a telling: the status and the commit. A
// build that is still red on the same commit, or red again after a check was
// run a second time, is the same news.
func told(c store.TaskChange) string { return c.Status + ":" + c.HeadSHA }

// openHeads is the branch of every open pull request the tasks hold, as
// repo#branch. A pull request based on one of them is not the bottom of its
// stack.
func openHeads(tasks []store.Task) map[string]bool {
	heads := map[string]bool{}
	for _, t := range tasks {
		for _, c := range t.Changes {
			if c.Number != 0 && c.State == "OPEN" {
				heads[c.Repo+"#"+c.Head] = true
			}
		}
	}
	return heads
}

// untold is the pull requests of a task that have gone red, or stopped
// merging, without its agent having been told. Only my own: a pull request I
// am reviewing is not the agent's to fix. And only the bottom of a stack,
// whichever task the rest of it is in: nothing above can merge until the
// bottom does, and what is red up there is as often as not the bottom's doing.
// A restack left halfway is no bottom either, as bottoms says.
func (m *Manager) untold(t store.Task, heads map[string]bool) []store.TaskChange {
	if t.State != store.TaskOpen || t.Routine != nil || t.Tells >= tellBudget {
		return nil
	}
	live := Live(t)
	feet := map[string]bool{}
	for _, c := range bottoms(live) {
		feet[c.Repo+"#"+c.Head] = true
	}
	var news []store.TaskChange
	for _, c := range live {
		if c.Number == 0 || c.Author != "" || m.tellPrompt(c.Status) == "" || c.Told == told(c) || heads[c.Repo+"#"+c.Base] || !feet[c.Repo+"#"+c.Head] {
			continue
		}
		news = append(news, c)
	}
	return news
}

func (m *Manager) tellPrompt(status string) string {
	switch status {
	case pr.Failing:
		return m.cfg.FailingPrompt
	case pr.Conflict:
		return m.cfg.ConflictPrompt
	}
	return ""
}

// telling is what the agent is told of those pull requests, as one message.
func (m *Manager) telling(t store.Task, news []store.TaskChange) string {
	var parts []string
	for _, c := range news {
		name := fmt.Sprintf("#%d", c.Number)
		if len(t.Worktrees) > 1 { // a number alone names one in each repository
			name += " in " + c.Repo
		}
		checks := strings.Join(c.Failing, ", ")
		if checks == "" {
			checks = "its checks"
		}
		parts = append(parts, strings.NewReplacer("<pr>", name, "<checks>", checks, "<base>", c.Base).
			Replace(m.tellPrompt(c.Status)))
	}
	return strings.Join(parts, " ")
}

// behind reports whether a pull request's worktree is on a commit GitHub has
// not described yet: one just pushed, which the last fetch was too early
// for, or one not pushed at all. What is known of the pull request is then
// about a commit the agent has already moved on from.
func behind(ctx context.Context, t store.Task, c store.TaskChange) bool {
	for _, w := range t.Worktrees {
		if w.Repo.Name == c.Repo && w.Ref == c.Head {
			head := git.Head(ctx, w.Path)
			return head != "" && head != c.HeadSHA
		}
	}
	return false
}

// Tell has an agent that has finished its turn told when a pull request of
// its task goes red or stops merging, so that the news does not wait for me
// to carry it. An agent in the middle of a turn, or asking me something, is
// told when it stops. One in a session somebody is on is not told at all:
// whoever is there can see the status, and may be typing.
func (m *Manager) Tell(ctx context.Context) error {
	tasks, err := m.store.Tasks(ctx)
	if err != nil {
		return err
	}
	heads := openHeads(tasks)
	var watched map[string]bool
	for _, t := range tasks {
		news := m.untold(t, heads)
		if len(news) == 0 {
			continue
		}
		if watched == nil {
			if watched, err = m.tmux.Watched(ctx); err != nil {
				return err
			}
		}
		if watched[t.Slug] {
			continue
		}
		pane, _ := m.agentPane(ctx, t.Slug)
		if pane == "" {
			continue
		}
		settled := news[:0]
		for _, c := range news {
			if !behind(ctx, t, c) {
				settled = append(settled, c)
			}
		}
		if len(settled) == 0 {
			continue
		}
		if err := m.tmux.Say(ctx, pane, m.telling(t, settled)); err != nil {
			continue // the pane went between looking and typing
		}
		record := map[int64]string{}
		for _, c := range settled {
			record[c.ID] = told(c)
			slog.Info("told the agent", "task", t.Slug, "pr", c.Number, "status", c.Status)
		}
		if err := m.store.Told(ctx, t.ID, record); err != nil {
			return err
		}
	}
	return nil
}
