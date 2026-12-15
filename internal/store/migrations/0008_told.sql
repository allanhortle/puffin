-- What a task's agent was last told about a pull request, unasked: the status
-- and the commit it had then. A build that is still red on the same commit is
-- not news to tell twice.
ALTER TABLE change ADD COLUMN told TEXT;

-- How many times a task's agent has been told something since I last went to
-- the task. There is a limit to that, so an agent that cannot fix what it is
-- told about stops being told, and waits for me.
ALTER TABLE task ADD COLUMN tells INTEGER NOT NULL DEFAULT 0;

-- Whatever is red today was red before agents were told anything, and is not
-- to be announced to every one of them at once.
UPDATE change SET told = status || ':' || coalesce(json_extract(snapshot, '$.head_sha'), '')
WHERE status IN ('FAILING', 'CONFLICT');
