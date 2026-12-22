package pr

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/allanhortle/puffin/internal/github"
)

func ptr[T any](v T) *T { return &v }

// An Actions check: a run of a workflow.
func run(name, conclusion string, workflow, runID int64) github.Context {
	suite := &github.CheckSuite{}
	suite.WorkflowRun = &struct {
		DatabaseID *int64 `json:"databaseId"`
		Workflow   *struct {
			DatabaseID *int64 `json:"databaseId"`
		} `json:"workflow"`
	}{DatabaseID: &runID}
	suite.WorkflowRun.Workflow = &struct {
		DatabaseID *int64 `json:"databaseId"`
	}{DatabaseID: &workflow}
	c := github.Context{Name: name, Conclusion: conclusion, CheckSuite: suite}
	if conclusion == "" {
		c.Status = "IN_PROGRESS"
	}
	return c
}

func status(context, state, description string) github.Context {
	return github.Context{Context: context, State: state, Description: description,
		CreatedAt: ptr(time.Unix(1, 0))}
}

// reviewed makes a pull request by "me" carry one reviewer's last review,
// made on the commit it is on now, and a request for another from asked,
// when that is not empty.
func reviewed(state, kind, login, asked string) func(*github.Node) {
	return func(n *github.Node) {
		n.Author, n.HeadRefOid = &github.Actor{Login: "me"}, "head"
		review := fmt.Sprintf(`{"state": %q, "commit": {"oid": "head"}, "author": {"__typename": %q, "login": %q}}`, state, kind, login)
		load := fmt.Sprintf(`{"latestReviews": {"nodes": [%s]}, "latestOpinionatedReviews": {"nodes": [%s]}}`, review, review)
		if asked != "" {
			load = fmt.Sprintf(`{"reviewRequests": {"nodes": [{"requestedReviewer": {"login": %q}}]}, %s`, asked, load[1:])
		}
		if err := json.Unmarshal([]byte(load), n); err != nil {
			panic(err)
		}
		if state == "CHANGES_REQUESTED" {
			n.ReviewDecision = state
		}
	}
}

// openThread leaves one thread on the pull request unresolved.
func openThread(n *github.Node) {
	if err := json.Unmarshal([]byte(`{"reviewThreads": {"nodes": [{"isResolved": false}]}}`), n); err != nil {
		panic(err)
	}
}

// asks has one reviewer, as GitHub gives them, asked for a review.
func asks(reviewer string) func(*github.Node) {
	return func(n *github.Node) {
		if err := json.Unmarshal([]byte(`{"reviewRequests": {"nodes": [{"requestedReviewer": `+reviewer+`}]}}`), n); err != nil {
			panic(err)
		}
	}
}

func node(mergeState string, contexts ...github.Context) github.Node {
	n := github.Node{Number: 1, State: "OPEN", HeadRefName: "a", BaseRefName: "main",
		Mergeable: "MERGEABLE", MergeStateStatus: mergeState, ReviewDecision: "REVIEW_REQUIRED"}
	n.Repository.NameWithOwner = "o/r"
	rollup := &github.Rollup{State: "SUCCESS"}
	rollup.Contexts.Nodes = contexts
	n.Commits = &struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *github.Rollup `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	}{Nodes: make([]struct {
		Commit struct {
			StatusCheckRollup *github.Rollup `json:"statusCheckRollup"`
		} `json:"commit"`
	}, 1)}
	n.Commits.Nodes[0].Commit.StatusCheckRollup = rollup
	return n
}

func TestStatus(t *testing.T) {
	gate := github.Context{Name: "Graphite / mergeability_check", Status: "IN_PROGRESS",
		CheckSuite: &github.CheckSuite{App: &struct {
			Slug string `json:"slug"`
		}{Slug: "graphite-app"}}}

	cases := []struct {
		name string
		node github.Node
		edit func(*github.Node)
		want string
	}{
		{name: "green and unblocked", node: node("CLEAN", run("test", "SUCCESS", 1, 10)), want: Ready},
		{name: "a failure", node: node("BLOCKED", run("test", "FAILURE", 1, 10)), want: Failing},
		{name: "a failure re-run green is not a failure",
			node: node("CLEAN", run("test", "FAILURE", 1, 10), run("test", "SUCCESS", 1, 11)), want: Ready},
		{name: "the re-run wins even when listed first",
			node: node("CLEAN", run("test", "SUCCESS", 1, 11), run("test", "FAILURE", 1, 10)), want: Ready},
		{name: "the same name in two workflows is two checks",
			node: node("BLOCKED", run("e2e", "FAILURE", 1, 10), run("e2e", "SUCCESS", 2, 11)), want: Failing},
		{name: "cancelled is green", node: node("UNSTABLE", run("test", "CANCELLED", 1, 10)), want: Ready},
		{name: "in flight", node: node("BLOCKED", run("test", "", 1, 10)), want: Building},
		{name: "the stack gate is not a build", node: node("CLEAN", gate), want: Ready},
		{name: "parked on a person outranks a build",
			node: node("BLOCKED", run("test", "", 1, 10),
				status("UI Tests", "PENDING", "3 changes must be accepted as baseline")),
			want: WaitingMe},
		{name: "an unread pending status is a build",
			node: node("BLOCKED", status("UI Tests", "PENDING", "Build 12 in progress")), want: Building},
		{name: "needs a review nobody is asked for", node: node("BLOCKED", run("test", "SUCCESS", 1, 10)), want: Unasked},
		{name: "out for review with a person", node: node("BLOCKED"), edit: asks(`{"login": "sam"}`), want: WaitingReview},
		{name: "out for review with a team", node: node("BLOCKED"), edit: asks(`{"name": "backend"}`), want: WaitingReview},
		{name: "out for review with an open thread is mine", node: node("BLOCKED"),
			edit: openThread, want: Commented},
		{name: "out for review with its threads resolved", node: node("BLOCKED"),
			edit: func(n *github.Node) {
				if err := json.Unmarshal([]byte(`{"reviewThreads": {"nodes": [{"isResolved": true}]}}`), n); err != nil {
					panic(err)
				}
			}, want: Unasked},
		{name: "approved and still blocked is mine", node: node("BLOCKED"),
			edit: func(n *github.Node) { n.ReviewDecision = "APPROVED" }, want: WaitingMe},
		{name: "a draft is blocked by itself", node: node("BLOCKED"),
			edit: func(n *github.Node) { n.IsDraft = true }, want: Ready},
		{name: "conflict", node: node("DIRTY"), want: Conflict},
		{name: "changes requested", node: node("BLOCKED"),
			edit: func(n *github.Node) { n.ReviewDecision = "CHANGES_REQUESTED" }, want: ChangesRequested},
		{name: "a reviewer who only commented hands it back", node: node("BLOCKED"),
			edit: reviewed("COMMENTED", "User", "sam", ""), want: Commented},
		{name: "a dismissed approval hands it back", node: node("BLOCKED"),
			edit: reviewed("DISMISSED", "User", "sam", ""), want: Commented},
		{name: "asked again, it is theirs", node: node("BLOCKED"),
			edit: reviewed("COMMENTED", "User", "sam", "sam"), want: WaitingReview},
		{name: "a bot's comments are not a review", node: node("BLOCKED"),
			edit: reviewed("COMMENTED", "Bot", "cursor", ""), want: Unasked},
		{name: "my own replies are not a review", node: node("BLOCKED"),
			edit: reviewed("COMMENTED", "User", "me", ""), want: Unasked},
		{name: "a push since the comments still has to be asked about", node: node("BLOCKED"),
			edit: func(n *github.Node) { reviewed("COMMENTED", "User", "sam", "")(n); n.HeadRefOid = "newer" },
			want: Unasked},
		{name: "changes requested by someone not asked again", node: node("BLOCKED"),
			edit: reviewed("CHANGES_REQUESTED", "User", "sam", "alex"), want: ChangesRequested},
		{name: "whoever requested changes, asked again, has the move", node: node("BLOCKED"),
			edit: reviewed("CHANGES_REQUESTED", "User", "sam", "sam"), want: WaitingReview},
		{name: "a comment outranks a build", node: node("BLOCKED", run("test", "", 1, 10)),
			edit: reviewed("COMMENTED", "User", "sam", ""), want: Commented},
		{name: "an open thread outranks a build", node: node("BLOCKED", run("test", "", 1, 10)),
			edit: openThread, want: Commented},
		{name: "an open thread outranks a baseline to accept",
			node: node("BLOCKED", status("UI Tests", "PENDING", "3 changes must be accepted as baseline")),
			edit: openThread, want: Commented},
		{name: "an open thread outranks ready", node: node("CLEAN"), edit: openThread, want: Commented},
		{name: "an open thread on a draft is mine", node: node("DRAFT"),
			edit: func(n *github.Node) { openThread(n); n.IsDraft = true }, want: Commented},
		{name: "a failure outranks an open thread", node: node("BLOCKED", run("test", "FAILURE", 1, 10)),
			edit: openThread, want: Failing},
		{name: "queued outranks an open thread", node: node("CLEAN"),
			edit: func(n *github.Node) { openThread(n); n.IsInMergeQueue = true }, want: Queued},
		{name: "a failure outranks a conflict", node: node("DIRTY", run("test", "FAILURE", 1, 10)), want: Failing},
		{name: "queued outranks everything open", node: node("BLOCKED", run("test", "FAILURE", 1, 10)),
			edit: func(n *github.Node) { n.IsInMergeQueue = true }, want: Queued},
		{name: "merged", node: node("CLEAN"), edit: func(n *github.Node) { n.State = "MERGED" }, want: Merged},
		{name: "mergeability not computed yet", node: node(""), want: Unknown},
	}
	for _, c := range cases {
		if c.edit != nil {
			c.edit(&c.node)
		}
		if got := Authored(c.node).Status; got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestRequestForChangesIsUnresolvedUntilAskedAgain(t *testing.T) {
	for asked, want := range map[string]int{"": 1, "alex": 1, "sam": 0} {
		n := node("BLOCKED")
		reviewed("CHANGES_REQUESTED", "User", "sam", asked)(&n)
		if got := Authored(n).Unresolved; got != want {
			t.Errorf("asked %q: %d unresolved, want %d", asked, got, want)
		}
	}
}

func TestChecksNameWhatIsWrong(t *testing.T) {
	checks := Authored(node("BLOCKED",
		run("lint", "FAILURE", 1, 10), run("build", "FAILURE", 1, 10), run("test", "SUCCESS", 1, 10),
		status("UI Review", "PENDING", "Awaiting 2 approvals"))).Checks
	want := Checks{Pass: 1, Fail: 2, Awaiting: 1,
		Failing: []string{"build", "lint"}, AwaitingOn: []string{"UI Review"}}
	if !reflect.DeepEqual(checks, want) {
		t.Errorf("got %+v, want %+v", checks, want)
	}
}

func TestDraftChangesOnlyHowReadyRenders(t *testing.T) {
	if l := (PR{Status: Ready, IsDraft: true}).Label(); l.Letter != "D" {
		t.Errorf("a ready draft renders %q", l.Letter)
	}
	if l := (PR{Status: Failing, IsDraft: true}).Label(); l.Letter != "F" {
		t.Errorf("a failing draft renders %q", l.Letter)
	}
}

func TestForkBranchesDoNotCollide(t *testing.T) {
	n := node("CLEAN")
	n.IsCrossRepository = true
	n.HeadRepositoryOwner = &github.Actor{Login: "someone"}
	if head := Authored(n).Head; head != "someone:a" {
		t.Errorf("head = %q", head)
	}
}

func TestStacks(t *testing.T) {
	open := func(repo string, number int, head, base string) PR {
		return PR{Repo: repo, Number: number, State: "OPEN", Head: head, Base: base}
	}
	// 30 was restacked beneath 10, so the lowest number is not the bottom.
	prs := []PR{
		open("o/r", 10, "b", "a"),
		open("o/r", 20, "c", "b"),
		open("o/r", 30, "a", "main"),
		open("o/r", 40, "lone", "main"),
		// The same numbers and branch names in another repository are no relation.
		open("o/other", 10, "b", "a"),
		// An old closed pull request on a branch that now carries 30.
		{Repo: "o/r", Number: 5, State: "CLOSED", Head: "a", Base: "main"},
	}
	s := BuildStacks(prs)

	if got := s.BottomOf(prs[1]).Number; got != 30 {
		t.Errorf("bottom of 20 is %d", got)
	}
	if got := s.StackOf(prs[1]); !reflect.DeepEqual(got, []int{10, 20, 30}) {
		t.Errorf("stack of 20 is %v", got)
	}
	if got := s.StackOf(prs[3]); !reflect.DeepEqual(got, []int{40}) {
		t.Errorf("stack of 40 is %v", got)
	}
	if got := s.BottomOf(prs[4]); got.Repo != "o/other" || got.Number != 10 {
		t.Errorf("the other repository's 10 resolved to %s#%d", got.Repo, got.Number)
	}
	if got, _ := s.ByHead("o/r", "a"); got.Number != 30 {
		t.Errorf("branch a carries %d", got.Number)
	}
	if _, ok := s.ByHead("o/r", "main"); ok {
		t.Error("main carries a pull request")
	}
}

func TestStackSurvivesACycle(t *testing.T) {
	prs := []PR{
		{Repo: "o/r", Number: 1, State: "OPEN", Head: "a", Base: "b"},
		{Repo: "o/r", Number: 2, State: "OPEN", Head: "b", Base: "a"},
	}
	done := make(chan PR, 1)
	go func() { done <- BuildStacks(prs).BottomOf(prs[0]) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("BottomOf did not return")
	}
}

func TestKeepKnown(t *testing.T) {
	before := []PR{{Repo: "o/r", Number: 1, Status: WaitingReview}, {Repo: "o/r", Number: 2, Status: Unknown}}
	fresh := []PR{
		{Repo: "o/r", Number: 1, Status: Unknown},
		{Repo: "o/r", Number: 2, Status: Unknown},
		{Repo: "o/r", Number: 3, Status: Unknown},
		{Repo: "o/q", Number: 1, Status: Unknown},
	}
	KeepKnown(fresh, before)
	want := []string{WaitingReview, Unknown, Unknown, Unknown}
	for i, p := range fresh {
		if p.Status != want[i] {
			t.Errorf("%s#%d: %s, want %s", p.Repo, p.Number, p.Status, want[i])
		}
	}
}

func TestWatched(t *testing.T) {
	reviewedAt := func(oid string) func(*github.Node) {
		return func(n *github.Node) {
			load := fmt.Sprintf(`{"reviews": {"nodes": [{"commit": {"oid": %q}}]}}`, oid)
			if err := json.Unmarshal([]byte(load), n); err != nil {
				panic(err)
			}
		}
	}
	for name, c := range map[string]struct {
		edit      func(*github.Node)
		requested bool
		want      string
	}{
		"reviewed at the head":              {reviewedAt("head"), false, Reviewed},
		"the author pushed since":           {reviewedAt("older"), false, ReviewUpdated},
		"asked again outranks pushed since": {reviewedAt("older"), true, ReviewRequested},
		"never reviewed":                    {func(*github.Node) {}, false, ReviewRequested},
		"merged":                            {func(n *github.Node) { n.State = "MERGED"; reviewedAt("older")(n) }, false, Merged},
		"closed":                            {func(n *github.Node) { n.State = "CLOSED" }, true, Closed},
	} {
		n := github.Node{Number: 1, State: "OPEN", HeadRefName: "a", HeadRefOid: "head"}
		c.edit(&n)
		if got := Watched(n, c.requested).Status; got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// GitHub queues an auto-merge pull request itself and sends no notification,
// so one with nothing left to wait for is watched as closely as a build.
func TestAutoMergeReadyIsBusy(t *testing.T) {
	auto := func(n github.Node) github.Node {
		n.AutoMergeRequest = &struct {
			EnabledAt time.Time `json:"enabledAt"`
		}{}
		return n
	}
	queued := auto(node("CLEAN"))
	queued.IsInMergeQueue = true
	for name, c := range map[string]struct {
		n    github.Node
		want bool
	}{
		"approved and green":   {auto(node("CLEAN", run("ci", "SUCCESS", 1, 1))), true},
		"no auto-merge":        {node("CLEAN", run("ci", "SUCCESS", 1, 1)), false},
		"waiting on a review":  {auto(node("BLOCKED", run("ci", "SUCCESS", 1, 1))), false},
		"failing":              {auto(node("UNSTABLE", run("ci", "FAILURE", 1, 1))), false},
		"behind":               {auto(node("BEHIND")), false},
		"already in the queue": {queued, true},
	} {
		p := Authored(c.n)
		if p.Busy() != c.want {
			t.Errorf("%s: Busy() = %v, want %v", name, p.Busy(), c.want)
		}
	}
}
