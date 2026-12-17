package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMissingFileGivesDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Agent != "claude" || cfg.TasksDir == "" {
		t.Errorf("defaults not applied: %+v", cfg)
	}
}

func TestExampleParses(t *testing.T) {
	cfg, err := Load("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	repo, ok := cfg.Repo["owner/name"]
	if !ok {
		t.Fatalf("no owner/name section: %+v", cfg.Repo)
	}
	if !repo.Worktree {
		t.Error("the example repository is not marked for worktrees")
	}
	if len(repo.Copy) == 0 || len(repo.PreRemove) == 0 || len(repo.Panes.Work) != 3 || len(cfg.PanesFor("owner/name", "review")) != 2 {
		t.Errorf("repo section incomplete: %+v", repo)
	}
	if strings.HasPrefix(cfg.Roots[0], "~") {
		t.Errorf("root not expanded: %s", cfg.Roots[0])
	}
}

func TestRejectsWhatItDoesNotUnderstand(t *testing.T) {
	for name, body := range map[string]string{
		"unknown key":        "agnet: claude",
		"unknown nested key": "repos:\n  a/b:\n    worktre: true",
		"bad split":          "repos:\n  a/b:\n    panes:\n      review:\n        - split: diagonal",
		"unknown task type":  "repos:\n  a/b:\n    panes:\n      explore:\n        - command: x",
		"panes as a list":    "repos:\n  a/b:\n    panes:\n      - command: x",
	} {
		if _, err := Load(write(t, body)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestAnOldTOMLConfigIsNotSilentlyIgnored(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("agent = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(filepath.Join(dir, "config.yaml")); err == nil {
		t.Error("a config.toml with no config.yaml was ignored")
	}
}

func TestEmptyFileGivesDefaults(t *testing.T) {
	cfg, err := Load(write(t, ""))
	if err != nil || cfg.Agent != "claude" || len(cfg.Read.Hide) != 0 {
		t.Errorf("empty file: %+v, %v", cfg, err)
	}
}

func TestHideForAnAuthor(t *testing.T) {
	cfg, err := Load(write(t, `
read:
  hide:
    - 'everyone'
    - author: cursor
      patterns: ['cursor one', 'cursor two']
    - author: someone
      patterns: ['theirs']
`))
	if err != nil {
		t.Fatal(err)
	}
	for author, want := range map[string]string{
		"cursor": "everyone,cursor one,cursor two", "cursor[bot]": "everyone,cursor one,cursor two",
		"Cursor": "everyone,cursor one,cursor two", "alice": "everyone", "": "everyone",
	} {
		if got := strings.Join(cfg.Read.HideFor(author), ","); got != want {
			t.Errorf("%q: %s, want %s", author, got, want)
		}
	}
}

func TestPanesFor(t *testing.T) {
	pane := func(command string) []Pane { return []Pane{{Command: command}} }
	cfg := Config{
		Panes: Layouts{Work: pane("default work"), Review: pane("default review")},
		Repo: map[string]Repo{
			"o/both":  {Panes: Layouts{Work: pane("own work"), Review: pane("own review")}},
			"o/work":  {Panes: Layouts{Work: pane("own work")}},
			"o/plain": {},
		},
	}
	for _, c := range []struct{ repo, flow, want string }{
		{"o/both", "work", "own work"},
		{"o/both", "review", "own review"},
		{"o/work", "work", "own work"},
		{"o/work", "review", "default review"}, // its own work layout is not a review's
		{"o/plain", "work", "default work"},
		{"o/plain", "review", "default review"},
		{"o/unlisted", "work", "default work"},
		{"", "work", "default work"},
	} {
		if got := cfg.PanesFor(c.repo, c.flow); len(got) != 1 || got[0].Command != c.want {
			t.Errorf("%s %s: %+v, want %s", c.repo, c.flow, got, c.want)
		}
	}

	// With no review layout anywhere, a review is laid out as work is.
	cfg.Panes.Review = nil
	if got := cfg.PanesFor("o/work", "review"); got[0].Command != "own work" {
		t.Errorf("a review with no layout: %+v", got)
	}
	if got := cfg.PanesFor("o/plain", "review"); got[0].Command != "default work" {
		t.Errorf("a review with only a default work layout: %+v", got)
	}
	if got := (Config{}).PanesFor("o/plain", "work"); got != nil {
		t.Errorf("no layout at all: %+v", got)
	}
}
