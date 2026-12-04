package store

import (
	"context"
	"time"
)

// Routine is what makes a task a routine: the agent conversation that knows
// what to watch, how long a reading stays fresh, and the last reading.
type Routine struct {
	// The agent's conversation. Each check runs on a copy of it.
	SessionID string `json:"session_id"`
	TTLSecs   int    `json:"ttl_secs"`
	// What a check may use with nobody there to ask.
	Tools string `json:"tools,omitempty"`
	// When the agent said it was set up. Nothing is checked before then.
	ReadyAt   string `json:"ready_at,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
	// Why the last check failed.
	Error    string `json:"error,omitempty"`
	Headline string `json:"headline,omitempty"`
	Report   string `json:"report,omitempty"`
	NewsAt   string `json:"news_at,omitempty"`
	SeenAt   string `json:"seen_at,omitempty"`
	// A check is running now. Known to the daemon, never stored.
	Checking bool `json:"checking,omitempty"`
}

// Ready says whether the routine has been set up, and so is checked.
func (r Routine) Ready() bool { return r.ReadyAt != "" }

// New says whether a check found news that I have not said I read. Stamps
// are all UTC and of one shape, so they compare as text.
func (r Routine) New() bool { return r.NewsAt != "" && r.NewsAt > r.SeenAt }

// Stale says whether the reading is older than it is allowed to be.
func (r Routine) Stale(now time.Time) bool {
	if !r.Ready() {
		return false
	}
	at, err := time.Parse(time.RFC3339, r.CheckedAt)
	return err != nil || now.Sub(at) >= time.Duration(r.TTLSecs)*time.Second
}

// CreateRoutine makes a task a routine.
func (s *Store) CreateRoutine(ctx context.Context, task int64, r Routine) error {
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO routine (task_id, session_id, ttl_secs) VALUES (?, ?, ?)`, task, r.SessionID, r.TTLSecs)
	return err
}

func (s *Store) routines(ctx context.Context) (map[int64]*Routine, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT task_id, session_id, ttl_secs, tools, coalesce(ready_at, ''), coalesce(checked_at, ''),
		       error, headline, report, coalesce(news_at, ''), coalesce(seen_at, '')
		FROM routine`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*Routine{}
	for rows.Next() {
		var task int64
		r := &Routine{}
		if err := rows.Scan(&task, &r.SessionID, &r.TTLSecs, &r.Tools, &r.ReadyAt, &r.CheckedAt,
			&r.Error, &r.Headline, &r.Report, &r.NewsAt, &r.SeenAt); err != nil {
			return nil, err
		}
		out[task] = r
	}
	return out, rows.Err()
}

// ReadyRoutine records that a routine is set up, and what its checks may
// use. The reading the agent took while setting up is the first, and I was
// there for it: the clock starts now, with nothing new.
func (s *Store) ReadyRoutine(ctx context.Context, task int64, tools, headline string, ttl int, now time.Time) error {
	at := stamp(now)
	_, err := s.DB.ExecContext(ctx, `
		UPDATE routine SET tools = ?, ready_at = ?, checked_at = ?, error = '',
		       headline = CASE WHEN ? = '' THEN headline ELSE ? END,
		       ttl_secs = CASE WHEN ? > 0 THEN ? ELSE ttl_secs END
		WHERE task_id = ?`, tools, at, at, headline, headline, ttl, ttl, task)
	return err
}

// SaveReading records a check that worked. One that found news is logged, so
// the log says when each routine last had something to say.
func (s *Store) SaveReading(ctx context.Context, task int64, changed bool, headline, report string, now time.Time) error {
	at := stamp(now)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		UPDATE routine SET checked_at = ?, error = '', headline = ?, report = ?,
		       news_at = CASE WHEN ? THEN ? ELSE news_at END
		WHERE task_id = ?`, at, headline, report, changed, at, task); err != nil {
		return err
	}
	if changed {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO event (at, task_id, kind, to_value) VALUES (?, ?, 'reading', ?)`,
			at, task, headline); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FailReading records a check that did not work. The last reading stays, and
// the routine is not tried again until this one has gone stale in its turn.
func (s *Store) FailReading(ctx context.Context, task int64, why string, now time.Time) error {
	_, err := s.DB.ExecContext(ctx,
		`UPDATE routine SET checked_at = ?, error = ? WHERE task_id = ?`, stamp(now), why, task)
	return err
}

// SeeRoutine records that I have read a routine's news, or with unseen that
// I have not after all.
func (s *Store) SeeRoutine(ctx context.Context, task int64, unseen bool, now time.Time) error {
	at := null(stamp(now))
	if unseen {
		at = null("")
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE routine SET seen_at = ? WHERE task_id = ?`, at, task)
	return err
}
