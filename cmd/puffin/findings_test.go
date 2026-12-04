package main

import "testing"

func TestCardText(t *testing.T) {
	summary, more := cardText("### Screenshot step drops state\n\n**Medium Severity**\n\n\n<!-- x -->\n\nUse `shot --goto &lt;path&gt;`, see [`SKILL.md#L25`](https://github.com/o/r/blob/abc/SKILL.md#L25).\n")
	if summary != "Screenshot step drops state" {
		t.Errorf("summary = %q", summary)
	}
	if want := "Medium Severity\n\nUse `shot --goto <path>`, see `SKILL.md#L25`."; more != want {
		t.Errorf("more = %q, want %q", more, want)
	}
	if summary, more := cardText("just one line"); summary != "just one line" || more != "" {
		t.Errorf("one line became %q and %q", summary, more)
	}
}
