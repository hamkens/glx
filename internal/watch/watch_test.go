package watch

import (
	"testing"
	"time"

	"github.com/hamkens/glx/internal/forge"
)

func pipe(id int64, status forge.Status, jobs ...forge.Job) *forge.Pipeline {
	return &forge.Pipeline{ID: id, Status: status, Jobs: jobs}
}

var testTarget = Target{Host: "gitlab.example.com", Repo: "p", PipelineID: 1}

func observe(r *Registry, p *forge.Pipeline) Change {
	entry := Entry{Target: testTarget}
	if entries := r.List(); len(entries) != 0 {
		entry = entries[0]
	}
	now := time.Now()
	return r.Update(entry, p, now, now)
}

func TestToggleAndHas(t *testing.T) {
	r := New()
	if r.Has(testTarget) {
		t.Fatal("should not be watched yet")
	}
	if added := r.Toggle(testTarget, "10"); !added {
		t.Fatal("first toggle should add")
	}
	if !r.Has(testTarget) || r.Len() != 1 {
		t.Fatal("should be watched")
	}
	if added := r.Toggle(testTarget, "10"); added {
		t.Fatal("second toggle should remove")
	}
	if r.Has(testTarget) || r.Len() != 0 {
		t.Fatal("should be unwatched")
	}
}

func TestUpdate_FirstFetchNoAlert(t *testing.T) {
	r := New()
	r.Toggle(testTarget, "")
	ch := observe(r, pipe(1, forge.StatusRunning))
	if ch.Kind != ChangeNone {
		t.Fatalf("first fetch should not alert, got %v", ch.Kind)
	}
}

func TestUpdate_PipelineFailed(t *testing.T) {
	r := New()
	r.Toggle(testTarget, "")
	observe(r, pipe(1, forge.StatusRunning))
	ch := observe(r, pipe(1, forge.StatusFailed))
	if ch.Kind != PipelineFailed {
		t.Fatalf("want PipelineFailed, got %v", ch.Kind)
	}
}

func TestUpdate_PipelinePassedAndStopsBeingActive(t *testing.T) {
	r := New()
	r.Toggle(testTarget, "")
	observe(r, pipe(1, forge.StatusRunning))
	ch := observe(r, pipe(1, forge.StatusSuccess))
	if ch.Kind != PipelineDone {
		t.Fatalf("want PipelineDone, got %v", ch.Kind)
	}
	if r.HasActive() {
		t.Fatal("a succeeded pipeline should no longer be active")
	}
	if len(r.ActiveTargets()) != 0 {
		t.Fatal("settled pipeline should not be an active target")
	}
}

func TestUpdate_JobFailedPreferredOverFinished(t *testing.T) {
	r := New()
	r.Toggle(testTarget, "")
	observe(r, pipe(1, forge.StatusRunning,
		forge.Job{ID: 1, Name: "test", Status: forge.StatusRunning},
		forge.Job{ID: 2, Name: "lint", Status: forge.StatusRunning},
	))
	ch := observe(r, pipe(1, forge.StatusRunning,
		forge.Job{ID: 1, Name: "test", Status: forge.StatusSuccess},
		forge.Job{ID: 2, Name: "lint", Status: forge.StatusFailed},
	))
	if ch.Kind != JobFailed || ch.JobName != "lint" {
		t.Fatalf("want JobFailed lint, got %v %q", ch.Kind, ch.JobName)
	}
}

func TestUpdate_UnwatchedIsNoop(t *testing.T) {
	r := New()
	ch := observe(r, pipe(1, forge.StatusFailed))
	if ch.Kind != ChangeNone {
		t.Fatalf("unwatched pipeline should produce no change, got %v", ch.Kind)
	}
}

// A pipeline can legitimately report "no status" (StatusNone), which must not be
// mistaken for "never fetched" — otherwise it would be polled forever.
func TestUpdate_StatusNoneIsStillFetched(t *testing.T) {
	r := New()
	r.Toggle(testTarget, "")
	observe(r, pipe(1, forge.StatusNone))
	if r.HasActive() {
		t.Fatal("a fetched pipeline with no status should not stay active")
	}
	entries := r.List()
	if len(entries) != 1 || !entries[0].Fetched() {
		t.Fatal("entry should be marked fetched after an update")
	}
}

func TestUpdateHealthAndHostIsolation(t *testing.T) {
	r := New()
	other := testTarget
	other.Host = "github.example.com"
	r.Toggle(testTarget, "")
	r.Toggle(other, "")
	first, second := r.List()[0], r.List()[1]
	started := time.Unix(100, 0)
	r.Update(first, pipe(1, forge.StatusRunning), started, started)
	later := started.Add(time.Second)
	r.Update(first, nil, later, later)
	r.Update(first, pipe(1, forge.StatusSuccess), started, later)
	got := r.List()
	if !got[0].RefreshFailed || got[0].Status != forge.StatusRunning || !got[0].LastSuccessAt.Equal(started) {
		t.Fatalf("failed refresh must preserve the last observation: %+v", got[0])
	}
	if got[1].Fetched() || got[1].RefreshFailed {
		t.Fatalf("second host was affected: %+v", got[1])
	}
	r.Update(second, pipe(1, forge.StatusSuccess), later, later)
	recovered := later.Add(time.Second)
	ch := r.Update(first, pipe(1, forge.StatusCanceled), recovered, recovered)
	got = r.List()
	if ch.Kind != PipelineDone || ch.NewStatus != forge.StatusCanceled || got[0].RefreshFailed ||
		!got[0].LastSuccessAt.Equal(recovered) || got[1].Status != forge.StatusSuccess {
		t.Fatalf("unexpected recovery: change %+v, entries %+v", ch, got)
	}
}

func TestUpdateDiscardsResultForReplacedWatch(t *testing.T) {
	r := New()
	r.Toggle(testTarget, "")
	entry := r.List()[0]
	r.Remove(testTarget)
	r.Toggle(testTarget, "")
	now := time.Now()
	r.Update(entry, pipe(1, forge.StatusFailed), now, now)
	if r.List()[0].Fetched() {
		t.Fatal("late result should not establish a baseline for a new watch")
	}
}
