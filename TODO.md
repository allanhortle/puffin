# Outstanding

Written 2026-11-23, at the end of the session that built puffin.

## Loose ends outside this repo

- **Dotfiles are uncommitted.** `.tmux.conf`,
  `.local/bin/ctx-fzf.mjs` and the new `.config/puffin/config.yaml` all carry
  puffin changes.
- **`~/.claude/settings.json` was edited by hand**: workmux's four status hooks
  removed, puffin's six added. There is no `puffin` command that installs
  them, so a new machine needs them added again.
- **`wmt`/`wmn` in `.zshrc` still run workmux.** The replacement is
  `puffin new -e`.
- **`prstatusd` and `prstatusd.mjs` are still in dotfiles**, unused, and
  `~/.cache/prstatus/` is stale. `prstatusd.mjs` had uncommitted edits, which
  is why it was not deleted.
- **The GitHub repo still has the old project's branches and tags**
  (`develop`, `feature/*`, 30 tags) and its old description.

## Still on workmux

- Existing workmux worktrees are legacy by decision: move one over with
  `puffin adopt PATH` when picking it back up.

## Known gaps

- **Replies without a push are invisible.** A reviewed PR only comes back when
  the author re-requests review or its head commit changes.
- **A restack counts as a push**, so a review can say `updated` with nothing
  changed. `puffin diff` then says so and opens nothing; the status still
  moves.
- **PRs from forks cannot be reviewed** as tasks.
- **A leftover local branch with commits holds a task open.** The branch a
  task started on stops counting once nothing has it checked out and it has
  no commits beyond origin's default branch. With commits of its own it still
  counts, as possibly unpushed work.
- **`puffin open N` and the click range carry only a number**, which is
  ambiguous across repositories. Your own PR wins.
- **Rebuilding a session drops a root agent**: a task that began as an
  exploration and later had a repo attached comes back with only the worktree
  window.
- **`adopt` loses the old worktree's conversation**, because Claude keys
  history by directory. A rebuilt or reopened session carries on with
  `claude --continue`, falling back to a fresh agent when there is nothing to
  continue; quitting that agent with an error also starts a fresh one.
- **A task named by the model takes a few seconds longer to make**, about 2.5s
  for Haiku. Reviews, `adopt` and `here` are still named by title, branch or
  directory, though all but `here` are given a label.
- **`-r` of the same repo twice in one `new` fails**: both want the same
  branch.
- **A task across several repos never runs a repo's `setup` commands or pane
  layout**, because its worktrees get no windows. Files are still copied.
- **`puffin stats` knows nothing from before 2026-11-26 about pull requests
  that had no task.** Their rows were deleted then, and their events point at
  nothing. Reviews in particular start from that date.
- **A review counts as handed back when it stops being asked for**, which is
  also what a merge without me looks like.
- **A branch name used twice overwrites the first pull request's row**, so the
  log keeps only the later one.
- **GitHub's mergeability flickers to UNKNOWN and back** many times a day and
  each is logged. `stats` ignores them; the event table still fills with them.
- **`puffin read` only draws pictures with `--pictures`**, off by default
  since 2026-11-30, and inside tmux not even then. tmux 3.8 does not know
  Kitty images, so drawing them meant `allow-passthrough on` and sending them
  straight to Ghostty: they were not kept inside the pane, a redraw or a
  window switch lost them, and they did not scroll back. That setting came
  out of `.tmux.conf` on 2026-11-30, after Ghostty's mouse handling broke
  until it was restarted, with passthrough the suspect. tmux master has Kitty
  images (from 2026-10-29, built with `--enable-images`); once a release has
  them `read` writes them plainly and tmux keeps them, with no change here.
- **No notifications.** The only signals are the list and the status words.
- **The left status needs the daemon.** With it stopped, the status bar stops
  updating.

## One list, built 2026-12-07

- **`puffin list` took the place of `tasks`, `prs` and `reviews`.** Nothing
  answers to the old names. `~/dotfiles/dotfiles/.local/bin/ctx-fzf.mjs`
  calls `puffin prs --json` and needs `list --prs --json`.
- **How long a row has been as it is, is since its status last changed.** A
  build that ran in the middle of a week out for review starts it again.
- **A team asked for a review is counted, not named.**
- **`--detail` leaves a row's last column off whole** when the terminal is
  too narrow for it, and says nothing of having done so.
- **A review nobody has started has no age** in `--detail`.
- **One task in full, `puffin list NAME`, does not say who it is with.**

## Routines, built 2026-12-04

- **Only seen on a toy.** One routine watching a number in a file, set up by
  a headless agent, was checked from the picker and redrew as `new`. A
  routine on Mixpanel, set up by the interactive agent in its pane, has not
  been made. Mixpanel's tools were seen to load and answer in a headless
  resumed session.
- **A check in the pane has only been seen with a stand-in agent**, a script
  that reads a line and reports. Typing into a real one, and the pause
  before the key that sends, are untried.
- **Every check grows the conversation** by a turn, in the pane or out of
  sight. Nothing compacts it. A copy that started from the same place each
  time was cheaper, and left nothing to inspect, which is why it went.
- **A check never runs beside a live agent.** Anything in the routine's
  session that is not a shell or puffin counts as one, so an editor left
  open there stops its checks.
- **A check in the pane waits on a permission prompt** for up to ten minutes
  and is then `broken`. The row says `?` meanwhile.
- **An agent is found by the pane its hooks last reported from**, so one
  that has not had a turn since puffin was rebuilt is not checked until it has.
- **A check uses the agent's default model.** Put `--model` in
  `routine_command` to make checks cheaper.
- **A check that is refused a tool is `broken`**, and says which. The list of
  tools only changes by running `puffin routine --ready --tools` again.
- **A routine is checked only from `puffin pick`.** `puffin list` shows the
  reading as it is and starts nothing.
- **A picker left open does not start checks** for readings that go stale
  while it is open.
- **A broken routine is not tried again** until its failure is itself older
  than the ttl, or `puffin routine --check`.
- **A routine is an ordinary `work` task with a row in `routine`**, because
  adding a flow to the check on `task.flow` means rebuilding the table.
  `puffin list --mine` lists it.
- **`puffin stats` knows nothing of routines.** News is logged as `reading`
  events, and nothing reads them yet.

## Not built

- Browsing every open PR in the org. It went with `prq`, which was removed
  on 2026-11-23. `puffin pr N` only knows your own PRs and your review
  requests.
- `tmux -C` control mode. Windows outside a task are still matched to PRs by
  polling pane directories, as prstatusd did.
- The `agent_run` table is in the schema and unused: agent state lives in tmux
  options. Either use it for history or drop it.
- A way to keep a per-window agent icon on tabs for sessions with several
  agents.

## Not yet seen on real work

- A review being re-requested. Unit tested only; the author pushing and the
  pull request merging have both been seen.
- `puffin adopt` on a real monorepo worktree, in particular whether
  `node_modules` survives the move.
- Clicking a letter in the status bar.
- **`puffin diff` posting a note has never been run against GitHub.** The
  mutation's shape was checked against the schema with a pull request that
  does not exist; the first real `y` is the test.
- **A note written in the last second before quitting hunk is lost.** hunk
  forgets notes when its window closes, so `puffin diff` reads them out once
  a second while it runs.
- **Threads in `puffin diff` have only been seen on one pull request**, with
  two open threads from a bot and no replies. A reply was shown by hand. A
  thread on a removed line, and one with a person's replies, have not been.
- **A thread in `puffin diff` is the first 100 threads' worth, read once.** A
  comment made while hunk is open does not appear until it is opened again.
- **A version is only what a force push replaced.** GitHub records no plain
  push, so commits added on top between two force pushes have no version of
  their own; name the commit with `--since` instead.
- **A review can only be submitted as an approval.** `puffin approve` sends
  the pending review with its notes; asking for changes, or commenting
  without a verdict, is still done on GitHub or Graphite.
- **`puffin approve` has never been run against GitHub**, for the same reason
  as posting a note.
