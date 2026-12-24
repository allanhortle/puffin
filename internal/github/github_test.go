package github

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type answers string

func (a answers) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(a)))}, nil
}

func answering(body string) *Client {
	c := New()
	c.token = "test"
	c.http.Transport = answers(body)
	return c
}

func TestFetchWatchedWithOneGone(t *testing.T) {
	refs := []Ref{{"o/gone", 1}, {"o/here", 2}, {"o/here", 3}}
	c := answering(`{"data":{"w0":null,"w1":{"pullRequest":{"number":2}},"w2":{"pullRequest":null}},
		"errors":[{"type":"NOT_FOUND","path":["w0"],"message":"no repository"},
		          {"type":"NOT_FOUND","path":["w2","pullRequest"],"message":"no pull request"}]}`)
	got, err := c.FetchWatched(context.Background(), "me", refs)
	if err != nil || len(got) != 1 || got[0].Number != 2 {
		t.Fatalf("got %+v, %v; want #2 alone", got, err)
	}
	if !c.missing[refs[0]] || c.missing[refs[1]] || !c.missing[refs[2]] {
		t.Errorf("missing: %v", c.missing)
	}
}

func TestFetchWatchedFailsOnAnythingElse(t *testing.T) {
	for name, body := range map[string]string{
		"another kind of error": `{"data":{"w0":null},"errors":[{"type":"FORBIDDEN","message":"no"}]}`,
		"both kinds":            `{"data":{"w0":null},"errors":[{"type":"NOT_FOUND","message":"gone"},{"message":"timeout"}]}`,
		"no data at all":        `{"errors":[{"type":"NOT_FOUND","message":"gone"}]}`,
	} {
		if got, err := answering(body).FetchWatched(context.Background(), "me", []Ref{{"o/r", 1}}); err == nil {
			t.Errorf("%s: got %v and no error", name, got)
		}
	}
}

// A search that was only half answered must not pass for the whole of it:
// what is missing from it is taken to be finished with.
func TestFetchPRsFailsOnAPartialAnswer(t *testing.T) {
	c := answering(`{"data":{"open":{"nodes":[]}},"errors":[{"type":"NOT_FOUND","message":"gone"}]}`)
	if _, err := c.FetchPRs(context.Background(), "me", time.Now()); err == nil {
		t.Error("no error")
	}
}
