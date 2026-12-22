package task

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/allanhortle/puffin/internal/name"
	"github.com/allanhortle/puffin/internal/store"
)

// A task's slug names its session, its directory and its branch, and is as
// long as that needs. Its label is for reading: ten characters at most, from
// the same model that names branches.

// Name is what a task goes by in a list: its label, or its slug without one.
func Name(t store.Task) string {
	if t.Label != "" {
		return t.Label
	}
	return t.Slug
}

// About is what a task's label is made from: what was asked for, or for a
// review, where that is the same every time, the pull request's title.
func About(t store.Task) string {
	if t.Prompt != "" && t.Flow != "review" {
		return t.Prompt
	}
	if t.Title != "" {
		return t.Title
	}
	return t.Slug
}

// labelSoon gives a new task its label once the model has thought of one.
// Nothing waits for it, and until then, or without one, the task goes by its
// slug. A slug as short as a label already needs none.
func (m *Manager) labelSoon(ctx context.Context, t store.Task) {
	if m.cfg.NameCommand == "" || len(t.Slug) <= name.LabelMax {
		return
	}
	ctx = context.WithoutCancel(ctx) // the request is over long before
	go func() {
		// One at a time, so that each sees the labels before it.
		m.labelMu.Lock()
		defer m.labelMu.Unlock()
		taken, err := m.names(ctx, t.ID)
		if err == nil {
			if label := name.Label(ctx, m.cfg.NameCommand, About(t), taken); label != "" {
				err = m.store.LabelNew(ctx, t.ID, t.Slug, label)
			}
		}
		if err != nil {
			slog.Warn("labelling a task failed", "task", t.Slug, "err", err)
		}
	}()
}

// names is what every other task goes by, and is called.
func (m *Manager) names(ctx context.Context, except int64) ([]string, error) {
	all, err := m.store.Tasks(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, t := range all {
		if t.ID == except {
			continue
		}
		out = append(out, t.Slug)
		if t.Label != "" {
			out = append(out, t.Label)
		}
	}
	return out, nil
}

// Label gives a task a label of my own choosing, or with an empty one takes
// it away.
func (m *Manager) Label(ctx context.Context, slug, to string) (store.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, err := m.store.Task(ctx, slug)
	if err != nil {
		return store.Task{}, fmt.Errorf("%q: %w", slug, err)
	}
	label := SlugifyName(to)
	if label == "" && to != "" {
		return t, fmt.Errorf("%q has nothing in it a label can be made from", to)
	}
	if len(label) > name.LabelMax {
		return t, fmt.Errorf("%q is %d characters, and a label has %d at most", label, len(label), name.LabelMax)
	}
	taken, err := m.names(ctx, t.ID)
	if err != nil {
		return t, err
	}
	if label != "" && contains(taken, label) {
		return t, fmt.Errorf("%q is already in use", label)
	}
	if err := m.store.LabelTask(ctx, t.ID, label); err != nil {
		return t, err
	}
	return m.store.Task(ctx, t.Slug)
}
