# A GUI for puffin

Notes from 2026-11-24. Nothing here is built. The question was how to give
puffin a window, for people who do not much like the terminal, with the least
effort.

## Where it landed

A thin window over what puffin already is:

- **tmux stays as the engine, hidden.** No prefix key, no status bar. Sessions,
  panes, agents and persistence work as they do now, and the daemon needs no
  second backend.
- **The window is two things**: a sidebar that renders the list from the puffin
  socket (the data behind `puffin pick`), and a terminal view.
- **Start with Go + Wails + xterm.js.** It stays in this module, the design is
  plain HTML and CSS, and it runs on macOS, Linux and Windows.

Quitting the window leaves agents running in tmux. Anyone who does not know
tmux is there needs to be shown that.

## The first try: Swift and libghostty, in `gui/`

Built 2026-12-10, in place of the Wails start above: the worry was that
xterm.js would be the worse terminal, and that tmux rules Windows out anyway.

- **`gui/`** is a SwiftPM package: a SwiftUI window with the list in a sidebar
  and one terminal beside it. `swift run` in `gui/` runs it, `gui/build-app.sh`
  makes `gui/Puffin.app`, and `--open NAME` goes straight to a task.
- **The terminal** is libghostty through `Lakr233/libghostty-spm`, a community
  package that downloads a prebuilt, patched libghostty. Nothing here builds
  Ghostty, and the binary is trusted as that package ships it. It reads
  Ghostty's own config file, so the font and colours are this machine's.
- **The list** is `puffin pick --json`, asked for every two seconds: the
  picker's rows with their parts apart. A hidden flag, for this.
- **tmux** is the first of the two ways below: one ordinary client. A click
  runs `puffin switch` to bring the session back, then `switch-client -c` on
  the window's own client, which it knows by the tty it wrote down on its way
  in. Moved from inside, by a prefix key or `puffin pick`, the list follows.

Not done: tmux is not hidden (its status bar and prefix are as configured),
`tmux_socket` in puffin's config is not read, and the app is found by neither
`puffin` nor the Dock until it is installed somewhere.

## Control mode, in `gui/` behind `--control`

Built 2026-12-10. The window draws a session itself, with tmux in control
mode: a terminal for every pane of the current window, placed by tmux's
layout, and the session's windows as tabs. `TmuxControl.swift` is the client,
`Layout.swift` reads tmux's layout string, and `TmuxSession.swift` joins panes
to terminals.

How it goes together:

- **Output.** `%output` bytes go into a libghostty surface that has no process
  behind it. They go in as a replay, so the terminal answers none of the
  program's questions: tmux already has, and a second answer would be typed
  into the pane.
- **Input.** What the terminal would write to a process goes to the pane with
  `send-keys -H`, which passes bytes on untouched. A program's own key
  encoding therefore works end to end: shift-enter in an agent does.
- **Layout.** tmux's, from `list-windows` and redrawn on `%layout-change`.
  Panes have no padding and are exactly their cells, so they sit on tmux's
  grid, with a line down the cell it leaves between two. A terminal with
  nothing in it lies under them all: it is the background, and its size is
  how many cells the window holds, which tmux is told.
- **Drawing a pane.** From `capture-pane -e -S -`, then the cursor, the
  alternate screen, and the keypad and mouse modes from the pane's formats.
  Output between the capture and the first live byte is held, not lost. It
  waits until the terminal is the pane's size, and is done again when that
  changes: text drawn into a terminal that is still growing scrolls out of
  sight, and tmux's rewrapping is not Ghostty's.
- **Moving.** `switch-client` down the same connection for a session,
  `select-window` for a tab, and a click in a pane is `select-pane`.

Checked with nobody at the window, by reading each terminal's screen back and
comparing it with `capture-pane`: three panes and a pager, a split and a
resize and a closed pane made from outside, a second window and back. All
came out the same as tmux. `PUFFIN_DEBUG_DIR` is the hook that did it.

- **The look** is flat, after cmux's: the terminal's background throughout, a
  bar of tabs along the top for the session's tmux windows with a button for
  another, and a line between two panes. A pane has no bar of its own, only
  three dots in its corner. Two looks were tried first and dropped: one after
  Blender's, each pane a rounded area on a dark ground, and a bar over every
  pane, which made tabs of things that are not tabs.
- **The gap between two panes, one over another, is not a row of cells.**
  Across, a pane is where its cells are. Down, it is under whatever is over
  it, with a few points and a line between. So how many rows the window
  holds depends on the layout, and tmux is told again when it changes: the
  tallest column of panes fits exactly, and a shorter one has room to spare
  under it.
- **No sidebar.** The list is behind a bar in the middle of the window's top
  that says which task the window is on. A click, or ⌘K, opens it to type
  into: the rows narrow to the ones the letters are found in, in order, and
  Enter goes to the first. A sidebar was tried first and was not liked.
- **In place of a prefix key**, the dots in a pane's corner split it, zoom
  it or close it, a tab's menu closes its window, and the edge between two
  panes drags, which is `resize-pane` on the pane before it.

Not there:

- No keys for any of that: control mode has no key bindings, and the window
  has none of its own yet.
- The look, the menu and the dragging were built without being seen: only
  the grid under them was checked.
- Modes tmux has no format for are not restored on arrival, the kitty
  keyboard protocol among them: a program that asked before the window
  attached is not asked again.
- Popups and menus are tmux's own drawing and do not exist here.

## Commands in the bar

Built 2026-12-11. Three of puffin's commands are buttons at the far end of
the window's top, beside refetch, and in the View menu with keys.

- **New task** (⌘N) is `puffin new`: a card to write the prompt in, a menu
  of the repositories `puffin repos` lists, and a box for `--bare`. The menu
  starts on the repository of the task the window is on. With none chosen
  puffin is run from `/` and falls back to its configured default, not to
  wherever the window was started. The window goes to the task once made.
- **Approve** (⇧⌘A) is `puffin approve` for the task the window is on, and
  is dim unless that is somebody else's pull request. The card says which
  one and takes what to say with it; nothing is sent before its button. A
  row's menu, in either list, has it too.
- **List** (⌘L) is `puffin list --detail`, in the terminal's place: a row in
  two lines, with its pull request, how long it has been as it is and who it
  is with. Along the top: all, mine or others, since when, a chip for every
  status word the rows have, and letters to narrow by. Whose and since are
  puffin's own flags; the chips and the letters work on what came back. A
  click goes to the row.

`puffin list --detail --json` is new for this: the rows as listed, with
`age` and `with`.

Checked through accessibility, with nobody at the window: each card and the
list open with the right things in them, the filters change the rows, and
approve is dim on a task of my own. Not checked: how any of it looks, that
the keys go to a card's text when it opens, Escape, and making a task or
approving for real.

## tmux as a server

tmux is already a server with clients. A GUI can be the client in two ways.

1. **An ordinary client in a pty.** The terminal view runs `tmux attach` and
   the sidebar drives it with `switch-client`. A day's work. The cost is that
   panes are tmux's: borders drawn in characters, no native divider drag, and
   scrollback and selection go through copy mode.
2. **Control mode (`tmux -C`).** tmux stops drawing and speaks a text protocol
   (`%output`, `%layout-change`, `%window-add`, `%session-changed`). The GUI
   draws each pane as its own terminal view, with native splits, scrollback and
   selection. This is how iTerm2's tmux integration works. More work: one view
   per pane, fed from `%output`, keys sent with `send-keys`, tmux's layout tree
   mirrored. It would also give the daemon push events in place of polling
   pane directories.

Do the first to find out whether the thing is worth having. The second is what
makes tmux invisible, and nothing from the first is thrown away.

## The terminal view

| | Wails + xterm.js | Swift + libghostty |
|---|---|---|
| Language | Go, HTML/CSS | Swift, a new codebase |
| Effort | Days | Weeks |
| Terminal quality | Good, not Ghostty's | Ghostty's |
| Platforms | macOS, Linux, Windows | macOS |

Go and libghostty:

- **libghostty-vt** (parser and terminal state) is a plain C library and binds
  from Go through cgo. It hands back a grid of cells; drawing, input and the
  pty are still ours, and Go has no strong toolkit to draw text with.
- **Full libghostty** (the GPU renderer) wants a native view from its host, an
  `NSView` with a Metal layer on macOS. From Go that is cgo plus Objective-C
  against an API that is not stable. Swift is the lower-effort way to this
  layer, with the Go daemon unchanged behind it.
- **In a webview**: libghostty-vt compiled to WebAssembly behind an
  xterm.js-compatible API would give Ghostty's emulation inside Wails, drawn by
  the browser's canvas.

Not checked: that Go bindings for libghostty-vt (`go-libghostty`) exist and are
current; that Coder's `ghostty-web` is the WebAssembly build described above;
that libghostty-vt reached 1.0 on 2026-11-06, which only secondary sources say.
The full embedding API was documented as not stabilised.

## cmux, tried and dropped

cmux is a macOS terminal built on libghostty, driven by a CLI and a unix
socket. The idea was a second backend: cmux in place of tmux, its sidebar in
place of `puffin pick`. A probe on 0.65.2 showed the CLI can do all of it:

| puffin needs | cmux 0.65.2 |
|---|---|
| A session with panes and an agent | `new-workspace --name --cwd --command --layout <json> --env` |
| A status word on the row | `set-status <key> <value> --color --icon --priority`, read back with `list-status` |
| To know which task a workspace is | `--env PUFFIN_TASK=…`, read back with `workspace env`; `description` comes back in `list-workspaces` |
| Order by rank, rename, close | `reorder-workspaces --order`, `rename-workspace`, `close-workspace` |
| Push instead of polling | `cmux events`, NDJSON: `workspace.created`, `renamed`, `reordered`, `notification.created` |

What would have shaped a backend:

- **Socket access.** By default only processes started inside a cmux terminal
  may connect. A daemon started elsewhere is refused unless cmux is put in
  password mode.
- **The status lane is cmux's.** `workspace status set` is an override that
  clears when cmux's own inference moves. Pills stay put.
- **cmux's own pull request pill** uses the workspace's first PR, not the
  bottom of the stack. It can be hidden, for the whole app only, with
  `sidebar.showPullRequests` in `~/.config/cmux/cmux.json`. `showBranchDirectory`,
  `showWorkspaceDescription`, `showNotificationMessage`, `showPorts` and
  `showLog` trim the rest of a row.
- **Custom sidebars** (beta) are JavaScript files in `~/.config/cmux/sidebars/`,
  interpreted at runtime. The bundled templates read title, PR, progress,
  agents and unread; none reads a status pill.

Dropped because the look is cmux's to decide, not because anything failed.

## Rex, tried and dropped

Rex is a terminal on libghostty with its own multiplexer: a server holding
sessions, windows (tabs) and blocks (panes), driven by a `rex` CLI and Lua.
Spiked on 2026-12-08 against 1.0.1 as a second backend in place of tmux.

| puffin needs | Rex 1.0.1 |
|---|---|
| A session with windows and panes | `rex new LABEL --cwd --env --window --json`, `rex window new`, `rex split -b BLOCK --split below --ratio 30 -c DIR` |
| To type into a pane and read it | `rex send` then `rex send-key enter`; `rex capture --trim` |
| To know which pane it is in | `REX_BLOCK`, as `TMUX_PANE` |
| A status on the row | OSC 7501 written to the pane's tty by any process: `state`, `app`, `title`, `msg`, `progress` |
| Order by rank | `session.move` with `before_session_id` |
| To switch the window | `client.perform` with `session.select` |
| The picker | A Lua action calling `rex.ui.pick`: title, subtitle, a word at the far end, an icon |
| Push instead of polling | `rex events --json` |

Unlike cmux, any process of the same user may connect to the socket.

What would have shaped a backend:

- **No options on a session.** Labels and env only, so Rex's ids would be
  stored in puffin's database.
- **Switching from outside needs Remote Control** turned on in the app's
  settings.
- **The sidebar is Rex's.** No plugin, theme or Lua call draws into it. A row's
  icon follows the status record's `app`; the text is the label and one
  message.
- **A server outlives the app that started it.** After an update the old
  server kept running from a deleted binary and could open no terminals until
  it was stopped. Its sessions did not come back under the new one.

Dropped because the sidebar is a list of tabs under session headings, one row
per tab, where puffin needs the session to be the row.
