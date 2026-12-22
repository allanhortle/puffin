package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/allanhortle/puffin/internal/paths"
	"github.com/allanhortle/puffin/internal/store"
)

func main() {
	if err := root().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "puffin:", err)
		os.Exit(1)
	}
}

// flagMap is the flags a command was given, by name with its dashes. A
// switch that was given has one empty value; a flag that was repeated has a
// value each time.
type flagMap map[string][]string

func (f flagMap) on(name string) bool {
	_, ok := f[name]
	return ok
}

// given reads the flags that were set on a command.
func given(cmd *cobra.Command) flagMap {
	flags := flagMap{}
	cmd.Flags().Visit(func(f *pflag.Flag) {
		name := "--" + f.Name
		switch f.Value.Type() {
		case "bool":
			if f.Value.String() == "true" {
				flags[name] = []string{""}
			}
		case "stringArray":
			flags[name], _ = cmd.Flags().GetStringArray(f.Name)
		default:
			flags[name] = []string{f.Value.String()}
		}
	})
	return flags
}

// The headings of puffin --help, in the order they are printed.
const (
	groupTasks  = "tasks"
	groupLists  = "lists"
	groupPRs    = "prs"
	groupDaemon = "daemon"
)

// command is one puffin command: what it is called and takes, a line for the
// list, the whole of what it does for its own --help, and its flags.
type command struct {
	use, group  string
	aliases     []string
	short, long string
	args        cobra.PositionalArgs
	flags       func(f *pflag.FlagSet)
	run         func(flags flagMap, rest []string) error
}

func (c command) cobra() *cobra.Command {
	cmd := &cobra.Command{
		Use:     c.use,
		Aliases: c.aliases,
		GroupID: c.group,
		Short:   c.short,
		Long:    c.long,
		Args:    c.args,
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.run(given(cmd), args)
		},
	}
	if cmd.Long == "" {
		cmd.Long = c.short
	}
	if c.flags != nil {
		cmd.Flags().SortFlags = false // in the order that explains them
		c.flags(cmd.Flags())
	}
	return cmd
}

// first is the one argument of a command that takes at most one.
func first(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

func root() *cobra.Command {
	root := &cobra.Command{
		Use:     "puffin",
		Short:   "Tasks, worktrees and pull requests, in tmux",
		Version: version,
		// An error is said once, by main, without the usage after it.
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	cobra.EnableCommandSorting = false // in the order they are used
	root.SetVersionTemplate("{{.Version}}\n")
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return fmt.Errorf("%w\nsee: %s --help", err, cmd.CommandPath())
	})
	root.AddGroup(
		&cobra.Group{ID: groupTasks, Title: "Tasks:"},
		&cobra.Group{ID: groupLists, Title: "Lists:"},
		&cobra.Group{ID: groupPRs, Title: "Pull requests:"},
		&cobra.Group{ID: groupDaemon, Title: "Daemon:"},
	)
	for _, c := range commands() {
		root.AddCommand(c.cobra())
	}
	root.AddCommand(agentCommand())
	return root
}

// agentCommand is for an agent's hooks, and so is never an error and never
// prints: whatever it is handed, the agent must not be held up by it.
func agentCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "agent STATE",
		Short: "For an agent's hooks: say what the agent in this pane is doing",
		Long: `For an agent's hooks: say what the agent in this pane is doing.

STATE is working, waiting, done, or off. The session shows it beside its
name. It does nothing outside tmux, and is never an error.`,
		DisableFlagParsing: true,
		Run: func(cmd *cobra.Command, args []string) {
			if s := first(args); s == "--help" || s == "-h" {
				cmd.Help()
				return
			}
			agent(first(args))
		},
	}
}

func commands() []command {
	one := cobra.MaximumNArgs(1)
	edit := func(f *pflag.FlagSet, what string) { f.BoolP("edit", "e", false, "write "+what+" in $EDITOR") }
	return []command{
		// Tasks.
		{
			use: "new [prompt...]", group: groupTasks,
			short: "Make a task for the repository you are standing in",
			long: `Make a task for the repository you are standing in, and an agent on the
prompt.

The repository's config says what kind: with "worktree: true" a branch and
a worktree, otherwise a session in the clone itself, which is returned to if
it already exists, with a new window for an agent on the prompt.`,
			flags: func(f *pflag.FlagSet) {
				f.StringArrayP("repo", "r", nil, "a `REPO` other than the one you are in; repeat it for a task across several, side by side under one agent")
				f.Bool("bare", false, "no worktree: an agent that can only read the repository")
				f.String("name", "", "the task's `NAME`, instead of one made from the prompt")
				edit(f, "the prompt")
				f.Bool("dictate", false, "write the prompt in a box, for a dictation app to type into")
				// Gone, and still answered so that they say where they went.
				f.Bool("attach", false, "")
				f.Bool("read", false, "")
				f.MarkHidden("attach")
				f.MarkHidden("read")
			},
			run: newTask,
		},
		{
			use: "attach REPO [prompt...]", group: groupTasks,
			short: "Give a task a worktree of REPO, with its own window and agent",
			flags: func(f *pflag.FlagSet) {
				f.String("task", "", "the `TASK`, instead of the one this tmux session belongs to")
				f.String("branch", "", "the `BRANCH`, instead of one named for the task")
				edit(f, "the prompt")
			},
			run: attach,
		},
		{
			use: "pr N", group: groupTasks,
			short: "Make, or return to, the task for a pull request",
			long: `Make, or return to, the task for a pull request: a worktree on its branch.

One of yours to carry on with, or one to review, with an agent started on
the review. OWNER/REPO#N if N alone is ambiguous.

With --split, one of yours that shares a task with other pull requests
leaves it for a task of its own, with a fresh worktree on its branch. It must
not be stacked with the others, nor checked out in the task it leaves.

With --to, it leaves for a task that is already there instead, under the same
two rules. Nothing is made: that task keeps the worktrees it has.`,
			args: one,
			flags: func(f *pflag.FlagSet) {
				f.Bool("split", false, "give it a task of its own, out of the one it shares")
				f.String("to", "", "move it to `TASK`, out of the one it shares")
			},
			run: func(flags flagMap, rest []string) error {
				_, split := flags["--split"]
				return reviewCommand(first(rest), split, last(flags["--to"]))
			},
		},
		{
			use: "here [PATH]", group: groupTasks,
			short: "Make a task that lives in a directory as it is",
			long: `Make a task that lives in any directory as it is, here or at PATH, git or
not: a session and an agent. Closing it leaves the directory.`,
			args: one,
			flags: func(f *pflag.FlagSet) {
				f.String("name", "", "the task's `NAME`, instead of the directory's")
			},
			run: inPlace,
		},
		{
			use: "adopt [PATH]", group: groupTasks,
			short: "Make a task out of an existing worktree",
			long: `Make a task out of an existing worktree, here or at PATH, by moving it
into the task as it stands.`,
			args: one,
			flags: func(f *pflag.FlagSet) {
				f.String("name", "", "the task's `NAME`, instead of the branch's")
			},
			run: adopt,
		},
		{
			use: "routine [what to watch...]", group: groupTasks,
			short: "Make a routine: an agent told what to keep an eye on",
			long: `Make a routine: an agent told what to keep an eye on.

It works out how with you, and is then asked again each time you open the
list with its reading gone stale: in its pane when it is sitting idle there,
or in the same conversation out of sight when its session is closed. News
puts it at the top of the list until you go to it.

For the routine's agent:
  puffin routine --ready --tools "…" [--headline "…"]
      it is set up, and its checks may use these tools and no others
  puffin routine --report --headline "…" --body "…" [--news]
      the reading it has just taken in its pane`,
			flags: func(f *pflag.FlagSet) {
				f.String("ttl", "", "how long a reading stays fresh, as a `SPAN`: 30m, 4h, 1d")
				f.String("name", "", "the routine's `NAME`, instead of one made from the prompt")
				edit(f, "what to watch")
				f.Bool("check", false, "read the routine named, or this session's, again now, whatever its age")
				f.Bool("ready", false, "for the routine's agent: it is set up")
				f.StringArray("tools", nil, "with --ready: the `TOOLS` its checks may use, and no others")
				f.String("headline", "", "with --ready, its first reading; with --report, the reading in a line of `TEXT`")
				f.Bool("report", false, "for the routine's agent: hand over a reading")
				f.String("body", "", "with --report: the reading in full, as `TEXT`")
				f.Bool("news", false, "with --report: it is worth your attention")
				f.String("task", "", "with --check, --ready or --report: the routine `NAME`, instead of this session's")
			},
			run: routine,
		},
		{
			use: "switch NAME", group: groupTasks,
			short: "Go to a task's session, bringing it back if it has gone",
			long: `Go to a task's session, bringing it back if it has gone. Going to a
routine reads its news.`,
			args: one,
			run:  func(_ flagMap, rest []string) error { return switchTo(first(rest)) },
		},
		{
			use: "rename [NAME] NEW", group: groupTasks,
			short: "Give a task and its session another name",
			long: `Give a task and its session another name. The directory and branches keep theirs.

With --label, only the short name it is listed under changes: ten characters
at most, or "" for none.`,
			flags: func(f *pflag.FlagSet) {
				f.Bool("label", false, "change only the short name it is listed under")
			},
			run: rename,
		},
		{
			use: "close [NAME]", group: groupTasks,
			short: "Remove a task's worktrees, session and directory",
			args:  one,
			flags: func(f *pflag.FlagSet) {
				f.Bool("force", false, "even if a worktree has uncommitted work")
			},
			run: closeTask,
		},
		{
			use: "reopen [NAME]", group: groupTasks,
			short: "Keep a task open whose pull requests have all merged",
			long: `There is more to do on a task whose pull requests have all merged: keep
it open until a new one opens. A swept task comes back with its worktrees,
and its agents carry on where they were.`,
			args: one,
			run:  func(_ flagMap, rest []string) error { return reopen(first(rest)) },
		},
		{
			use: "sweep", group: groupTasks,
			short: "Close every task whose pull requests have all merged or closed",
			args:  cobra.NoArgs,
			run:   func(flagMap, []string) error { return sweep() },
		},
		{
			use: "snooze [NAME]", group: groupTasks,
			short: "Put a task at the bottom of the list until something about it moves",
			long: `Put a task at the bottom of the list until something about it moves: a
status, a thread, a push, or its agent. A routine is not snoozed.`,
			args: one,
			flags: func(f *pflag.FlagSet) {
				f.Bool("off", false, "wake it now")
				// For the picker's ctrl-x.
				f.Bool("toggle", false, "")
				f.String("row", "", "")
				f.MarkHidden("toggle")
				f.MarkHidden("row")
			},
			run: snooze,
		},

		// Lists.
		{
			use: "pick", group: groupLists,
			short: "Pick from one list of your tasks and the reviews asked of you",
			long: `One list of your tasks and the reviews asked of you, whatever waits on you
first.

  enter   go to it, starting a review if it is one
  ctrl-o  open the pull request
  ctrl-r  refetch
  ctrl-s  sweep
  ctrl-x  snooze the task, or wake it

Opening it has every routine whose reading has gone stale read again, and
the list redraws as each answers.`,
			args: cobra.NoArgs,
			flags: func(f *pflag.FlagSet) {
				// For the picker to reload itself.
				f.Bool("list", false, "")
				f.MarkHidden("list")
				// For a window that draws the list itself.
				f.Bool("json", false, "")
				f.MarkHidden("json")
			},
			run: pick,
		},
		{
			use: "list [NAME]", group: groupLists,
			aliases: []string{"ls"},
			short:   "List your tasks and the reviews asked of you",
			long: `Your tasks and the reviews asked of you, as the picker lists them, or one
task with its worktrees and pull requests.`,
			args: one,
			flags: func(f *pflag.FlagSet) {
				f.BoolP("detail", "l", false, "a row's pull request, how long it has been as it is, and who it is with: asked, approved, wanting changes")
				f.Bool("prs", false, "a row for every pull request the daemon holds, instead of a row a task")
				f.StringArray("state", nil, "only rows in a `STATE`: the word a row starts with, such as waiting or review, or open, done or discarded. several with commas")
				f.Bool("mine", false, "only your own work")
				f.Bool("others", false, "only other people's pull requests")
				f.String("since", "", "the tasks something has happened to since `WHEN`, finished ones too: today, yesterday, a date, or 3d or 12h ago")
				f.Bool("today", false, "the same as --since today")
				f.Bool("json", false, "for other tools to read: the tasks, with --detail the rows as listed, or with --prs everything the daemon holds")
			},
			run: list,
		},
		{
			use: "reading [NAME]", group: groupLists,
			short: "Show a routine's last reading",
			args:  one,
			flags: func(f *pflag.FlagSet) {
				f.Bool("follow", false, "keep showing it as it changes")
			},
			run: reading,
		},
		{
			use: "repos", group: groupLists,
			short: "List the repositories found under the configured roots",
			args:  cobra.NoArgs,
			flags: func(f *pflag.FlagSet) {
				f.Bool("scan", false, "look under the roots again")
			},
			run: func(flags flagMap, _ []string) error { return repos(flags.on("--scan")) },
		},
		{
			use: "stats", group: groupLists,
			short: "Show what the last week came to: merged, red builds, reviews, tasks",
			args:  cobra.NoArgs,
			flags: func(f *pflag.FlagSet) {
				f.String("days", "", "over the last `N` days, instead of 7")
				f.Bool("json", false, "the raw numbers")
			},
			run: stats,
		},
		{
			use: "db", group: groupLists,
			short: "Copy the database to look through, and say where the copy is",
			long: `A copy of the database as it is now, to look through with whatever reads
SQLite. It prints where the copy is:

  vd $(puffin db)
  sqlite3 $(puffin db)

The copy is read-only and nothing reads it back, so nothing done to it
reaches puffin. Each run replaces the last copy. It needs no daemon.`,
			args: cobra.NoArgs,
			run: func(flagMap, []string) error {
				ctx, cancel := timeout(clientTimeout)
				defer cancel()
				if err := store.Snapshot(ctx, paths.DB(), paths.Snapshot()); err != nil {
					return err
				}
				fmt.Println(paths.Snapshot())
				return nil
			},
		},

		// Pull requests.
		{
			use: "read [PR]", group: groupPRs,
			short: "Show a pull request's title, people, size and description",
			long: `A pull request's title, people, size and description, rendered, with its
pictures as links. PR is a number or link; nothing means this branch's.`,
			args: one,
			flags: func(f *pflag.FlagSet) {
				f.Bool("pictures", false, "draw the pictures in place, in Ghostty or kitty. unreliable inside tmux")
			},
			run: read,
		},
		{
			use: "comments [PR]", group: groupPRs,
			short: "Show what has been said on a pull request",
			long: `What has been said on a pull request, rendered: the conversation, then
each thread on the diff with the lines it is about. With no PR named, in a
stack, that is the pull request at the bottom of it.

Read by anything but a terminal, an agent say, it is plain and short, and
each thread carries the id that ` + "`puffin resolve`" + ` takes.`,
			args: one,
			flags: func(f *pflag.FlagSet) {
				f.Bool("unresolved", false, "only what is still open: threads, and requests for changes not yet asked to look again")
				f.Bool("all", false, "with what bots posted under it too")
			},
			run: comments,
		},
		{
			use: "resolve THREAD...", group: groupPRs,
			short: "Resolve threads on a pull request's diff",
			long: `Resolve threads on a pull request's diff. THREAD is the id a thread has in
` + "`puffin comments`" + ` when an agent, or a pipe, reads it.`,
			run: resolve,
		},
		{
			use: "diff [PR]", group: groupPRs,
			short: "Show a pull request's changes, in hunk",
			long: `A pull request's changes, in hunk. One you have reviewed opens on what its
author changed since, even across a rebase.`,
			args: one,
			flags: func(f *pflag.FlagSet) {
				f.String("since", "", "from `WHERE` instead: base, reviewed, a version (v1, v2), a commit")
				f.Bool("pick", false, "choose where from in a list")
				f.Bool("versions", false, "list where it can be diffed from, and stop")
				f.Bool("resolved", false, "show the resolved threads on its lines too, not only the open ones")
			},
			run: diff,
		},
		{
			use: "approve [PR]", group: groupPRs,
			short: "Approve a pull request as it stands",
			long: `Approve a pull request as it stands, and submit with it any notes waiting
in your pending review. Nothing means this branch's.

Run at a terminal in tmux, it then goes to the top of the list, as choosing
it in the picker would: the next thing waiting on you. An agent running it
stays where it is.`,
			args: one,
			flags: func(f *pflag.FlagSet) {
				f.StringP("message", "m", "", "the `TEXT` the review says")
			},
			run: approve,
		},
		{
			use: "watch [TARGET]", group: groupPRs,
			short: "Follow one pull request",
			long:  `Follow one pull request. TARGET is a number, branch or worktree; nothing means this branch's.`,
			args:  one,
			run:   func(_ flagMap, rest []string) error { return watch(first(rest)) },
		},
		{
			use: "open TARGET", group: groupPRs,
			short: "Open a pull request in the browser, by number",
			args:  one,
			run:   func(_ flagMap, rest []string) error { return open(first(rest)) },
		},

		// The daemon.
		{
			use: "start", group: groupDaemon,
			short: "Start the daemon in the background, if it is not running",
			args:  cobra.NoArgs,
			run:   func(flagMap, []string) error { return start() },
		},
		{
			use: "stop", group: groupDaemon,
			short: "Stop the daemon and clear the letters",
			args:  cobra.NoArgs,
			run:   func(flagMap, []string) error { return stop() },
		},
		{
			use: "restart", group: groupDaemon,
			short: "Stop the daemon and start it again",
			args:  cobra.NoArgs,
			run: func(flagMap, []string) error {
				if err := stop(); err != nil {
					return err
				}
				return start()
			},
		},
		{
			use: "toggle", group: groupDaemon,
			short: "Stop the daemon if it is running, start it if it is not",
			args:  cobra.NoArgs,
			run: func(flagMap, []string) error {
				if _, down := ping(); down == nil {
					return stop()
				}
				return start()
			},
		},
		{
			use: "status", group: groupDaemon,
			short: "Show daemon health, last fetch and resolved windows",
			args:  cobra.NoArgs,
			flags: func(f *pflag.FlagSet) {
				f.Bool("json", false, "the raw reply")
			},
			run: func(flags flagMap, _ []string) error { return status(flags.on("--json")) },
		},
		{
			use: "refresh", group: groupDaemon,
			short: "Run one poll cycle now",
			args:  cobra.NoArgs,
			flags: func(f *pflag.FlagSet) {
				f.Bool("force", false, "refetch even if nothing moved")
			},
			run: func(flags flagMap, _ []string) error { return refresh(flags.on("--force")) },
		},
		{
			use: "daemon", group: groupDaemon,
			short: "Run the daemon in the foreground",
			args:  cobra.NoArgs,
			run:   func(flagMap, []string) error { return runDaemon() },
		},

		{
			use:   "version",
			short: "Print puffin's version",
			args:  cobra.NoArgs,
			run: func(flagMap, []string) error {
				fmt.Println(version)
				return nil
			},
		},
	}
}
