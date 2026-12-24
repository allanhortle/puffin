package task

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/allanhortle/puffin/internal/api"
	"github.com/allanhortle/puffin/internal/config"
	"github.com/allanhortle/puffin/internal/store"
)

const (
	// A check is an agent making a few queries. One still going after this
	// long is stuck.
	checkTimeout = 10 * time.Minute
	// Checks at once. Each is an agent of its own, and the list is only
	// waiting on the slowest.
	checksAtOnce = 3
)

// taskToken stands for the routine's name in the prompt its agent is given.
const taskToken = "<task>"

// readingSchema is the shape a check answers in.
const readingSchema = `{"type":"object","properties":{"changed":{"type":"boolean"},"headline":{"type":"string"},"report":{"type":"string"}},"required":["changed","headline","report"]}`

// ParseTTL reads how long a reading stays fresh: 30m, 4h, 1d, or anything
// time.ParseDuration takes.
func ParseTTL(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseFloat(days, 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("%q is not a length of time: say 30m, 4h or 1d", s)
		}
		return time.Duration(n * 24 * float64(time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < time.Minute {
		return 0, fmt.Errorf("%q is not a length of time of a minute or more: say 30m, 4h or 1d", s)
	}
	return d, nil
}

func newSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80 // a version 4 UUID
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// NewRoutine makes a routine: a task with no repository, whose agent is told
// what to watch and sets itself up to be asked again. Nothing is checked
// until the agent says it is ready.
func (m *Manager) NewRoutine(ctx context.Context, req api.NewRoutine) (store.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return store.Task{}, errors.New("a routine needs to be told what to watch")
	}
	if m.cfg.AgentSessionFlag == "" || m.cfg.AgentResumeIDFlag == "" {
		return store.Task{}, errors.New("a routine needs agent_session_flag and agent_resume_id_flag in the config, to come back to its agent's conversation")
	}
	want := req.TTL
	if want == "" {
		want = m.cfg.RoutineTTL
	}
	ttl, err := ParseTTL(want)
	if err != nil {
		return store.Task{}, err
	}
	session, err := newSessionID()
	if err != nil {
		return store.Task{}, err
	}

	name := SlugifyName(req.Name)
	if name == "" {
		name = SlugifyName(req.Suggested)
	}
	if name == "" {
		name = Slugify(prompt)
	}
	slug, err := m.freeSlug(ctx, name)
	if err != nil {
		return store.Task{}, err
	}
	t := store.Task{Slug: slug, Dir: filepath.Join(m.cfg.TasksDir, slug), Flow: "work", Prompt: prompt,
		Routine: &store.Routine{SessionID: session, TTLSecs: int(ttl / time.Second)}}
	t.Title, _, _ = strings.Cut(prompt, "\n")

	if err := os.MkdirAll(filepath.Join(t.Dir, stateDir), 0o755); err != nil {
		return store.Task{}, err
	}
	if err := m.store.CreateTask(ctx, &t, time.Now()); err != nil {
		return store.Task{}, err
	}
	if err := m.store.CreateRoutine(ctx, t.ID, *t.Routine); err != nil {
		return store.Task{}, m.abandon(ctx, t, err)
	}
	if req.Name == "" {
		m.labelSoon(ctx, t)
	}
	if err := m.openSession(ctx, t, strings.ReplaceAll(m.cfg.RoutinePrompt, taskToken, slug)+prompt, false); err != nil {
		return store.Task{}, m.abandon(ctx, t, err)
	}
	return m.store.Task(ctx, slug)
}

// routineAgent is the command for a routine's own agent: started under the
// id its checks will carry on, or carrying that conversation on. Carrying on
// fails when the conversation was never begun, and it is begun then.
func (m *Manager) routineAgent(r store.Routine, promptFile string, resume bool) string {
	fresh := m.cfg.Agent + " " + m.cfg.AgentSessionFlag + " " + quote(r.SessionID)
	if promptFile != "" {
		fresh += ` "$(cat ` + quote(promptFile) + `)"`
	}
	if !resume {
		return fresh
	}
	return m.cfg.Agent + " " + m.cfg.AgentResumeIDFlag + " " + quote(r.SessionID) + " || " + fresh
}

// routinePanes is a routine's window: the reading beside the agent that
// takes it, unless the config lays it out otherwise.
func (m *Manager) routinePanes() []config.Pane {
	if len(m.cfg.Panes.Routine) > 0 {
		return m.cfg.Panes.Routine
	}
	return []config.Pane{
		{Command: "puffin reading --follow"},
		{Split: "horizontal", Command: agentToken, Focus: true},
	}
}

// RoutineReady is the agent saying its routine is set up: what a check may
// use, and the reading it has just shown me.
func (m *Manager) RoutineReady(ctx context.Context, req api.RoutineReady) (store.Task, error) {
	t, err := m.store.Task(ctx, req.Task)
	if err != nil {
		return store.Task{}, fmt.Errorf("%q: %w", req.Task, err)
	}
	if t.Routine == nil {
		return t, fmt.Errorf("%s is not a routine", t.Slug)
	}
	tools := strings.Join(strings.FieldsFunc(req.Tools, func(r rune) bool { return r == ' ' || r == ',' }), " ")
	if tools == "" {
		return t, errors.New("a routine's checks run with nobody to ask, so say what they may use: --tools \"Read Edit mcp__…\"")
	}
	secs := 0
	if req.TTL != "" {
		ttl, err := ParseTTL(req.TTL)
		if err != nil {
			return t, err
		}
		secs = int(ttl / time.Second)
	}
	if err := m.store.ReadyRoutine(ctx, t.ID, tools, strings.TrimSpace(req.Headline), secs, time.Now()); err != nil {
		return t, err
	}
	m.syncSoon(ctx)
	return m.store.Task(ctx, t.Slug)
}

// syncSoon redraws the status bar after a routine moved. A bar that could
// not be drawn is no reason to fail what moved.
func (m *Manager) syncSoon(ctx context.Context) {
	if err := m.SyncStatus(ctx); err != nil {
		slog.Debug("redrawing after a routine moved failed", "err", err)
	}
}

// Check starts a check of every routine whose reading has gone stale, or of
// the one named whatever its age, and returns the slugs of those started. It
// does not wait for them: a check is an agent at work, and takes as long as
// that takes. ctx is the daemon's, which the checks outlive any one request
// under.
func (m *Manager) Check(ctx context.Context, slug string) ([]string, error) {
	tasks, err := m.store.Tasks(ctx)
	if err != nil {
		return nil, err
	}
	if t, ok := store.Find(tasks, slug); ok {
		slug = t.Slug // it may have been called by its label
	}
	now := time.Now()
	started := []string{}
	found := slug == ""
	for _, t := range tasks {
		if t.Routine == nil || t.State != store.TaskOpen || (slug != "" && t.Slug != slug) {
			continue
		}
		found = true
		if slug != "" && !t.Routine.Ready() {
			return nil, fmt.Errorf("%s has not been set up yet: its agent says so with `puffin routine --ready`", t.Slug)
		}
		if slug == "" && !t.Routine.Stale(now) {
			continue
		}
		if !m.claim(t.ID) {
			continue // already being checked
		}
		started = append(started, t.Slug)
		go m.check(ctx, t)
	}
	if !found {
		return nil, fmt.Errorf("%q: %w", slug, store.ErrNoTask)
	}
	if len(started) > 0 {
		m.syncSoon(ctx)
	}
	return started, nil
}

func (m *Manager) claim(id int64) bool {
	m.checkMu.Lock()
	defer m.checkMu.Unlock()
	if m.checking[id] {
		return false
	}
	m.checking[id] = true
	return true
}

func (m *Manager) isChecking(id int64) bool {
	m.checkMu.Lock()
	defer m.checkMu.Unlock()
	return m.checking[id]
}

func (m *Manager) check(ctx context.Context, t store.Task) {
	defer func() {
		m.checkMu.Lock()
		delete(m.checking, t.ID)
		m.checkMu.Unlock()
		if ctx.Err() == nil {
			m.syncSoon(ctx)
		}
	}()
	select {
	case m.checkSlots <- struct{}{}:
		defer func() { <-m.checkSlots }()
	case <-ctx.Done():
		return
	}
	r, err := m.read(ctx, t)
	if ctx.Err() != nil {
		return // the daemon is stopping, which says nothing about the routine
	}
	if errors.Is(err, errBusy) {
		slog.Info("not checked", "routine", t.Slug, "why", err)
		return // the reading stays stale, and is asked for again next time
	}
	now := time.Now()
	if err != nil {
		slog.Error("check failed", "routine", t.Slug, "err", err)
		err = m.store.FailReading(ctx, t.ID, err.Error(), now)
	} else {
		slog.Info("checked", "routine", t.Slug, "changed", r.Changed, "headline", r.Headline)
		err = m.store.SaveReading(ctx, t.ID, r.Changed, r.Headline, r.Report, now)
	}
	if err != nil {
		slog.Error("saving a reading failed", "routine", t.Slug, "err", err)
	}
}

type reading struct {
	Changed  bool   `json:"changed"`
	Headline string `json:"headline"`
	Report   string `json:"report"`
}

// errBusy means the routine's agent is in its session and in the middle of
// something. The check is left for the next time it is asked for: nothing
// else may write to that conversation while the agent has it open.
var errBusy = errors.New("its agent is busy in its session")

// read runs one check, always in the routine's own conversation, so what a
// check did is there to be read afterwards. The agent takes it in its pane
// when it is sitting idle there, where I can watch. With the session closed
// the routine command carries the conversation on out of sight.
func (m *Manager) read(ctx context.Context, t store.Task) (reading, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	pane, live := m.agentPane(ctx, t.Slug)
	switch {
	case pane != "":
		return m.readInPane(ctx, t, pane)
	case live:
		return reading{}, errBusy
	}
	return m.readAlone(ctx, t)
}

// Programs that are not an agent: a shell, and puffin showing the reading.
// A message typed at a shell would be run as commands.
var notAgents = map[string]bool{"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true, "ksh": true, "tcsh": true, "nu": true, "puffin": true}

// agentPane is the pane of an agent in the session that has finished its
// turn and is waiting to be told something. Without one, live says whether
// anything that could be an agent is running there at all: one that has not
// reported yet, or is working, or is asking me something.
func (m *Manager) agentPane(ctx context.Context, session string) (pane string, live bool) {
	panes, err := m.tmux.Panes(ctx, session)
	if err != nil {
		return "", false // no session
	}
	for _, p := range panes {
		if notAgents[strings.TrimPrefix(p.Command, "-")] {
			continue
		}
		live = true
		if p.Agent == AgentDone {
			return p.ID, true
		}
	}
	return "", live
}

// paneReport is what the agent in a pane is told after the check prompt: how
// to hand the reading over, since it cannot answer in a shape as the routine
// command does.
const paneReport = `puffin is asking and I may not be here, so ask me nothing. When you have the reading, hand it over by running: puffin routine --report --task %s --headline "<headline>" --body "<report>" and add --news only if changed is true.`

func panePrompt(check, slug string) string {
	return strings.Join(strings.Fields(check+" "+fmt.Sprintf(paneReport, slug)), " ")
}

const (
	// How often a check in a pane looks at what its agent is doing.
	paneInterval = 2 * time.Second
	// How long an agent may take to start on what it was told.
	paneStart = 30 * time.Second
)

// readInPane asks the agent in its pane to check, and waits for it to hand
// the reading over with `puffin routine --report`.
func (m *Manager) readInPane(ctx context.Context, t store.Task, pane string) (reading, error) {
	got := make(chan reading, 1)
	m.checkMu.Lock()
	m.reports[t.ID] = got
	m.checkMu.Unlock()
	defer func() {
		m.checkMu.Lock()
		delete(m.reports, t.ID)
		m.checkMu.Unlock()
	}()
	if err := m.tmux.Say(ctx, pane, panePrompt(m.cfg.RoutineCheckPrompt, t.Slug)); err != nil {
		return reading{}, errBusy // the pane went between looking and typing
	}
	slog.Info("asked the agent in its pane", "routine", t.Slug, "pane", pane)
	tick := time.NewTicker(paneInterval)
	defer tick.Stop()
	asked, started := time.Now(), false
	for {
		select {
		case r := <-got:
			return r, nil
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return reading{}, fmt.Errorf("its agent had not reported after %s: look in its session", checkTimeout)
			}
			return reading{}, ctx.Err()
		case <-tick.C:
		}
		state := ""
		if panes, err := m.tmux.Panes(ctx, t.Slug); err == nil {
			for _, p := range panes {
				if p.ID == pane {
					state = p.Agent
				}
			}
		}
		switch {
		case state == AgentWorking || state == AgentWaiting:
			started = true
			continue
		case state == AgentDone && !started && time.Since(asked) < paneStart:
			continue // it has not taken the message in yet
		}
		// Its turn is over, or it has gone. A report made as its last act
		// is already here.
		select {
		case r := <-got:
			return r, nil
		default:
		}
		if state == "" {
			return reading{}, errors.New("its agent went away before reporting")
		}
		return reading{}, errors.New("its agent finished without reporting: it hands a reading over with `puffin routine --report`")
	}
}

// Report is a routine's agent handing over a reading it took in its pane:
// the answer to a check that asked it, or one I had it take myself.
func (m *Manager) Report(ctx context.Context, req api.RoutineReport) (store.Task, error) {
	t, err := m.store.Task(ctx, req.Task)
	if err != nil {
		return store.Task{}, fmt.Errorf("%q: %w", req.Task, err)
	}
	if t.Routine == nil {
		return t, fmt.Errorf("%s is not a routine", t.Slug)
	}
	if !t.Routine.Ready() {
		return t, fmt.Errorf("%s has not been set up yet: say so first with `puffin routine --ready`", t.Slug)
	}
	r := reading{Changed: req.Changed, Headline: firstLine(req.Headline), Report: strings.TrimSpace(req.Report)}
	if r.Headline == "" {
		return t, errors.New("a reading needs a headline: --headline \"the number first\"")
	}
	m.checkMu.Lock()
	waiting := m.reports[t.ID]
	m.checkMu.Unlock()
	if waiting != nil {
		select {
		case waiting <- r:
			return t, nil // the check that asked saves it
		default: // it already has one, and this is a later reading
		}
	}
	if err := m.store.SaveReading(ctx, t.ID, r.Changed, r.Headline, r.Report, time.Now()); err != nil {
		return t, err
	}
	m.syncSoon(ctx)
	return m.store.Task(ctx, t.Slug)
}

// readAlone runs the routine command, in the routine's directory: the
// agent's conversation carried on with nobody there.
func (m *Manager) readAlone(ctx context.Context, t store.Task) (reading, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", m.cfg.RoutineCommand)
	cmd.Dir = t.Dir
	cmd.Env = append(os.Environ(),
		"PUFFIN_SESSION="+t.Routine.SessionID,
		"PUFFIN_TOOLS="+t.Routine.Tools,
		"PUFFIN_SCHEMA="+readingSchema,
		"PUFFIN_PROMPT="+m.cfg.RoutineCheckPrompt,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return reading{}, fmt.Errorf("still going after %s", checkTimeout)
	}
	return parseReading(out, stderr.String(), err)
}

// parseReading takes what the routine command printed. A check that was
// refused a tool has not read what it was asked to, whatever it then said.
func parseReading(out []byte, stderr string, runErr error) (reading, error) {
	var answer struct {
		IsError bool     `json:"is_error"`
		Result  string   `json:"result"`
		Reading *reading `json:"structured_output"`
		Denials []struct {
			Tool string `json:"tool_name"`
		} `json:"permission_denials"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &answer); err != nil {
		said := strings.TrimSpace(stderr)
		if said == "" {
			said = strings.TrimSpace(string(out))
		}
		if said == "" && runErr != nil {
			said = runErr.Error()
		}
		return reading{}, fmt.Errorf("the check did not answer: %s", firstLine(said))
	}
	if len(answer.Denials) > 0 {
		var tools []string
		for _, d := range answer.Denials {
			if !contains(tools, d.Tool) {
				tools = append(tools, d.Tool)
			}
		}
		return reading{}, fmt.Errorf("the check was not allowed %s: add it with `puffin routine --ready --tools`", strings.Join(tools, ", "))
	}
	if answer.IsError || answer.Reading == nil {
		return reading{}, fmt.Errorf("the check failed: %s", firstLine(answer.Result))
	}
	answer.Reading.Headline = firstLine(answer.Reading.Headline)
	return *answer.Reading, nil
}

func contains(list []string, s string) bool {
	for _, have := range list {
		if have == s {
			return true
		}
	}
	return false
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if len(line) > 200 {
		line = line[:200] + "…"
	}
	return line
}

// RankRoutine is how pressing a routine is. News I have not read is mine,
// and so is a check that broke. One being read is the machine's. Everything
// else about a routine is quiet, and sits under whatever moves.
func RankRoutine(t store.Task) int {
	r := t.Routine
	switch {
	case t.Agent == AgentWaiting:
		return Mine
	case !r.Ready():
		return Idle // still being set up, with me there
	case r.New():
		return Mine
	case r.Checking:
		return Machine
	case r.Error != "":
		return Mine
	}
	return Watching
}

// summariseRoutine is the word for a routine.
func summariseRoutine(r store.Routine) Summary {
	switch {
	case !r.Ready():
		return Summary{Word: "setup", Colour: "colour242"}
	case r.New():
		return Summary{Word: "new", Colour: "red"}
	case r.Checking:
		return Summary{Word: "checking", Colour: "yellow"}
	case r.Error != "":
		return Summary{Word: "broken", Colour: "red"}
	}
	// Nothing new, or news I have read. A routine is never snoozed: reading
	// its news only puts it back to waiting for the next.
	return Summary{Word: "quiet", Colour: "colour242"}
}
