// Package browser opens pages, going to the tab a page is already in rather
// than opening another.
package browser

import (
	"context"
	_ "embed"
	"log/slog"
	"os/exec"
	"strings"
	"time"
)

//go:embed show.applescript
var show string

// showLimit is how long Chrome is given to look through its tabs. The first
// time, macOS asks whether puffin may control it, and waits for the answer:
// the page opens afresh meanwhile.
const showLimit = 3 * time.Second

// Open shows a page: in the Chrome tab it is already in, or a new one.
func Open(ctx context.Context, url string) error {
	if shown(ctx, url) {
		return nil
	}
	return exec.CommandContext(ctx, "open", url).Run()
}

func shown(ctx context.Context, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, showLimit)
	defer cancel()
	out, err := exec.CommandContext(ctx, "osascript", "-e", show, url).CombinedOutput()
	if err != nil {
		slog.Warn("looking for an open tab failed", "err", err, "said", strings.TrimSpace(string(out)))
		return false
	}
	return strings.TrimSpace(string(out)) == "shown"
}
