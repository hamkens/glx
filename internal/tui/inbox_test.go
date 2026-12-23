package tui

import (
	"context"
	"errors"
	"testing"

	"github.com/hamkens/glx/internal/forge"
)

type inboxForge struct {
	forge.Forge
	host     string
	fail     bool
	approved string
}

func (f *inboxForge) Host() string                     { return f.host }
func (f *inboxForge) Provider() forge.Provider         { return forge.ProviderGitLab }
func (f *inboxForge) Capabilities() forge.Capabilities { return forge.Capabilities{} }
func (f *inboxForge) Approve(_ context.Context, repo, id string) error {
	f.approved = repo + "!" + id
	return nil
}

func (f *inboxForge) Changes(ctx context.Context, scope forge.Scope, cursor string, _ int) (*forge.ChangePage, error) {
	if !forge.Forced(ctx) || forge.FeedbackRequested(ctx) != (scope == forge.ScopeAuthored) || scope == forge.ScopeAssigned {
		return nil, errors.New("unexpected request")
	}
	if cursor == "" {
		return &forge.ChangePage{HasNextPage: true, EndCursor: "next", Changes: []forge.Change{{Repo: "org/app", ID: "1"}}}, nil
	}
	if cursor != "next" || (f.fail && scope == forge.ScopeAuthored) {
		return nil, errors.New("page failed")
	}
	return &forge.ChangePage{Changes: []forge.Change{{Repo: "org/app", ID: "2"}}}, nil
}

func TestInboxPollIndependentOfView(t *testing.T) {
	a, b := &inboxForge{host: "one"}, &inboxForge{host: "two", fail: true}
	m := newRootModel(forge.NewFleet(a, b))
	m.view = viewJobLog
	m.mrList.scopeIdx = 2
	_, cmd := m.Update(inboxTickMsg{})
	msg := cmd().(inboxLoadedMsg)
	if len(msg.results) != 4 {
		t.Fatalf("unexpected poll: %+v", msg)
	}
	for _, result := range msg.results {
		if result.source.Scope == forge.ScopeAssigned {
			t.Fatal("assigned should not be polled")
		}
		if result.source.Host == b.host && result.source.Scope == forge.ScopeAuthored {
			if result.rows != nil {
				t.Fatal("a partial scan must not replace the baseline")
			}
			continue
		}
		if len(result.rows) != 2 || result.rows[1].Host != result.source.Host {
			t.Fatalf("missing page or host: %+v", result)
		}
	}
	row := msg.results[2].rows[1]
	res := m.mrList.approveActionCmd(row)().(actionDoneMsg)
	if res.err != nil || a.approved != "" || b.approved != "org/app!2" {
		t.Fatalf("action did not use the row host: %+v", res)
	}
}
