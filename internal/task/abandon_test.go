package task

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/allanhortle/puffin/internal/api"
	"github.com/allanhortle/puffin/internal/config"
	"github.com/allanhortle/puffin/internal/pr"
	"github.com/allanhortle/puffin/internal/store"
	"github.com/allanhortle/puffin/internal/tmux"
)

// workshop is a manager on a clone, a store and a tmux server of its own.
func workshop(t *testing.T) (m *Manager, clone string, git func(args ...string) string) {
	t.Helper()
	for _, need := range []string{"git", "tmux"} {
		if _, err := exec.LookPath(need); err != nil {
			t.Skip(need + " is not installed")
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clone = filepath.Join(root, "src", "r")
	git = func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", clone, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	if err := os.MkdirAll(clone, 0o755); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "first")

	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(root, "puffin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.SaveClone(ctx, "o/r", clone, "main"); err != nil {
		t.Fatal(err)
	}
	tm := tmux.Client{Socket: fmt.Sprintf("puffin-test-%d-%d", os.Getpid(), time.Now().UnixNano())}
	t.Cleanup(func() { tm.Run(context.Background(), "kill-server") })
	cfg := config.Config{TasksDir: filepath.Join(root, "tasks"), Agent: "true",
		Repo: map[string]config.Repo{"o/r": {Worktree: true}}}
	return New(cfg, st, tm), clone, git
}

func nothingLeft(t *testing.T, m *Manager, git func(...string) string) {
	t.Helper()
	ctx := context.Background()
	if tasks, err := m.store.Tasks(ctx); err != nil || len(tasks) != 0 {
		t.Errorf("tasks left: %+v, %v", tasks, err)
	}
	if counts, err := m.store.Counts(ctx); err != nil || counts.OpenTasks != 0 || counts.Worktrees != 0 {
		t.Errorf("counts: %+v, %v", counts, err)
	}
	if left, _ := os.ReadDir(m.cfg.TasksDir); len(left) != 0 {
		t.Errorf("directories left: %v", left)
	}
	if trees := git("worktree", "list"); strings.Count(trees, "\n") != 1 {
		t.Errorf("worktrees left:\n%s", trees)
	}
}

func TestNewThatFailsLeavesNothing(t *testing.T) {
	m, clone, git := workshop(t)
	ctx := context.Background()
	// A file that cannot be copied stops it once the worktree is made.
	secret := filepath.Join(clone, "secret")
	if err := os.WriteFile(secret, nil, 0o000); err != nil {
		t.Fatal(err)
	}
	repo := m.cfg.Repo["o/r"]
	repo.Copy = []string{"secret"}
	m.cfg.Repo["o/r"] = repo

	req := api.NewTask{Name: "thing", Repos: []api.RepoRef{{Name: "o/r"}}}
	if _, err := m.New(ctx, req); err == nil || strings.Contains(err.Error(), "could not be") {
		t.Fatalf("err = %v, want the copy's failure alone", err)
	}
	nothingLeft(t, m, git)

	// Asked again once it can work, it has the same name.
	if err := os.Chmod(secret, 0o600); err != nil {
		t.Fatal(err)
	}
	made, err := m.New(ctx, req)
	if err != nil || made.Slug != "thing" || len(made.Worktrees) != 1 {
		t.Fatalf("again: %+v, %v", made, err)
	}
	if !m.tmux.HasSession(ctx, "thing") {
		t.Error("it has no session")
	}
}

func TestNewThatFailsAfterItsWorktreeIsRecorded(t *testing.T) {
	m, _, git := workshop(t)
	// tmux refuses to split a pane beyond the room there is.
	panes := make([]config.Pane, 200)
	m.cfg.Panes.Work = panes
	_, err := m.New(context.Background(), api.NewTask{Name: "thing", Repos: []api.RepoRef{{Name: "o/r"}}})
	if err == nil {
		t.Fatal("no error")
	}
	nothingLeft(t, m, git)
	if m.tmux.HasSession(context.Background(), "thing") {
		t.Error("its session is still there")
	}
}

func TestReviewThatFailsLeavesNothing(t *testing.T) {
	m, clone, git := workshop(t)
	ctx := context.Background()
	git("checkout", "-q", "-b", "theirs") // in use, so no worktree can have it
	m.Lookup = func(context.Context, string, int) (pr.PR, error) {
		return pr.PR{Repo: "o/r", Number: 7, Head: "theirs", Base: "main", Title: "A thing", State: "OPEN", Author: "them", Status: pr.ReviewRequested}, nil
	}
	if _, err := m.Review(ctx, "o/r", 7, false, ""); err == nil {
		t.Fatal("no error")
	}
	nothingLeft(t, m, git)

	git("checkout", "-q", "main")
	made, err := m.Review(ctx, "o/r", 7, false, "")
	if err != nil || made.Slug != "review-7-a-thing" {
		t.Fatalf("again: %+v, %v (clone %s)", made, err, clone)
	}
}
