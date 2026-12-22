package name

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestFit(t *testing.T) {
	for in, want := range map[string]string{
		"ts7": "ts7", "win-notice": "win-notice", "": "",
		"calendar-access":       "calendar",
		"notifications":         "notifictns",
		"transcription-notices": "transcrptn",
		"rhythmsbcdfgh":         "rhythmsbcd",
	} {
		if got := Fit(in); got != want || len(got) > LabelMax {
			t.Errorf("Fit(%q) = %q, want %q", in, got, want)
		}
	}
}

// answers is a name command that gives each answer in turn, and the last
// one from then on.
func answers(t *testing.T, list ...string) string {
	dir := t.TempDir()
	for i, a := range list {
		if err := os.WriteFile(filepath.Join(dir, string(rune('0'+i))), []byte(a), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return `cd "` + dir + `"; cat >>asked; f=$(ls [0-9] | head -1); cat $f; [ $(ls [0-9] | wc -l) -gt 1 ] && rm $f; true`
}

func TestLabel(t *testing.T) {
	for name, c := range map[string]struct {
		answers []string
		want    string
	}{
		"as asked":                       {[]string{"win-notice"}, "win-notice"},
		"tidied":                         {[]string{"Here it is:\n`SSO invite`\n"}, "sso-invite"},
		"too long, then not":             {[]string{"calendar-access", "cal-access"}, "cal-access"},
		"too long both times is cut":     {[]string{"calendar-access"}, "calendar"},
		"taken, then not":                {[]string{"ts7", "ts-rc"}, "ts-rc"},
		"taken both times is none":       {[]string{"ts7"}, ""},
		"cut down to one that is taken":  {[]string{"ts7-installation"}, ""},
		"prose is no label":              {[]string{"I would call this one the calendar"}, ""},
		"prose, then a label after all":  {[]string{"I would call this one the calendar", "cal"}, "cal"},
		"nothing said is nothing gained": {[]string{""}, ""},
	} {
		if got := Label(context.Background(), answers(t, c.answers...), "a task", []string{"ts7"}); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := Label(context.Background(), "echo oops; exit 1", "a task", nil); got != "" {
		t.Errorf("a failed command gave %q", got)
	}
	if got := Label(context.Background(), "", "a task", nil); got != "" {
		t.Errorf("no command gave %q", got)
	}
}
