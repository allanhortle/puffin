-- A routine is a task that keeps an eye on something: an agent is told what
-- to watch, and is asked again whenever its last reading has gone stale. The
-- task itself is an ordinary one with no repository; this row is what makes
-- it a routine.
CREATE TABLE routine (
  task_id    INTEGER PRIMARY KEY REFERENCES task (id) ON DELETE CASCADE,
  session_id TEXT NOT NULL,             -- the agent's conversation, copied for each check
  ttl_secs   INTEGER NOT NULL,          -- how long a reading stays fresh
  tools      TEXT NOT NULL DEFAULT '',  -- what a check may use unattended
  ready_at   TEXT,                      -- when the agent said it was set up; NULL until then
  checked_at TEXT,                      -- when it was last read, or last failed to be
  error      TEXT NOT NULL DEFAULT '',  -- why the last check failed, or empty
  headline   TEXT NOT NULL DEFAULT '',
  report     TEXT NOT NULL DEFAULT '',
  news_at    TEXT,                      -- when a check last found news
  seen_at    TEXT                       -- when I last said I had read it
) STRICT;
