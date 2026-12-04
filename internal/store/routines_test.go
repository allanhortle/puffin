package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestRoutine(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "puffin.db"))
	now := time.Unix(1_700_000_000, 0)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	routine := func() Routine {
		t.Helper()
		task, err := s.Task(ctx, "signups")
		must(err)
		if task.Routine == nil {
			t.Fatal("the task has lost its routine")
		}
		return *task.Routine
	}

	task := Task{Slug: "signups", Dir: "/tasks/signups", Flow: "work"}
	must(s.CreateTask(ctx, &task, now))
	must(s.CreateRoutine(ctx, task.ID, Routine{SessionID: "abc", TTLSecs: 3600}))

	r := routine()
	if r.Ready() || r.New() || r.Stale(now.Add(48*time.Hour)) {
		t.Fatalf("a routine not yet set up is never ready, new or stale: %+v", r)
	}

	must(s.ReadyRoutine(ctx, task.ID, "Read Edit", "120 this week", 0, now))
	r = routine()
	if !r.Ready() || r.New() || r.Tools != "Read Edit" || r.Headline != "120 this week" || r.TTLSecs != 3600 {
		t.Fatalf("set up, with its first reading already seen: %+v", r)
	}
	if r.Stale(now.Add(59 * time.Minute)) {
		t.Error("stale inside its ttl")
	}
	if !r.Stale(now.Add(time.Hour)) {
		t.Error("fresh once its ttl has passed")
	}

	// A check with nothing to say moves the clock and nothing else.
	must(s.SaveReading(ctx, task.ID, false, "121 this week", "flat", now.Add(time.Hour)))
	if r = routine(); r.New() || r.Headline != "121 this week" || r.Stale(now.Add(90*time.Minute)) {
		t.Fatalf("no news: %+v", r)
	}

	must(s.SaveReading(ctx, task.ID, true, "90 this week", "down a quarter", now.Add(2*time.Hour)))
	if r = routine(); !r.New() {
		t.Fatalf("news is new: %+v", r)
	}
	var logged int
	must(s.DB.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE kind = 'reading' AND task_id = ?`, task.ID).Scan(&logged))
	if logged != 1 {
		t.Errorf("only news is logged: %d readings", logged)
	}

	// A check that breaks keeps the reading, and the news with it.
	must(s.FailReading(ctx, task.ID, "not allowed a tool", now.Add(3*time.Hour)))
	if r = routine(); r.Error == "" || !r.New() || r.Headline != "90 this week" {
		t.Fatalf("a failed check: %+v", r)
	}

	must(s.SeeRoutine(ctx, task.ID, false, now.Add(4*time.Hour)))
	if r = routine(); r.New() {
		t.Fatalf("read, so no longer new: %+v", r)
	}
	must(s.SeeRoutine(ctx, task.ID, true, now.Add(4*time.Hour)))
	if r = routine(); !r.New() {
		t.Fatalf("unread again: %+v", r)
	}

	// The next news is new whatever was read before it.
	must(s.SeeRoutine(ctx, task.ID, false, now.Add(4*time.Hour)))
	must(s.SaveReading(ctx, task.ID, true, "60 this week", "down again", now.Add(5*time.Hour)))
	if r = routine(); !r.New() || r.Error != "" {
		t.Fatalf("news after reading: %+v", r)
	}

	// A routine is never finished by the sweep's rule: it has no pull request.
	done, err := s.CompleteTasks(ctx, now)
	must(err)
	if len(done) != 0 {
		t.Errorf("completed %v", done)
	}
}
