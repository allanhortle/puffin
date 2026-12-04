package main

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/allanhortle/puffin/internal/config"
	"github.com/allanhortle/puffin/internal/github"
	"github.com/allanhortle/puffin/internal/paths"
)

// card is one note to show in hunk, with whatever was said under it.
type card struct {
	// What it is, so that it is shown once: a thread's place among the pull
	// request's threads, and a reply's place in its thread.
	key     string
	path    string
	line    int
	old     bool // on the old side of the diff
	author  string
	summary string
	more    string
	replies []card
}

var (
	cardTag     = regexp.MustCompile(`(?s)<!--.*?-->|</?[a-zA-Z][^>]*>`)
	cardLink    = regexp.MustCompile(`!?\[([^\]]*)\]\([^)\s]*\)`)
	cardHeading = regexp.MustCompile(`(?m)^#{1,6}\s+`)
	cardBold    = regexp.MustCompile(`\*\*|__`)
	cardGap     = regexp.MustCompile(`\n(\s*\n)+`)
)

// cardText splits what somebody said into the line a card is headed with
// and the rest of it. hunk shows a note as plain text, so the Markdown that
// only reads well drawn is taken out: headings, bold, tags, and the
// addresses behind links.
func cardText(body string) (summary, more string) {
	body = cardTag.ReplaceAllString(body, "")
	body = cardLink.ReplaceAllString(body, "$1")
	body = cardHeading.ReplaceAllString(body, "")
	body = cardBold.ReplaceAllString(body, "")
	body = cardGap.ReplaceAllString(html.UnescapeString(body), "\n\n")
	summary, more, _ = strings.Cut(strings.TrimSpace(body), "\n")
	return strings.TrimSpace(summary), strings.TrimSpace(more)
}

// feed puts into the hunk showing a pull request the threads on GitHub
// about its lines. They are read once, as hunk opens, and shown as hunk
// becomes ready to take them.
type feed struct {
	repo   string
	number int
	// Whether the old side is the pull request's own base, which is the only
	// time a thread on a removed line has a line to go on.
	fromBase bool
	// Resolved threads too.
	resolved bool

	threads []card
	fetched bool
	// The id hunk gave each card shown, by its key.
	shown map[string]string
	// Threads on a line this diff has no hunk for: one the pull request did
	// not touch, or did before the point this diff starts from, or one that
	// has since gone.
	lost map[string]bool
}

func newFeed(repo string, number int, fromBase, resolved bool) *feed {
	return &feed{repo: repo, number: number, fromBase: fromBase, resolved: resolved,
		shown: map[string]string{}, lost: map[string]bool{}}
}

var notInDiff = regexp.MustCompile(`covers line|No diff file matches`)

// push shows every thread not yet shown. Anything that fails for a reason
// other than the line being outside the diff is tried again next time: it
// is most likely hunk not being ready, or closing.
func (f *feed) push(session string) {
	if !f.fetched {
		f.fetch()
	}
	ctx, cancel := timeout(noteTimeout)
	defer cancel()
	for _, t := range f.threads {
		f.show(ctx, session, t)
	}
}

// fetch reads the pull request's threads. A failure leaves none: the diff
// is still worth reading without them, and `puffin comments` will say why.
func (f *feed) fetch() {
	f.fetched = true
	ctx, cancel := timeout(readTimeout)
	defer cancel()
	d, err := github.New().Discuss(ctx, f.repo, f.number)
	if err != nil {
		return
	}
	cfg, _ := config.Load(paths.Config())
	said := func(c github.Comment) card {
		out := card{author: "@" + or(c.Author, "ghost")}
		out.summary, out.more = cardText(plainBody(c.Body, cfg.Read))
		if out.summary == "" {
			out.summary = "(nothing but a picture)"
		}
		return out
	}
	for i, t := range d.Threads {
		if t.Resolved && !f.resolved {
			continue
		}
		c := said(t.Comments[0])
		c.key, c.path, c.line, c.old = "thread:"+strconv.Itoa(i), t.Path, t.Line, t.Old
		if t.Resolved {
			c.author += " · resolved"
		}
		for j, reply := range t.Comments[1:] {
			r := said(reply)
			r.key = c.key + ":" + strconv.Itoa(j)
			c.replies = append(c.replies, r)
		}
		// A line that has since gone, or one of the base's when the old side
		// of this diff is something else, is nowhere this diff can show.
		if t.Line == 0 || t.Outdated || (t.Old && !f.fromBase) {
			f.lost[c.key] = true
			continue
		}
		f.threads = append(f.threads, c)
	}
}

// show puts a card and its replies into hunk, each once.
func (f *feed) show(ctx context.Context, session string, c card) {
	if f.lost[c.key] {
		return
	}
	type comment struct {
		FilePath  string `json:"filePath,omitempty"`
		NewLine   int    `json:"newLine,omitempty"`
		OldLine   int    `json:"oldLine,omitempty"`
		ReplyTo   string `json:"replyTo,omitempty"`
		Summary   string `json:"summary"`
		Rationale string `json:"rationale,omitempty"`
		Author    string `json:"author"`
	}
	// One at a time: hunk takes a batch whole or not at all, and one card
	// off the diff would keep every other out.
	apply := func(key string, c comment) bool {
		if f.shown[key] != "" {
			return true
		}
		batch, _ := json.Marshal(map[string][]comment{"comments": {c}})
		run := exec.CommandContext(ctx, "hunk", "session", "comment", "apply", session, "--stdin", "--json")
		run.Stdin = bytes.NewReader(batch)
		var said bytes.Buffer
		run.Stderr = &said
		out, err := run.Output()
		if err != nil {
			if notInDiff.Match(said.Bytes()) {
				f.lost[key] = true
			}
			return false
		}
		var reply struct {
			Result struct {
				Applied []struct {
					CommentID string `json:"commentId"`
				} `json:"applied"`
			} `json:"result"`
		}
		if json.Unmarshal(out, &reply) != nil || len(reply.Result.Applied) == 0 {
			return false
		}
		f.shown[key] = reply.Result.Applied[0].CommentID
		return true
	}

	root := comment{FilePath: c.path, Summary: c.summary, Rationale: c.more, Author: c.author}
	if c.old {
		root.OldLine = c.line
	} else {
		root.NewLine = c.line
	}
	if !apply(c.key, root) {
		return
	}
	for _, r := range c.replies {
		// In order: a reply that fails holds back the ones after it.
		if !apply(r.key, comment{ReplyTo: f.shown[c.key], Summary: r.summary, Rationale: r.more, Author: r.author}) {
			return
		}
	}
}

// unshown says, in a sentence, what could not be shown and where to read
// it.
func (f *feed) unshown() string {
	n := len(f.lost)
	if n == 0 {
		return ""
	}
	return plural(n, "thread is", "threads are") + " on lines this diff does not show: `puffin comments` has them"
}
