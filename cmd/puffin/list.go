package main

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
	"github.com/allanhortle/puffin/internal/task"
)

// entry is one row of the list: a task, or a pull request asking for my
// review that has no task yet.
type entry struct {
	task   *store.Task
	review *pr.PR
}

// entries is the one list: my tasks and the reviews asked of me, whatever is
// waiting on me first. A review request counts as waiting on me, and follows
// the tasks that are.
func entries(tasks []store.Task, asked []pr.PR) []entry {
	tasked := map[string]bool{}
	for _, t := range tasks {
		for _, c := range t.Changes {
			tasked[prKey(c.Repo, c.Number)] = true
		}
	}
	var out []entry
	reviews := func() {
		for i, p := range asked {
			if !tasked[prKey(p.Repo, p.Number)] {
				out = append(out, entry{review: &asked[i]})
			}
		}
	}
	placed := false
	for i, t := range tasks {
		// What could merge is over everything, the reviews too.
		if rank := task.Rank(t); !placed && rank > task.Mine && rank != task.Ready {
			reviews()
			placed = true
		}
		out = append(out, entry{task: &tasks[i]})
	}
	if !placed {
		reviews()
	}
	return out
}

func prKey(repo string, number int) string { return fmt.Sprintf("%s#%d", repo, number) }

// word is what the row starts with.
func (e entry) word() string {
	if e.task == nil {
		return "review"
	}
	return task.Summarise(*e.task).Word
}

func (e entry) row() pickRow {
	if e.task == nil {
		return reviewLine(*e.review)
	}
	return pickLine(*e.task)
}

func rowsOf(es []entry) []pickRow {
	rows := make([]pickRow, len(es))
	for i, e := range es {
		rows[i] = e.row()
	}
	return rows
}

// list is every way of looking at what puffin holds: the picker's list, the
// same with who each row is with, one task in full, or a row a pull request.
func list(flags flagMap, rest []string) error {
	var err error
	has := func(names ...string) bool {
		for _, name := range names {
			if _, ok := flags[name]; ok {
				return true
			}
		}
		return false
	}
	// Mine is work of my own, and the others are somebody else's pull
	// requests: the ones I have a task to review, and the ones asking.
	mine, others := has("--mine"), has("--others")
	if mine == others {
		mine, others = true, true
	}
	// A state is the word a row starts with, or what became of the task:
	// open, done or discarded. Several, with commas or by repeating the flag.
	var states []string
	if has("--state") {
		states = strings.Split(strings.Join(flags["--state"], ","), ",")
	}
	if has("--prs") {
		return listPRs(mine, others, states, has("--json"))
	}

	since := last(flags["--since"])
	if has("--today") {
		since = "today"
	}
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	c := daemonClient()
	var all []store.Task
	var asked []pr.PR
	var from time.Time
	if since != "" {
		if from, err = sinceTime(since, time.Now()); err != nil {
			return err
		}
		if all, err = c.TasksSince(ctx, from); err != nil {
			return err
		}
		sort.SliceStable(all, func(i, j int) bool { return task.Before(all[i], all[j]) })
	} else {
		if all, err = ranked(); err != nil {
			return err
		}
		// A review nobody has started has had nothing happen to it, and is
		// not one task in full.
		if others && len(rest) == 0 {
			r, err := c.Reviews(ctx)
			if err != nil {
				return err
			}
			asked = r.PRs
		}
	}
	kept := all[:0]
	for _, t := range all {
		review := t.Flow == "review"
		if (review && !others) || (!review && !mine) {
			continue
		}
		if states != nil && !slices.Contains(states, t.State) && !slices.Contains(states, task.Summarise(t).Word) {
			continue
		}
		kept = append(kept, t)
	}
	all = kept
	if states != nil && !slices.Contains(states, "review") {
		asked = nil
	}

	wantsDetail := has("-l", "--detail")
	if has("--json") && !wantsDetail {
		return printJSON(all)
	}
	if len(rest) > 0 {
		for _, t := range all {
			if t.Slug == rest[0] {
				printTask(t, true)
				return nil
			}
		}
		return fmt.Errorf("%q: %w", rest[0], store.ErrNoTask)
	}
	// Cut to the terminal, so that a long title does not wrap the columns
	// out of line.
	width := 0
	if term.IsTerminal(int(os.Stdout.Fd())) {
		width, _, _ = term.GetSize(int(os.Stdout.Fd()))
	}
	es := entries(all, asked)
	if since != "" && !has("--json") {
		fmt.Println(paint("colour242", fmt.Sprintf("  %s since %s", plural(len(all), "task", "tasks"), from.Format("Mon 2 Jan 15:04"))))
	}
	lines := layOut(rowsOf(es), width)
	if wantsDetail {
		held, err := c.PRs(ctx)
		if err != nil {
			return err
		}
		live := map[string]pr.PR{}
		for _, p := range append(held.PRs, held.Reviews.PRs...) {
			live[prKey(p.Repo, p.Number)] = p
		}
		if has("--json") {
			rows := []jsonRow{}
			for _, e := range es {
				row := e.json()
				row.Age, row.With = e.about(live, time.Now())
				rows = append(rows, row)
			}
			return printJSON(rows)
		}
		lines = detail(es, live, time.Now(), width)
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

// age is how long ago a stamp was, in one unit: 12m, 5h, 3d.
func age(at string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return ""
	}
	switch d := now.Sub(t); {
	case d < time.Hour:
		return fmt.Sprintf("%dm", max(int(d/time.Minute), 0))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
}

// with says who a pull request of mine is with: who is asked for a review,
// and whose verdict stands. Nobody asked, on one that is out for review, is
// the thing worth seeing, and is red.
func with(p pr.PR) string {
	var parts []string
	asked := append([]string(nil), p.Asked...)
	if p.AskedTeams > 0 {
		asked = append(asked, plural(p.AskedTeams, "team", "teams"))
	}
	if len(asked) > 0 {
		parts = append(parts, "asked "+strings.Join(asked, ", "))
	} else if p.Status == pr.WaitingReview {
		parts = append(parts, paint("red", "nobody asked"))
	}
	for _, said := range []struct {
		word string
		who  []string
	}{{"approved", p.Approved}, {"changes", p.ChangesBy}, {"commented", p.Commented}} {
		if len(said.who) > 0 {
			parts = append(parts, said.word+" "+strings.Join(said.who, ", "))
		}
	}
	switch {
	case p.Checks.Fail > 0:
		parts = append(parts, paint("red", plural(p.Checks.Fail, "check failing", "checks failing")))
	case p.Checks.Awaiting > 0:
		parts = append(parts, "held by "+strings.Join(p.Checks.AwaitingOn, ", "))
	case p.Checks.Pending > 0:
		parts = append(parts, "building")
	}
	return strings.Join(parts, paint("colour242", " · "))
}

// linkPR makes text a link to a pull request, on a terminal. Anything else
// reading the output gets the text alone.
func linkPR(repo string, number int, text string) string {
	if !colourful || number == 0 {
		return text
	}
	return hyperlink(prURL(pr.PR{Repo: repo, Number: number}), text)
}

// shown is how many columns a string takes up once its colours and links
// are taken out.
func shown(s string) int {
	n := 0
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "\x1b]"): // a link, up to its terminator
			end := strings.Index(s[i:], "\x1b\\")
			if end < 0 {
				return n
			}
			i += end + 2
		case s[i] == '\x1b': // a colour, up to its m
			end := strings.IndexByte(s[i:], 'm')
			if end < 0 {
				return n
			}
			i += end + 1
		default:
			_, size := utf8.DecodeRuneInString(s[i:])
			i += size
			n++
		}
	}
	return n
}

// about is what a row has to say that the picker has no room for: how long
// it has been as it is, and who it is with.
func (e entry) about(live map[string]pr.PR, now time.Time) (howLong, who string) {
	if e.task == nil {
		return "", "by " + e.review.Author
	}
	if e.task.Routine != nil && e.task.State == store.TaskOpen {
		if read := age(e.task.Routine.CheckedAt, now); read != "" {
			who = "read " + read + " ago"
		}
		return "", who
	}
	sum := task.Summarise(*e.task)
	if sum.Author != "" {
		who = "by " + sum.Author
	} else if p, ok := live[prKey(sum.Repo, sum.Number)]; ok && e.task.State == store.TaskOpen {
		who = with(p)
	}
	return age(sum.StatusAt, now), who
}

// detail is the list with what the picker has no room for: the pull request
// that speaks for a row, how long it has been as it is, and who it is with.
// The title gives way to that.
func detail(es []entry, live map[string]pr.PR, now time.Time, lineWidth int) []string {
	type cells struct {
		word, colour, threads, more, icon string
		age, number, name, with           string
		repo                              string
		pr                                int
	}
	rows := make([]cells, len(es))
	words, threads, mores, icons := 0, 0, 0, 0
	ages, numbers, names := 0, 0, 0
	for i, e := range es {
		c := cells{name: e.row().name}
		c.age, c.with = e.about(live, now)
		switch {
		case e.task == nil:
			c.word, c.colour = "review", "red"
		default:
			sum := task.Summarise(*e.task)
			c.word, c.colour = sum.Word, sum.Colour
			if sum.Unresolved > 0 {
				c.threads = strconv.Itoa(sum.Unresolved)
			}
			if sum.More > 0 {
				c.more = "+" + strconv.Itoa(sum.More)
			}
			if icon, ok := task.Icons[e.task.Agent]; ok {
				c.icon = paint(icon.Colour, icon.Glyph)
			}
			if sum.Number != 0 && (e.task.Routine == nil || e.task.State != store.TaskOpen) {
				c.number, c.repo, c.pr = fmt.Sprintf("#%d", sum.Number), sum.Repo, sum.Number
			}
		}
		rows[i] = c
		words, threads, mores = max(words, len(c.word)), max(threads, len(c.threads)), max(mores, len(c.more))
		icons = max(icons, shown(c.icon))
		ages, numbers = max(ages, len(c.age)), max(numbers, len(c.number))
		names = max(names, utf8.RuneCountInString(c.name))
	}
	// A column is as wide as the widest thing in it, and one that is empty in
	// every row is not there at all.
	cell := func(colour, s string, shown, width int) string {
		if width == 0 {
			return ""
		}
		return column(paint(colour, s), shown, width+1)
	}
	lines := make([]string, len(rows))
	for i, c := range rows {
		line := cell(c.colour, c.word, len(c.word), words) +
			cell("red", c.threads, len(c.threads), threads) +
			cell("colour242", c.more, len(c.more), mores) +
			cell("", c.icon, shown(c.icon), icons) +
			cell("colour242", fmt.Sprintf("%*s", ages, c.age), ages, ages) + " " +
			column(linkPR(c.repo, c.pr, paint("colour242", c.number)), len(c.number), numbers+2) +
			column(paint("bold", c.name), utf8.RuneCountInString(c.name), names+2)
		// What does not fit is left off whole: half a name is no use.
		if room := lineWidth - shown(line); lineWidth > 0 && shown(c.with) > room {
			c.with = ""
		}
		lines[i] = strings.TrimRight(line+c.with, " ")
	}
	return lines
}

// listPRs is a row for every pull request the daemon holds, whether or not
// a task has it: mine, open ones first, then the ones asking for my review.
func listPRs(mine, others bool, states []string, asJSON bool) error {
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	all, err := daemonClient().PRs(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(all)
	}
	var rows []pr.PR
	if mine {
		for _, open := range []bool{true, false} {
			for _, p := range all.PRs {
				if (p.State == "OPEN") == open {
					rows = append(rows, p)
				}
			}
		}
	}
	if others {
		rows = append(rows, all.Reviews.PRs...)
	}
	for _, p := range rows {
		label := p.Label()
		if states != nil && !slices.Contains(states, label.Word) {
			continue
		}
		line := paint(label.Colour, fmt.Sprintf("%-*s", wordWidth, label.Word)) + " " +
			linkPR(p.Repo, p.Number, paint("colour242", prKey(p.Repo, p.Number))) + " "
		if p.Status == pr.ReviewRequested && p.Author != "" {
			line += paint("blue", "@"+p.Author) + " "
		}
		line += p.Title
		if p.Unresolved > 0 {
			line += " " + paint("red", fmt.Sprintf("•%d", p.Unresolved))
		}
		fmt.Println(line)
	}
	// The count is the whole total, the list only the first page of it.
	if more := all.Reviews.Count - len(all.Reviews.PRs); others && states == nil && more > 0 {
		fmt.Println(paint("colour242", fmt.Sprintf("… and %d more asking for your review", more)))
	}
	return nil
}
