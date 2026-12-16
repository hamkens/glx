// Package watch maintains an in-memory registry of pipelines the user has
// marked to monitor. A single background poller (in the TUI root) refreshes
// the active entries and diffs their status to raise change alerts.
package watch

import (
	"sort"
	"sync"
	"time"

	"github.com/hamkens/glx/internal/forge"
)

// Target identifies a pipeline on its owning forge.
type Target struct {
	Host       string
	Repo       string
	PipelineID int64
}

// Entry is a single watched pipeline plus the metadata needed to show it and
// to detect changes between polls.
type Entry struct {
	Target
	ChangeID string // the MR/PR this pipeline belongs to, if known (display only)

	// Last observed state, updated on each successful fetch.
	Status  forge.Status // StatusNone until the first fetch
	fetched bool         // whether Status reflects a real fetch

	LastSuccessAt time.Time
	RefreshFailed bool
	lastStarted   time.Time

	JobStatus map[int64]forge.Status // jobID -> status
	WebURL    string
	Added     int // monotonic sequence for stable ordering (oldest first)
}

// active reports whether the entry's pipeline is still progressing and should
// keep being polled.
func (e Entry) active() bool {
	if !e.fetched {
		return true // not yet fetched; poll at least once
	}
	return e.Status.Active()
}

// Active is the exported form used by the UI.
func (e Entry) Active() bool { return e.active() }

// Fetched reports whether this entry has been polled at least once, which the
// UI uses to distinguish "no pipeline status yet" from "pipeline has no CI".
func (e Entry) Fetched() bool { return e.fetched }

// Registry is a concurrency-safe set of watched pipelines.
type Registry struct {
	mu      sync.Mutex
	entries map[Target]*Entry
	seq     int
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{entries: make(map[Target]*Entry)}
}

// Toggle adds the pipeline if absent (returns true), or removes it if present
// (returns false).
func (r *Registry) Toggle(target Target, changeID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[target]; ok {
		delete(r.entries, target)
		return false
	}
	r.seq++
	r.entries[target] = &Entry{
		Target:   target,
		ChangeID: changeID,
		Added:    r.seq,
	}
	return true
}

// Remove deletes a watched pipeline if present.
func (r *Registry) Remove(target Target) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.entries, target)
}

// Has reports whether a pipeline is being watched.
func (r *Registry) Has(target Target) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.entries[target]
	return ok
}

// Len returns the number of watched pipelines.
func (r *Registry) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// List returns a snapshot of all entries, oldest-added first.
func (r *Registry) List() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Entry, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Added < out[j].Added })
	return out
}

// ActiveTargets returns the watches that still need automatic polling.
func (r *Registry) ActiveTargets() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Entry
	for _, e := range r.entries {
		if e.active() {
			out = append(out, *e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Added < out[j].Added })
	return out
}

// HasActive reports whether any watched pipeline still needs polling.
func (r *Registry) HasActive() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.entries {
		if e.active() {
			return true
		}
	}
	return false
}

// Change describes a status transition detected during an update.
type Change struct {
	Entry     Entry
	Kind      ChangeKind
	JobName   string // set for job-level changes
	NewStatus forge.Status
}

// ChangeKind classifies a detected change.
type ChangeKind int

const (
	ChangeNone ChangeKind = iota
	PipelineDone
	PipelineFailed
	JobFailed
	JobFinished
)

// Update records the result of a refresh. A nil pipeline marks a failed fetch
// and keeps the previous observation. A result for a removed watch or an
// older overlapping fetch is discarded.
func (r *Registry) Update(entry Entry, p *forge.Pipeline, started, observedAt time.Time) Change {
	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.entries[entry.Target]
	if !ok || e.Added != entry.Added || started.Before(e.lastStarted) {
		return Change{}
	}
	e.lastStarted = started
	e.RefreshFailed = p == nil
	if p == nil {
		return Change{}
	}

	prevStatus := e.Status
	prevFetched := e.fetched
	prevJobs := e.JobStatus

	// Record the new state.
	e.Status = p.Status
	e.fetched = true
	e.LastSuccessAt = observedAt
	e.WebURL = p.WebURL
	e.JobStatus = make(map[int64]forge.Status, len(p.Jobs))
	for _, j := range p.Jobs {
		e.JobStatus[j.ID] = j.Status
	}

	// First fetch: establish baseline, no alert.
	if !prevFetched {
		return Change{}
	}

	// Pipeline-level transition takes priority.
	if prevStatus != p.Status {
		switch p.Status {
		case forge.StatusFailed:
			return Change{Entry: *e, Kind: PipelineFailed, NewStatus: p.Status}
		case forge.StatusSuccess, forge.StatusCanceled:
			return Change{Entry: *e, Kind: PipelineDone, NewStatus: p.Status}
		}
	}

	// Otherwise the first job-level change (failure preferred over completion).
	var finished string
	for _, j := range p.Jobs {
		old, seen := prevJobs[j.ID]
		if !seen || old == j.Status {
			continue
		}
		if j.Status == forge.StatusFailed {
			return Change{Entry: *e, Kind: JobFailed, JobName: j.Name, NewStatus: j.Status}
		}
		if !j.Status.Active() && finished == "" {
			finished = j.Name
		}
	}
	if finished != "" {
		return Change{Entry: *e, Kind: JobFinished, JobName: finished}
	}
	return Change{}
}
