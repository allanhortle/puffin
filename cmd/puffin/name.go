package main

import (
	"context"
	"regexp"
	"strings"

	"github.com/allanhortle/puffin/internal/api"
	"github.com/allanhortle/puffin/internal/config"
	"github.com/allanhortle/puffin/internal/name"
	"github.com/allanhortle/puffin/internal/paths"
	"github.com/allanhortle/puffin/internal/task"
)

var issueID = regexp.MustCompile(`\b[A-Za-z]{2,10}-\d+\b`)

// wantsBranch says whether a new task will get a branch, and so is worth
// naming well: one in a repository worked in worktrees, or none at all, which
// falls to the default repository or to a task with no repository. A
// repository worked in place names its own session.
func wantsBranch(repos []api.RepoRef, bare bool) bool {
	if bare {
		return true
	}
	cfg, err := config.Load(paths.Config())
	if err != nil {
		return false
	}
	names := []string{cfg.DefaultRepo}
	if len(repos) > 0 {
		names = names[:0]
		for _, r := range repos {
			names = append(names, r.Name)
		}
	}
	for _, name := range names {
		if name == "" {
			return true
		}
		for full, rc := range cfg.Repo {
			if rc.Worktree && (full == name || strings.HasSuffix(full, "/"+name)) {
				return true
			}
		}
	}
	return false
}

// suggestName asks the configured name command what to call a task, with
// the configured instructions in PUFFIN_NAME_PROMPT and the task on stdin.
// Any failure is no suggestion: the task is then named by the prompt's words.
func suggestName(ctx context.Context, prompt string) string {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return ""
	}
	cfg, err := config.Load(paths.Config())
	if err != nil || cfg.NameCommand == "" {
		return ""
	}
	out, err := name.Ask(ctx, cfg.NameCommand, cfg.NamePrompt, prompt, "")
	if err != nil {
		return ""
	}
	return cleanName(out, prompt)
}

// cleanName makes a branch name of the command's answer: its last line, with
// the issue id the prompt names in front, if the answer left it off. A line
// of prose is no name.
func cleanName(answer, prompt string) string {
	line := name.LastLine(answer)
	if len(strings.Fields(line)) > 1 {
		return ""
	}
	branch := task.SlugifyName(line)
	if branch == "" {
		return ""
	}
	if id := strings.ToLower(issueID.FindString(prompt)); id != "" && !strings.Contains(branch, id) {
		branch = task.SlugifyName(id + "-" + branch)
	}
	return branch
}
