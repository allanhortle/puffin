// Package config reads ~/.config/puffin/config.yaml. puffin sits above every
// repository, so what a worktree of one needs is written here, keyed by the
// repository's name, rather than in a file inside it.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/allanhortle/puffin/internal/paths"
)

type Config struct {
	// Directories scanned for the main clone of each repository.
	Roots []string `yaml:"roots"`
	// Where each task's directory is made.
	TasksDir string `yaml:"tasks_dir"`
	// The command an agent window runs.
	Agent string `yaml:"agent"`
	// The flag that lets the agent read a directory outside the one it starts
	// in. Empty means the agent has no such flag.
	AgentDirFlag string `yaml:"agent_dir_flag"`
	// The flag that has the agent carry on its last conversation in the
	// directory it starts in, for a session brought back. Empty means it
	// always starts afresh.
	AgentResumeFlag string `yaml:"agent_resume_flag"`
	// What names a new task, and so its branch, from its prompt: a shell
	// command given an instruction and the prompt on stdin, which answers
	// with the name. Empty names a task by its prompt's first words.
	NameCommand string `yaml:"name_command"`
	// The instructions the name command is run with, as PUFFIN_NAME_PROMPT.
	// The default command gives it to the model as its system prompt.
	NamePrompt string `yaml:"name_prompt"`
	// The flag that starts the agent's conversation under an id of puffin's
	// choosing, and the one that carries on the conversation with that id. A
	// routine needs both: its checks carry on the conversation that set
	// it up.
	AgentSessionFlag  string `yaml:"agent_session_flag"`
	AgentResumeIDFlag string `yaml:"agent_resume_id_flag"`
	// What the agent in a new routine is told, before what to watch. <task>
	// stands for the routine's name.
	RoutinePrompt string `yaml:"routine_prompt"`
	// What a routine's agent is asked at each check.
	RoutineCheckPrompt string `yaml:"routine_check_prompt"`
	// The shell command that runs one check, in the routine's directory. It
	// is given PUFFIN_SESSION, PUFFIN_TOOLS, PUFFIN_SCHEMA and PUFFIN_PROMPT,
	// and answers as `claude -p --output-format json` does.
	RoutineCommand string `yaml:"routine_command"`
	// How long a routine's reading stays fresh when it does not say: 30m, 4h, 1d.
	RoutineTTL string `yaml:"routine_ttl"`
	// What the agent in a new review task is asked to do.
	ReviewPrompt string `yaml:"review_prompt"`
	// What a task's agent is told, unasked, when one of its pull requests
	// goes red or stops merging, if it has finished its turn. <pr> stands for
	// the pull request, <checks> for the checks that failed and <base> for
	// the branch it conflicts with. Empty tells it nothing.
	FailingPrompt  string `yaml:"failing_prompt"`
	ConflictPrompt string `yaml:"conflict_prompt"`
	// The name of the tmux server to talk to, as given to `tmux -L`. Empty
	// means whichever server tmux would pick on its own.
	TmuxSocket string `yaml:"tmux_socket"`
	// The repository a new task is for when it is not started inside one.
	DefaultRepo string `yaml:"default_repo"`
	// How a window is laid out in any repository that does not say for
	// itself, for each type of task.
	Panes Layouts `yaml:"panes"`
	// Keyed by owner/name.
	Repo map[string]Repo `yaml:"repos"`
	// How `puffin read` shows a description.
	Read Read `yaml:"read"`
	// Where a task's ticket is, for the Stream Deck's key that opens it.
	Linear Linear `yaml:"linear"`
	// Whether the list and a session's status show each status's icon, which
	// takes the font puffin has them in: see the README.
	IconFont bool `yaml:"icon_font"`
	// A Stream Deck driven by Bitfocus Companion, as a board of tasks.
	Companion Companion `yaml:"companion"`
}

// Linear is where tickets are kept.
type Linear struct {
	// The workspace, as its address has it: linear.app/WORKSPACE.
	Workspace string `yaml:"workspace"`
	// The teams' keys, such as PROD: what a ticket's id starts with.
	Teams []string `yaml:"teams"`
}

// Companion is a Stream Deck under Bitfocus Companion showing the tasks, the
// ones waiting on me first, one to a key. Pressing a key goes to its task.
// Nothing is sent while URL is empty.
type Companion struct {
	// Where Companion answers, such as http://127.0.0.1:8000.
	URL string `yaml:"url"`
	// The page the keys are on.
	Page int `yaml:"page"`
	// The keys, in order, as "row/column" counted from 0.
	Keys []string `yaml:"keys"`
	// The custom variable the board is put in, as JSON keyed by
	// "row/column": puffin unless set. It must already be made in Companion.
	Variable string `yaml:"variable"`
	// Where puffin listens for a key's press, such as 127.0.0.1:7690. Each
	// button sends GET /press?row=$(this:row)&column=$(this:column) there.
	Listen string `yaml:"listen"`
	// The app brought to the front after a press, such as Ghostty.
	Focus string `yaml:"focus"`
	// A folder of status icons to use instead of puffin's, one PNG for each
	// status word named for it: ready.png, draft.png and so on.
	Icons string `yaml:"icons"`
	// A key, as "row/column", whose button is the design for all of them.
	// Whenever it changes in Companion it is copied over every other key.
	Master string `yaml:"master"`
}

// Repo is what a fresh worktree of one repository needs before it is usable,
// and what has to happen before it is taken away.
type Repo struct {
	// Whether work in this repository happens on branches, each in a
	// worktree of its own. Without it the repository is worked on in place:
	// a task there is a session in the clone itself, and nothing is made.
	Worktree bool `yaml:"worktree"`
	// Globs, relative to the main clone, copied into a new worktree.
	Copy []string `yaml:"copy"`
	// Shell commands run in a new worktree, in the pane whose command is
	// "<setup>", or the first pane when none is.
	Setup []string `yaml:"setup"`
	// Shell commands run in a worktree before it is removed.
	PreRemove []string `yaml:"pre_remove"`
	// How a window is laid out, for each type of task. A type left out is
	// laid out as the config's own panes say.
	Panes Layouts `yaml:"panes"`
}

// Layouts is a window's panes, in order, for each type of task.
type Layouts struct {
	// A task made to change something: from a prompt, adopted, or one of my
	// own pull requests picked back up.
	Work []Pane `yaml:"work"`
	// A task made to review somebody else's pull request.
	Review []Pane `yaml:"review"`
	// A routine's one window. It has no repository, so only the default
	// layout's is used.
	Routine []Pane `yaml:"routine"`
}

// For is the panes these layouts have for a task of the flow, with no
// falling back to another type.
func (l Layouts) For(flow string) []Pane {
	if flow == "review" {
		return l.Review
	}
	return l.Work
}

// PanesFor is how a window is laid out for a task of the flow in a
// repository, named owner/name. The repository's own layout for that type
// comes first, then the config's for that type, so a repository that only
// lays out its work still gets the reviews everything else does. A review
// with neither is laid out as work is. None at all means a single agent.
func (c Config) PanesFor(repo, flow string) []Pane {
	own := c.Repo[repo].Panes
	for _, panes := range [][]Pane{own.For(flow), c.Panes.For(flow), own.Work, c.Panes.Work} {
		if len(panes) > 0 {
			return panes
		}
	}
	return nil
}

type Pane struct {
	// "<agent>" stands for the configured agent command, and "<setup>" for the
	// repository's setup commands, which run only when the worktree is new.
	Command string `yaml:"command"`
	// "horizontal" or "vertical"; empty for the window's first pane.
	Split string `yaml:"split"`
	Focus bool   `yaml:"focus"`
}

// Read is what `puffin read` and `puffin comments` leave out.
type Read struct {
	// Regular expressions for what to cut out of a description or a comment
	// before it is drawn: a block a bot fills in, the buttons and signature
	// it ends every comment with. Nothing is hidden unless the config says so.
	Hide []Hide `yaml:"hide"`
}

// Hide is patterns to cut, from what anyone wrote or from what one author
// did. In the file it is a pattern alone, for anyone, or an author with a
// list of patterns.
type Hide struct {
	Author   string   `yaml:"author"`
	Patterns []string `yaml:"patterns"`
}

func (h *Hide) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		h.Patterns = []string{n.Value}
		return nil
	}
	type plain Hide
	return n.Decode((*plain)(h))
}

// HideFor is the patterns that apply to what author wrote: those for anyone,
// and those for that author. A bot's login is matched with or without its
// [bot], and in any case.
func (r Read) HideFor(author string) []string {
	who := func(s string) string { return strings.ToLower(strings.TrimSuffix(s, "[bot]")) }
	var out []string
	for _, h := range r.Hide {
		if h.Author == "" || who(h.Author) == who(author) {
			out = append(out, h.Patterns...)
		}
	}
	return out
}

// Load reads the file at path. A missing file is not an error: every setting
// has a default.
func Load(path string) (Config, error) {
	cfg := Config{Agent: "claude", AgentDirFlag: "--add-dir", AgentResumeFlag: "--continue", NameCommand: DefaultNameCommand, NamePrompt: DefaultNamePrompt, ReviewPrompt: "/code-review",
		AgentSessionFlag: "--session-id", AgentResumeIDFlag: "--resume", RoutinePrompt: DefaultRoutinePrompt,
		RoutineCheckPrompt: DefaultRoutineCheckPrompt, RoutineCommand: DefaultRoutineCommand, RoutineTTL: "1h",
		FailingPrompt: DefaultFailingPrompt, ConflictPrompt: DefaultConflictPrompt,
		TasksDir: paths.Tasks()}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		// The config was TOML once. Running on defaults instead of it would
		// be a quiet surprise.
		old := filepath.Join(filepath.Dir(path), "config.toml")
		if _, err := os.Stat(old); err == nil {
			return cfg, fmt.Errorf("%s is no longer read: puffin's config is %s now, in YAML; see config.example.yaml", old, path)
		}
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	// A misspelt key would otherwise be silently ignored.
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	layouts := map[string]Layouts{"the default": cfg.Panes}
	for name, repo := range cfg.Repo {
		layouts[fmt.Sprintf("repo %q", name)] = repo.Panes
	}
	for whose, l := range layouts {
		for flow, panes := range map[string][]Pane{"work": l.Work, "review": l.Review, "routine": l.Routine} {
			for i, pane := range panes {
				switch pane.Split {
				case "", "horizontal", "vertical":
				default:
					return cfg, fmt.Errorf("%s: %s %s pane %d: split must be horizontal or vertical, not %q",
						path, whose, flow, i+1, pane.Split)
				}
			}
		}
	}
	cfg.TasksDir = paths.Expand(cfg.TasksDir)
	for i, root := range cfg.Roots {
		cfg.Roots[i] = paths.Expand(root)
	}
	return cfg, nil
}

// DefaultNameCommand asks a small, quick model, with none of the user's
// settings, hooks, tools or MCP servers, and keeps no record of having asked.
// The flags are in this order because --allowedTools takes every word after
// it, up to the next flag, as a tool.
const DefaultRoutineCommand = `claude -p --resume "$PUFFIN_SESSION" --output-format json --allowedTools "$PUFFIN_TOOLS" --json-schema "$PUFFIN_SCHEMA" "$PUFFIN_PROMPT"`

const DefaultRoutinePrompt = `This task is a routine: something to keep an eye on, read again and again.
puffin will come back to this conversation whenever the last reading has gone
stale and ask you to check again, with nobody there to answer questions.

Set it up now:

1. Work out how to get the data, and take a first reading. Ask me if it is
   not clear what counts as news.
2. Write routine.md here: what is watched, exactly how to fetch it (tool
   names, queries, ids, date ranges), and the rule for what is news worth my
   attention and what is not.
3. Write readings.md here: a dated log of readings, starting with this one.
   It is your only memory from one check to the next, so keep it short and
   keep it current.
4. Show me the first reading.
5. Then run: puffin routine --ready --task <task> --headline "<the reading in a few words>" --tools "<tools>"
   A check may use only the tools named there, space separated. Name every
   MCP tool a check calls by its full name, and Read, Edit and Write for the
   two files. Leave out anything that changes data anywhere else.

What to watch:

`

// Each is typed to the agent as one line.
const (
	DefaultFailingPrompt  = `puffin: the build is failing on <pr>: <checks>. I may not be here, so ask me nothing. Find out why, fix it and push. If this branch did not cause it, say so and stop.`
	DefaultConflictPrompt = `puffin: <pr> conflicts with <base>. I may not be here, so ask me nothing. Bring it up to date with <base>, resolve the conflicts and push.`
)

const DefaultRoutineCheckPrompt = `Check again. Follow routine.md: take a new reading and compare it with readings.md, then add it to readings.md.

Answer with:
- changed: true only if there is news worth my attention by routine.md's rule. A number that moved as it always does is not news.
- headline: one line under 60 characters, the number first.
- report: a few lines of markdown. What moved, by how much, against what, and anything odd about the data.`

const DefaultNameCommand = `claude -p --model haiku --system-prompt "$PUFFIN_NAME_PROMPT" --no-session-persistence --tools "" --setting-sources "" --strict-mcp-config`

// DefaultNamePrompt is the auto_name system prompt from workmux.
const DefaultNamePrompt = `You output a single git branch name. Nothing else.

Your ENTIRE response must be one line: the branch name. Do not think out
loud, restate the task, explain your choice, or add any preamble, quotes,
punctuation, or trailing text. The first and only thing you write is the
branch name itself.

Rules:
- kebab-case (lowercase, hyphen-separated)
- 2-4 words, 40 characters MAX (hard limit)
- name the core task/feature, not the implementation details
- no feat/, fix/, chore/ prefixes
- if the prompt is a Linear dump, prefix with the lowercase identifier:
  hoth-123-short-title, prod-456-short-title

Examples:
Task: "I need permission to read that file. Once you grant it I can examine
the workmux config and help shorten the auto-naming prompt." -> shorten-auto-name-prompt
Task: "PROD-5259 build a team reporting page for admins" -> prod-5259-team-reporting
`
