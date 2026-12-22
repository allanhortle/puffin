// Package pr turns what GitHub says about a pull request into the one thing
// worth showing: whose move it is.
package pr

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/allanhortle/puffin/internal/github"
)

// One status per pull request, and its colour says whose move it is: yellow a
// machine's, blue a reviewer's, red mine, green nobody's, grey nothing to do.
//
// WAITING_ME covers both a Chromatic baseline parked on my approval and a
// merge GitHub will not let through, because a human being in the way is the
// whole of what the letter has to say: which human does not change what I do
// next.
const (
	Ready         = "READY"
	Building      = "BUILDING"
	WaitingReview = "WAITING_REVIEW"
	WaitingMe     = "WAITING_ME"
	// It needs a review and nobody is being asked for one, so it would wait
	// for ever: asking is mine to do.
	Unasked          = "UNASKED"
	Failing          = "FAILING"
	Conflict         = "CONFLICT"
	ChangesRequested = "CHANGES_REQUESTED"
	// A reviewer has had their say without giving a verdict, and is not
	// being asked again. GitHub goes on calling that waiting for review.
	Commented = "COMMENTED"
	Queued    = "QUEUED"
	Merged    = "MERGED"
	Closed    = "CLOSED"
	Unknown   = "UNKNOWN"

	// What a pull request I am reviewing can be in: asking for my review,
	// reviewed and back with its author, or changed by its author since I
	// reviewed it.
	ReviewRequested = "REVIEW_REQUESTED"
	Reviewed        = "REVIEWED"
	ReviewUpdated   = "REVIEW_UPDATED"
)

// Label is how a status is drawn. The word is what the list and a session's
// status show. The letter is for a window's tab, where there is no room for
// more, and only ever describes one of my own pull requests.
type Label struct {
	Word   string
	Letter string
	Colour string // a tmux colour name
}

var draft = Label{"draft", "D", "yellow"}

var labels = map[string]Label{
	Ready:    {"ready", "G", "green"},
	Building: {"building", "B", "yellow"},
	// One letter between them on a tab, told apart by colour. In words they
	// are what they are: out with a reviewer, or held up on me.
	WaitingReview:    {"waiting", "W", "blue"},
	WaitingMe:        {"blocked", "W", "red"},
	Unasked:          {"waiting", "W", "red"}, // waiting too, but on me to ask
	Failing:          {"failing", "F", "red"},
	Conflict:         {"conflict", "C", "red"},
	ChangesRequested: {"changes", "R", "red"},
	Commented:        {"comments", "R", "red"},
	Queued:           {"queued", "Q", "magenta"},
	Merged:           {"merged", "M", "magenta"},
	Closed:           {"closed", "X", "colour242"},
	Unknown:          {"?", "?", "colour242"},
	// Somebody else's pull request: a review asked of me, one whose author
	// has pushed since I reviewed, and one that is back with its author.
	ReviewRequested: {"review", "?", "red"},
	ReviewUpdated:   {"updated", "?", "red"},
	Reviewed:        {"reviewed", "?", "blue"},
}

// URL is where a pull request is read and merged: Graphite's page for it.
func URL(repo string, number int) string {
	return fmt.Sprintf("https://app.graphite.com/github/pr/%s/%d", repo, number)
}

// LetterOf is the letter for a status word, as a tab shows it, or the word's
// first letter for one that is no pull request's status, such as local.
func LetterOf(word string) string {
	if word == draft.Word {
		return draft.Letter
	}
	for _, l := range labels {
		if l.Word == word {
			return l.Letter
		}
	}
	if word == "" {
		return ""
	}
	return strings.ToUpper(word[:1])
}

// LabelOf is how a status is drawn.
func LabelOf(status string) Label {
	if l, ok := labels[status]; ok {
		return l
	}
	return labels[Unknown]
}

// Checks is a commit's checks, counted by what has to happen next.
type Checks struct {
	Pass       int      `json:"pass"`
	Fail       int      `json:"fail"`
	Pending    int      `json:"pending"`  // a machine is still working
	Awaiting   int      `json:"awaiting"` // parked on a person
	Failing    []string `json:"failing,omitempty"`
	AwaitingOn []string `json:"awaiting_on,omitempty"`
}

// PR is a pull request, normalised. Head is the branch name, prefixed with
// `owner:` when the branch lives in a fork, so it is unique within Repo.
type PR struct {
	Repo    string `json:"repo"`
	Number  int    `json:"number"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	State   string `json:"state"` // OPEN, MERGED or CLOSED
	Head    string `json:"head"`
	Base    string `json:"base"`
	HeadSHA string `json:"head_sha"`
	IsDraft bool   `json:"is_draft"`
	Author  string `json:"author"`

	Mergeable        string `json:"mergeable"`
	MergeStateStatus string `json:"merge_state_status"`
	ReviewDecision   string `json:"review_decision"`
	IsInMergeQueue   bool   `json:"is_in_merge_queue"`
	QueuePosition    *int   `json:"queue_position"`
	AutoMerge        bool   `json:"auto_merge,omitempty"`
	Unresolved       int    `json:"unresolved"`
	// The people whose last review was comments alone, or an approval since
	// dismissed, who have seen the commit it is on now and are not being
	// asked for another.
	Commented []string `json:"commented,omitempty"`
	// Everyone who requested changes has been asked to look again, so the
	// changes GitHub still says are requested are theirs to withdraw.
	Reasked bool `json:"reasked,omitempty"`
	// Who a review is asked of now, and how many teams besides. Then whose
	// verdict stands: an approval, or a request for changes.
	Asked      []string `json:"asked,omitempty"`
	AskedTeams int      `json:"asked_teams,omitempty"`
	Approved   []string `json:"approved,omitempty"`
	ChangesBy  []string `json:"changes_by,omitempty"`
	Checks     Checks   `json:"checks"`

	// The commit my last review was submitted on, for a pull request I am
	// reviewing.
	ReviewedSHA string `json:"reviewed_sha,omitempty"`

	Status string `json:"status"`
}

// Label is how the pull request renders. Draftness is deliberately not a
// status: every pull request here starts as a draft, so a draft letter would
// hide red CI on most of the bar. It changes how READY renders and nothing
// else.
func (p PR) Label() Label {
	if p.Status == Ready && p.IsDraft {
		return draft
	}
	return LabelOf(p.Status)
}

// Busy means a machine is working on it, so its state will move soon without
// any notification arriving to say so. GitHub working out whether it can
// merge is one such machine: until it has, the status shown is the last one
// known, and a conflict the base branch has just made is not showing.
//
// So is auto-merge once nothing stands in its way: GitHub queues or merges
// the pull request itself, and no notification says it has.
func (p PR) Busy() bool {
	return p.Checks.Pending > 0 || p.IsInMergeQueue || p.MergeStateStatus == "UNKNOWN" ||
		p.AboutToMerge()
}

// AboutToMerge is auto-merge with nothing left to wait for: approved, green
// and mergeable. BEHIND is left out, since a branch that must be brought up to
// date first can wait on that indefinitely.
func (p PR) AboutToMerge() bool {
	if !p.AutoMerge || p.IsDraft || p.IsInMergeQueue || p.Checks.Fail > 0 || p.Checks.Pending > 0 {
		return false
	}
	switch p.MergeStateStatus {
	case "CLEAN", "HAS_HOOKS", "UNSTABLE":
		return true
	}
	return false
}

func base(n github.Node) PR {
	p := PR{
		Repo:    n.Repository.NameWithOwner,
		Number:  n.Number,
		Title:   n.Title,
		URL:     n.URL,
		State:   n.State,
		Head:    n.HeadRefName,
		Base:    n.BaseRefName,
		HeadSHA: n.HeadRefOid,
		IsDraft: n.IsDraft,
	}
	if n.Author != nil {
		p.Author = n.Author.Login
	}
	// Two forks can both offer a branch called `patch-1`.
	if n.IsCrossRepository && n.HeadRepositoryOwner != nil {
		p.Head = n.HeadRepositoryOwner.Login + ":" + n.HeadRefName
	}
	// Whoever's it is: on one I am reviewing they say whether what was
	// raised has been answered.
	if n.ReviewThreads != nil {
		for _, t := range n.ReviewThreads.Nodes {
			if !t.IsResolved {
				p.Unresolved++
			}
		}
	}
	return p
}

// Authored normalises one of my own pull requests and derives its status.
func Authored(n github.Node) PR {
	p := base(n)
	p.Mergeable = or(n.Mergeable, "UNKNOWN")
	p.MergeStateStatus = or(n.MergeStateStatus, "UNKNOWN")
	p.ReviewDecision = or(n.ReviewDecision, "NONE")
	p.IsInMergeQueue = n.IsInMergeQueue
	if n.MergeQueueEntry != nil {
		p.QueuePosition = &n.MergeQueueEntry.Position
	}
	p.AutoMerge = n.AutoMergeRequest != nil
	asked := map[string]bool{}
	if n.ReviewRequests != nil {
		for _, r := range n.ReviewRequests.Nodes {
			switch {
			case r.RequestedReviewer == nil:
			case r.RequestedReviewer.Login == "":
				p.AskedTeams++ // only a person has a login
			default:
				asked[r.RequestedReviewer.Login] = true
				p.Asked = append(p.Asked, r.RequestedReviewer.Login)
			}
		}
	}
	if n.LatestOpinionatedReviews != nil {
		for _, r := range n.LatestOpinionatedReviews.Nodes {
			switch {
			case r.Author == nil:
			case r.State == "APPROVED":
				p.Approved = append(p.Approved, r.Author.Login)
			case r.State == "CHANGES_REQUESTED":
				p.ChangesBy = append(p.ChangesBy, r.Author.Login)
				// A request for changes is open like a thread is, and is
				// settled by asking its reviewer to look again.
				if !asked[r.Author.Login] {
					p.Unresolved++
				}
			}
		}
	}
	p.Commented = commented(n, asked)
	p.Reasked = reasked(n, asked)
	p.Checks = summariseChecks(n)
	p.Status = deriveStatus(p)
	return p
}

// commented is the people who have reviewed without leaving a verdict that
// stands, and whose move that still is. Their move is made and the next is
// mine: answer them, push, or ask for another look. Any of those hands it
// back, so one counts only while the pull request is on the commit they
// reviewed and nobody has asked them again. A bot's review is left out, since
// it says what it has to in threads, and so is my own, which GitHub makes of
// every reply I write.
func commented(n github.Node, asked map[string]bool) []string {
	if n.LatestReviews == nil {
		return nil
	}
	var who []string
	for _, r := range n.LatestReviews.Nodes {
		a := r.Author
		if a == nil || a.Typename != "User" || asked[a.Login] || (n.Author != nil && a.Login == n.Author.Login) {
			continue
		}
		if r.Commit != nil && r.Commit.Oid != n.HeadRefOid {
			continue
		}
		if r.State == "COMMENTED" || r.State == "DISMISSED" {
			who = append(who, a.Login)
		}
	}
	return who
}

// reasked says whether everyone whose request for changes still stands has
// been asked to review again. GitHub goes on saying changes are requested
// until they answer, but the move is theirs.
func reasked(n github.Node, asked map[string]bool) bool {
	if n.LatestOpinionatedReviews == nil {
		return false
	}
	wanting := 0
	for _, r := range n.LatestOpinionatedReviews.Nodes {
		if r.State != "CHANGES_REQUESTED" {
			continue
		}
		if r.Author == nil || !asked[r.Author.Login] {
			return false
		}
		wanting++
	}
	return wanting > 0
}

// KeepKnown gives each pull request in fresh whose status GitHub could not
// say the status it had before. GitHub forgets whether anything can merge
// each time the base branch moves and answers UNKNOWN until it has worked it
// out again, which says nothing about the pull request: what was true a
// minute ago is the better guess, and the next fetch has the answer.
func KeepKnown(fresh, before []PR) {
	type key struct {
		repo   string
		number int
	}
	was := map[key]string{}
	for _, p := range before {
		was[key{p.Repo, p.Number}] = p.Status
	}
	for i, p := range fresh {
		if old := was[key{p.Repo, p.Number}]; p.Status == Unknown && old != "" {
			fresh[i].Status = old
		}
	}
}

// ToReview normalises a pull request that is asking for my review. Whose move
// it is has already been answered by it landing in that search at all.
func ToReview(n github.Node) PR {
	p := base(n)
	p.Status = ReviewRequested
	return p
}

// Watched normalises a pull request I have a review task for, fetched by
// number rather than found by a search. requested says it is also, right
// now, asking for my review.
//
// With no request outstanding, the head having moved off the commit I
// reviewed is the only sign that it wants another look. A restack moves it
// too, so this can say "new" when nothing of substance changed; that is the
// cheap side to be wrong on.
//
// That holds after I requested changes too. A push may be the work still
// under way and not the end of it, but nothing on GitHub tells the two
// apart, and an author who forgets to ask again is the costlier to miss. One
// not worth looking at yet can be snoozed.
func Watched(n github.Node, requested bool) PR {
	p := base(n)
	if n.Reviews != nil && len(n.Reviews.Nodes) > 0 && n.Reviews.Nodes[0].Commit != nil {
		p.ReviewedSHA = n.Reviews.Nodes[0].Commit.Oid
	}
	switch {
	case p.State == "MERGED":
		p.Status = Merged
	case p.State == "CLOSED":
		p.Status = Closed
	case requested || p.ReviewedSHA == "":
		p.Status = ReviewRequested
	case p.ReviewedSHA != p.HeadSHA:
		p.Status = ReviewUpdated
	default:
		p.Status = Reviewed
	}
	return p
}

func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func set(values ...string) map[string]bool {
	m := make(map[string]bool, len(values))
	for _, v := range values {
		m[v] = true
	}
	return m
}

var (
	failStates = set("FAILURE", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE", "ERROR")
	// CANCELLED is green on purpose. Restacking a graphite branch cancels its
	// in-flight runs, and GitHub's own rollup state calls that a FAILURE even
	// though no check failed.
	greenStates = set("SUCCESS", "SKIPPED", "NEUTRAL", "CANCELLED")
)

// Chromatic parks its UI statuses at PENDING once the build is done and a
// person has to act: accept a baseline, or go collect approvals. Nothing is
// running, so counting it as building hides it behind whatever genuinely is.
// Matched on the description rather than the context name, because the very
// same context is also, legitimately, PENDING while the build runs. An
// unrecognised description therefore falls through to building, which is the
// safe way round: a check we cannot read stays yellow instead of crying wolf.
var awaitingDescriptions = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^awaiting \d+ approval`),
	regexp.MustCompile(`(?i)must be accepted as baseline`),
}

func needsAPerson(c github.Context) bool {
	for _, pattern := range awaitingDescriptions {
		if pattern.MatchString(c.Description) {
			return true
		}
	}
	return false
}

// Graphite's mergeability check sits IN_PROGRESS until every downstack pull
// request has merged, which can be weeks on a parked stack. It says nothing a
// stack's bottom letter does not, and counting it as building would keep the
// busy backstop on for as long as the stack waits.
func isStackGate(c github.Context) bool {
	return c.CheckSuite != nil && c.CheckSuite.App != nil &&
		c.CheckSuite.App.Slug == "graphite-app" &&
		c.Name == "Graphite / mergeability_check"
}

func checkState(c github.Context) string {
	return or(c.Conclusion, or(c.State, c.Status))
}

func contextName(c github.Context) string {
	return or(c.Name, or(c.Context, "?"))
}

// What a check has to match to count as the same check across attempts. The
// workflow rather than the run, so a re-run lands on the attempt it replaced,
// and the workflow as well as the name, because two workflows legitimately
// publish a check under one name. A check posted by an app rather than by
// Actions has no workflow and groups by the app instead.
func attemptKey(c github.Context) string {
	if s := c.CheckSuite; s != nil {
		if s.WorkflowRun != nil && s.WorkflowRun.Workflow != nil && s.WorkflowRun.Workflow.DatabaseID != nil {
			return fmt.Sprintf("workflow:%d %s", *s.WorkflowRun.Workflow.DatabaseID, contextName(c))
		}
		if s.App != nil {
			return fmt.Sprintf("app:%s %s", s.App.Slug, contextName(c))
		}
	}
	return "app: " + contextName(c)
}

// Which of two attempts is the later one. Run ids climb, so they order a
// workflow's attempts even while the newest is still queued and carries no
// start time; everything else falls back to when it was posted. Only ever
// compared within one attemptKey, so the two scales never meet.
func attemptOrder(c github.Context) int64 {
	if s := c.CheckSuite; s != nil && s.WorkflowRun != nil && s.WorkflowRun.DatabaseID != nil {
		return *s.WorkflowRun.DatabaseID
	}
	if c.StartedAt != nil {
		return c.StartedAt.UnixMilli()
	}
	if c.CreatedAt != nil {
		return c.CreatedAt.UnixMilli()
	}
	return 0
}

// A commit's rollup keeps every attempt of a check, so a re-run sits alongside
// the run it replaced and a failure that has since been re-run green still
// counts as a failure. GitHub's own rollup state has the same flaw, which is
// why it is only trusted when there are no contexts to read.
func latestAttempts(contexts []github.Context) []github.Context {
	newest := map[string]int{}
	var out []github.Context
	for _, c := range contexts {
		if isStackGate(c) {
			continue
		}
		key := attemptKey(c)
		i, held := newest[key]
		switch {
		case !held:
			newest[key] = len(out)
			out = append(out, c)
		case attemptOrder(c) >= attemptOrder(out[i]):
			out[i] = c
		}
	}
	return out
}

func names(contexts []github.Context) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range contexts {
		if name := contextName(c); !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func summariseChecks(n github.Node) Checks {
	var rollup *github.Rollup
	if n.Commits != nil && len(n.Commits.Nodes) > 0 {
		rollup = n.Commits.Nodes[0].Commit.StatusCheckRollup
	}
	if rollup == nil {
		return Checks{}
	}
	contexts := latestAttempts(rollup.Contexts.Nodes)

	var checks Checks
	if len(contexts) == 0 {
		// Nothing to classify ourselves, so the rollup state is all we have.
		if failStates[rollup.State] {
			checks.Fail = 1
		}
		if rollup.State == "PENDING" {
			checks.Pending = 1
		}
		return checks
	}

	var failing, awaiting []github.Context
	for _, c := range contexts {
		switch state := checkState(c); {
		case failStates[state]:
			failing = append(failing, c)
		case greenStates[state]:
			checks.Pass++
		// Neither green nor failing: in flight, or parked on a human.
		// Splitting the two is the whole point. Pending has to mean a machine
		// is still working, otherwise the busy backstop chases a state that
		// will never move.
		case needsAPerson(c):
			awaiting = append(awaiting, c)
		default:
			checks.Pending++
		}
	}
	checks.Fail = len(failing)
	checks.Awaiting = len(awaiting)
	checks.Failing = names(failing)
	checks.AwaitingOn = names(awaiting)
	return checks
}

func deriveStatus(p PR) string {
	switch {
	case p.State == "MERGED":
		return Merged
	case p.State == "CLOSED":
		return Closed
	case p.IsInMergeQueue:
		return Queued
	case p.Checks.Fail > 0:
		return Failing
	case p.Mergeable == "CONFLICTING" || p.MergeStateStatus == "DIRTY":
		return Conflict
	case p.ReviewDecision == "CHANGES_REQUESTED" && !p.Reasked:
		return ChangesRequested
	// An open thread is mine to answer whoever left it, and whatever else is
	// going on: a build running, a draft, an approval. It is ahead of WAITING_ME
	// because answering it usually means a push, which asks for the baselines
	// to be accepted all over again.
	case p.Unresolved > 0:
		return Commented
	// Not on a draft, where nobody is asked for a review to begin with, and
	// not once it is approved: whoever only commented was then outvoted.
	case len(p.Commented) > 0 && !p.IsDraft && p.ReviewDecision != "APPROVED":
		return Commented
	// Ahead of BUILDING deliberately, as the comments are. A build clears
	// itself and this does not, so the thing worth showing while
	// both are outstanding is the one wanting me.
	case p.Checks.Awaiting > 0:
		return WaitingMe
	case p.Checks.Pending > 0:
		return Building
	}

	switch p.MergeStateStatus {
	// Nothing is failing or pending by this point, so UNSTABLE can only mean
	// cancelled or neutral runs, which already count as green.
	case "CLEAN", "BEHIND", "HAS_HOOKS", "DRAFT", "UNSTABLE":
		return Ready
	case "BLOCKED":
		if p.IsDraft {
			return Ready // blocked by its own draftness, not by anyone
		}
		if p.ReviewDecision == "REVIEW_REQUIRED" || p.Reasked {
			if len(p.Asked) == 0 && p.AskedTeams == 0 {
				return Unasked
			}
			return WaitingReview
		}
		return WaitingMe
	}
	// GitHub computes mergeability lazily and answers UNKNOWN while it works.
	return Unknown
}
