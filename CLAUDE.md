# Puffin

## When a change is finished

Put it where it runs, without being asked. A change is not finished until the
running thing has it.

- **Go** (`cmd/`, `internal/`): install it and restart the daemon.

  ```sh
  go build -o ~/.local/bin/puffin ./cmd/puffin && puffin restart
  ```

- **The window** (`gui/`): rebuild the app and restart it. Quitting it leaves
  the tmux sessions and their agents running.

  ```sh
  gui/build-app.sh && { pkill -x Puffin; sleep 1; open gui/Puffin.app --args --control; }
  ```

A change to both does both, Go first: the window runs the installed `puffin`.
