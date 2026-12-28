package cron

import (
	"context"
	"errors"
	"sort"
	"strings"

	"godeep/pkg/settings"
)

const (
	settingsNS      = "cron"
	settingsJobsKey = "jobs"
)

// Job is a scheduled command persisted in godeep.db.
type Job struct {
	ID      int    `json:"id"`
	Expr    string `json:"expr"`
	Command string `json:"command"`
	Enabled bool   `json:"enabled"`
}

// Store manages cron jobs in memory and optionally persists them via pkg/settings.
type Store struct {
	settings *settings.Store
	jobs     []Job
	nextID   int
}

// NewStore creates a Store backed by settingsStore (may be nil for in-memory use).
func NewStore(settingsStore *settings.Store) *Store {
	return &Store{
		settings: settingsStore,
		nextID:   1,
	}
}

// Load reads jobs from godeep.db if a settings store is configured.
func (st *Store) Load(ctx context.Context) error {
	if st.settings == nil {
		return nil
	}
	var jobs []Job
	ok, err := st.settings.Get(ctx, settingsNS, settingsJobsKey, &jobs)
	if err != nil {
		return err
	}
	if !ok {
		st.jobs = nil
		st.nextID = 1
		return nil
	}
	st.jobs = jobs
	maxID := 0
	for _, j := range st.jobs {
		if j.ID > maxID {
			maxID = j.ID
		}
	}
	st.nextID = maxID + 1
	return nil
}

// Save writes jobs to godeep.db if a settings store is configured.
func (st *Store) Save(ctx context.Context) error {
	if st.settings == nil {
		return nil
	}
	return st.settings.Put(ctx, settingsNS, settingsJobsKey, st.jobs)
}

// List returns a copy of all jobs sorted by ID.
func (st *Store) List() []Job {
	out := make([]Job, len(st.jobs))
	copy(out, st.jobs)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Add validates expr and command, adds a new enabled job, and saves.
func (st *Store) Add(ctx context.Context, expr, command string) (Job, error) {
	expr = strings.TrimSpace(expr)
	command = strings.TrimSpace(command)
	if _, err := Parse(expr); err != nil {
		return Job{}, err
	}
	if command == "" {
		return Job{}, errors.New("cron: command must not be empty")
	}
	j := Job{
		ID:      st.nextID,
		Expr:    expr,
		Command: command,
		Enabled: true,
	}
	st.nextID++
	st.jobs = append(st.jobs, j)
	if err := st.Save(ctx); err != nil {
		return Job{}, err
	}
	return j, nil
}

// Remove deletes the job with the given ID, returning false if not found.
func (st *Store) Remove(ctx context.Context, id int) (bool, error) {
	idx := -1
	for i, j := range st.jobs {
		if j.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, nil
	}
	st.jobs = append(st.jobs[:idx], st.jobs[idx+1:]...)
	if err := st.Save(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// SetEnabled toggles whether a job is enabled and saves.
func (st *Store) SetEnabled(ctx context.Context, id int, enabled bool) (bool, error) {
	for i := range st.jobs {
		if st.jobs[i].ID == id {
			st.jobs[i].Enabled = enabled
			if err := st.Save(ctx); err != nil {
				return false, err
			}
			return true, nil
		}
	}
	return false, nil
}
