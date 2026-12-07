package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"
	"golang.org/x/term"

	"github.com/allanhortle/puffin/internal/api"
	"github.com/allanhortle/puffin/internal/client"
	"github.com/allanhortle/puffin/internal/paths"
	"github.com/allanhortle/puffin/internal/store"
	"github.com/allanhortle/puffin/internal/task"
)

// How often something that follows a routine asks the daemon how it stands.
const routineInterval = 2 * time.Second

// routine makes a routine, or with --ready is its agent saying it is set up,
// with --report is its agent handing over a reading, or with --check reads
// one now.
func routine(args []string) error {
	flags, rest, err := parse(args, "--ttl", "--name", "--tools", "--headline", "--task", "--body")
	if err != nil {
		return err
	}
	_, ready := flags["--ready"]
	_, check := flags["--check"]
	_, report := flags["--report"]
	if ready || check || report {
		slug := last(flags["--task"])
		if slug == "" && len(rest) > 0 {
			slug = rest[0]
		}
		if slug == "" {
			if slug, err = currentTask(); err != nil {
				return errors.New("name the routine, unless you are in its session")
			}
		}
		ctx, cancel := timeout(clientTimeout)
		defer cancel()
		if check {
			if _, err := daemonClient().Check(ctx, slug); err != nil {
				return err
			}
			fmt.Println("checking", slug)
			return nil
		}
		if report {
			_, news := flags["--news"]
			if _, err := daemonClient().Report(ctx, api.RoutineReport{Task: slug, Changed: news,
				Headline: last(flags["--headline"]), Report: last(flags["--body"])}); err != nil {
				return err
			}
			fmt.Println("reading taken for", slug)
			return nil
		}
		t, err := daemonClient().RoutineReady(ctx, api.RoutineReady{Task: slug,
			Tools: strings.Join(flags["--tools"], " "), Headline: last(flags["--headline"]), TTL: last(flags["--ttl"])})
		if err != nil {
			return err
		}
		fmt.Printf("%s is ready. It is read again when you open the list and its reading is more than %s old, using only: %s\n",
			t.Slug, span(time.Duration(t.Routine.TTLSecs)*time.Second), t.Routine.Tools)
		return nil
	}

	prompt := strings.Join(rest, " ")
	if wantsEditor(flags) {
		if prompt, err = edit(prompt); err != nil {
			return err
		}
	}
	if strings.TrimSpace(prompt) == "" {
		return errors.New("a routine needs to be told what to watch: puffin routine [--ttl 4h] what to watch")
	}
	if ttl := last(flags["--ttl"]); ttl != "" {
		if _, err := task.ParseTTL(ttl); err != nil {
			return err
		}
	}
	name := last(flags["--name"])
	var t store.Task
	err = slow("making the routine", func(ctx context.Context, c *client.Client) (err error) {
		suggested := ""
		if name == "" {
			c.OnStep("naming the routine")
			suggested = suggestName(ctx, prompt)
			c.OnStep("making the routine")
		}
		t, err = c.NewRoutine(ctx, api.NewRoutine{Name: name, Suggested: suggested, Prompt: prompt, TTL: last(flags["--ttl"])})
		return err
	})
	if err != nil {
		return err
	}
	return goTo(t.Slug)
}

// reading shows a routine's last reading, and with --follow goes on showing
// it as it changes.
func reading(args []string) error {
	flags, rest, err := parse(args)
	if err != nil {
		return err
	}
	slug := ""
	if len(rest) > 0 {
		slug = rest[0]
	} else if slug, err = currentTask(); err != nil {
		return errors.New("name the routine, unless you are in its session")
	}
	find := func() (store.Task, error) {
		ctx, cancel := timeout(clientTimeout)
		defer cancel()
		all, err := daemonClient().Tasks(ctx)
		if err != nil {
			return store.Task{}, err
		}
		for _, t := range all {
			if t.Slug == slug {
				if t.Routine == nil {
					return t, fmt.Errorf("%s is not a routine", slug)
				}
				return t, nil
			}
		}
		return store.Task{}, fmt.Errorf("%q: %w", slug, store.ErrNoTask)
	}
	if _, follow := flags["--follow"]; !follow {
		t, err := find()
		if err != nil {
			return err
		}
		fmt.Print(readingText(t, time.Now()))
		return nil
	}
	shown := ""
	for {
		text := ""
		if t, err := find(); err != nil {
			// The daemon restarting is no reason to stop following.
			text = paint("colour242", err.Error()) + "\n"
		} else {
			text = readingText(t, time.Now())
		}
		if text != shown {
			fmt.Print("\x1b[H\x1b[2J" + text)
			shown = text
		}
		time.Sleep(routineInterval)
	}
}

// readingText is a routine as its pane shows it: where it stands, its
// headline, and the report under it.
func readingText(t store.Task, now time.Time) string {
	r := *t.Routine
	sum := task.Summarise(t)
	grey := func(s string) string { return paint("colour242", s) }
	ttl := span(time.Duration(r.TTLSecs) * time.Second)

	var b strings.Builder
	line := paint(sum.Colour, sum.Word) + "  " + paint("bold", t.Slug)
	switch {
	case !r.Ready():
		line += grey("  not set up yet: its agent says when with `puffin routine --ready`")
	case r.CheckedAt != "":
		if at, err := time.Parse(time.RFC3339, r.CheckedAt); err == nil {
			line += grey(fmt.Sprintf("  read %s ago, fresh for %s", span(now.Sub(at)), ttl))
		}
	}
	b.WriteString(line + "\n")
	if r.Error != "" {
		b.WriteString("\n" + paint("red", r.Error) + "\n")
		if r.Headline != "" {
			b.WriteString(grey("the last reading that worked:") + "\n")
		}
	}
	if r.Headline != "" {
		b.WriteString("\n" + paint("bold", r.Headline) + "\n")
	}
	if r.Report != "" {
		b.WriteString("\n" + renderMarkdown(r.Report))
	}
	return b.String()
}

func renderMarkdown(text string) string {
	width, style := 80, styles.NoTTYStyle
	if term.IsTerminal(int(os.Stdout.Fd())) {
		style = styles.DarkStyle
		if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
			width = w
		}
	}
	renderer, err := glamour.NewTermRenderer(glamour.WithStandardStyle(style),
		glamour.WithWordWrap(min(width-4, readMaxWidth)))
	if err != nil {
		return text + "\n"
	}
	out, err := renderer.Render(text)
	if err != nil {
		return text + "\n"
	}
	return strings.Trim(out, "\n") + "\n"
}

// checkStale has the daemon start reading every routine whose reading has
// gone stale. Looking at the list is what keeps routines read: nothing is
// checked while nobody looks. A daemon that cannot be asked is the list's
// problem to report, not this one's.
func checkStale() {
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	daemonClient().Check(ctx, "")
}

// pickSocket is where one picker's finder listens to be told to reload. It
// is beside the daemon's socket because macOS's temp paths are too long for
// a socket, and fzf wants the name to end as it does.
func pickSocket() string {
	// A picker that was killed left its socket behind. Nothing listens on one
	// whose process has gone.
	stale, _ := filepath.Glob(filepath.Join(filepath.Dir(paths.Socket()), "pick-*.sock"))
	for _, path := range stale {
		var pid int
		if _, err := fmt.Sscanf(filepath.Base(path), "pick-%d.sock", &pid); err != nil {
			continue
		}
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			os.Remove(path)
		}
	}
	return filepath.Join(filepath.Dir(paths.Socket()), fmt.Sprintf("pick-%d.sock", os.Getpid()))
}

// routinesLook is everything about the routines that the list draws.
func routinesLook(tasks []store.Task) string {
	var parts []string
	for _, t := range tasks {
		if t.Routine != nil {
			parts = append(parts, t.Slug+"\t"+t.State+"\t"+task.Summarise(t).Word+"\t"+t.Routine.Headline)
		}
	}
	return strings.Join(parts, "\n")
}

// followRoutines reloads the finder listening on socket whenever a routine
// in the list moves, so a check that the list started shows its answer in
// the list that started it. It stops when ctx does.
func followRoutines(ctx context.Context, socket, reload string) {
	look := func() (string, bool) {
		asking, cancel := context.WithTimeout(ctx, clientTimeout)
		defer cancel()
		all, err := daemonClient().Tasks(asking)
		if err != nil {
			return "", false
		}
		return routinesLook(all), true
	}
	finder := &http.Client{Timeout: clientTimeout, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
	// The list was drawn a moment before this first look, so a check that
	// started in between is caught by the reload its "checking" causes.
	shown, _ := look()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(routineInterval):
		}
		now, ok := look()
		if !ok || now == shown {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://fzf", strings.NewReader("reload("+reload+")"))
		if err != nil {
			return
		}
		if res, err := finder.Do(req); err == nil {
			res.Body.Close()
			shown = now
		}
	}
}
