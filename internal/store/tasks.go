package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const (
	TaskOpen      = "open"
	TaskDone      = "done"
	TaskDiscarded = "discarded"
)

// ErrNoTask means no live task has that slug.
var ErrNoTask = errors.New("no such task")

type Repo struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"` // owner/name
	Path          string `json:"path,omitempty"`
	DefaultBranch string `json:"default_branch,omitempty"`
}

type Worktree struct {
	ID     int64  `json:"id"`
	TaskID int64  `json:"task_id"`
	Repo   Repo   `json:"repo"`
	Path   string `json:"path"`
	Ref    string `json:"ref,omitempty"`
}

// TaskChange is a branch a task owns and, once it has one, its pull request.
type TaskChange struct {
	ID     int64  `json:"-"`
	Repo   string `json:"repo"`
	Head   string `json:"head"`
	Base   string `json:"base,omitempty"`
	Title  string `json:"title,omitempty"`
	Number int    `json:"number,omitempty"`
	State  string `json:"state"`
	Status string `json:"status"`
	// Review threads nobody has resolved.
	Unresolved int  `json:"unresolved,omitempty"`
	IsDraft    bool `json:"is_draft,omitempty"`
	// Whose pull request it is, when it is somebody else's that I review.
	Author string `json:"author,omitempty"`
	// The commit it is on, once it has a pull request.
	HeadSHA string `json:"head_sha,omitempty"`
	// When it took the status it has now.
	StatusAt string `json:"status_at,omitempty"`
	// The checks that are red on that commit, by name.
	Failing []string `json:"failing,omitempty"`
	// The status and commit its task's agent was last told of, unasked.
	Told string `json:"-"`
}

type Task struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	// What it goes by where there is little room: ten characters at most, or
	// empty for the slug.
	Label string `json:"label,omitempty"`
	Dir   string `json:"dir"`
	Title string `json:"title,omitempty"`
	Flow  string `json:"flow"`
	// The task lives in a directory it does not own, which is never removed.
	InPlace   bool   `json:"in_place,omitempty"`
	State     string `json:"state"`
	LinearID  string `json:"linear_id,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	CreatedAt string `json:"created_at"`
	// What the task looked like when it was snoozed, or empty. It is only
	// still snoozed while it looks the same.
	Snooze string `json:"snooze,omitempty"`
	// How many times its agent has been told something, unasked, since I
	// last went to it.
	Tells int `json:"-"`
	// What the task's agents are doing, the most pressing of them: waiting,
	// working or done. Read from tmux when the task is listed, never stored.
	Agent string `json:"agent,omitempty"`
	// Set when the task is a routine: something watched, not something made.
	Routine   *Routine     `json:"routine,omitempty"`
	Reads     []Repo       `json:"reads"`
	Worktrees []Worktree   `json:"worktrees"`
	Changes   []TaskChange `json:"changes"`
}

// SaveClone records where a repository's main clone is.
func (s *Store) SaveClone(ctx context.Context, name, path, defaultBranch string) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO repo (name_with_owner, main_clone_path, default_branch) VALUES (?, ?, ?)
		ON CONFLICT (name_with_owner) DO UPDATE
		SET main_clone_path = excluded.main_clone_path, default_branch = excluded.default_branch`,
		name, path, defaultBranch)
	return err
}

// Repos is every repository with a known clone.
func (s *Store) Repos(ctx context.Context) ([]Repo, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, name_with_owner, main_clone_path, coalesce(default_branch, '')
		FROM repo WHERE main_clone_path IS NOT NULL ORDER BY name_with_owner`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Repo
	for rows.Next() {
		var r Repo
		if err := rows.Scan(&r.ID, &r.Name, &r.Path, &r.DefaultBranch); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SlugTaken reports whether a task that still has its directory uses slug.
func (s *Store) SlugTaken(ctx context.Context, slug string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx,
		`SELECT count(*) FROM task WHERE slug = ? AND swept_at IS NULL`, slug).Scan(&n)
	return n > 0, err
}

// CreateTask inserts t, with the repositories its root agent may read, and
// fills in its id.
func (s *Store) CreateTask(ctx context.Context, t *Task, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t.CreatedAt = stamp(now)
	t.State = TaskOpen
	res, err := tx.ExecContext(ctx, `
		INSERT INTO task (slug, dir, title, flow, linear_id, prompt, created_at, in_place)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		t.Slug, t.Dir, t.Title, t.Flow, null(t.LinearID), t.Prompt, t.CreatedAt, t.InPlace)
	if err != nil {
		return err
	}
	if t.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	for _, r := range t.Reads {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO task_repo (task_id, repo_id) VALUES (?, ?)`, t.ID, r.ID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO event (at, task_id, kind, to_value) VALUES (?, ?, 'task', ?)`,
		t.CreatedAt, t.ID, TaskOpen); err != nil {
		return err
	}
	return tx.Commit()
}

// RenameTask changes a task's slug, and drops its label: the new name was
// chosen, and is the one to show. Its directory keeps the path it was made
// with.
func (s *Store) RenameTask(ctx context.Context, id int64, slug string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE task SET slug = ?, label = '' WHERE id = ?`, slug, id)
	return err
}

// LabelTask sets what a task goes by where there is little room.
func (s *Store) LabelTask(ctx context.Context, id int64, label string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE task SET label = ? WHERE id = ?`, label, id)
	return err
}

// LabelNew is LabelTask for a label nobody chose: it gives way to one that
// was, and to a new name, made while it was being thought of.
func (s *Store) LabelNew(ctx context.Context, id int64, slug, label string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE task SET label = ? WHERE id = ? AND slug = ? AND label = ''`, label, id, slug)
	return err
}

// Find is the task of that name: its slug, or failing that the label it is
// listed under.
func Find(tasks []Task, name string) (Task, bool) {
	for _, t := range tasks {
		if t.Slug == name {
			return t, true
		}
	}
	for _, t := range tasks {
		if name != "" && t.Label == name {
			return t, true
		}
	}
	return Task{}, false
}

// Tasks is every task that still has its directory, oldest first.
func (s *Store) Tasks(ctx context.Context) ([]Task, error) {
	return s.tasks(ctx, `swept_at IS NULL`)
}

// TasksSince is every task something has happened to since then, swept or
// not, oldest first: one made or closed, or one whose pull requests changed
// status, which is what a push, a review or a merge each does.
//
// A swept task no longer owns its pull requests, so they are found through
// the log, which goes on saying whose each status change was.
func (s *Store) TasksSince(ctx context.Context, since time.Time) ([]Task, error) {
	at := stamp(since)
	tasks, err := s.tasks(ctx, `created_at >= ? OR closed_at >= ?
		OR id IN (SELECT task_id FROM event WHERE at >= ? AND task_id IS NOT NULL)`, at, at, at)
	if err != nil {
		return nil, err
	}
	for i := range tasks {
		if len(tasks[i].Changes) > 0 {
			continue
		}
		if tasks[i].Changes, err = s.loggedChanges(ctx, tasks[i].ID); err != nil {
			return nil, err
		}
	}
	return tasks, nil
}

// loggedChanges is the pull requests the log has a task changing the status
// of, as they are now.
func (s *Store) loggedChanges(ctx context.Context, task int64) ([]TaskChange, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT r.name_with_owner, c.head_ref, c.base_ref, coalesce(c.pr_number, 0), c.state, c.status,
		       coalesce(json_extract(c.snapshot, '$.unresolved'), 0), c.is_draft,
		       CASE WHEN c.role = 'reviewer' THEN coalesce(c.author, '') ELSE '' END,
		       coalesce(json_extract(c.snapshot, '$.head_sha'), ''),
		       coalesce((SELECT max(e.at) FROM event e WHERE e.change_id = c.id AND e.kind = 'status'), '')
		FROM change c JOIN repo r ON r.id = c.repo_id
		WHERE c.id IN (SELECT change_id FROM event WHERE task_id = ? AND change_id IS NOT NULL)
		ORDER BY c.id`, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	changes := []TaskChange{}
	for rows.Next() {
		var c TaskChange
		if err := rows.Scan(&c.Repo, &c.Head, &c.Base, &c.Number, &c.State, &c.Status,
			&c.Unresolved, &c.IsDraft, &c.Author, &c.HeadSHA, &c.StatusAt); err != nil {
			return nil, err
		}
		changes = append(changes, c)
	}
	return changes, rows.Err()
}

// SetSnooze snoozes a task as it looks now, or with nothing wakes it.
func (s *Store) SetSnooze(ctx context.Context, id int64, looks string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE task SET snoozed = ? WHERE id = ?`, null(looks), id)
	return err
}

// Told records what a task's agent has just been told, unasked: for each of
// its pull requests, by id, the status and commit it was told of. It counts
// as one telling.
func (s *Store) Told(ctx context.Context, task int64, told map[int64]string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for change, what := range told {
		if _, err := tx.ExecContext(ctx, `UPDATE change SET told = ? WHERE id = ?`, what, change); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task SET tells = tells + 1 WHERE id = ?`, task); err != nil {
		return err
	}
	return tx.Commit()
}

// ForgetTells lets a task's agent be told things again from the start: I have
// been to the task since.
func (s *Store) ForgetTells(ctx context.Context, task int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE task SET tells = 0 WHERE id = ?`, task)
	return err
}

// SweptTask is the task last swept away under that slug.
func (s *Store) SweptTask(ctx context.Context, slug string) (Task, error) {
	tasks, err := s.tasks(ctx,
		`id = (SELECT max(id) FROM task WHERE slug = ? AND swept_at IS NOT NULL)`, slug)
	if err != nil {
		return Task{}, err
	}
	if len(tasks) == 0 {
		return Task{}, ErrNoTask
	}
	return tasks[0], nil
}

func (s *Store) tasks(ctx context.Context, where string, args ...any) ([]Task, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, slug, dir, title, flow, state, coalesce(linear_id, ''), prompt, created_at, in_place,
		       coalesce(snoozed, ''), tells, label
		FROM task WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	var tasks []Task
	for rows.Next() {
		t := Task{Reads: []Repo{}, Worktrees: []Worktree{}, Changes: []TaskChange{}}
		if err := rows.Scan(&t.ID, &t.Slug, &t.Dir, &t.Title, &t.Flow, &t.State,
			&t.LinearID, &t.Prompt, &t.CreatedAt, &t.InPlace, &t.Snooze, &t.Tells, &t.Label); err != nil {
			rows.Close()
			return nil, err
		}
		tasks = append(tasks, t)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	byID := map[int64]*Task{}
	for i := range tasks {
		byID[tasks[i].ID] = &tasks[i]
	}

	reads, err := s.DB.QueryContext(ctx, `
		SELECT tr.task_id, r.id, r.name_with_owner, coalesce(r.main_clone_path, ''), coalesce(r.default_branch, '')
		FROM task_repo tr JOIN repo r ON r.id = tr.repo_id ORDER BY r.name_with_owner`)
	if err != nil {
		return nil, err
	}
	for reads.Next() {
		var task int64
		var r Repo
		if err := reads.Scan(&task, &r.ID, &r.Name, &r.Path, &r.DefaultBranch); err != nil {
			reads.Close()
			return nil, err
		}
		if t := byID[task]; t != nil {
			t.Reads = append(t.Reads, r)
		}
	}
	if err := reads.Close(); err != nil {
		return nil, err
	}

	routines, err := s.routines(ctx)
	if err != nil {
		return nil, err
	}
	for id, r := range routines {
		if t := byID[id]; t != nil {
			t.Routine = r
		}
	}

	worktrees, err := s.LiveWorktrees(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range worktrees {
		if t := byID[w.TaskID]; t != nil {
			t.Worktrees = append(t.Worktrees, w)
		}
	}

	changes, err := s.DB.QueryContext(ctx, `
		SELECT c.task_id, c.id, r.name_with_owner, c.head_ref, c.base_ref, c.title, coalesce(c.pr_number, 0), c.state, c.status,
		       coalesce(json_extract(c.snapshot, '$.unresolved'), 0), c.is_draft,
		       CASE WHEN c.role = 'reviewer' THEN coalesce(c.author, '') ELSE '' END,
		       coalesce(json_extract(c.snapshot, '$.head_sha'), ''),
		       coalesce((SELECT max(e.at) FROM event e WHERE e.change_id = c.id AND e.kind = 'status'), ''),
		       coalesce(json_extract(c.snapshot, '$.checks.failing'), '[]'), coalesce(c.told, '')
		FROM change c JOIN repo r ON r.id = c.repo_id
		WHERE c.task_id IS NOT NULL ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	defer changes.Close()
	for changes.Next() {
		var task int64
		var c TaskChange
		var failing string
		if err := changes.Scan(&task, &c.ID, &c.Repo, &c.Head, &c.Base, &c.Title, &c.Number, &c.State, &c.Status,
			&c.Unresolved, &c.IsDraft, &c.Author, &c.HeadSHA, &c.StatusAt, &failing, &c.Told); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(failing), &c.Failing) // none is as good as unreadable
		if t := byID[task]; t != nil {
			t.Changes = append(t.Changes, c)
		}
	}
	return tasks, changes.Err()
}

// Task is the live task with that slug.
func (s *Store) Task(ctx context.Context, slug string) (Task, error) {
	tasks, err := s.Tasks(ctx)
	if err != nil {
		return Task{}, err
	}
	if t, ok := Find(tasks, slug); ok {
		return t, nil
	}
	return Task{}, ErrNoTask
}

// LiveWorktrees is every worktree that has not been removed.
func (s *Store) LiveWorktrees(ctx context.Context) ([]Worktree, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT w.id, w.task_id, w.path, coalesce(w.current_ref, ''),
		       r.id, r.name_with_owner, coalesce(r.main_clone_path, ''), coalesce(r.default_branch, '')
		FROM worktree w JOIN repo r ON r.id = w.repo_id
		WHERE w.removed_at IS NULL ORDER BY w.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Worktree
	for rows.Next() {
		var w Worktree
		if err := rows.Scan(&w.ID, &w.TaskID, &w.Path, &w.Ref,
			&w.Repo.ID, &w.Repo.Name, &w.Repo.Path, &w.Repo.DefaultBranch); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// AddWorktree records a new worktree on branch, and that the task owns the
// branch. A branch that already has a row, because its pull request has been
// seen, keeps everything but its owner.
func (s *Store) AddWorktree(ctx context.Context, w *Worktree, base string, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `
		INSERT INTO worktree (task_id, repo_id, path, current_ref, created_at) VALUES (?, ?, ?, ?, ?)`,
		w.TaskID, w.Repo.ID, w.Path, null(w.Ref), stamp(now))
	if err != nil {
		return err
	}
	if w.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO change (repo_id, head_ref, base_ref, task_id, role) VALUES (?, ?, ?, ?, 'author')
		ON CONFLICT (repo_id, head_ref) DO UPDATE SET task_id = excluded.task_id`,
		w.Repo.ID, w.Ref, base, w.TaskID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetWorktreeRef records the branch a worktree has checked out, and claims
// that branch for the worktree's task if nothing owns it yet: a branch made
// inside a task's worktree is that task's work, whether or not it has a pull
// request.
func (s *Store) SetWorktreeRef(ctx context.Context, w Worktree, ref string) error {
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE worktree SET current_ref = ? WHERE id = ?`, null(ref), w.ID); err != nil {
		return err
	}
	if ref == "" {
		return nil
	}
	// Its base is not known until GitHub says what the pull request targets.
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO change (repo_id, head_ref, base_ref, task_id, role) VALUES (?, ?, '', ?, 'author')
		ON CONFLICT (repo_id, head_ref) DO NOTHING`,
		w.Repo.ID, ref, w.TaskID); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE change SET task_id = ? WHERE repo_id = ? AND head_ref = ? AND task_id IS NULL`,
		w.TaskID, w.Repo.ID, ref)
	return err
}

// LocalBranch is a branch a task owns that has no pull request.
type LocalBranch struct {
	ChangeID      int64
	Clone         string
	DefaultBranch string
	Head          string
}

func (s *Store) LocalBranches(ctx context.Context) ([]LocalBranch, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT c.id, r.main_clone_path, coalesce(r.default_branch, ''), c.head_ref
		FROM change c JOIN repo r ON r.id = c.repo_id
		WHERE c.pr_number IS NULL AND r.main_clone_path IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LocalBranch
	for rows.Next() {
		var b LocalBranch
		if err := rows.Scan(&b.ChangeID, &b.Clone, &b.DefaultBranch, &b.Head); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GiveChange hands a branch, and its pull request with it, to another task.
func (s *Store) GiveChange(ctx context.Context, id, task int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE change SET task_id = ? WHERE id = ?`, task, id)
	return err
}

func (s *Store) DeleteChange(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM change WHERE id = ?`, id)
	return err
}

func (s *Store) RemoveWorktree(ctx context.Context, id int64, now time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE worktree SET removed_at = ? WHERE id = ?`, stamp(now), id)
	return err
}

// LinkStacks gives every pull request in a stack to the task that owns any
// one of them. A branch stacked on a task's branch is the same piece of work,
// whether or not a worktree was ever standing on it when a cycle ran.
func (s *Store) LinkStacks(ctx context.Context) error {
	type row struct {
		id, repo   int64
		head, base string
		task       sql.NullInt64
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, repo_id, head_ref, base_ref, task_id FROM change WHERE role = 'author' AND state IN ('LOCAL', 'OPEN')`)
	if err != nil {
		return err
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.repo, &r.head, &r.base, &r.task); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}

	type key struct {
		repo int64
		ref  string
	}
	byHead := map[key]int{}
	parent := make([]int, len(all))
	for i, r := range all {
		byHead[key{r.repo, r.head}] = i
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		if parent[i] != i {
			parent[i] = find(parent[i])
		}
		return parent[i]
	}
	for i, r := range all {
		if below, ok := byHead[key{r.repo, r.base}]; ok {
			parent[find(i)] = find(below)
		}
	}
	owner := map[int]int64{}
	for i, r := range all {
		if r.task.Valid {
			if _, claimed := owner[find(i)]; !claimed {
				owner[find(i)] = r.task.Int64
			}
		}
	}
	for i, r := range all {
		task, ok := owner[find(i)]
		if r.task.Valid || !ok {
			continue
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE change SET task_id = ? WHERE id = ?`, task, r.id); err != nil {
			return err
		}
	}
	return nil
}

// CompleteTasks marks done every open task whose pull requests have all
// merged or closed, and returns their slugs. A branch with no pull request
// yet keeps its task open. Nothing is removed: that waits for a sweep.
func (s *Store) CompleteTasks(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, slug FROM task t
		WHERE state = 'open' AND kept_open = 0
		  AND EXISTS (SELECT 1 FROM change c WHERE c.task_id = t.id)
		  AND NOT EXISTS (SELECT 1 FROM change c WHERE c.task_id = t.id AND c.state IN ('LOCAL', 'OPEN'))`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	var slugs []string
	for rows.Next() {
		var id int64
		var slug string
		if err := rows.Scan(&id, &slug); err != nil {
			rows.Close()
			return nil, err
		}
		ids, slugs = append(ids, id), append(slugs, slug)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if err := s.SetTaskState(ctx, id, TaskOpen, TaskDone, now); err != nil {
			return nil, err
		}
	}
	return slugs, nil
}

// Reopen brings a finished task back, swept or not, and keeps it open until
// a pull request of its own opens.
func (s *Store) Reopen(ctx context.Context, t Task, now time.Time) error {
	if _, err := s.DB.ExecContext(ctx, `
		UPDATE task SET state = 'open', closed_at = NULL, swept_at = NULL, kept_open = 1 WHERE id = ?`,
		t.ID); err != nil {
		return err
	}
	if t.State == TaskOpen {
		return nil
	}
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO event (at, task_id, kind, from_value, to_value) VALUES (?, ?, 'task', ?, 'open')`,
		stamp(now), t.ID, t.State)
	return err
}

// ReleaseKeptOpen lets a reopened task finish again once it has an open pull
// request: from there it is like any other.
func (s *Store) ReleaseKeptOpen(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE task SET kept_open = 0
		WHERE kept_open = 1 AND EXISTS (
		  SELECT 1 FROM change c WHERE c.task_id = task.id AND c.state = 'OPEN' AND c.pr_number IS NOT NULL)`)
	return err
}

// RemovedWorktrees is every worktree a task once had, newest last.
func (s *Store) RemovedWorktrees(ctx context.Context, task int64) ([]Worktree, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT w.id, w.task_id, w.path, coalesce(w.current_ref, ''),
		       r.id, r.name_with_owner, coalesce(r.main_clone_path, ''), coalesce(r.default_branch, '')
		FROM worktree w JOIN repo r ON r.id = w.repo_id
		WHERE w.task_id = ? AND w.removed_at IS NOT NULL ORDER BY w.id`, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Worktree
	for rows.Next() {
		var w Worktree
		if err := rows.Scan(&w.ID, &w.TaskID, &w.Path, &w.Ref,
			&w.Repo.ID, &w.Repo.Name, &w.Repo.Path, &w.Repo.DefaultBranch); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) SetTaskState(ctx context.Context, id int64, from, to string, now time.Time) error {
	at := stamp(now)
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE task SET state = ?, closed_at = coalesce(closed_at, ?) WHERE id = ?`, to, at, id); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO event (at, task_id, kind, from_value, to_value) VALUES (?, ?, 'task', ?, ?)`,
		at, id, from, to)
	return err
}

// MarkSwept records that a task's session and directory are gone, which frees
// its slug. Its pull requests stop belonging to it, so they go back to being
// a cache of what GitHub says, and a branch that never got one is forgotten.
func (s *Store) MarkSwept(ctx context.Context, id int64, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM change WHERE task_id = ? AND pr_number IS NULL`,
		`UPDATE change SET task_id = NULL WHERE task_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task SET swept_at = ? WHERE id = ?`, stamp(now), id); err != nil {
		return err
	}
	return tx.Commit()
}
