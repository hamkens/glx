package tui

import (
	"context"
	"errors"
	"testing"

	"github.com/hamkens/glx/internal/forge"
	"github.com/hamkens/glx/internal/watch"
)

type watchForge struct {
	forge.Forge
	host   string
	status forge.Status
	err    error
}

func (f *watchForge) Host() string { return f.host }

func (f *watchForge) PipelineWithJobs(_ context.Context, _ string, id int64) (*forge.Pipeline, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &forge.Pipeline{ID: id, Status: f.status}, nil
}

func TestWatchRefreshUsesTheOwningHost(t *testing.T) {
	first := &watchForge{host: "first.example.com", status: forge.StatusRunning}
	second := &watchForge{host: "second.example.com", status: forge.StatusPending}
	m := rootModel{client: forge.NewFleet(first, second), watch: watch.New()}
	for _, host := range []string{first.host, second.host} {
		m.watch.Toggle(watch.Target{Host: host, Repo: "group/project", PipelineID: 42}, "")
	}
	m.Update(m.fetchWatchesCmd(m.watch.ActiveTargets(), false)())
	entries := m.watch.List()
	if len(entries) != 2 || entries[0].Status != forge.StatusRunning || entries[1].Status != forge.StatusPending {
		t.Fatalf("watches were routed to the wrong host: %+v", entries)
	}

	first.status = forge.StatusFailed
	second.err = errors.New("unavailable")
	m.Update(m.fetchWatchesCmd(m.watch.ActiveTargets(), false)())
	entries = m.watch.List()
	if entries[0].Status != forge.StatusFailed || entries[1].Status != forge.StatusPending || !entries[1].RefreshFailed {
		t.Fatalf("refresh did not preserve the failed host's last status: %+v", entries)
	}

	first.status = forge.StatusSuccess
	second.err = nil
	second.status = forge.StatusCanceled
	m.Update(m.fetchWatchesCmd(m.watch.List(), true)())
	entries = m.watch.List()
	if entries[0].Status != forge.StatusSuccess || entries[1].Status != forge.StatusCanceled || entries[1].RefreshFailed {
		t.Fatalf("manual refresh did not update settled watches or clear refresh errors: %+v", entries)
	}
}
