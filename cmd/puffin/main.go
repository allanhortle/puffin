package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/allanhortle/puffin/internal/api"
	"github.com/allanhortle/puffin/internal/browser"
	"github.com/allanhortle/puffin/internal/client"
	"github.com/allanhortle/puffin/internal/config"
	"github.com/allanhortle/puffin/internal/daemon"
	"github.com/allanhortle/puffin/internal/git"
	"github.com/allanhortle/puffin/internal/glyph"
	"github.com/allanhortle/puffin/internal/paths"
	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
	"github.com/allanhortle/puffin/internal/task"
	"github.com/allanhortle/puffin/internal/tmux"
)

const version = "0.0.1"

const (
	// Nothing a client waits on is allowed to wait forever.
	clientTimeout = 5 * time.Second
	// A refresh waits out a whole cycle, which has its own deadline.
	refreshTimeout = 100 * time.Second
	// Making or removing a worktree takes as long as git takes.
	taskTimeout   = 16 * time.Minute
	watchInterval = 2 * time.Second
)

func daemonClient() *client.Client { return client.New(paths.Socket()) }

// slow runs a request that takes as long as git takes, saying what it is
// doing while it does. Without that, making or closing a task looks hung.
func slow(first string, do func(ctx context.Context, c *client.Client) error) error {
	ctx, cancel := timeout(taskTimeout)
	defer cancel()
	spin := startSpinner(first)
	defer spin.stop()
	c := daemonClient()
	c.OnStep = spin.set
	return do(ctx, c)
}

// spinner is one line on the terminal: what is happening now, and for how
// long the whole thing has been going. It draws nothing unless a person is
// there to read it.
type spinner struct {
	mu      sync.Mutex
	step    string
	started time.Time
	quit    chan struct{}
	done    sync.WaitGroup
}

func startSpinner(first string) *spinner {
	s := &spinner{step: first, started: time.Now(), quit: make(chan struct{})}
	if info, err := os.Stderr.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return s
	}
	s.done.Add(1)
	go func() {
		defer s.done.Done()
		frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		tick := time.NewTicker(80 * time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			s.mu.Lock()
			step := s.step
			s.mu.Unlock()
			line := fmt.Sprintf("%c %s", frames[i%len(frames)], step)
			if elapsed := time.Since(s.started); elapsed >= 2*time.Second {
				line += fmt.Sprintf(" \x1b[2m%s\x1b[0m", elapsed.Round(time.Second))
			}
			fmt.Fprint(os.Stderr, "\r\x1b[K"+line)
			select {
			case <-s.quit:
				fmt.Fprint(os.Stderr, "\r\x1b[K")
				return
			case <-tick.C:
			}
		}
	}()
	return s
}

func (s *spinner) set(step string) {
	s.mu.Lock()
	s.step = step
	s.mu.Unlock()
}

// stop clears the line. Safe to call more than once.
func (s *spinner) stop() {
	select {
	case <-s.quit:
	default:
		close(s.quit)
	}
	s.done.Wait()
}

func timeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

func ping() (api.Status, error) {
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	return daemonClient().Status(ctx)
}

func runDaemon() error {
	cfg, err := config.Load(paths.Config())
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	return daemon.Run(ctx, daemon.Options{
		Version: version,
		Config:  cfg,
		DB:      paths.DB(),
		Socket:  paths.Socket(),
		Lock:    paths.Lock(),
	})
}

// start is idempotent, so a tmux config reload can call it freely.
func start() error {
	if _, err := ping(); err == nil {
		return nil
	}
	// One that holds the lock without answering is on its way out. Wait for
	// it, or the new daemon would find the lock taken and give up.
	for patience := time.Now().Add(clientTimeout); daemon.Running(paths.Lock()) && time.Now().Before(patience); {
		time.Sleep(20 * time.Millisecond)
		if _, err := ping(); err == nil {
			return nil
		}
	}
	// Fail here, where the message reaches a terminal, rather than in the log.
	if _, err := config.Load(paths.Config()); err != nil {
		return err
	}

	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(paths.Log()), 0o755); err != nil {
		return err
	}
	log, err := os.OpenFile(paths.Log(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer log.Close()

	cmd := exec.Command(self, "daemon")
	cmd.Stdout, cmd.Stderr = log, log
	// Its own session, so it outlives the terminal or tmux hook that started it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	deadline := time.After(clientTimeout)
	for {
		select {
		case <-exited:
			return fmt.Errorf("the daemon exited as it started; see %s", paths.Log())
		case <-deadline:
			return fmt.Errorf("the daemon did not answer within %s; see %s", clientTimeout, paths.Log())
		case <-time.After(50 * time.Millisecond):
			if _, err := ping(); err == nil {
				return nil
			}
		}
	}
}

// stop returns once the daemon has gone, so that a start straight after it
// does not find the old one still holding the lock.
func stop() error {
	ctx, cancel := timeout(2 * clientTimeout)
	defer cancel()
	err := daemonClient().Shutdown(ctx)
	if err != nil && !errors.Is(err, client.ErrNotRunning) {
		return err
	}
	for daemon.Running(paths.Lock()) {
		select {
		case <-ctx.Done():
			return errors.New("the daemon was asked to stop and has not")
		case <-time.After(20 * time.Millisecond):
		}
	}
	return nil
}

func ago(t *time.Time) string {
	if t == nil {
		return "never"
	}
	return time.Since(*t).Round(time.Second).String() + " ago"
}

func status(asJSON bool) error {
	s, err := ping()
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(s)
	}

	poll := s.Poll
	fmt.Printf("daemon:     %s\n", paint("green", fmt.Sprintf("running (pid %d, %s)", s.PID, s.Version)))
	fmt.Printf("last cycle: %s\n", ago(poll.LastCycleAt))
	if poll.LastError != "" {
		fmt.Printf("last error: %s\n", paint("red", poll.LastError))
	}
	fmt.Printf("last fetch: %s\n", ago(poll.LastFetchAt))
	rate := "unknown"
	if poll.RateRemaining != nil {
		rate = fmt.Sprintf("%d left", *poll.RateRemaining)
	}
	fmt.Printf("rate limit: %s\n", rate)
	fmt.Printf("prs:        %d open, %d recently closed\n", poll.Open, poll.Closed)
	fmt.Printf("to review:  %d\n", poll.Reviews)
	fmt.Printf("tasks:      %d open, %d worktrees\n", s.Counts.OpenTasks, s.Counts.Worktrees)
	fmt.Printf("database:   %s (schema %d)\n", s.DB, s.SchemaVersion)

	for _, w := range poll.Windows {
		if w.PR == 0 {
			fmt.Printf("  %s %s → %s\n", w.ID, w.Branch, paint("colour242", "no pr"))
			continue
		}
		parts := []string{fmt.Sprintf("#%d %s", w.PR, w.Status)}
		if w.Pinned {
			parts = append(parts, "pinned")
		}
		if len(w.Stack) > 1 {
			parts = append(parts, fmt.Sprintf("stack of %d", len(w.Stack)))
		}
		if w.Bottom != w.PR {
			parts = append(parts, fmt.Sprintf("letter from bottom #%d %s", w.Bottom, w.BottomStatus))
		}
		if w.Unresolved > 0 {
			parts = append(parts, fmt.Sprintf("%d unresolved on the bottom", w.Unresolved))
		}
		fmt.Printf("  %s %s → %s\n", w.ID, w.Branch, strings.Join(parts, ", "))
	}
	return nil
}

func refresh(force bool) error {
	ctx, cancel := timeout(refreshTimeout)
	defer cancel()
	cycle, err := daemonClient().Refresh(ctx, force)
	if err != nil {
		return err
	}
	suffix := ""
	if cycle.Refetched {
		suffix = " (refetched)"
	}
	fmt.Printf("%d prs, %d windows, %d to review%s\n", cycle.PRs, cycle.Windows, cycle.Reviews, suffix)
	return nil
}

// prs lists my own pull requests, the ones needing something first. With
// --json it is the interface other tools read instead of a state file.
// stats prints what the log says about the last so many days.
func stats(flags flagMap, _ []string) error {
	var err error
	days := 7
	if given := flags["--days"]; len(given) > 0 {
		if days, err = strconv.Atoi(given[0]); err != nil || days < 1 {
			return fmt.Errorf("--days wants a number of days, not %q", given[0])
		}
	}
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	got, err := daemonClient().Stats(ctx, days)
	if err != nil {
		return err
	}
	if _, ok := flags["--json"]; ok {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(got)
	}
	fmt.Print(statsText(got, days))
	return nil
}

// span is a length of time to the two units that matter: 14m, 5h 12m, 2d 3h.
func span(d time.Duration) string {
	minutes := int(d.Round(time.Minute) / time.Minute)
	switch {
	case minutes < 60:
		return fmt.Sprintf("%dm", minutes)
	case minutes < 24*60:
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	default:
		return fmt.Sprintf("%dd %dh", minutes/(24*60), minutes%(24*60)/60)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func statsText(got store.Stats, days int) string {
	var b strings.Builder
	heading := "Last " + plural(days, "day", "days")
	if got.LogStart.IsZero() {
		return heading + "\n\n  Nothing has been logged yet.\n"
	}
	b.WriteString(heading + "\n\n")
	row := func(name, count, detail string) {
		fmt.Fprintf(&b, "  %-9s %-12s %s\n", name, count, paint("colour242", detail))
	}
	timed := func(sp store.Spread, what string) string {
		if sp.N == 0 {
			return ""
		}
		return fmt.Sprintf("median %s %s, longest %s", span(sp.Median), what, span(sp.Longest))
	}

	shipped := timed(got.MergeTime, "from opened to merged")
	if got.MergeTime.N > 0 && got.MergeTime.N < got.Merged {
		shipped += fmt.Sprintf(" (of the %d seen from the start)", got.MergeTime.N)
	}
	row("Shipped", strconv.Itoa(got.Merged)+" merged", shipped)

	open, words := 0, []string{}
	for _, c := range got.Open {
		open += c.N
		words = append(words, strconv.Itoa(c.N)+" "+c.Word)
	}
	row("Open now", strconv.Itoa(open), strings.Join(words, "  "))

	red := ""
	if got.Failures > 0 {
		red = "on " + plural(got.FailedPRs, "pull request", "pull requests")
		if fixed := timed(got.FixTime, "red"); fixed != "" {
			red += "; " + fixed
		}
	}
	row("CI", strconv.Itoa(got.Failures)+" red", red)
	row("Waiting", plural(got.ReviewWait.N, "time", "times"), timed(got.ReviewWait, "with a reviewer"))

	handed := ""
	if got.ReviewTime.N > 0 {
		handed = strconv.Itoa(got.ReviewTime.N) + " handed back; " + timed(got.ReviewTime, "each")
	}
	row("Reviews", strconv.Itoa(got.Asked)+" asked", handed)
	row("Tasks", strconv.Itoa(got.TasksStarted)+" started",
		fmt.Sprintf("%d done  %d discarded", got.TasksDone, got.TasksDiscarded))
	return b.String()
}

func prURL(p pr.PR) string { return pr.URL(p.Repo, p.Number) }

// open is where a click on the status bar lands, with whatever tmux read out
// of the range under the pointer.
func open(target string) error {
	if target == "" {
		return errors.New("open needs a pull request number")
	}
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	found, err := daemonClient().PR(ctx, url.Values{"target": {target}})
	if err != nil {
		return err
	}
	return browser.Open(context.Background(), prURL(found.PR))
}

// here says which pull request to look for when nobody named one: the one
// for the branch checked out in the current directory.
func here(ctx context.Context) (url.Values, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	info := git.Inspect(ctx, dir)
	if info == nil || info.Branch == "" {
		return nil, errors.New("not on a branch")
	}
	return url.Values{"repo": {git.RepoName(ctx, info.CommonDir)}, "branch": {info.Branch}}, nil
}

func watch(target string) error {
	c := daemonClient()
	ask := func(q url.Values) (api.PR, error) {
		ctx, cancel := timeout(clientTimeout)
		defer cancel()
		return c.PR(ctx, q)
	}

	query := url.Values{"target": {target}}
	if target == "" {
		ctx, cancel := timeout(clientTimeout)
		q, err := here(ctx)
		cancel()
		if err != nil {
			return err
		}
		query = q
	}
	found, err := ask(query)
	if err != nil {
		return err
	}
	p := found.PR
	// From here on, by the one thing about it that cannot change.
	query = url.Values{"repo": {p.Repo}, "number": {strconv.Itoa(p.Number)}}

	fmt.Println(paint("bold", p.Title))
	heading := p.Head + " → " + p.Base
	if p.IsDraft {
		heading += "  (draft)"
	}
	fmt.Println(paint("colour242", heading))
	fmt.Println(paint("colour242", p.URL))
	fmt.Println(paint("colour242", prURL(p)))

	const bell = "\a"
	clock := func() string { return paint("colour242", time.Now().Format("15:04:05")) }
	var printed *time.Time
	previous := ""
	for {
		if found.FetchedAt != nil && (printed == nil || !printed.Equal(*found.FetchedAt)) {
			printed = found.FetchedAt
			p = found.PR
			fmt.Println(clock(), watchLine(p, found.Stack))
			if previous != "" && previous != p.Status {
				fmt.Print(bell)
			}
			previous = p.Status
			if p.State != "OPEN" {
				fmt.Printf("\nPR is %s, exiting.\n%s", paint(pr.LabelOf(p.State).Colour, p.State), bell)
				return nil
			}
		}
		time.Sleep(watchInterval)
		if found, err = ask(query); err != nil {
			fmt.Println(clock(), paint("yellow", err.Error()+", exiting")+bell)
			return nil
		}
	}
}

func watchLine(p pr.PR, stack []int) string {
	checks := p.Checks
	var parts []string
	switch {
	case checks.Fail > 0:
		parts = append(parts, paint("red", fmt.Sprintf("⨯%d", checks.Fail)))
	case checks.Pending > 0:
		parts = append(parts, paint("yellow", fmt.Sprintf("%2d", checks.Pending))+":"+
			paint("green", strconv.Itoa(checks.Pass)))
	default:
		parts = append(parts, paint("green", strconv.Itoa(checks.Pass)))
	}

	threads := "green"
	if p.Unresolved > 0 {
		threads = "red"
	}
	parts = append(parts, paint(threads, fmt.Sprintf("•%d", p.Unresolved)))

	// The colour is read from the same table as the tab's letter, so this
	// view cannot end up disagreeing with it about whose move it is.
	status := p.Status
	if p.IsInMergeQueue && p.QueuePosition != nil {
		status = fmt.Sprintf("%s#%d", pr.Queued, *p.QueuePosition)
	}
	parts = append(parts, paint(pr.LabelOf(p.Status).Colour, status))

	if len(stack) > 1 {
		numbers := make([]string, len(stack))
		for i, n := range stack {
			numbers[i] = strconv.Itoa(n)
			if n == p.Number {
				numbers[i] = "[" + numbers[i] + "]"
			}
		}
		parts = append(parts, paint("colour242", "stack "+strings.Join(numbers, " ")))
	}
	if len(checks.Failing) > 0 {
		parts = append(parts, paint("red", strings.Join(checks.Failing, ", ")))
	}
	if len(checks.AwaitingOn) > 0 {
		parts = append(parts, paint("red", "needs you: "+strings.Join(checks.AwaitingOn, ", ")))
	}
	return strings.Join(parts, " ")
}

func last(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

func tmuxClient() (tmux.Client, error) {
	cfg, err := config.Load(paths.Config())
	return tmux.Client{Socket: cfg.TmuxSocket}, err
}

// goTo moves this terminal to a task's session when it is inside tmux, and
// says how to get there when it is not.
func goTo(slug string) error {
	if os.Getenv("TMUX") == "" {
		fmt.Printf("%s is ready: tmux attach -t %s\n", slug, slug)
		return nil
	}
	tm, err := tmuxClient()
	if err != nil {
		return err
	}
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	return tm.Switch(ctx, slug)
}

// currentTask is the task this terminal's tmux session belongs to: a task's
// session carries the task's name.
func currentTask() (string, error) {
	if os.Getenv("TMUX") == "" {
		return "", errors.New("not inside tmux, so name the task")
	}
	tm, err := tmuxClient()
	if err != nil {
		return "", err
	}
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	return tm.CurrentSession(ctx)
}

func wantsEditor(flags flagMap) bool { return flags.on("--edit") }

// edit opens the editor on a prompt and returns what was saved. A long
// prompt, or one pasted from somewhere, has no business on a command line.
func edit(start string) (string, error) {
	file, err := os.CreateTemp("", "puffin-prompt-*.md")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	if _, err := file.WriteString(start); err != nil {
		return "", err
	}
	file.Close()

	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	// Through the shell, because $EDITOR is allowed to carry arguments.
	cmd := exec.Command("sh", "-c", editor+` "$1"`, "sh", file.Name())
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w", editor, err)
	}
	saved, err := os.ReadFile(file.Name())
	if err != nil {
		return "", err
	}
	prompt := strings.TrimSpace(string(saved))
	if prompt == "" {
		return "", errors.New("the prompt was empty, so nothing was made")
	}
	return prompt, nil
}

// repoNames turns "." into the repository the current directory belongs to,
// so a task can be started from wherever the work is without naming it.
func repoNames(names []string) ([]string, error) {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = name
		if name != "." {
			continue
		}
		dir, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		ctx, cancel := timeout(clientTimeout)
		info := git.Inspect(ctx, dir)
		if info != nil {
			out[i] = git.RepoName(ctx, info.CommonDir)
		}
		cancel()
		if info == nil || out[i] == "" {
			return nil, errors.New("\".\" needs to be inside a clone that has an origin")
		}
	}
	return out, nil
}

// standing is the repository the current directory belongs to: its name, if
// it has an origin to take one from, and its clone.
func standing() (api.RepoRef, bool) {
	dir, err := os.Getwd()
	if err != nil {
		return api.RepoRef{}, false
	}
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	info := git.Inspect(ctx, dir)
	if info == nil {
		return api.RepoRef{}, false
	}
	// The clone, not the worktree: a worktree's common directory is its
	// clone's .git.
	return api.RepoRef{Name: git.RepoName(ctx, info.CommonDir), Path: filepath.Dir(info.CommonDir)}, true
}

func newTask(flags flagMap, rest []string) error {
	var err error
	for _, old := range []string{"--attach", "--read"} {
		if _, used := flags[old]; used {
			return fmt.Errorf("%s is gone: name a repository with -r, and add --bare for a task with no worktree", old)
		}
	}
	prompt := strings.Join(rest, " ")
	if wantsEditor(flags) {
		if prompt, err = edit(prompt); err != nil {
			return err
		}
	}
	// A task is for the repository you are standing in, unless you say
	// otherwise. Standing in none is not an error: the daemon falls back to
	// the configured default, and to a bare task after that.
	var repos []api.RepoRef
	for _, name := range flags["--repo"] {
		if name != "." {
			repos = append(repos, api.RepoRef{Name: name})
			continue
		}
		ref, ok := standing()
		if !ok {
			return errors.New("\".\" needs to be inside a repository")
		}
		repos = append(repos, ref)
	}
	if len(repos) == 0 {
		if ref, ok := standing(); ok {
			repos = []api.RepoRef{ref}
		}
	}
	_, bare := flags["--bare"]
	create := func(prompt string) (store.Task, error) {
		return makeTask(last(flags["--name"]), prompt, repos, bare)
	}
	if !flags.on("--dictate") {
		t, err := create(prompt)
		if err != nil {
			return err
		}
		return goTo(t.Slug)
	}
	// What was said is not to be said again: if the task could not be made,
	// the box comes back with it, and why.
	note := ""
	for {
		if prompt, err = dictate(placeName(repos), prompt, note); errors.Is(err, errNothingSaid) {
			return nil
		} else if err != nil {
			return err
		}
		t, err := create(prompt)
		if err == nil {
			return goTo(t.Slug)
		}
		note = err.Error()
	}
}

// placeName is where a new task will be, in words.
func placeName(repos []api.RepoRef) string {
	var names []string
	for _, r := range repos {
		if r.Name == "" {
			r.Name = filepath.Base(r.Path)
		}
		names = append(names, r.Name)
	}
	if len(names) > 0 {
		return strings.Join(names, ", ")
	}
	if cfg, err := config.Load(paths.Config()); err == nil && cfg.DefaultRepo != "" {
		return cfg.DefaultRepo
	}
	return "no repository"
}

func makeTask(name, prompt string, repos []api.RepoRef, bare bool) (store.Task, error) {
	var t store.Task
	err := slow("making the task", func(ctx context.Context, c *client.Client) (err error) {
		suggested := ""
		if name == "" && wantsBranch(repos, bare) {
			c.OnStep("naming the task")
			suggested = suggestName(ctx, prompt)
			c.OnStep("making the task")
		}
		t, err = c.NewTask(ctx, api.NewTask{Name: name, Prompt: prompt, Suggested: suggested, Repos: repos, Bare: bare})
		return err
	})
	return t, err
}

func attach(flags flagMap, rest []string) error {
	var err error
	if len(rest) == 0 {
		return errors.New("attach needs a repository")
	}
	names, err := repoNames(rest[:1])
	if err != nil {
		return err
	}
	prompt := strings.Join(rest[1:], " ")
	if wantsEditor(flags) {
		if prompt, err = edit(prompt); err != nil {
			return err
		}
	}
	task := last(flags["--task"])
	if task == "" {
		if task, err = currentTask(); err != nil {
			return err
		}
	}
	var t store.Task
	err = slow("attaching", func(ctx context.Context, c *client.Client) (err error) {
		t, err = c.Attach(ctx, api.Attach{
			Task:   task,
			Repo:   names[0],
			Branch: last(flags["--branch"]),
			Prompt: prompt,
		})
		return err
	})
	if err != nil {
		return err
	}
	w := t.Worktrees[len(t.Worktrees)-1]
	fmt.Printf("%s: %s on %s\n", t.Slug, w.Path, w.Ref)
	return nil
}

var taskColours = map[string]string{store.TaskOpen: "green", store.TaskDone: "magenta", store.TaskDiscarded: "colour242"}

// ranked is every task, the ones waiting on me first.
func ranked() ([]store.Task, error) {
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	all, err := daemonClient().Tasks(ctx)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(all, func(i, j int) bool { return task.Before(all[i], all[j]) })
	return all, nil
}

// sinceTime reads where a list should start: today, yesterday, a date, or
// so many days or hours ago. A day starts at midnight here, not in UTC.
func sinceTime(s string, now time.Time) (time.Time, error) {
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch s {
	case "today":
		return midnight, nil
	case "yesterday":
		return midnight.AddDate(0, 0, -1), nil
	}
	if day, err := time.ParseInLocation("2006-01-02", s, now.Location()); err == nil {
		return day, nil
	}
	if n, err := strconv.Atoi(strings.TrimRight(s, "dh")); err == nil && n > 0 && len(s) > 1 {
		switch s[len(s)-1] {
		case 'd':
			return now.AddDate(0, 0, -n), nil
		case 'h':
			return now.Add(-time.Duration(n) * time.Hour), nil
		}
	}
	return time.Time{}, fmt.Errorf("since %q: want today, yesterday, a date like 2026-12-01, or 3d or 12h", s)
}

func changeLabel(c store.TaskChange) pr.Label {
	return pr.PR{Status: c.Status, IsDraft: c.IsDraft}.Label()
}

func printTask(t store.Task, detail bool) {
	line := paint(taskColours[t.State], fmt.Sprintf("%-5s", t.State)) + " " + paint("bold", t.Slug)
	if t.Label != "" {
		line += " (" + t.Label + ")"
	}
	if t.Title != "" && t.Title != t.Slug {
		line += " " + paint("colour242", t.Title)
	}
	fmt.Println(line)
	switch {
	case t.Routine != nil:
		sum := task.Summarise(t)
		fmt.Printf("      %s %s\n", paint(sum.Colour, fmt.Sprintf("%-*s", wordWidth, sum.Word)),
			paint("colour242", "routine, fresh for "+span(time.Duration(t.Routine.TTLSecs)*time.Second)))
		if t.Routine.Headline != "" {
			fmt.Println("      " + t.Routine.Headline)
		}
		if t.Routine.Error != "" {
			fmt.Println("      " + paint("red", t.Routine.Error))
		}
	case t.InPlace:
		fmt.Println("      " + paint("colour242", "in place, "+t.Dir))
	case len(t.Worktrees) == 0:
		fmt.Println("      " + paint("colour242", "no worktree"))
	}
	for _, w := range t.Worktrees {
		ref := w.Ref
		if ref == "" {
			ref = "detached"
		}
		fmt.Printf("      %s %s\n", filepath.Base(w.Path), paint("colour242", w.Repo.Name+" on "+ref))
	}
	changes := t.Changes
	// An open task shows the pull request being worked on, and only that the
	// rest are there: what is stacked above it cannot merge first, and its
	// state is a distraction until it is the bottom.
	waiting := 0
	if live := task.Live(t); t.State == store.TaskOpen && len(live) > 1 {
		changes, waiting = []store.TaskChange{task.Headline(live)}, len(live)-1
	}
	for _, c := range changes {
		if c.Number == 0 {
			fmt.Printf("      %s\n", paint("colour242", fmt.Sprintf("%-*s %s", wordWidth, "local", c.Head)))
			continue
		}
		label := changeLabel(c)
		line := fmt.Sprintf("      %s %s %s", paint(label.Colour, fmt.Sprintf("%-*s", wordWidth, label.Word)),
			linkPR(c.Repo, c.Number, fmt.Sprintf("#%d", c.Number)), paint("colour242", c.Head))
		if c.Unresolved > 0 {
			line += " " + paint("red", fmt.Sprintf("•%d", c.Unresolved))
		}
		fmt.Println(line)
	}
	if waiting > 0 {
		fmt.Println("      " + paint("colour242", fmt.Sprintf("%-*s ", wordWidth, "")+plural(waiting, "more pull request", "more pull requests")+" waiting their turn"))
	}
	if !detail {
		return
	}
	for _, r := range t.Reads {
		fmt.Println("      " + paint("colour242", "reads "+r.Name))
	}
	fmt.Println("      " + paint("colour242", t.Dir))
	if t.Prompt != "" {
		fmt.Println()
		fmt.Println(t.Prompt)
	}
}

const (
	taskRow   = "task"
	reviewRow = "review"
)

func column(s string, shown, width int) string {
	return s + strings.Repeat(" ", max(width-shown, 1))
}

// The longest status word, and the whole status column: the word, a space,
// two for threads, a space, three for the rest of the stack.
const (
	wordWidth    = 9
	numbersWidth = 6 // •12+34
	lettersWidth = wordWidth + 1 + numbersWidth
)

// pickRow is one row of the list before it is laid out: what Enter should
// act on, which is not displayed, then the status, the name, whose pull
// request it is when it is not mine, and the title.
type pickRow struct {
	key, status, name, author, title string
	icon, colour                     string // its icon by name, in its status's colour
	agent                            string // its agent's mark, for a list without icons
	bold                             bool
}

// What a row's status takes up: the status column and the space after it. An
// agent's mark and the space after it follow in a list without icons.
const (
	statusShown = lettersWidth + 1
	markWidth   = 2
)

// layOut makes the rows into lines whose authors all start in one column, a
// little past the longest name, and whose titles all start in the next. A
// width cuts each title to fit a line that long; none leaves it whole. With
// icons, each row starts with its own, which speaks for its agent too.
func layOut(rows []pickRow, lineWidth int, icons bool) []string {
	width, authors, extra := 0, 0, markWidth
	if icons {
		extra = glyph.LeadWidth
	}
	for _, r := range rows {
		width = max(width, utf8.RuneCountInString(r.name))
		authors = max(authors, utf8.RuneCountInString(r.author))
	}
	lines := make([]string, len(rows))
	for i, r := range rows {
		name := r.name
		if r.bold {
			name = paint("bold", name)
		}
		title := []rune(r.title)
		if room := lineWidth - extra - statusShown - (width + 2) - (authors + 2); lineWidth > 0 && len(title) > max(room, 0) {
			title = append(title[:max(room-1, 0)], '…')
		}
		if icons {
			lines[i] = paint(r.colour, glyph.Lead(r.icon)) + r.status
		} else {
			lines[i] = r.status + column(r.agent, shown(r.agent), markWidth)
		}
		lines[i] += column(name, utf8.RuneCountInString(r.name), width+2) +
			column(paint("blue", r.author), utf8.RuneCountInString(r.author), authors+2) +
			paint("colour242", string(title))
	}
	return lines
}

// pickLine is one task as the list shows it.
//
// A task shows one letter however many pull requests it has: the most
// pressing, which is the one that decides where the task sorts, then how many
// more there are. A stack of eight is one piece of work, not eight letters.
func pickLine(t store.Task) pickRow {
	sum := task.Summarise(t)
	// Two columns of fixed width, so every row's name starts in the same
	// place: the word, then its numbers, both in the word's colour.
	letters := paint(sum.Colour, fmt.Sprintf("%-*s %-*s", wordWidth, sum.Word, numbersWidth, sum.Numbers()))
	name := task.Name(t)
	if t.State != store.TaskOpen {
		name += " (" + t.State + ")"
	}
	title := t.Title
	if title == t.Slug {
		title = ""
	}
	// A routine says what it last read, once it has read anything.
	if t.Routine != nil && t.Routine.Headline != "" {
		title = t.Routine.Headline
	}
	return pickRow{key: taskRow + " " + t.Slug, icon: task.IconOf(t), colour: sum.Colour, agent: agentMark(t.Agent),
		status: column(letters, lettersWidth, lettersWidth),
		name:   name, author: sum.Author, title: title, bold: true}
}

// iconFont says whether there is a font to draw the icons with.
func iconFont() bool {
	cfg, err := config.Load(paths.Config())
	return err == nil && cfg.IconFont
}

func agentMark(state string) string {
	if icon, ok := task.Icons[state]; ok {
		return paint(icon.Colour, icon.Glyph)
	}
	return ""
}

// reviewLine is a pull request asking for my review that has no task yet.
func reviewLine(p pr.PR) pickRow {
	name := fmt.Sprintf("%s#%d", p.Repo[strings.Index(p.Repo, "/")+1:], p.Number)
	return pickRow{key: fmt.Sprintf("%s %s %d", reviewRow, p.Repo, p.Number), icon: "review", colour: "red",
		status: column(paint("red", "review"), len("review"), statusShown),
		name:   name, author: p.Author, title: p.Title}
}

// pickLines is the one list as the finder takes it: each row behind a key
// that says what Enter should act on.
func pickLines() ([]string, error) {
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	c := daemonClient()
	all, err := c.Tasks(ctx)
	if err != nil {
		return nil, err
	}
	asked, err := c.Reviews(ctx)
	if err != nil {
		return nil, err
	}
	rows := rowsOf(listed(all, asked.PRs))
	out := layOut(rows, 0, iconFont())
	for i, row := range rows {
		out[i] = row.key + "\t" + out[i]
	}
	return out, nil
}

// jsonRow is a row of the one list for whatever draws it itself: the same
// parts the picker lays out, apart rather than painted.
type jsonRow struct {
	Kind    string `json:"kind"` // task or review
	Slug    string `json:"slug,omitempty"`
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Author  string `json:"author,omitempty"`
	Word    string `json:"word"`
	Colour  string `json:"colour"`
	Threads int    `json:"threads,omitempty"`
	More    int    `json:"more,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Repo    string `json:"repo,omitempty"`
	Number  int    `json:"number,omitempty"`
	// Only in a list with --detail.
	Age  string `json:"age,omitempty"`
	With string `json:"with,omitempty"`
}

// json is the row with its parts apart.
func (e entry) json() jsonRow {
	row := e.row()
	if e.task == nil {
		return jsonRow{Kind: reviewRow, Name: row.name, Title: row.title, Author: row.author,
			Word: "review", Colour: "red", Repo: e.review.Repo, Number: e.review.Number}
	}
	sum := task.Summarise(*e.task)
	return jsonRow{Kind: taskRow, Slug: e.task.Slug, Name: row.name, Title: row.title, Author: row.author,
		Word: sum.Word, Colour: sum.Colour,
		Threads: sum.Unresolved, More: sum.More, Agent: e.task.Agent, Repo: sum.Repo, Number: sum.Number}
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func pickJSON() error {
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	c := daemonClient()
	all, err := c.Tasks(ctx)
	if err != nil {
		return err
	}
	asked, err := c.Reviews(ctx)
	if err != nil {
		return err
	}
	rows := []jsonRow{}
	for _, e := range listed(all, asked.PRs) {
		rows = append(rows, e.json())
	}
	return printJSON(rows)
}

// pick is the one list, in a finder. Enter goes to a task, or starts the
// review of a pull request and goes to that. ctrl-o opens the pull request
// in the browser instead, and ctrl-r asks GitHub again.
func pick(flags flagMap, _ []string) error {
	var err error
	colourful = os.Getenv("NO_COLOR") == "" // fzf reads the colours, whatever stdout is
	_, list := flags["--list"]
	if flags.on("--json") {
		return pickJSON()
	}
	if !list {
		checkStale() // before the list is drawn, so that it says what is being read
	}
	lines, err := pickLines()
	if err != nil {
		return err
	}
	if list {
		for _, line := range lines {
			fmt.Println(line)
		}
		return nil
	}

	self, err := os.Executable()
	if err != nil {
		return err
	}
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	socket := pickSocket()
	defer os.Remove(socket)
	following, stopFollowing := context.WithCancel(context.Background())
	defer stopFollowing()
	go followRoutines(following, socket, q(self)+" pick --list")
	// Drawn as the file finder in my editor is: nothing but the list, the
	// prompt under it, green for the row the pointer is on and for what
	// matched, and grey for everything that is not the list.
	fzf := []string{"--ansi", "--no-sort", "--delimiter", "\t", "--with-nth", "2..",
		"--style", "minimal", "--no-reverse",
		"--color", "fg+:2,bg+:-1,hl:2,hl+:-1,pointer:2,border:242,info:242,prompt:242",
		"--expect", "ctrl-o",
		"--listen", socket,
		"--bind", "ctrl-r:reload(" + q(self) + " refresh >/dev/null 2>&1; " + q(self) + " pick --list)",
		// What the sweep closed, and what it kept and why, becomes the header:
		// a sweep that silently did nothing would look like a key that failed.
		"--bind", "ctrl-s:transform-header(" + q(self) + " sweep 2>&1)+reload(" + q(self) + " pick --list)",
		// {1} is the hidden first field, which says what the row is.
		"--bind", "ctrl-x:execute-silent(" + q(self) + " snooze --toggle --row {1})+reload(" + q(self) + " pick --list)"}
	if len(lines) == 0 {
		fzf = append(fzf, "--header", "nothing open. start with: puffin new [--attach REPO] what it is for")
	}
	cmd := exec.Command("fzf", fzf...)
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n"))
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && (exit.ExitCode() == 130 || exit.ExitCode() == 1) {
		return nil // dismissed, or nothing matched
	}
	if err != nil {
		return fmt.Errorf("fzf: %w", err)
	}
	key, chosen, _ := strings.Cut(strings.TrimRight(string(out), "\n"), "\n")
	id, _, _ := strings.Cut(chosen, "\t")
	fields := strings.Fields(id)
	inBrowser := key == "ctrl-o"

	switch {
	case len(fields) == 2 && fields[0] == taskRow:
		if !inBrowser {
			return switchTo(fields[1])
		}
		ctx, cancel := timeout(clientTimeout)
		defer cancel()
		all, err := daemonClient().Tasks(ctx)
		if err != nil {
			return err
		}
		for _, t := range all {
			for _, c := range t.Changes {
				if t.Slug == fields[1] && c.Number != 0 && c.State == "OPEN" {
					return browser.Open(context.Background(), prURL(pr.PR{Repo: c.Repo, Number: c.Number}))
				}
			}
		}
		return fmt.Errorf("%s has no open pull request", fields[1])
	case len(fields) == 3 && fields[0] == reviewRow:
		number, _ := strconv.Atoi(fields[2])
		if inBrowser {
			return browser.Open(context.Background(), prURL(pr.PR{Repo: fields[1], Number: number}))
		}
		return review(fields[1], number, false, "")
	}
	return nil
}

// review starts, or returns to, the review of a pull request.
func review(repo string, number int, split bool, to string) error {
	var t store.Task
	err := slow(fmt.Sprintf("checking out %s#%d", repo, number), func(ctx context.Context, c *client.Client) (err error) {
		t, err = c.Review(ctx, repo, number, split, to)
		return err
	})
	if err != nil {
		return err
	}
	return goTo(t.Slug)
}

func reviewCommand(target string, split bool, to string) error {
	if split && to != "" {
		return errors.New("--split makes it a task of its own and --to names one it joins: give one")
	}
	repo, n, named := strings.Cut(target, "#")
	if !named {
		repo, n = "", target
	}
	number, err := strconv.Atoi(n)
	if err != nil || (named && strings.Count(repo, "/") != 1) {
		return errors.New("give a pull request as a number, or as owner/repo#number")
	}
	if !named {
		// A number alone: the daemon knows which repository it means when
		// it holds the pull request, and otherwise it is the one I am
		// standing in, or the default.
		ctx, cancel := timeout(clientTimeout)
		repo, _, _, err = readTarget(ctx, n)
		cancel()
		if err != nil {
			return err
		}
	}
	return review(repo, number, split, to)
}

func switchTo(slug string) error {
	if slug == "" {
		return errors.New("switch needs a task")
	}
	err := slow("opening "+slug, func(ctx context.Context, c *client.Client) error {
		t, err := c.Ensure(ctx, slug)
		if err == nil {
			slug = t.Slug // it may have been called by its label
		}
		return err
	})
	if err != nil {
		return err
	}
	return goTo(slug)
}

func closeTask(flags flagMap, rest []string) error {
	var err error
	slug := ""
	if len(rest) > 0 {
		slug = rest[0]
	} else if slug, err = currentTask(); err != nil {
		return err
	}
	_, force := flags["--force"]
	return slow("closing "+slug, func(ctx context.Context, c *client.Client) error {
		return c.Close(ctx, slug, force)
	})
}

// agent records what the agent in this pane is doing, for the agent's own
// hooks to call. It must never get in the agent's way, so it is quick,
// silent, and does nothing at all outside tmux.
func agent(state string) {
	pane := os.Getenv("TMUX_PANE")
	if pane == "" {
		return
	}
	switch state {
	case task.AgentWorking, task.AgentWaiting, task.AgentDone:
	case "off":
		state = ""
	default:
		return
	}
	tm, err := tmuxClient()
	if err != nil {
		return
	}
	ctx, cancel := timeout(2 * time.Second)
	defer cancel()
	// The daemon turns this into what the session shows beside its name.
	if tm.SetAgent(ctx, pane, state) != nil {
		return
	}
	c := daemonClient()
	c.Sync(ctx)
	// What an agent does on GitHub reaches me through no notification: my own
	// review, push or pull request is not news to GitHub. So look when a turn
	// ends, and straight after a command that will have changed something.
	if state == task.AgentDone || (state == task.AgentWorking && touchedGitHub(hookInput())) {
		c.Nudge(ctx)
	}
}

// hookInput is the JSON the agent hands a hook on stdin, or nothing if there
// is none to read. A hook must never hang, so it does not wait long.
func hookInput() []byte {
	if info, err := os.Stdin.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
		return nil
	}
	read := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		read <- data
	}()
	select {
	case data := <-read:
		return data
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}

// A command that pushes, opens, reviews or merges.
var githubCommand = regexp.MustCompile(`(^|[;&|(\s])(gh\s+(pr|api|issue)|gt\s+\w+|git\s+push)(\s|$)`)

// touchedGitHub reports whether a hook's input describes a shell command that
// will have changed something on GitHub.
func touchedGitHub(input []byte) bool {
	var hook struct {
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}
	if json.Unmarshal(input, &hook) != nil || hook.ToolName != "Bash" {
		return false
	}
	return githubCommand.MatchString(hook.ToolInput.Command)
}

func inPlace(flags flagMap, rest []string) error {
	var err error
	path := "."
	if len(rest) > 0 {
		path = rest[0]
	}
	if path, err = filepath.Abs(path); err != nil {
		return err
	}
	var t store.Task
	err = slow("opening a session", func(ctx context.Context, c *client.Client) (err error) {
		t, err = c.Here(ctx, api.Here{Path: path, Name: last(flags["--name"])})
		return err
	})
	if err != nil {
		return err
	}
	return goTo(t.Slug)
}

func adopt(flags flagMap, rest []string) error {
	var err error
	path := "."
	if len(rest) > 0 {
		path = rest[0]
	}
	if path, err = filepath.Abs(path); err != nil {
		return err
	}
	var t store.Task
	err = slow("adopting the worktree", func(ctx context.Context, c *client.Client) (err error) {
		t, err = c.Adopt(ctx, api.Adopt{Path: path, Name: last(flags["--name"])})
		return err
	})
	if err != nil {
		return err
	}
	return goTo(t.Slug)
}

func rename(flags flagMap, args []string) error {
	var from, to string
	var err error
	switch len(args) {
	case 1:
		to = args[0]
		if from, err = currentTask(); err != nil {
			return err
		}
	case 2:
		from, to = args[0], args[1]
	default:
		return errors.New("rename needs a new name, and the task unless you are in its session")
	}
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	do := daemonClient().Rename
	if flags.on("--label") {
		do = daemonClient().Label
	}
	t, err := do(ctx, from, to)
	if err != nil {
		return err
	}
	fmt.Println(task.Name(t))
	return nil
}

// snooze puts a task to the bottom of the list. It stays there until
// something about it moves: a status, a thread, a push, or its agent.
func snooze(flags flagMap, rest []string) error {
	var err error
	slug := ""
	if len(rest) > 0 {
		slug = rest[0]
	}
	// The picker hands over the row the pointer is on, which is a task or a
	// review nobody has started. Only a task can be snoozed.
	if row, picked := flags["--row"]; picked {
		kind, name, _ := strings.Cut(last(row), " ")
		if kind != taskRow || name == "" {
			return nil
		}
		slug = name
	}
	if slug == "" {
		if slug, err = currentTask(); err != nil {
			return errors.New("snooze needs a task, unless you are in its session")
		}
	}
	_, wake := flags["--off"]
	ctx, cancel := timeout(clientTimeout)
	defer cancel()
	c := daemonClient()
	if _, toggle := flags["--toggle"]; toggle {
		all, err := c.Tasks(ctx)
		if err != nil {
			return err
		}
		if t, ok := store.Find(all, slug); ok {
			wake = wake || task.Snoozed(t)
		}
	}
	_, err = c.Snooze(ctx, slug, wake)
	if err != nil {
		return err
	}
	if _, picked := flags["--row"]; picked {
		return nil
	}
	if wake {
		fmt.Println("woke", slug)
	} else {
		fmt.Println("snoozed", slug, "until something about it moves")
	}
	return nil
}

func reopen(slug string) error {
	if slug == "" {
		var err error
		if slug, err = currentTask(); err != nil {
			return errors.New("reopen needs a task, unless you are in its session")
		}
	}
	var t store.Task
	err := slow("reopening "+slug, func(ctx context.Context, c *client.Client) (err error) {
		t, err = c.Reopen(ctx, slug)
		return err
	})
	if err != nil {
		return err
	}
	return switchTo(t.Slug)
}

func sweep() error {
	var swept api.Swept
	err := slow("sweeping", func(ctx context.Context, c *client.Client) (err error) {
		swept, err = c.Sweep(ctx)
		return err
	})
	if err != nil {
		return err
	}
	for _, slug := range swept.Closed {
		fmt.Println("closed", slug)
	}
	for slug, why := range swept.Kept {
		fmt.Println(paint("yellow", "kept "+slug+": ") + why)
	}
	if len(swept.Closed)+len(swept.Kept) == 0 {
		fmt.Println("nothing is done")
	}
	return nil
}

func repos(scan bool) error {
	ctx, cancel := timeout(refreshTimeout)
	defer cancel()
	found, err := daemonClient().Repos(ctx, scan)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		fmt.Printf("none known; set roots in %s and run `puffin repos --scan`\n", paths.Config())
	}
	for _, r := range found {
		fmt.Printf("%s %s\n", r.Name, paint("colour242", r.Path+" ("+r.DefaultBranch+")"))
	}
	return nil
}

// Keyed by tmux colour name, since that is how a label names its colour.
var ansi = map[string]string{
	"green": "32", "yellow": "33", "blue": "34", "red": "31", "magenta": "35",
	"colour242": "2", "bold": "1",
}

var colourful = func() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if os.Getenv("CLICOLOR_FORCE") != "" {
		return true
	}
	info, err := os.Stdout.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}()

func paint(colour, s string) string {
	code, ok := ansi[colour]
	if !ok || !colourful {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}
