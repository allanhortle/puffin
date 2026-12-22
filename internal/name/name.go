// Package name asks a small, quick model what to call things: a task's
// branch, and the label it goes by where there is little room.
package name

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	timeout = 30 * time.Second
	// More than this of a prompt says nothing more about what to call it.
	aboutLimit = 4000
	// LabelMax is the longest a label may be.
	LabelMax = 10
)

// Ask runs the name command, with its instructions in PUFFIN_NAME_PROMPT and
// what is to be named on stdin.
func Ask(ctx context.Context, command, instructions, about, more string) (string, error) {
	if len(about) > aboutLimit {
		about = about[:aboutLimit]
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	// Somewhere with nothing of the project in it to read.
	cmd.Dir = os.TempDir()
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "PUFFIN_NAME_PROMPT="+instructions)
	cmd.Stdin = strings.NewReader("Task: " + strconv.Quote(about) + "\n" + more)
	out, err := cmd.Output()
	return string(out), err
}

// LastLine is what a model answered, without the talk before it or the
// quotes around it.
func LastLine(answer string) string {
	var line string
	for _, l := range strings.Split(answer, "\n") {
		if l = strings.Trim(strings.TrimSpace(l), "`'\"."); l != "" {
			line = l
		}
	}
	return line
}

const labelPrompt = `You output a single short label for a piece of work, to tell it apart from
the others in a list. Nothing else.

Your ENTIRE response must be one line: the label. Do not answer the task,
think out loud, explain your choice, or add quotes or punctuation.

Rules:
- 10 characters MAX, the hyphen included (hard limit). Count them.
- 2 words, lowercase, joined by a hyphen: the thing it is about, then what
  about it. One word only when nothing else could be meant by it.
- one broad word is too vague: calendar, text, harness, database
- choose what a colleague would call it out loud, not the first words given
- no filler such as fix, add, update or review, unless nothing else fits
- short words, or the short form people really use: notif, config, auth, cal.
  Never drop letters to make a word fit; pick a shorter word
- no ticket or pull request numbers
- not one of the labels already in use

Examples:
Task: "The bakery app prints the wrong oven temperature on receipts" -> oven-temp
Task: "Can you upgrade us to postgres 18" -> pg18
Task: "have a look at our old cron jobs and see what can be cleaned up" -> cron-clean
Task: "ABC-123 images uploaded from a phone come out sideways" -> img-rotate
Task: "Signing in with a passkey ignores the page you came from" -> passkey-to
`

// Label asks for a label, and again if what comes back is too long or taken.
// One still too long is cut down; one still taken is no label at all, as two
// tasks under one name are worse than a long name.
func Label(ctx context.Context, command, about string, taken []string) string {
	about = strings.TrimSpace(about)
	if command == "" || about == "" {
		return ""
	}
	more := ""
	if len(taken) > 0 {
		more = "Labels already in use: " + strings.Join(taken, ", ") + "\n"
	}
	label := ""
	for try := 0; try < 3; try++ {
		out, err := Ask(ctx, command, labelPrompt, about, more)
		if err != nil {
			break
		}
		line := LastLine(out)
		if len(strings.Fields(line)) > 3 {
			continue // prose, and no label
		}
		if label = clean(line); label == "" {
			continue
		}
		switch {
		case len(label) > LabelMax:
			more += label + " is " + strconv.Itoa(len(label)) + " characters. 10 is the most: use two shorter words.\n"
		case slices.Contains(taken, label):
			more += label + " is already in use.\n"
		default:
			return label
		}
	}
	if label = Fit(label); slices.Contains(taken, label) {
		return ""
	}
	return label
}

var notLabel = regexp.MustCompile(`[^a-z0-9]+`)

func clean(s string) string {
	return strings.Trim(notLabel.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// Fit cuts a label down to LabelMax: whole words from the end while there
// are any to spare, since the first says most, then vowels, then letters.
func Fit(label string) string {
	for len(label) > LabelMax {
		cut := strings.LastIndex(label, "-")
		if cut < 0 {
			break
		}
		label = label[:cut]
	}
	for i := len(label) - 1; i > 0 && len(label) > LabelMax; i-- {
		if strings.IndexByte("aeiou", label[i]) >= 0 {
			label = label[:i] + label[i+1:]
		}
	}
	return label[:min(len(label), LabelMax)]
}
