package task

import (
	"regexp"
	"strings"

	"github.com/allanhortle/puffin/internal/store"
)

// Tickets finds a task's Linear ticket. It knows the teams there are, as
// plenty else looks like a ticket: task-1224-0842, review-541, utf-8.
type Tickets struct{ id *regexp.Regexp }

func NewTickets(teams []string) Tickets {
	var keys []string
	for _, team := range teams {
		if team = strings.TrimSpace(team); team != "" {
			keys = append(keys, regexp.QuoteMeta(team))
		}
	}
	if len(keys) == 0 {
		return Tickets{}
	}
	return Tickets{regexp.MustCompile(`(?i)\b(?:` + strings.Join(keys, "|") + `)-\d+\b`)}
}

// Of is the ticket a task is for, such as PROD-123, or empty. The pull
// request that speaks for the task says best, since a task can hold several
// and each have its own; then what the task was asked for with; then any
// other pull request of its.
func (k Tickets) Of(t store.Task) string {
	if k.id == nil {
		return ""
	}
	live := Live(t)
	if len(live) > 0 {
		if id := k.ofChange(Headline(live)); id != "" {
			return id
		}
	}
	// A ticket further into a prompt may only be mentioned, unless it is
	// linked to.
	for _, asked := range []string{t.LinearID, linearLink.FindString(t.Prompt), t.Slug} {
		if id := k.id.FindString(asked); id != "" {
			return strings.ToUpper(id)
		}
	}
	for _, c := range append(live, t.Changes...) {
		if id := k.ofChange(c); id != "" {
			return id
		}
	}
	return ""
}

var linearLink = regexp.MustCompile(`linear\.app/[\w-]+/issue/[A-Za-z]+-\d+`)

// ofChange reads a title before a branch, and the end of it before the start:
// "Undo PROD-1 (PROD-2)" is for PROD-2.
func (k Tickets) ofChange(c store.TaskChange) string {
	if ids := k.id.FindAllString(c.Title, -1); len(ids) > 0 {
		return strings.ToUpper(ids[len(ids)-1])
	}
	return strings.ToUpper(k.id.FindString(c.Head))
}
