-- A task I have put to the bottom of the list by hand. What is kept is what
-- the task looked like when I did: its pull requests' statuses, open threads
-- and commits, and what its agent was doing. It is snoozed for as long as it
-- still looks like that, so anything moving wakes it with nothing to undo.
ALTER TABLE task ADD COLUMN snoozed TEXT;
