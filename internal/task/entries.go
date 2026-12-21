package task

import (
	"fmt"
	"sort"

	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
)

// Entry is one row of the one list: a task, or a pull request asking for my
// review that has no task yet. Exactly one is set.
type Entry struct {
	Task   *store.Task
	Review *pr.PR
}

// Entries is the one list, as the picker and the Stream Deck show it: tasks,
// ranked, and the reviews asked of me, whatever is waiting on me first. A
// review request counts as waiting on me, and follows the tasks that are.
// What could merge is over everything, the reviews too.
func Entries(tasks []store.Task, asked []pr.PR) []Entry {
	tasked := map[string]bool{}
	for _, t := range tasks {
		for _, c := range t.Changes {
			tasked[fmt.Sprintf("%s#%d", c.Repo, c.Number)] = true
		}
	}
	var out []Entry
	reviews := func() {
		for i, p := range asked {
			if !tasked[fmt.Sprintf("%s#%d", p.Repo, p.Number)] {
				out = append(out, Entry{Review: &asked[i]})
			}
		}
	}
	placed := false
	for i, t := range tasks {
		if rank := Rank(t); !placed && rank > Mine && rank != Ready {
			reviews()
			placed = true
		}
		out = append(out, Entry{Task: &tasks[i]})
	}
	if !placed {
		reviews()
	}
	return out
}

// List is the one list from everything puffin holds: every task not swept,
// finished ones included until they are, ranked, with the reviews asked of
// me among them. The picker and the Stream Deck both show it, each in its
// own way, so neither has anything the other lacks.
func List(tasks []store.Task, asked []pr.PR) []Entry {
	ranked := append([]store.Task(nil), tasks...)
	sort.SliceStable(ranked, func(i, j int) bool { return Before(ranked[i], ranked[j]) })
	return Entries(ranked, asked)
}
