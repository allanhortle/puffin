package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/allanhortle/puffin/internal/config"
	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
	"github.com/allanhortle/puffin/internal/task"
	"github.com/allanhortle/puffin/internal/tmux"
)

// How often the board is brought up to date, and how often it is sent again
// whether or not it changed, for a Companion that has restarted and forgotten
// it. A press brings it up to date at once besides.
const (
	companionInterval = time.Second
	companionResend   = 30 * time.Second
)

// companion keeps a Stream Deck under Bitfocus Companion showing the open
// tasks, the ones waiting on me first, and goes to a task when its key is
// pressed. puffin draws nothing itself: it puts the board, as JSON keyed by
// "row/column", into one custom variable, and each button's layers read
// what they show out of it with jsonpath.
type companion struct {
	cfg   config.Companion
	d     *daemon
	tasks *task.Manager
	icons *iconSet
	tmux  tmux.Client
	http  *http.Client
	ctx   context.Context // the daemon's, which a review started by a press outlives the press under

	mu    sync.Mutex
	shown map[string]task.Entry  // key -> what it shows, so a press goes where it says
	held  map[string]*time.Timer // modifier keys held down, each let go when it runs out
	kick  chan struct{}          // a press asking for the board now
	sent  []byte                 // the board as Companion was last sent it
	at    time.Time              // when it was last sent

	masterCopied string // the master as it was when last copied
	masterErr    string // the last thing that stopped a copy, said once
}

// Key is one key of the board, as a button's expressions read it.
type Key struct {
	Kind    string `json:"kind"`    // task, review (asked of me, no task yet), fixed, or empty
	Active  bool   `json:"active"`  // a fixed key: whether pressing it would do anything where I am
	Focused bool   `json:"focused"` // a task's key: it is the session I am in

	iconName  string // which icon it shows: its status's, or its agent's
	Name      string `json:"name"`       // the task's name, its ticket left off
	Slug      string `json:"slug"`       // the task's name in full
	Letter    string `json:"letter"`     // its status as a tab shows it
	Icon      string `json:"icon"`       // its status as a picture in its colour, green on the session I am in, its agent's while it works or asks, for an image layer: a PNG data URL
	IconWhite string `json:"icon_white"` // the same in white, for one on its colour
	IconOn    string `json:"icon_on"`    // a fixed key's icon while it is held, where it has one
	Word      string `json:"word"`       // its status in words
	Status    string `json:"status"`     // the word, then threads and stack: draft •1+5
	Numbers   string `json:"numbers"`    // threads and stack alone: •1+5
	Agent     string `json:"agent"`      // working, waiting, done, or empty
	Mark      string `json:"mark"`       // the agent as a sign: ~ ? •
	Colour    string `json:"colour"`     // the status's colour, as #rrggbb
	Author    string `json:"author"`     // whose pull request, when it is somebody else's
	Threads   int    `json:"threads"`    // open threads on the pull request
	Stack     int    `json:"stack"`      // pull requests in its stack, 0 for one alone
}

func newCompanion(d *daemon, tm tmux.Client) *companion {
	return &companion{cfg: d.opts.Config.Companion, d: d, tasks: d.tasks, tmux: tm, icons: newIconSet(d.opts.Config.Companion.Icons),
		http: &http.Client{Timeout: 3 * time.Second}, shown: map[string]task.Entry{}, held: map[string]*time.Timer{}, kick: make(chan struct{}, 1)}
}

// run keeps the board up to date until ctx ends, and listens for presses
// alongside.
func (c *companion) run(ctx context.Context) {
	c.ctx = ctx
	defer c.letGo()
	if c.cfg.Listen != "" {
		go c.listen(ctx)
	}
	tick := time.NewTicker(companionInterval)
	defer tick.Stop()
	for {
		c.update(ctx)
		c.propagate(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-c.kick:
		}
	}
}

// refresh has the board brought up to date now, for a press whose effect
// should show without waiting for the next tick.
func (c *companion) refresh() {
	select {
	case c.kick <- struct{}{}:
	default: // one is already coming
	}
}

func (c *companion) update(ctx context.Context) {
	all, err := c.tasks.Tasks(ctx)
	if err != nil {
		return
	}
	var open []store.Task
	for _, t := range all {
		if t.State == store.TaskOpen {
			open = append(open, t)
		}
	}
	asked, err := c.d.poller.reviews(ctx)
	if err != nil {
		return
	}
	// The picker's list, finished tasks and all: the deck is another way of
	// showing it, not a list of its own.
	list := task.List(all, asked.PRs)

	_, here, _ := c.tmux.Focused(ctx)
	board := map[string]Key{}
	shown := map[string]task.Entry{}
	for i, key := range c.cfg.Keys {
		k := Key{Colour: "#000000"}
		if i < len(list) {
			shown[key] = list[i]
			if list[i].Task != nil {
				k = c.keyOf(*list[i].Task)
				// The session I am in has its icon in green, ready's colour,
				// so the key says where I am without the master having to
				// ask. Its icon tells it from a ready key.
				if list[i].Task.Slug == here {
					k.Focused, k.Icon = true, c.icons.of(k.iconName, focusColour)
				}
			} else {
				k = c.reviewKey(*list[i].Review)
			}
		}
		board[key] = k
	}
	for name, k := range c.fixedBoard(ctx, open) {
		board[name] = k
	}
	body, _ := json.Marshal(board)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.shown = shown
	if bytes.Equal(body, c.sent) && time.Since(c.at) < companionResend {
		return
	}
	if err := c.send(ctx, body); err != nil {
		if ctx.Err() == nil {
			slog.Warn("companion: sending the board failed", "err", err)
		}
		return
	}
	c.sent, c.at = body, time.Now()
}

func (c *companion) send(ctx context.Context, body []byte) error {
	url := strings.TrimRight(c.cfg.URL, "/") + "/api/custom-variable/" + c.variable() + "/value"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("companion answered %s for custom variable %q: is it made?", res.Status, c.variable())
	}
	return nil
}

func (c *companion) variable() string {
	if c.cfg.Variable != "" {
		return c.cfg.Variable
	}
	return "puffin"
}

// keyOf is a task as its key reads it.
func (c *companion) keyOf(t store.Task) Key {
	s := task.Summarise(t)
	status := s.Word
	if n := s.Numbers(); n != "" {
		status += " " + n
	}
	colour, ok := keyColours[s.Colour]
	if !ok {
		colour = keyColours["colour242"]
	}
	k := Key{Kind: "task", Author: s.Author, Name: keyName(t.Slug), Slug: t.Slug, Letter: pr.LetterOf(s.Word), Word: s.Word, Status: status, Numbers: s.Numbers(),
		Agent: t.Agent, Mark: agentMarks[t.Agent], Colour: colour, Threads: s.Unresolved}
	// An agent at work, or stopped to ask me something, is what the key
	// shows: the pull request's state only matters once it has stopped.
	k.iconName = s.Word
	if icon, ok := agentIcons[t.Agent]; ok {
		k.iconName = icon
	}
	k.Icon, k.IconWhite = c.icons.of(k.iconName, colour), c.icons.of(k.iconName, "")
	if s.More > 0 {
		k.Stack = s.More + 1
	}
	return k
}

// reviewKey is a pull request asking for my review that has no task yet, as
// the picker's review rows show it.
func (c *companion) reviewKey(p pr.PR) Key {
	return Key{Kind: "review", Name: p.Title, Letter: pr.LetterOf("review"), Icon: c.icons.of("review", keyColours["red"]), IconWhite: c.icons.of("review", ""), Word: "review", Status: "review",
		Author: p.Author, Colour: keyColours["red"]}
}

// agentIcons is the icon a key shows in place of its status's while its
// agent is at work or asking me something.
var agentIcons = map[string]string{task.AgentWorking: "agent-working", task.AgentWaiting: "agent-waiting"}

var agentMarks = map[string]string{task.AgentWorking: "~", task.AgentWaiting: "?", task.AgentDone: "•"}

// focusColour is the icon of the session I am in.
const focusColour = "#3ee05a" // ready's green

// The colours of the list's words, bright, for icons on a dark key. Grey is
// for what is not moving, and stays quiet.
var keyColours = map[string]string{
	"red": "#ff4444", "green": "#3ee05a", "yellow": "#ffd21f", "blue": "#3d9cff",
	"magenta": "#d96bff", "cyan": "#22e0e0", "white": "#e8e8e8", "colour242": "#7a7a7a",
}

// keyName is as much of a task's name as fits a key: its words, without a
// ticket at either end. prod-7860-firestore-leaks, review-10115-windows-app
// and track-rollout-success-p-prod-478 carry what says least about which
// task it is; install-typescript-7-1-rc keeps its version.
func keyName(slug string) string {
	words := strings.Split(slug, "-")
	// A ticket is a number with at most two short words naming its kind.
	short := func(w string) bool { return len(w) <= 6 && !isNumber(w) }
	for k := 0; k < min(3, len(words)-1); k++ {
		if !isNumber(words[k]) {
			if !short(words[k]) {
				break
			}
			continue
		}
		words = words[k+1:]
		break
	}
	if n := len(words); n > 1 && isNumber(words[n-1]) {
		cut := n - 1
		for cut > 0 && n-1-cut < 2 && len(words[cut-1]) <= 4 && !isNumber(words[cut-1]) {
			cut--
		}
		if cut > 0 {
			words = words[:cut]
		}
	}
	return strings.Join(words, " ")
}

func isNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (c *companion) startReview(p pr.PR) {
	t, err := c.tasks.Review(c.ctx, p.Repo, p.Number, false, "")
	if err != nil {
		slog.Error("companion: starting a review failed", "pr", fmt.Sprintf("%s#%d", p.Repo, p.Number), "err", err)
		return
	}
	if err := c.tmux.Switch(c.ctx, t.Slug); err != nil {
		slog.Error("companion: going to a review failed", "task", t.Slug, "err", err)
		return
	}
	c.focus(c.ctx)
}

// focus brings the terminal to the front, where the task now is.
func (c *companion) focus(ctx context.Context) {
	if c.cfg.Focus != "" {
		_ = exec.CommandContext(ctx, "open", "-a", c.cfg.Focus).Run()
	}
}

// listen answers a key's press: GET or POST /press?row=R&column=C goes to
// the task that key shows, as choosing it in the picker would. A key showing
// none does nothing.
func (c *companion) listen(ctx context.Context) {
	mux := http.NewServeMux()
	mux.HandleFunc("/press", func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("row") + "/" + r.URL.Query().Get("column")
		c.mu.Lock()
		e := c.shown[key]
		c.mu.Unlock()
		// A review with no task yet is started as the picker starts it: a
		// worktree and an agent, which take longer than Companion waits for
		// an answer, so the answer does not wait for them.
		if e.Review != nil {
			go c.startReview(*e.Review)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// A key with no task is pressed for nothing. An error would mark
		// Companion's connection as failing, and every key on it with it.
		if e.Task == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		slug := e.Task.Slug
		began := time.Now()
		// As the picker does: going to a task brings its session back if it
		// has gone, and is my turn at it, which reads a routine's news.
		if _, err := c.tasks.Ensure(r.Context(), slug); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		ensured := time.Since(began)
		if err := c.tmux.Switch(r.Context(), slug); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		switched := time.Since(began)
		c.refresh()
		c.focus(r.Context())
		w.WriteHeader(http.StatusNoContent)
		slog.Info("companion: pressed", "key", key, "task", slug, "ensure", ensured.Round(time.Millisecond),
			"switch", switched.Round(time.Millisecond), "all", time.Since(began).Round(time.Millisecond))
	})
	c.fixedKeys(mux)
	ln, err := net.Listen("tcp", c.cfg.Listen)
	if err != nil {
		slog.Error("companion: cannot listen for presses", "addr", c.cfg.Listen, "err", err)
		return
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("companion: listening for presses stopped", "err", err)
	}
}
