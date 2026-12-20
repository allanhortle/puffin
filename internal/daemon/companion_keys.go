package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/allanhortle/puffin/internal/github"
	"github.com/allanhortle/puffin/internal/store"
	"github.com/allanhortle/puffin/internal/task"
)

// The fixed keys: ones that act on wherever I am, or go somewhere that is
// always there. Each answers at once and does its work after, since
// Companion waits only a moment, and says what it did on tmux's status line,
// since a key has no other way to answer.
func (c *companion) fixedKeys(mux *http.ServeMux) {
	mux.HandleFunc("/snooze", c.act(c.snoozeHere))
	mux.HandleFunc("/approve", c.act(c.approveHere))
	mux.HandleFunc("/open", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("session")
		if name == "" {
			http.Error(w, "open needs ?session=NAME", http.StatusBadRequest)
			return
		}
		go c.report(func(ctx context.Context) (string, error) { return "", c.open(ctx, name) })
		w.WriteHeader(http.StatusNoContent)
	})
}

// act runs what a fixed key does on the task I am in.
func (c *companion) act(do func(context.Context, store.Task) (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		go c.report(func(ctx context.Context) (string, error) {
			t, err := c.here(ctx)
			if err != nil {
				return "", err
			}
			return do(ctx, t)
		})
		w.WriteHeader(http.StatusNoContent)
	}
}

// report does what a key asked and shows how it went where I am.
func (c *companion) report(do func(context.Context) (string, error)) {
	ctx, cancel := context.WithTimeout(c.ctx, time.Minute)
	defer cancel()
	said, err := do(ctx)
	if err != nil {
		slog.Warn("companion: a key failed", "err", err)
		said = "puffin: " + err.Error()
	}
	if said == "" {
		return
	}
	if client, _, err := c.tmux.Focused(ctx); err == nil {
		_ = c.tmux.Notify(ctx, client, said)
	}
}

// here is the task of the session I am in.
func (c *companion) here(ctx context.Context) (store.Task, error) {
	_, session, err := c.tmux.Focused(ctx)
	if err != nil {
		return store.Task{}, err
	}
	all, err := c.tasks.Tasks(ctx)
	if err != nil {
		return store.Task{}, err
	}
	for _, t := range all {
		if t.Slug == session && t.State == store.TaskOpen {
			return t, nil
		}
	}
	return store.Task{}, fmt.Errorf("%s is not a task", session)
}

// snoozeHere snoozes the task I am in, or wakes it if it is asleep.
func (c *companion) snoozeHere(ctx context.Context, t store.Task) (string, error) {
	wake := task.Snoozed(t)
	if _, err := c.tasks.Snooze(ctx, t.Slug, wake); err != nil {
		return "", err
	}
	if wake {
		return "woke " + t.Slug, nil
	}
	return "snoozed " + t.Slug, nil
}

// approveHere approves the pull request the task I am in is reviewing, as
// `puffin approve` does, with any notes waiting in my pending review. Only
// somebody else's: my own is not mine to approve.
func (c *companion) approveHere(ctx context.Context, t store.Task) (string, error) {
	sum := task.Summarise(t)
	if sum.Number == 0 {
		return "", fmt.Errorf("%s has no pull request", t.Slug)
	}
	if sum.Author == "" {
		return "", fmt.Errorf("#%d is yours: there is nothing to approve", sum.Number)
	}
	// Said before it is so, as `puffin approve` does: the list stops asking
	// for the review now.
	if err := c.d.store.MarkReviewed(ctx, time.Now(), sum.Repo, sum.Number); err == nil {
		_ = c.tasks.SyncStatus(ctx)
	}
	done, err := github.New().Approve(ctx, sum.Repo, sum.Number, "")
	if err != nil {
		_, _ = c.d.poller.Refresh(ctx, true) // it was not so; GitHub says what is
		return "", err
	}
	c.d.poller.Nudge()
	said := fmt.Sprintf("approved %s#%d", sum.Repo, sum.Number)
	if done.Notes > 0 {
		said += fmt.Sprintf(" with %d pending notes", done.Notes)
	}
	return said, nil
}

// open goes to a session by name: a task's, brought back if it has gone, or
// any other, made in my home directory if there is none.
func (c *companion) open(ctx context.Context, name string) error {
	if _, err := c.tasks.Ensure(ctx, name); err != nil {
		if !errors.Is(err, store.ErrNoTask) {
			return err
		}
		if !c.tmux.HasSession(ctx, name) {
			home, _ := os.UserHomeDir()
			if _, err := c.tmux.NewSession(ctx, name, name, home); err != nil {
				return err
			}
		}
	}
	if err := c.tmux.Switch(ctx, name); err != nil {
		return err
	}
	c.focus(ctx)
	return nil
}
