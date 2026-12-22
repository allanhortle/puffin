// Package api is what the client and the daemon say to each other: JSON over
// HTTP on a unix socket.
package api

import (
	"encoding/json"
	"time"

	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
)

const (
	StatusPath    = "/v1/status"
	ShutdownPath  = "/v1/shutdown"
	RefreshPath   = "/v1/refresh" // POST; ?force=1 skips the "has anything moved" check
	ReviewsPath   = "/v1/reviews"
	PRPath        = "/v1/pr" // GET; ?target= or ?repo=&branch= or ?repo=&number=
	PRsPath       = "/v1/prs"
	ReposPath     = "/v1/repos"           // GET lists; POST scans the roots again
	TasksPath     = "/v1/tasks"           // GET lists; POST makes one
	AttachPath    = "/v1/tasks/attach"    // POST
	EnsurePath    = "/v1/tasks/ensure"    // POST ?task=
	ClosePath     = "/v1/tasks/close"     // POST ?task=&force=1
	SweepPath     = "/v1/tasks/sweep"     // POST
	ReviewPath    = "/v1/tasks/review"    // POST ?repo=&number=[&split=1]
	RenamePath    = "/v1/tasks/rename"    // POST ?task=&to=, and &label=1 for its label
	AdoptPath     = "/v1/tasks/adopt"     // POST
	HerePath      = "/v1/tasks/here"      // POST
	SyncPath      = "/v1/sync"            // POST; an agent changed state, show it now
	ApprovingPath = "/v1/approving"       // POST ?repo=&number=; I am approving it, say so before GitHub does
	NudgePath     = "/v1/nudge"           // POST; something just changed on GitHub, look soon
	StatsPath     = "/v1/stats"           // GET ?days=
	ReopenPath    = "/v1/tasks/reopen"    // POST ?task=
	SnoozePath    = "/v1/tasks/snooze"    // POST ?task=&wake=1
	RoutinesPath  = "/v1/routines"        // POST makes one
	ReadyPath     = "/v1/routines/ready"  // POST; its agent says it is set up
	CheckPath     = "/v1/routines/check"  // POST; starts every stale one, or ?task= whatever its age
	BoxPath       = "/v1/box"             // GET: a box to dictate in is open, and is told of the new key as it is pressed; POST ?text=1&pasted=1, what is in it
	ReportPath    = "/v1/routines/report" // POST; its agent hands over a reading
)

// Box is one line of what a box being dictated into is told: what the
// microphone is doing, and Start once when it is to make the task.
type Box struct {
	Mic   string `json:"mic,omitempty"`
	Start bool   `json:"start,omitempty"`
}

const (
	MicOn     = "on"     // listening
	MicTyping = "typing" // stopped, with the words still to come
)

type Status struct {
	Version       string       `json:"version"`
	PID           int          `json:"pid"`
	StartedAt     time.Time    `json:"started_at"`
	DB            string       `json:"db"`
	SchemaVersion int          `json:"schema_version"`
	Counts        store.Counts `json:"counts"`
	Poll          Poll         `json:"poll"`
}

// Poll is the state of the GitHub poller. A cycle and a fetch go stale for
// different reasons: no fetch means nothing has moved on GitHub, no cycle
// means the loop itself has stopped turning, and only the second is a fault.
type Poll struct {
	LastCycleAt   *time.Time `json:"last_cycle_at"`
	LastFetchAt   *time.Time `json:"last_fetch_at"`
	LastError     string     `json:"last_error,omitempty"`
	RateRemaining *int       `json:"rate_remaining"`
	Open          int        `json:"open"`
	Closed        int        `json:"closed"`
	Reviews       int        `json:"reviews"`
	Windows       []Window   `json:"windows"`
}

// Window is a tmux window and the pull request its tab reports on, which is
// the bottom of the stack the window's branch belongs to.
type Window struct {
	ID           string `json:"id"`
	Repo         string `json:"repo"`
	Branch       string `json:"branch"`
	Path         string `json:"path"`
	Pinned       bool   `json:"pinned,omitempty"`
	PR           int    `json:"pr,omitempty"`
	Status       string `json:"status,omitempty"`
	Bottom       int    `json:"bottom,omitempty"`
	BottomStatus string `json:"bottom_status,omitempty"`
	Stack        []int  `json:"stack,omitempty"`
	Unresolved   int    `json:"unresolved,omitempty"`
}

// Cycle is what one pass of the poller did.
type Cycle struct {
	Refetched bool `json:"refetched"`
	Windows   int  `json:"windows"`
	PRs       int  `json:"prs"`
	Reviews   int  `json:"reviews"`
}

// Reviews is the pull requests waiting on my review. Count is the true total;
// PRs is only the first page of it.
type Reviews struct {
	Count int     `json:"count"`
	PRs   []pr.PR `json:"prs"`
}

// PRs is everything the poller holds, for the tools that build their own
// lists out of it: my pull requests, the ones asking for my review, and the
// windows that have one open.
type PRs struct {
	FetchedAt *time.Time `json:"fetched_at"`
	PRs       []pr.PR    `json:"prs"`
	Reviews   Reviews    `json:"reviews"`
	Windows   []Window   `json:"windows"`
}

type PR struct {
	PR    pr.PR `json:"pr"`
	Stack []int `json:"stack"`
	// The open pull request at the foot of its stack, when that is another.
	Bottom    int        `json:"bottom,omitempty"`
	FetchedAt *time.Time `json:"fetched_at"`
}

// RepoRef names a repository. Path is its clone, when whoever is asking is
// standing in it: that is how a repository outside the configured roots can
// be named at all, and where a task that works in place will live.
type RepoRef struct {
	Name string `json:"name,omitempty"` // owner/name, or just the name
	Path string `json:"path,omitempty"`
}

// NewTask asks for a task in Repos. What that means is the repository's to
// say: one configured for worktrees gets a branch and a worktree, any other
// is worked on in place. Bare asks for neither: an agent that can read the
// repositories and nothing more.
type NewTask struct {
	Name   string `json:"name,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	// A name made from the prompt by the name command, for a task that gets
	// a branch. Name, when given, wins.
	Suggested string    `json:"suggested,omitempty"`
	Repos     []RepoRef `json:"repos,omitempty"`
	Bare      bool      `json:"bare,omitempty"`
}

// NewRoutine asks for a routine: an agent told what to watch, asked again
// whenever its last reading is older than TTL.
type NewRoutine struct {
	Name      string `json:"name,omitempty"`
	Suggested string `json:"suggested,omitempty"`
	Prompt    string `json:"prompt"`
	// 30m, 4h, 1d. Empty is the config's.
	TTL string `json:"ttl,omitempty"`
}

// RoutineReady is a routine's agent saying it is set up.
type RoutineReady struct {
	Task string `json:"task"`
	// What a check may use with nobody to ask, space separated.
	Tools string `json:"tools"`
	// The reading it took while setting up.
	Headline string `json:"headline,omitempty"`
	// A new TTL, or empty to keep the one it was made with.
	TTL string `json:"ttl,omitempty"`
}

// RoutineReport is a routine's agent handing over a reading it took in its
// own pane.
type RoutineReport struct {
	Task string `json:"task"`
	// Whether it is news worth my attention.
	Changed  bool   `json:"changed"`
	Headline string `json:"headline"`
	Report   string `json:"report"`
}

// Checked is the routines a request started checking.
type Checked struct {
	Started []string `json:"started"`
}

// Attach asks for a worktree of Repo in Task, on Branch, or on a branch named
// for the task when that is empty.
type Attach struct {
	Task   string `json:"task"`
	Repo   string `json:"repo"`
	Branch string `json:"branch,omitempty"`
	Prompt string `json:"prompt,omitempty"`
}

// Here asks for a task that lives in the directory at Path, as it is.
type Here struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

// Adopt asks for the worktree at Path to become a task.
type Adopt struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

// Swept is what a sweep did: the tasks it closed, and why it kept the rest.
type Swept struct {
	Closed []string          `json:"closed"`
	Kept   map[string]string `json:"kept"`
}

// Progress is one line of the reply to anything that changes a task. Such a
// request takes as long as git takes, so its reply is a stream: a line for
// each step as it starts, then a last one, Done, carrying the result or the
// error.
type Progress struct {
	Step   string          `json:"step,omitempty"`
	Done   bool            `json:"done,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type Error struct {
	Error string `json:"error"`
}
