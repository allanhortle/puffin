-- What a task goes by where there is little room for its slug: ten
-- characters at most, or empty for the slug itself.
ALTER TABLE task ADD COLUMN label TEXT NOT NULL DEFAULT '';
