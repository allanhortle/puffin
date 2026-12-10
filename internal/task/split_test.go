package task

import (
	"strings"
	"testing"

	"github.com/allanhortle/puffin/internal/store"
)

func TestOnlyAPullRequestThatStandsAloneSplits(t *testing.T) {
	pull := func(number int, head, base, state string) store.TaskChange {
		return store.TaskChange{Repo: "o/r", Number: number, Head: head, Base: base, State: state}
	}
	a, b := pull(1, "a", "main", "OPEN"), pull(2, "b", "main", "OPEN")
	onA := pull(3, "c", "a", "OPEN")
	merged := pull(4, "d", "main", "MERGED")
	elsewhere := store.TaskChange{Repo: "o/other", Number: 5, Head: "a", Base: "b", State: "OPEN"}
	for name, c := range map[string]struct {
		changes []store.TaskChange
		split   store.TaskChange
		want    string // part of the refusal, or none
	}{
		"two side by side":                 {[]store.TaskChange{a, b}, b, ""},
		"beside one in another repository": {[]store.TaskChange{b, elsewhere}, b, ""},
		"the top of a stack":               {[]store.TaskChange{a, onA}, onA, "stacked"},
		"the bottom of a stack":            {[]store.TaskChange{a, onA}, a, "stacked"},
		"beside a stack it is no part of":  {[]store.TaskChange{a, onA, b}, b, ""},
		"the only one":                     {[]store.TaskChange{a}, a, "all"},
		"the only one left open":           {[]store.TaskChange{a, merged}, a, "all"},
		"one that has merged":              {[]store.TaskChange{a, merged}, merged, "not open"},
	} {
		err := splittable(store.Task{Slug: "task", State: store.TaskOpen, Changes: c.changes}, c.split)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want a refusal saying %q", name, err, c.want)
		}
	}
}
