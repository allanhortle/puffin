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

	"github.com/allanhortle/puffin/internal/browser"
	"github.com/allanhortle/puffin/internal/config"
	"github.com/allanhortle/puffin/internal/front"
	"github.com/allanhortle/puffin/internal/meet"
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
	page  int                    // which page of the list the keys show, from 0
	pages int                    // how many there are
	pager string                 // the key that turns the page, or empty while one page holds the list
	held  map[string]*time.Timer // modifier keys held down, each let go when it runs out
	kick  chan struct{}          // a press asking for the board now
	// The reviews being got ready for a press, by repo#number: a worktree
	// and an agent take a few seconds, and the key shows an hourglass
	// meanwhile, as the picker shows a spinner.
	loading   map[string]bool
	dictation *dictation // the new key's
	talk      *talk      // the microphone's
	tickets   task.Tickets
	call      meet.Mic  // my microphone in the Meet call in front
	closing   closeAsk  // the close key's first press, waiting on its second
	sent      []byte    // the board as Companion was last sent it
	at        time.Time // when it was last sent

	masterCopied string // the master as it was when last copied
	masterErr    string // the last thing that stopped a copy, said once
}

// Key is one key of the board, as a button's expressions read it.
type Key struct {
	Kind    string `json:"kind"`    // task, review (asked of me, no task yet), page (turns the page), fixed, or empty
	Active  bool   `json:"active"`  // a fixed key: whether pressing it would do anything where I am
	Focused bool   `json:"focused"` // a task's key: it is the session I am in

	iconName  string // which icon it shows: its status's, or its agent's
	Name      string `json:"name"`       // the task's name, its ticket left off
	Slug      string `json:"slug"`       // the task's name in full
	Letter    string `json:"letter"`     // its status as a tab shows it
	Icon      string `json:"icon"`       // its status as a picture in its colour, its agent's while it works or asks, for an image layer: a PNG data URL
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
	c := &companion{ctx: d.ctx, cfg: d.opts.Config.Companion, d: d, tasks: d.tasks, tmux: tm, icons: newIconSet(d.opts.Config.Companion.Icons),
		http: &http.Client{Timeout: 3 * time.Second}, shown: map[string]task.Entry{}, held: map[string]*time.Timer{}, kick: make(chan struct{}, 1), loading: map[string]bool{}}
	c.dictation = c.newDictation()
	c.tickets = task.NewTickets(d.opts.Config.Linear.Teams)
	c.talk = &talk{hold: c.holdOrSay, tap: c.tapOrSay}
	return c
}

// run keeps the board up to date until ctx ends, and listens for presses
// alongside.
func (c *companion) run(ctx context.Context) {
	defer c.letGo()
	if c.cfg.Listen != "" {
		go c.listen(ctx)
		go c.watchCall(ctx)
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
	// A list longer than the keys is shown a page at a time, and the last
	// key turns the page.
	keys, pager := c.cfg.Keys, ""
	page, pages := c.turned(len(list))
	if pages > 1 {
		pager = keys[len(keys)-1]
		keys = keys[:len(keys)-1]
		list = list[page*len(keys):]
		board[pager] = c.pageKey(page, pages)
	}
	for i, key := range keys {
		k := Key{Colour: "#000000"}
		if i < len(list) {
			shown[key] = list[i]
			if list[i].Task != nil {
				k = c.keyOf(*list[i].Task)
				// How the session I am in stands out is the master's to say.
				k.Focused = list[i].Task.Slug == here
			} else {
				k = c.reviewKey(*list[i].Review)
				if c.isLoading(*list[i].Review) {
					frame := loadingFrame()
					k.Word, k.Icon, k.IconWhite = "loading", c.icons.of(frame, k.Colour), c.icons.of(frame, "")
				}
			}
		}
		board[key] = k
	}
	for name, k := range c.fixedBoard(ctx, all, open) {
		board[name] = k
	}
	body, _ := json.Marshal(board)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.shown, c.pager = shown, pager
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

// pageCount is how many pages a list of n takes on so many keys: one if it
// fits, and otherwise as many as it needs with a key of each given to turning
// the page.
func pageCount(n, keys int) int {
	if n <= keys || keys < 2 {
		return 1
	}
	return (n + keys - 2) / (keys - 1)
}

// turned is the page the keys are on for a list of n, and how many there
// are. A list that has shrunk past the page takes it back to the last.
func (c *companion) turned(n int) (page, pages int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pages = pageCount(n, len(c.cfg.Keys))
	c.page = min(c.page, c.pages-1)
	return c.page, c.pages
}

// turn goes to the next page, or from the last to the first, if key is the
// one that turns it, and says whether it was.
func (c *companion) turn(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pager == "" || key != c.pager {
		return false
	}
	c.page = (c.page + 1) % max(1, c.pages)
	return true
}

// pageKey is the key that turns the page: a controller's start button, or
// on the last page its back button, with the page it is on. Its word says
// where a press goes, next or first.
func (c *companion) pageKey(page, pages int) Key {
	icon, word := "key-page", "next"
	if page == pages-1 {
		icon, word = "key-page-back", "first"
	}
	return Key{Kind: "page", Name: fmt.Sprintf("%d/%d", page+1, pages), Word: word, Active: true, Colour: "#ffffff",
		Icon: c.icons.of(icon, "#ffffff"), IconWhite: c.icons.of(icon, "")}
}

func (c *companion) send(ctx context.Context, body []byte) error {
	if err := c.post(ctx, "/api/custom-variable/"+c.variable()+"/value", body); err != nil {
		return fmt.Errorf("custom variable %q, is it made? %w", c.variable(), err)
	}
	return nil
}

// post makes one call of Companion's HTTP API.
func (c *companion) post(ctx context.Context, path string, body []byte) error {
	url := strings.TrimRight(c.cfg.URL, "/") + path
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
		return fmt.Errorf("companion answered %s", res.Status)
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
	k := Key{Kind: "task", Author: s.Author, Name: taskName(t), Slug: t.Slug, Letter: pr.LetterOf(s.Word), Word: s.Word, Status: status, Numbers: s.Numbers(),
		Agent: t.Agent, Mark: agentMarks[t.Agent], Colour: colour, Threads: s.Unresolved}
	k.iconName = task.IconOf(t)
	k.Icon, k.IconWhite = c.icons.of(k.iconName, colour), c.icons.of(k.iconName, "")
	if s.More > 0 {
		k.Stack = s.More + 1
	}
	return k
}

// reviewKey is a pull request asking for my review that has no task yet, as
// the picker's review rows show it, but by its branch: a title is a sentence,
// and a key has room for its first few words.
func (c *companion) reviewKey(p pr.PR) Key {
	return Key{Kind: "review", Name: branchName(p), Letter: pr.LetterOf("review"), Icon: c.icons.of("review", keyColours["red"]), IconWhite: c.icons.of("review", ""), Word: "review", Status: "review",
		Author: p.Author, Colour: keyColours["red"]}
}

var agentMarks = map[string]string{task.AgentWorking: "~", task.AgentWaiting: "?", task.AgentDone: "•"}

// The colours of the list's words, bright, for icons on a dark key. Grey is
// for what is not moving, and stays quiet.
var keyColours = map[string]string{
	"red": "#ff4444", "green": "#3ee05a", "yellow": "#ffd21f", "blue": "#3d9cff",
	"magenta": "#d96bff", "cyan": "#22e0e0", "white": "#e8e8e8", "colour242": "#7a7a7a",
}

// branchName is a pull request's branch as words, without the folders it is
// in, such as a date or whose it is, and without its ticket.
func branchName(p pr.PR) string {
	branch := p.Head[strings.LastIndexAny(p.Head, "/:")+1:]
	if name := keyName(task.SlugifyName(branch)); name != "" {
		return name
	}
	return p.Title
}

// taskName is a task's label as words, or without one what fits of its slug.
func taskName(t store.Task) string {
	if t.Label != "" {
		return strings.ReplaceAll(t.Label, "-", " ")
	}
	return keyName(t.Slug)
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

// loadingFrame is the hourglass as it is now: the sand runs, a frame a tick.
func loadingFrame() string { return fmt.Sprintf("loading-%d", time.Now().Unix()%3+1) }

func (c *companion) isLoading(p pr.PR) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loading[fmt.Sprintf("%s#%d", p.Repo, p.Number)]
}

func (c *companion) startReview(p pr.PR) {
	key := fmt.Sprintf("%s#%d", p.Repo, p.Number)
	c.mu.Lock()
	c.loading[key] = true
	c.mu.Unlock()
	c.refresh()
	defer func() {
		c.mu.Lock()
		delete(c.loading, key)
		c.mu.Unlock()
		c.refresh()
	}()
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

// looking says whether the app in front is the terminal, so that being in a
// session is also seeing it. Not knowing counts as so.
func (c *companion) looking(app string) bool {
	return c.cfg.Focus == "" || app == "" || strings.EqualFold(app, c.cfg.Focus)
}

// focus brings the terminal to the front, where the task now is.
func (c *companion) focus(ctx context.Context) {
	if c.cfg.Focus != "" {
		_ = exec.CommandContext(ctx, "open", "-a", c.cfg.Focus).Run()
	}
}

// notFromPages refuses what a web page asked for. Any page open in a browser
// here can send a request to this machine, and a key can close a task or
// press Enter. A browser says where a request came from, in headers a page
// cannot take off; Companion and curl send none. An address typed in by hand
// comes from nowhere, and is let through.
func notFromPages(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site, origin := r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Origin")
		if (site != "" && site != "none") || origin != "" {
			slog.Warn("companion: refused a press from a web page", "path", r.URL.Path, "origin", origin)
			http.Error(w, "not from a web page", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// listen answers a key's press: GET or POST /press?row=R&column=C goes to
// the task that key shows, as choosing it in the picker would, or opens its
// pull request if I am there already, or turns the page if it is the key for
// that. A key showing none does nothing.
func (c *companion) listen(ctx context.Context) {
	mux := http.NewServeMux()
	mux.HandleFunc("/press", func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("row") + "/" + r.URL.Query().Get("column")
		if c.turn(key) {
			c.refresh()
			w.WriteHeader(http.StatusNoContent)
			return
		}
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
		// Pressed where I already am, it goes back and forth between the
		// session and its pull request.
		if _, here, err := c.tmux.Focused(r.Context()); err == nil && here == slug {
			if _, app := front.App(); !c.looking(app) {
				c.focus(r.Context())
			} else if sum := task.Summarise(*e.Task); sum.Number != 0 {
				// After answering: looking through the tabs can outlast the press.
				go func() { _ = browser.Open(c.ctx, pr.URL(sum.Repo, sum.Number)) }()
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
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
	server := &http.Server{Handler: notFromPages(mux), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("companion: listening for presses stopped", "err", err)
	}
}
