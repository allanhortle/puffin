# puffin

puffin is a coding 'macro loop'.

In real-time strategy games, a macro loop is a short round you repeat every
half a minute: look at everything you own, restart whatever has gone idle,
and go back to the fight.

puffin is that round for work done with agents in tmux. It keeps your tasks,
the reviews asked of you and the things you are watching in one fzf list, with
whatever is waiting on you at the top.

## The task loop

A task is a piece of work: a tmux session, git worktrees and an agent, kept
track of from the first prompt to merged. The loop is:

1. Open the list.
2. Choose the top item.
3. Answer an agent question, do some code review, check a routines metric.
4. Repeat

### The list

`prefix Space` opens `puffin pick`, a fuzzy finder over everything open.

- **What is waiting on you** is at the top, with its status in red.
- **Numbers** sit after the status, in its colour: `•4` is four threads
  nobody has resolved, `+6` a stack of six pull requests.
- **Agent states** are `~` while it is working, `?` when it is asking you
  something, and `•` when it has finished its turn. With [icons](#icons) on,
  the row's icon says the first two instead.

| Key      | What it does                                                             |
| -------- | ------------------------------------------------------------------------ |
| `enter`  | Opens or creates a session for the task.                                 |
| `ctrl-o` | Opens the tasks's pull request in the browser.                           |
| `ctrl-r` | Refetches from GitHub.                                                   |
| `ctrl-s` | Sweeps: closes every task whose pull requests have all merged or closed. |
| `ctrl-x` | Snoozes the task, or wakes it.                                           |

A row is waiting on you in four cases:

- Its bottom pull request is failing, conflicted, blocked on you, has changes requested, needs a review nobody is asked for, or has a reviewer's comments to answer.
- A review is asked of you.
- Its agent is asking you something.
- It is a routine with news you have not read, or whose last check failed.

The first two give way while the task's agent is working: it is the agent's move until it stops.

The status words for your own work:

| Whose           | Word               | Meaning                                                                                                                         |
| --------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------------- |
| Yours           | `ready`            | Nothing is in the way of merging.                                                                                               |
|                 | `draft`            | Ready, and still a draft.                                                                                                       |
|                 | `building`         | Checks are running.                                                                                                             |
|                 | `queued`           | In the merge queue.                                                                                                             |
|                 | `blocked`          | Held up on you.                                                                                                                 |
|                 | `failing`          | A check failed.                                                                                                                 |
|                 | `conflict`         | It conflicts with its base.                                                                                                     |
|                 | `waiting`          | Out with a reviewer, in blue. In red, it needs a review and nobody is asked for one.                                            |
|                 | `changes`          | A reviewer requested changes, and has not been asked to look again.                                                             |
|                 | `comments`         | A thread is still open, even while checks run. Or a reviewer only commented on the commit it is on now, and is not asked again. |
| No pull request | `local`            | Work with no pull request yet.                                                                                                  |
|                 | `here`             | A task that lives in a directory as it is, with no state to follow.                                                             |
|                 | `merged`, `closed` | Finished.                                                                                                                       |
| Any task        | `snoozed`          | You snoozed it and nothing has moved since.                                                                                     |

### Starting a task

```
puffin new [-e] [prompt…]
```

This makes a task for the repository you are standing in. The repository's
entry in the config decides what kind of task you get:

| The repository                     | What `puffin new` gives you                                                                                 |
| ---------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| has `worktree: true`               | A branch, a worktree, and an agent in it working on the prompt.                                             |
| anything else                      | A session in the clone itself, worked on in place. There is one per clone, so asking again takes you to it, with a new window and agent for the new prompt. |
| none (you are not in a repository) | A task for `default_repo` from the config. Without that, an agent with no repository.                       |

Options:

- `-r REPO` names a repository other than the one you are in. Repeat it for
  work across several. Each gets a worktree in the task's directory, and the
  session is one window with one agent at the root.
- `--bare` skips the worktree. The agent can read the repository and nothing
  more, which suits a question that will not become a change.
- `-e` opens `$EDITOR` to write the prompt.
- `--name NAME` names the task yourself.

Without `--name`, a quick model names the task and its branch from the prompt,
with any issue id in front. The model is `name_command` in the config (Claude
Haiku by default) and its instructions are `name_prompt` (workmux's
`auto_name` system prompt by default). With no model, the name is the prompt's
first words.

The same model then gives every task a label of ten characters at most, such
as `win-notice`, from its prompt or for a review its pull request's title. The
list and the Stream Deck show it in place of the name, and any command takes
either. It turns up a few seconds after the task does; until then, or with no
model, the name is shown. A name you chose yourself is left as it is.

Other ways to start:

| Command                 | What you get                                                                             |
| ----------------------- | ---------------------------------------------------------------------------------------- |
| `puffin attach REPO`    | Another worktree in the task you are in, with its own window and agent.                  |
| `puffin pr N`           | A task for an open pull request: your own to carry on with, or someone else's to review. |
| `puffin pr N --split`   | A task of its own for a pull request that shares one: a fresh worktree on its branch.    |
| `puffin pr N --to TASK` | Move a pull request that shares a task to another task that is already there.            |
| `puffin adopt [PATH]`   | A new task made from an existing worktree, which is moved into it as it stands.          |
| `puffin here [PATH]`    | A session in any directory, git or not. Closing it leaves the directory alone.           |

### Putting a task down, and finishing one

| Command                    | What it does                                                                                                                                                             |
| -------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `puffin switch NAME`       | Goes to a task's session, rebuilding it if it has gone. It is what `enter` in the list does.                                                                             |
| `puffin snooze [NAME]`     | Puts a task at the bottom of the list, greyed, until something about it moves: a status, a thread, a push, or its agent. `--off` wakes it now. A routine is not snoozed. |
| `puffin sweep`             | Closes every task whose pull requests have all merged or closed.                                                                                                         |
| `puffin close [NAME]`      | Removes a task's worktrees, session and directory. A worktree with uncommitted work stops it unless you pass `--force`.                                                  |
| `puffin reopen [NAME]`     | Keeps a task open after its pull requests have merged, because there is more to do. A swept task comes back with its worktrees.                                          |
| `puffin rename [NAME] NEW` | Renames a task and its session. The directory and branches keep their names. `--label` changes only the short name it is listed under.                                   |

## Reviewing other people's code

A review asked of you is in the same list as your own work, at the top
until an agent is on it.
`enter` on it, or `puffin pr N`, checks out its branch in a new task and
starts an agent on `review_prompt` (`/code-review` by default).

Its status words:

| Word       | Meaning                                         |
| ---------- | ----------------------------------------------- |
| `review`   | A review is asked of you.                       |
| `reviewed` | You reviewed it and it is back with the author. |
| `updated`  | The author pushed since you reviewed.           |

The commands below take a number or a link. With nothing, they use the pull
request of the branch you are on.

### `puffin read [PR]`

Shows what to know before the diff: title, author, status, branches, size,
reviewers and labels, then the description rendered as Markdown. The
description's pictures are shown as links. `--pictures` draws them in place
in Ghostty or kitty. That is off by default because it is unreliable inside
tmux.

Neither this nor `puffin comments` pages what it prints: it stays in the
terminal's own scrollback.

### `puffin comments [PR]`

Lists what has been said. With no PR named, on a branch in a stack, that is
the pull request at the bottom of the stack, not the branch's own:

1. The conversation under the pull request, with each review's verdict.
2. Every thread on the diff, with the lines it was started on and whether it
   is resolved.

`--unresolved` keeps only the open threads. Comments that bots post under the
pull request, and Graphite's stack comment, are left out unless you pass
`--all`. A bot's threads on the diff always stay, because that is where
review bots report what they found.

Read by anything but a terminal, an agent say, the same list is plain and
short: no drawing, no times, and the diff only for a thread whose line has
since gone. Each thread starts with its id:

```
PRRT_kwDOAbc123 src/app.ts:42
  alice: this leaks the handle
  bob: only on the error path
```

### `puffin resolve THREAD...`

Resolves threads on the diff, by the ids `puffin comments` gives an agent.
`puffin comments --unresolved` then `puffin resolve` is what an agent fixing
review comments needs.

### `puffin diff [PR]`

Opens the changes in [hunk](https://github.com/modem-dev/hunk). If you have
reviewed the pull request, it shows only what the author changed since your
last review. Otherwise it shows the whole change.

`--since` starts from somewhere else:

| Value         | Diffs from                                             |
| ------------- | ------------------------------------------------------ |
| `base`        | The base branch, which is the whole change.            |
| `reviewed`    | The commit your last review was made on.               |
| `v1`, `v2`, … | A version: what the branch was before each force push. |
| a commit      | That commit.                                           |

`--pick` chooses the starting point from a list, and `--versions` prints the
list.

What the diff leaves out:

- **Changes from the base.** If the branch was rebased, or the base was merged
  into it, a plain diff would also show everything that landed on the base in
  between. puffin replays the old version onto the new base in memory and
  diffs against the result. This works in a stack too, where the branch below
  was rewritten as well.
- **Pushes that changed nothing.** After a restack, puffin says nothing
  changed and opens nothing.

If the replay conflicts, puffin says so. The conflicted files carry conflict
markers on the old side, so their diff shows how the author resolved the
conflict.

Notes you write in hunk (press `c`) are offered as comments on your pending
review when hunk closes. A pending review is a draft that only you can see
until you submit it.

The open threads on the pull request are shown on their lines, each headed
with who said it and with the replies under it. `--resolved` shows the
resolved ones too. hunk calls them agent notes, so they are hidden until
you press `a`, unless hunk's config has `agent_notes = true`. They are read
once, as hunk opens, and cannot be answered from hunk.

hunk can only show a thread on a line that is in the diff. A thread on a line
that has since gone, or on a line this diff leaves out, is counted as hunk
closes; `puffin comments` shows them all.

### `puffin approve [PR] [-m TEXT]`

Approves the pull request at the commit it is on now. If you have a pending
review, puffin submits that, so the notes from `puffin diff` go out with the
approval.

## Routines

A routine is a task that keeps an eye on something instead of changing
something: a metric, a queue, a dashboard.

```
puffin routine [--ttl 4h] [-e] what to watch…
```

This makes a task with no repository and starts an agent on what you asked
for. The agent works out with you how to get the data and what counts as
news, writes that down in `routine.md`, starts a log in `readings.md`, and
shows you the first reading. It then runs `puffin routine --ready --tools "…"`
to say which tools a check may use. Approving that command is approving the
list.

Nothing runs on a clock. A reading stays fresh for the routine's `--ttl`
(`routine_ttl` in the config, `1h` by default), and opening the picker has
every routine whose reading is older than that read again:

1. The row says `checking`, and the picker opens without waiting.
2. If the routine's agent is sitting idle in its session, the daemon types
   the check into its pane. The agent takes the reading where you can see
   it, and hands it over with `puffin routine --report`. It asks for
   permission as it would for you, so allow that command and the tools a
   check uses, or it waits for you with `?` on its row.
3. If the agent is there and busy, nothing is checked. The reading stays
   stale and is asked for again the next time you open the picker.
4. With no agent running in its session, the daemon runs `routine_command`
   in the routine's directory. By default that carries the agent's own
   conversation on with `claude -p --resume`, allowed only the tools it
   named, and asks it to check again.
5. Either way the answer is whether there is news, a headline and a report,
   and the picker redraws the row.

A routine with news is marked `new`, in red, at the top of the list. Its session
shows the report beside the agent, so you can ask about it. Going to it is
reading it: it goes back to `quiet` at the bottom until a check finds
something else.

| Word       | Meaning                               |
| ---------- | ------------------------------------- |
| `new`      | A check found news you have not read. |
| `checking` | It is being read now.                 |
| `broken`   | The last check failed.                |
| `quiet`    | Nothing new, or news you have opened. |
| `setup`    | Its agent has not said it is ready.   |

| Command                              | What it does                                                                             |
| ------------------------------------ | ---------------------------------------------------------------------------------------- |
| `puffin routine --check [NAME]`      | Reads a routine again now, whatever its age.                                             |
| `puffin reading [NAME]`              | Prints a routine's last reading. `--follow` keeps it on screen.                          |
| `puffin routine --ready --tools "…"` | Changes what a routine's checks may use. `--ttl` changes how long a reading stays fresh. |

Every check is a turn in the routine's one conversation, never a copy of it,
so what a check did is there to read: scroll up in its pane, or resume the
conversation. Anything you tell the agent in its session, such as a new
threshold, is there for the next check. The conversation grows by a turn
each time, so compact it now and then; `readings.md` is what a check relies
on from one to the next.

## Lists and reports

These print what the picker shows, and what happened over a day or a week.

| Command                          | What it does                                                                                                                                                                                                                                                                           |
| -------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `puffin list [NAME]`             | Lists your tasks and the reviews asked of you as the picker does: status, name, author, title. With a name, prints that task with its worktrees and pull requests. `--json` prints the tasks for other tools.                                                                          |
| `puffin list -l`, `--detail`     | Swaps the title for the pull request that speaks for the row, how long it has had its status, and who it is with: who is asked for a review, who approved, who wants changes, and whether checks are failing. `nobody asked` in red is a pull request out for review with no reviewer. |
| `puffin list --state STATE`      | Lists only the rows in a state: the word a row starts with, such as `waiting` or `review`, or `open`, `done` or `discarded`. Several with commas. `puffin list --state review` is everything waiting on your review.                                                                   |
| `puffin list --mine`, `--others` | Lists only your own work, or only other people's pull requests.                                                                                                                                                                                                                        |
| `puffin list --since WHEN`       | Lists the tasks something has happened to since then, finished and swept ones too. `WHEN` is `today`, `yesterday`, a date, or `3d` or `12h` ago. `--today` is `--since today`.                                                                                                         |
| `puffin list --prs`              | Lists a row for every pull request the daemon holds instead of a row a task, whether or not a task has it. Takes `--state`, `--mine` and `--others`. With `--json` it prints everything the daemon holds.                                                                              |
| `puffin stats`                   | Says what the last week came to: merged, red builds, reviews, tasks. `--days N` is another span, and `--json` the raw numbers.                                                                                                                                                         |
| `puffin db`                      | Copies the database as it is now and prints where the copy is, for `vd $(puffin db)` or `sqlite3 $(puffin db)`. The copy is read-only and each run replaces the last.                                                                                                                  |
| `puffin watch [TARGET]`          | Follows one pull request as it moves. `TARGET` is a number, branch or worktree, or nothing for this branch's.                                                                                                                                                                          |

`puffin --help` lists every command under a heading, and `puffin list --help`,
or any other command with `--help`, says what it does and takes.

## The daemon

puffin is one binary. `puffin daemon` runs in the background and does the
watching:

- It asks GitHub about your pull requests and the reviews asked of you. It
  checks GitHub's notification feed about once a minute and refetches when
  something moved. It also refetches every 5 minutes regardless, or every 30
  seconds while a build is running or a pull request is in the merge queue.
- It reads tmux to see which sessions and windows belong to which task, and
  writes the status words back to the status bar.
- It is the only writer to the SQLite database. Every other command is a
  client that talks to it over a unix socket.

| Command          | What it does                                                  |
| ---------------- | ------------------------------------------------------------- |
| `puffin start`   | Starts the daemon in the background, if it is not running.    |
| `puffin stop`    | Stops it and clears the status bar.                           |
| `puffin restart` | Stops and starts it. Do this after rebuilding.                |
| `puffin toggle`  | Stops it if it is running, starts it if it is not.            |
| `puffin status`  | Shows whether it is running, and when it last fetched.        |
| `puffin refresh` | Runs one poll now. `--force` refetches even if nothing moved. |
| `puffin daemon`  | Runs it in the foreground.                                    |

## The window

`gui/` is a macOS app over the same list and the same tmux sessions, for
anyone who would rather not live in a terminal. It is a first try: see
`GUI-ideas.md` for how it is put together and what is missing.

- The bar along the top says which task the window is on. A click on it, or
  ⌘K, opens the list to type into.
- Beside it are the detailed list (⌘L) and refetch (⇧⌘R). New task (⌘N) is
  at the near end and approve (⇧⌘A) at the far end.
- Under the bar is the task's tmux session: its windows as tabs, and a
  terminal for every pane.

Quitting the window leaves the sessions and their agents running in tmux.

It is not a download yet. Build it on the Mac it will run on, which needs
Apple silicon, macOS 14 and Swift 6.2 (Xcode 26):

```
gui/build-app.sh
open gui/Puffin.app --args --control
```

- An app built on your own Mac opens without a warning. One copied from
  somebody else's is stopped the first time: allow it under System Settings,
  Privacy & Security, Open Anyway.
- The window is only a face. Everything under [Setup](#setup) has to be done
  first: `puffin` on your `PATH`, the daemon running, `tmux`, and `gh` signed
  in.
- The terminal reads Ghostty's config file, if there is one, for its font and
  colours.
- `--control` has the window draw the panes itself. Without it the window is
  one ordinary tmux client, status bar and prefix key included.

## Setup

```
go build -o ~/.local/bin/puffin ./cmd/puffin
puffin start
```

puffin has no credentials of its own. It uses the token from `gh auth token`.

### Config

The config is `~/.config/puffin/config.yaml`. `config.example.yaml` shows
every setting.

- `roots` are the directories puffin scans for clones.
- Each entry under `repos` says whether the repository uses worktrees, and
  what a new worktree needs: files to `copy`, commands to run for `setup` and
  `pre_remove`, and the `panes` to lay out.
- `panes` lay out a window per type of task, `work` and `review`, so a review
  can open on `puffin read`. A top-level `panes` is the default for every
  repository, and a repository's own `panes` come before it. puffin looks for
  a layout in this order:
  1. the repository's layout for that type of task
  2. the default layout for that type
  3. the repository's `work` layout
  4. the default `work` layout
  5. a single agent pane

  A repository worked on in place is laid out the same way. A directory that
  is not a repository gets a single agent.

- `panes: routine:` lays out a routine's window. Without it, that is
  `puffin reading --follow` beside the agent.
- `routine_ttl`, `routine_prompt`, `routine_check_prompt` and
  `routine_command` are how long a reading stays fresh, what a new routine's
  agent is told, what it is asked at each check, and the command that runs a
  check.
- `failing_prompt` and `conflict_prompt` are what a task's agent is told,
  unasked, when a pull request goes red or stops merging. `<pr>`, `<checks>`
  and `<base>` stand for the pull request, the failed checks and the branch
  it conflicts with. Empty tells it nothing.
- `read: hide:` is a list of regular expressions. Whatever they match is cut
  from descriptions and comments before `puffin read` and `puffin comments`
  draw them. An entry is a pattern, for anyone, or an `author` with a list of
  `patterns` that cut only what that login wrote, matched in any case and
  with or without `[bot]`. It has no default. The example hides Cursor's
  summary block, and cuts each Cursor Bugbot comment down to its
  description.

### Stream Deck

With `companion:` set, the daemon puts the open tasks on a Stream Deck run by
[Bitfocus Companion](https://bitfocus.io/companion), the ones waiting on you
first, and pressing a key switches tmux to its task. Pressed again, it goes
back and forth: from the terminal to the task's pull request on Graphite, in
the Chrome tab it is already in if there is one, and from Chrome or any other
app back to the terminal, which `focus:` names. puffin draws nothing: it
puts the board in a custom variable, as JSON keyed by `row/column`, and each
button reads its own entry. In Companion:

1. Make a custom variable named `puffin` (a User Value).
2. Add a **Generic: HTTP Requests** connection.
3. Design one button. Its layers read their entry with expressions such as
   ``jsonpath($(custom:puffin), `$['${$(this:row)}/${$(this:column)}'].name`)``;
   each entry has `name`, `slug`, `letter`, `word`, `status`, `agent`,
   `numbers` (open threads and stack, as `•2+4`), `mark`, `colour` (as
   `#rrggbb`), `icon` and `icon_white` (the status as a PNG for an image
   layer, in its colour or white), `kind`, `author`, `threads`, `stack`,
   and `focused`, true on the key of the session you are in, for the
   design to set it apart. While a task's agent is working or waiting on you, its `icon`
   is the agent's (sparkles, or a question mark) rather than the status's.
   A review being got ready after a press shows a running hourglass, and
   `word` is `loading`, until its session is there.
   `icons:` names a folder of your own icons, one PNG per status word
   (`ready.png`, `draft.png`…), in place of puffin's 1-bit pixel set: each is
   cropped to its drawing, scaled up in whole pixels, and its light fill
   coloured, its dark lines left clear, so 1-bit pixel art stays sharp
   and reads on a dark key. Its press action
   is a GET to
   `http://127.0.0.1:7690/press?row=$(this:row)&column=$(this:column)`.
   A request a web page makes is refused.
4. Name that key as `master`. puffin copies it over every other key, and
   again whenever it changes. This reads Companion's database and uses the
   API its own interface does, neither of them published, so a Companion
   upgrade may break it.

With more tasks than keys, the last key turns the page instead of showing a
task: on to the next, or from the last back to the first. Its entry has the
`kind` `page`, a `name` such as `2/3`, and the `word` `next` or `first`.

Fixed keys can be any other buttons, each a GET to the same port. They act on
the session you are in, and say what they did on tmux's status line. The
board carries snooze, approve, a microphone, a settings cog and enter under
their names, `$.snooze`, `$.approve`, `$.mic` (with an `icon_on` for while
it is held), `$.settings`, `$.enter`, `$.sweep`, `$.new`, `$.close`, `$.mute`, `$.ticket`, `$.controls` and `$.back`, with an `icon`, `icon_white`, `colour` and `name` saying what a
press would do where you are (`wake` on a snoozed task, `approve #10227` on a
review), and `active` false, in grey, when it would do nothing:

| Path                   | What it does                                                         |
| ---------------------- | -------------------------------------------------------------------- |
| `/snooze`              | Snoozes the task you are in, or wakes it.                            |
| `/approve`             | Approves the pull request the task you are in reviews, as `puffin approve` does, then goes to the top of the list. |
| `/ticket`              | Opens the Linear ticket of the task you are in: the one its pull request names in its title or branch, or the one its prompt starts with or links to. Needs `linear:` in the config. |
| `/sweep`               | Sweeps, as `puffin sweep` does: closes every task whose pull requests have all merged or closed. An hourglass while it runs, then the broom again. |
| `/new?key=KEY&state=down` / `up` | Makes a task by talking, for the repository you are in: see below. Without `state`, a tap. |
| `/close`               | Closes the task you are in, as `puffin close` does, on a second press within five seconds: the first turns the key red. An hourglass while it goes. Uncommitted work stops it. |
| `/mute`                | Presses the microphone button of the Google Meet call in front, so the call shows you muted or not. Does nothing when no call is in front. Needs Accessibility access, and Meet in English. |
| `/open?session=NAME`   | Goes to a session: a task's, brought back if gone, or any other, made in your home directory if there is none. |
| `/hold?key=KEY&state=down` / `up` | Holds a modifier key, such as `right_cmd`, until `up`: a button's press and release, for a dictation app's hold-to-talk key. Let go after two minutes regardless. With `&tap=enter` too, on both, a press under a quarter of a second taps `enter` instead, so one key talks and sends. Needs Accessibility access for the app puffin runs under. |
| `/tap?key=KEY` | Taps `enter`, `escape`, `tab` or `space` once, into whatever app is in front, as the key on a keyboard would. |

The new key is held to talk and tapped to go. Held, it opens a box in a popup
(`puffin new --dictate`) and holds `KEY`, the one your dictation app listens
for, until you let go; the app then types what it heard into the box. Hold it
again to add more, and tap it to start the task. A tap with no box open opens
an empty one to type in. `$.new` shows a microphone while it listens, an
hourglass while the words are coming or the task is being made, and a green
tick when a tap would start it. In the box, Enter starts the task, `alt-enter`
is a new line, `ctrl-e` opens your editor, and Escape cancels.

`/sweep` and `/close` take `back=PAGE/ROW/COLUMN` as well, such as
`/sweep?back=2/2/4`: a button puffin presses for you once the work is done, and
not if it fails or, for `/close`, on the press that only asks. Give it the one
that sets the deck to your main page, with the deck itself as its surface
rather than "current surface": puffin's press comes from none.

`$.mute` is a crossed-out microphone in red while you are muted, a white one
while you are heard, and grey when Meet is not the window in front.

`$.controls` and `$.back` are icons for a second Companion page of keys of your
own: give each button Companion's own action, **Surface: Set to page**. puffin
has no part in which Companion page the deck is on.

### tmux

In `.tmux.conf`:

- Start the daemon with `puffin start`.
- Bind `puffin pick` to a key.
- Use `@puffin_status` and `@pr` in the status formats.

### Icons

The list and a session's status can show the Stream Deck's icon for each
status beside its word, or its agent's while it is working (sparkles) or
asking you something (a question mark), as the keys do. They are characters in
a font of puffin's own:

1. Install `internal/glyph/PuffinIcons.ttf`.
2. Have the terminal use it for them. In Ghostty:
   `font-codepoint-map = U+F5000-U+F50FF=Puffin Icons`
3. Set `icon_font: true` in puffin's config, and `puffin restart`.

They are sharpest at 14 points on a Retina screen. `internal/glyph/build.py`
makes the font again from the icons.

### Agent state

Claude Code hooks tell puffin what the agent in a pane is doing by calling
`puffin agent STATE`:

| Hook                              | State     |
| --------------------------------- | --------- |
| `UserPromptSubmit`, `PostToolUse` | `working` |
| `Notification`                    | `waiting` |
| `Stop`                            | `done`    |
| `SessionStart`                    | `done`    |
| `SessionEnd`                      | `off`     |

`SessionStart` is matched on `startup|resume|clear`, not `compact`, which
happens in the middle of a turn. Without it an agent that was started and
never spoken to has no state, and a routine waits on it as though it were
busy.

### What an agent is told without you

When a pull request of yours goes `FAILING` or `CONFLICT`, the daemon types
the news to the task's agent, so it starts on the fix without waiting for you
to carry it there. Which checks failed, or which branch it conflicts with, is
in the message.

- Only the bottom of a stack counts. A pull request based on another open
  one of yours says nothing, whichever task that one is in.
- Only an agent that has finished its turn is told. One that is working, or
  asking you something, is told when it stops.
- A session a client is on is left alone: you can see the status there, and
  may be typing.
- The same status on the same commit is told once, so a flaky check run again
  says nothing new.
- An agent is told three times at most. Going to the task, with `pick` or
  `switch`, lets it be told again.
- Nothing is told while its worktree is on a commit GitHub has not caught up
  with.

`failing_prompt` and `conflict_prompt` are what is typed. Set either to `""`
to have that one left to you.

### Where data lives

| Directory                | Contents                               |
| ------------------------ | -------------------------------------- |
| `~/.local/share/puffin/` | The database and the task directories. |
| `~/.local/state/puffin/` | The socket, lock and log.              |
