package task

import (
	"testing"

	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
)

func TestTicketOf(t *testing.T) {
	open := func(head, title, status string) store.TaskChange {
		return store.TaskChange{Repo: "o/r", Head: head, Base: "main", Title: title, Number: 1, State: "OPEN", Status: status}
	}
	for name, c := range map[string]struct {
		task store.Task
		want string
	}{
		"in a title":                 {store.Task{Changes: []store.TaskChange{open("fix", "Undo ABC-1 (ABC-2)", pr.Ready)}}, "ABC-2"},
		"in a branch":                {store.Task{Changes: []store.TaskChange{open("2026-01-02/abc-12-fix", "Fix", pr.Ready)}}, "ABC-12"},
		"what it was asked for with": {store.Task{LinearID: "ABC-3"}, "ABC-3"},
		"linked to in the prompt":    {store.Task{Prompt: "do https://linear.app/acme/issue/ABC-4/a-title"}, "ABC-4"},
		"only mentioned":             {store.Task{Prompt: "like ABC-5 but better"}, ""},
		"the pull request over the prompt": {store.Task{LinearID: "ABC-3",
			Changes: []store.TaskChange{open("abc-6", "Six", pr.Ready)}}, "ABC-6"},
		"the one that speaks for it": {store.Task{Changes: []store.TaskChange{
			open("abc-7", "Seven", pr.WaitingReview), open("abc-8", "Eight", pr.Failing)}}, "ABC-8"},
		"another of its, failing that": {store.Task{Changes: []store.TaskChange{
			open("abc-7", "Seven", pr.WaitingReview), open("tidy", "Tidy", pr.Failing)}}, "ABC-7"},
		"no such team": {store.Task{Slug: "task-1224-0842", Changes: []store.TaskChange{open("task-1224-0842", "UTF-8", pr.Ready)}}, ""},
		"nothing":      {store.Task{}, ""},
	} {
		if got := NewTickets([]string{"ABC", "DEF"}).Of(c.task); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := NewTickets(nil).Of(store.Task{LinearID: "ABC-3"}); got != "" {
		t.Errorf("with no teams: %q", got)
	}
}
