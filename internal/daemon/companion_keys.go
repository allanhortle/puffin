package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"time"

	"github.com/allanhortle/puffin/internal/github"
	"github.com/allanhortle/puffin/internal/keys"
	"github.com/allanhortle/puffin/internal/store"
	"github.com/allanhortle/puffin/internal/task"
)

// The fixed keys: ones that act on wherever I am, or go somewhere that is
// always there. Each answers at once and does its work after, since
// Companion waits only a moment, and says what it did on tmux's status line,
// since a key has no other way to answer.
func (c *companion) fixedKeys(mux *http.ServeMux) {
	mux.HandleFunc("/snooze", c.act(c.snoozeHere))
	mux.HandleFunc("/approve", c.act(c.approveHere))
	mux.HandleFunc("/ticket", c.act(c.ticketHere))
	mux.HandleFunc("/sweep", func(w http.ResponseWriter, r *http.Request) {
		go c.sweep(r.URL.Query().Get("back"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/close", func(w http.ResponseWriter, r *http.Request) {
		c.act(func(ctx context.Context, t store.Task) (string, error) {
			return c.closeHere(t, r.URL.Query().Get("back"))
		})(w, r)
	})
	mux.HandleFunc("/new", c.newKey)
	mux.HandleFunc("/mute", func(w http.ResponseWriter, _ *http.Request) {
		go c.mute()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/hold", c.hold)
	mux.HandleFunc("/tap", func(w http.ResponseWriter, r *http.Request) {
		c.tapOrSay(r.URL.Query().Get("key"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/open", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("session")
		if name == "" {
			http.Error(w, "open needs ?session=NAME", http.StatusBadRequest)
			return
		}
		go c.report(func(ctx context.Context) (string, error) { return "", c.open(ctx, name) })
		w.WriteHeader(http.StatusNoContent)
	})
}

// holdLimit is the longest a key is held for: a release Companion never
// sends would otherwise leave it down, and every key typed after it a
// shortcut.
const holdLimit = 2 * time.Minute

// hold presses a modifier key on ?state=down and lets it go on ?state=up,
// for a Stream Deck key held to talk: ?key=right_cmd while Handy listens for
// right Command. Companion sends the one on the button's press and the other
// on its release. With ?tap=enter as well, a press too short to be talking
// taps that instead.
func (c *companion) hold(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name, tap, down := q.Get("key"), q.Get("tap"), q.Get("state") == "down"
	switch {
	case tap == "":
		c.holdOrSay(name, down)
	case down:
		c.talk.press(name)
	default:
		c.talk.release(name, tap)
	}
	w.WriteHeader(http.StatusNoContent) // a failure here would mark the connection
}

// holdOrSay is holdKey for a button, which is told of a failure on the
// status line.
func (c *companion) holdOrSay(name string, down bool) {
	if err := c.holdKey(name, down); err != nil {
		slog.Warn("companion: holding a key failed", "key", name, "err", err)
		go c.report(func(context.Context) (string, error) { return "", err })
	}
}

// tapOrSay is keys.Tap for a button, likewise.
func (c *companion) tapOrSay(name string) {
	if err := keys.Tap(name); err != nil {
		slog.Warn("companion: tapping a key failed", "key", name, "err", err)
		go c.report(func(context.Context) (string, error) { return "", err })
	}
}

func (c *companion) holdKey(name string, down bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := c.held[name]; t != nil {
		t.Stop()
		delete(c.held, name)
	}
	if err := keys.Press(name, down); err != nil {
		return err
	}
	if down {
		c.held[name] = time.AfterFunc(holdLimit, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			delete(c.held, name)
			_ = keys.Press(name, false)
			slog.Warn("companion: let go of a key held too long", "key", name)
		})
	}
	return nil
}

// letGo lets go of every key still held, as the daemon stops.
func (c *companion) letGo() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for name, t := range c.held {
		t.Stop()
		_ = keys.Press(name, false)
		delete(c.held, name)
	}
}

// act runs what a fixed key does on the task I am in.
func (c *companion) act(do func(context.Context, store.Task) (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		go c.report(func(ctx context.Context) (string, error) {
			t, err := c.here(ctx)
			if err != nil {
				return "", err
			}
			return do(ctx, t)
		})
		w.WriteHeader(http.StatusNoContent)
	}
}

// report does what a key asked and shows how it went where I am.
func (c *companion) report(do func(context.Context) (string, error)) {
	ctx, cancel := context.WithTimeout(c.ctx, time.Minute)
	defer cancel()
	said, err := do(ctx)
	c.refresh()
	if err != nil {
		slog.Warn("companion: a key failed", "err", err)
		said = "puffin: " + err.Error()
	}
	if said == "" {
		return
	}
	if client, _, err := c.tmux.Focused(ctx); err == nil {
		_ = c.tmux.Notify(ctx, client, said)
	}
}

// here is the task of the session I am in.
func (c *companion) here(ctx context.Context) (store.Task, error) {
	_, session, err := c.tmux.Focused(ctx)
	if err != nil {
		return store.Task{}, err
	}
	all, err := c.tasks.Tasks(ctx)
	if err != nil {
		return store.Task{}, err
	}
	for _, t := range all {
		if t.Slug == session && t.State == store.TaskOpen {
			return t, nil
		}
	}
	return store.Task{}, fmt.Errorf("%s is not a task", session)
}

// snoozeHere snoozes the task I am in, or wakes it if it is asleep.
func (c *companion) snoozeHere(ctx context.Context, t store.Task) (string, error) {
	wake := task.Snoozed(t)
	if _, err := c.tasks.Snooze(ctx, t.Slug, wake); err != nil {
		return "", err
	}
	if wake {
		return "woke " + t.Slug, nil
	}
	return "snoozed " + t.Slug, nil
}

// openBox runs `puffin new --dictate` in a popup where I am, so the task is
// for the repository I am standing in, and returns once it has gone.
func (c *companion) openBox() {
	client, session, err := c.tmux.Focused(c.ctx)
	if err == nil {
		c.focus(c.ctx) // the typing goes to the terminal
		var self string
		if self, err = os.Executable(); err == nil {
			err = c.tmux.Popup(c.ctx, client, session, self, "new", "--dictate")
		}
	}
	if c.ctx.Err() != nil {
		return // the daemon stopped under it, and the popup is tmux's
	}
	c.report(func(context.Context) (string, error) { return "", err })
}

// closeAsk is a task the close key has been pressed on once.
type closeAsk struct {
	slug string
	at   time.Time
}

// closeWait is how long the close key waits for its second press.
const closeWait = 5 * time.Second

// on says whether it is this task, and still waiting.
func (a closeAsk) on(slug string, now time.Time) bool {
	return a.slug == slug && now.Sub(a.at) < closeWait
}

// confirmClose is a press of the close key on a task: the first asks, and a
// second on the same task before it lapses says yes.
func (c *companion) confirmClose(slug string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing.on(slug, now) {
		c.closing = closeAsk{}
		return true
	}
	c.closing = closeAsk{slug, now}
	return false
}

// closeHere closes the task I am in, as `puffin close` does, on the second
// press: its worktrees and its session go, and a key is easily knocked.
// Uncommitted work still stops it. The key is an hourglass while it goes, and
// once it has, the deck is taken back.
func (c *companion) closeHere(t store.Task, back string) (string, error) {
	c.mu.Lock()
	busy := c.loading[closingKey]
	c.mu.Unlock()
	if busy {
		return "", nil
	}
	if !c.confirmClose(t.Slug, time.Now()) {
		return "press close again to close " + t.Slug, nil
	}
	done, ok := c.begin(closingKey)
	if !ok {
		return "", nil
	}
	defer done()
	// Longer than a key is otherwise given: a worktree has to go.
	ctx, cancel := context.WithTimeout(c.ctx, sweepLimit)
	defer cancel()
	if err := c.tasks.Close(ctx, t.Slug, false); err != nil {
		return "", err
	}
	c.goBack(ctx, back)
	return "closed " + t.Slug, nil
}

// begin says a key is at work, until done is called, unless it already is.
func (c *companion) begin(key string) (done func(), ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loading[key] {
		return nil, false
	}
	c.loading[key] = true
	c.refresh()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.loading, key)
	}, true
}

var buttonAt = regexp.MustCompile(`^\d+/\d+/\d+$`)

// goBack takes the deck back to where the fixed keys were gone to from, by
// pressing the button that does: puffin has no part in which of Companion's
// pages the deck is on. back is that button's page/row/column, or empty for a
// key that leaves the deck where it is.
func (c *companion) goBack(ctx context.Context, back string) {
	if back == "" {
		return
	}
	err := fmt.Errorf("back=%s is not page/row/column", back)
	if buttonAt.MatchString(back) {
		err = c.post(ctx, "/api/location/"+back+"/press", nil)
	}
	if err != nil {
		slog.Warn("companion: going back failed", "err", err)
	}
}

// The fixed keys' names among what is being got on with.
const (
	sweeping   = "sweep"
	closingKey = "close"
)

// sweepLimit is as long as a sweep is given: it takes away a worktree for
// each task it closes, which is slower than anything else a key does.
const sweepLimit = 10 * time.Minute

// sweep closes every finished task, as `puffin sweep` does. A press while
// one is under way does nothing. The key is all it says it with: an hourglass
// while it runs, then the broom again as the deck is taken back. Only a failure
// goes to the status line, and leaves the deck where it is.
func (c *companion) sweep(back string) {
	done, ok := c.begin(sweeping)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, sweepLimit)
	defer cancel()
	_, err := c.tasks.Sweep(ctx)
	done()
	if err == nil {
		c.goBack(ctx, back)
	}
	c.report(func(context.Context) (string, error) { return "", err })
}

// ticketHere opens the ticket the task I am in is for, in Linear's own app
// where there is one and the browser where there is not.
func (c *companion) ticketHere(ctx context.Context, t store.Task) (string, error) {
	id := c.tickets.Of(t)
	if id == "" {
		return "", fmt.Errorf("%s names no ticket", task.Name(t))
	}
	at := "/issue/" + id
	if w := c.d.opts.Config.Linear.Workspace; w != "" {
		at = "/" + w + at
	}
	if exec.CommandContext(ctx, "open", "linear:/"+at).Run() == nil {
		return "", nil
	}
	return "", exec.CommandContext(ctx, "open", "https://linear.app"+at).Run()
}

// approveHere approves the pull request the task I am in is reviewing, as
// `puffin approve` does, with any notes waiting in my pending review. Only
// somebody else's: my own is not mine to approve.
func (c *companion) approveHere(ctx context.Context, t store.Task) (string, error) {
	sum := task.Summarise(t)
	if sum.Number == 0 {
		return "", fmt.Errorf("%s has no pull request", t.Slug)
	}
	if sum.Author == "" {
		return "", fmt.Errorf("#%d is yours: there is nothing to approve", sum.Number)
	}
	// Said before it is so, as `puffin approve` does: the list stops asking
	// for the review now.
	if err := c.d.store.MarkReviewed(ctx, time.Now(), sum.Repo, sum.Number); err == nil {
		_ = c.tasks.SyncStatus(ctx)
	}
	done, err := github.New().Approve(ctx, sum.Repo, sum.Number, "")
	if err != nil {
		_, _ = c.d.poller.Refresh(ctx, true) // it was not so; GitHub says what is
		return "", err
	}
	c.d.poller.Nudge()
	said := fmt.Sprintf("approved %s#%d", sum.Repo, sum.Number)
	if done.Notes > 0 {
		said += fmt.Sprintf(" with %d pending notes", done.Notes)
	}
	// On to whatever is at the top of the list now, as the next thing.
	if next, err := c.goNext(ctx, sum.Repo, sum.Number); err != nil {
		said += "; " + err.Error()
	} else if next != "" {
		said += ", on to " + next
	}
	return said, nil
}

// goNext goes to the top of the list, past the pull request just dealt with,
// as choosing it in the picker would, and says what that was.
func (c *companion) goNext(ctx context.Context, repo string, number int) (string, error) {
	all, err := c.tasks.Tasks(ctx)
	if err != nil {
		return "", err
	}
	asked, err := c.d.poller.reviews(ctx)
	if err != nil {
		return "", err
	}
	next, ok := task.Next(task.List(all, asked.PRs), repo, number)
	switch {
	case !ok:
		return "", nil
	case next.Review != nil:
		go c.startReview(*next.Review)
		return fmt.Sprintf("review %s#%d", next.Review.Repo, next.Review.Number), nil
	}
	if _, err := c.tasks.Ensure(ctx, next.Task.Slug); err != nil {
		return "", err
	}
	if err := c.tmux.Switch(ctx, next.Task.Slug); err != nil {
		return "", err
	}
	c.focus(ctx)
	return next.Task.Slug, nil
}

// open goes to a session by name: a task's, brought back if it has gone, or
// any other, made in my home directory if there is none.
func (c *companion) open(ctx context.Context, name string) error {
	if _, err := c.tasks.Ensure(ctx, name); err != nil {
		if !errors.Is(err, store.ErrNoTask) {
			return err
		}
		if !c.tmux.HasSession(ctx, name) {
			home, _ := os.UserHomeDir()
			if _, err := c.tmux.NewSession(ctx, name, name, home); err != nil {
				return err
			}
		}
	}
	if err := c.tmux.Switch(ctx, name); err != nil {
		return err
	}
	c.focus(ctx)
	return nil
}

// fixedBoard is the fixed keys as the board carries them, under their own
// names rather than a row and column, since they are wherever I put them:
// $.snooze, $.approve, $.mic, $.settings, $.enter, $.sweep, $.new, $.close, $.mute, $.ticket, and $.controls and
// $.back for going to a Companion page of my own and back. Each says what pressing it would do in the session
// I am in. They are white, and grey when a press would do nothing.
func (c *companion) fixedBoard(ctx context.Context, all, open []store.Task) map[string]Key {
	var here *store.Task
	if _, session, err := c.tmux.Focused(ctx); err == nil {
		for i := range open {
			if open[i].Slug == session {
				here = &open[i]
			}
		}
	}
	// White, since colour on the deck is for a task's status; grey when a
	// press would do nothing.
	fixed := func(name, icon string, active bool) Key {
		colour := "#ffffff"
		if !active {
			colour = fixedDisabled
		}
		return Key{Kind: "fixed", Name: name, Word: name, Active: active, Colour: colour,
			Icon: c.icons.of(icon, colour), IconWhite: c.icons.of(icon, "")}
	}

	snooze := fixed("snooze", "key-snooze", here != nil && here.Routine == nil)
	if here != nil && task.Snoozed(*here) {
		snooze = fixed("wake", "key-wake", true)
	}
	approve := fixed("approve", "key-approve", false)
	if here != nil {
		if sum := task.Summarise(*here); sum.Number != 0 && sum.Author != "" {
			approve = fixed("approve", "key-approve", true)
			approve.Name = fmt.Sprintf("approve #%d", sum.Number)
			approve.Author = sum.Author
		}
	}
	ticket := fixed("ticket", "key-ticket", false)
	if here != nil {
		if id := c.tickets.Of(*here); id != "" {
			ticket = fixed("ticket", "key-ticket", true)
			ticket.Name = id
		}
	}
	// The microphone is held for as long as I talk, and is the same
	// wherever I am. Its icon_on is for the button while it is held.
	mic := fixed("mic", "key-mic", true)
	mic.IconOn = c.icons.of("key-mic-on", mic.Colour)
	// A settings cog, for whatever key goes to a session of my own.
	settings := fixed("settings", "key-settings", true)
	enter := fixed("enter", "key-enter", true)

	done := 0
	for _, t := range all {
		if t.State == store.TaskDone {
			done++
		}
	}
	sweep := fixed("sweep", "key-sweep", done > 0)
	if done > 0 {
		sweep.Name = fmt.Sprintf("sweep %d", done)
	}
	c.mu.Lock()
	busy, closing, asked, call := c.loading[sweeping], c.loading[closingKey], c.closing, c.call
	c.mu.Unlock()
	shut := fixed("close", "key-close", here != nil)
	if here != nil && asked.on(here.Slug, time.Now()) {
		// Red, the one time a fixed key is: the next press does it.
		shut.Name, shut.Word, shut.Colour = "close?", "close?", keyColours["red"]
		shut.Icon = c.icons.of("key-close", shut.Colour)
	}
	if closing {
		shut = fixed("closing", loadingFrame(), true)
	}
	if busy {
		sweep = fixed("sweeping", loadingFrame(), true)
	}
	// The new key says what it is doing, and then what a tap would do.
	fresh := fixed("new", "key-new", true)
	switch does := c.dictation.shows(); does {
	case "listening":
		fresh = fixed(does, "key-mic-on", true)
	case "typing", "making":
		fresh = fixed(does, loadingFrame(), true)
	case "start":
		fresh = fixed(does, "key-start", true)
		fresh.Colour = keyColours["green"]
		fresh.Icon = c.icons.of("key-start", fresh.Colour)
	}
	return map[string]Key{"mute": c.muteKey(call, fixed), "snooze": snooze, "approve": approve, "ticket": ticket, "mic": mic, "settings": settings, "enter": enter,
		"sweep": sweep, "new": fresh, "close": shut, "controls": fixed("controls", "key-controls", true), "back": fixed("back", "key-page-back", true)}
}

// fixedDisabled is a fixed key's grey, light enough to see on a dark key.
const fixedDisabled = "#6a6a6a"
