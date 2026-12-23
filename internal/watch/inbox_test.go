package watch

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/hamkens/glx/internal/forge"
)

func testPublisher(t *testing.T) *Publisher {
	t.Helper()
	p := &Publisher{path: filepath.Join(t.TempDir(), "inbox.json")}
	if err := p.loadInbox(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInboxWaitsForAction(t *testing.T) {
	p := testPublisher(t)
	now := time.Unix(100, 0)
	source := Source{"gitlab.test", forge.ScopeAuthored}
	row := forge.Change{Repo: "team/project", ID: "7", Pipeline: forge.StatusRunning, MergeState: forge.MergeStateMergeable, ApprovalsLeft: 2}
	update := func() {
		p.UpdateInbox(source, forge.ProviderGitLab, []forge.Change{row}, now)
	}
	update()
	row.ApprovalsLeft = 1
	row.Pipeline = forge.StatusSuccess
	update()
	row.ApprovalsLeft, row.Approved = 0, true
	row.Pipeline, row.PipelineID = forge.StatusRunning, 123
	update()
	row.Pipeline = forge.StatusFailed
	update()
	if len(p.events) != 0 || *p.summary() != (Summary{Failed: 1}) {
		t.Fatalf("builds and partial approvals should be silent: %+v %+v", p.events, p.summary())
	}
	row.Pipeline, row.PipelineID = forge.StatusSuccess, 124
	row.AutoMerge = true
	update()
	row.AutoMerge, row.Draft = false, true
	update()
	row.Draft, row.Conflicts = false, true
	update()
	row.Conflicts, row.MergeState = false, forge.MergeStateThreadsUnresolved
	update()
	if len(p.events) != 0 || p.summary().Ready != 0 {
		t.Fatal("auto-merge, draft, conflict and unresolved threads must not trigger readiness")
	}
	row.MergeState = forge.MergeStateMergeable
	update()
	update()
	if len(p.events) != 1 || p.events[0].Kind != "ready" || p.events[0].Change != "!7" || p.summary().Ready != 1 {
		t.Fatalf("expected a single ready notification: %+v", p.events)
	}
	row.FeedbackAt, row.ChangesRequested = now, true
	update()
	update()
	if len(p.events) != 2 || p.events[1].Kind != "changes_requested" || *p.summary() != (Summary{Passed: 1, ChangesRequested: 1}) {
		t.Fatalf("changes requested should take precedence over a comment: %+v", p.events)
	}
}

func TestInboxDistinguishesCommenterApproval(t *testing.T) {
	p := testPublisher(t)
	now := time.Unix(100, 0)
	row := forge.Change{Host: "one", Repo: "org/app", ID: "1", Approved: true}
	update := func() {
		p.UpdateInbox(Source{row.Host, forge.ScopeAuthored}, forge.ProviderGitLab, []forge.Change{row}, now)
	}
	update()
	row.ApprovedFeedbackAt = now
	update()
	if len(p.events) != 0 || *p.summary() != (Summary{ApprovedFeedback: 1}) || !p.HasFeedback(row) {
		t.Fatal("a comment from an approver should be visible without an alert")
	}
	row.FeedbackAt = now.Add(time.Minute)
	row.ApprovedFeedbackAt = now.Add(2 * time.Minute)
	update()
	if len(p.events) != 1 || p.events[0].Kind != "feedback" || *p.summary() != (Summary{Feedback: 1}) {
		t.Fatal("another reviewer's approval must not hide or double-count unread feedback")
	}
	row.FeedbackAt = time.Time{}
	update()
	if len(p.events) != 1 || *p.summary() != (Summary{ApprovedFeedback: 1}) {
		t.Fatal("subsequent approval should move feedback to the quiet count")
	}
	row.FeedbackAt, row.ApprovedFeedbackAt = row.ApprovedFeedbackAt, time.Time{}
	update()
	if len(p.events) != 1 || *p.summary() != (Summary{Feedback: 1}) {
		t.Fatal("withdrawing approval should not replay a comment")
	}
	p.MarkSeen(row.Host, &forge.ChangeDetail{Repo: row.Repo, ID: row.ID, Discussions: []forge.Discussion{
		{Notes: []forge.Note{{Author: "alice", CreatedAt: row.FeedbackAt.Format(time.RFC3339)}}},
	}})
	if p.HasFeedback(row) || *p.summary() != (Summary{}) {
		t.Fatal("seen feedback should clear")
	}
}

func TestInboxReviewRequests(t *testing.T) {
	p := testPublisher(t)
	source := Source{"one", forge.ScopeReviewer}
	row := forge.Change{Repo: "org/app", ID: "1", Draft: true, ReviewState: forge.ReviewStateRequested}
	update := func() {
		p.UpdateInbox(source, forge.ProviderGitHub, []forge.Change{row, row}, time.Time{})
	}
	update()
	if p.summary().Reviews != 0 {
		t.Fatal("draft counted as pending")
	}
	row.Draft = false
	update()
	row.ReviewState = forge.ReviewStateReviewed
	update()
	row.ReviewState = forge.ReviewStateRequested
	update()
	p.UpdateInbox(source, forge.ProviderGitHub, nil, time.Time{})
	if !p.summary().RefreshFailed || p.summary().Reviews != 1 {
		t.Fatal("lost review on failed refresh")
	}
	update()
	if p.summary().RefreshFailed || len(p.events) != 2 || p.events[1].Kind != "review_requested" {
		t.Fatalf("expected review and re-review: %+v", p.events)
	}
	p.UpdateInbox(source, forge.ProviderGitHub, []forge.Change{}, time.Time{})
	if p.summary().Reviews != 0 {
		t.Fatal("removed review still counted")
	}
}

func TestInboxFeedbackIsScopedToHostAndDisplayedNotes(t *testing.T) {
	p := testPublisher(t)
	now := time.Unix(100, 0)
	row := forge.Change{Repo: "org/app", ID: "1", FeedbackAt: now}
	update := func() {
		for _, host := range []string{"one", "two"} {
			p.UpdateInbox(Source{host, forge.ScopeAuthored}, forge.ProviderGitLab, []forge.Change{row}, now)
		}
	}
	update()
	if len(p.events) != 0 || p.summary().Feedback != 0 {
		t.Fatal("first scan should be silent")
	}
	row.FeedbackAt = now.Add(time.Minute)
	update()
	d := &forge.ChangeDetail{ID: row.ID, Repo: row.Repo, Discussions: []forge.Discussion{
		{Notes: []forge.Note{{Author: "reviewer", CreatedAt: now.Format(time.RFC3339)}}},
	}}
	p.MarkSeen("one", d)
	if p.summary().Feedback != 2 {
		t.Fatal("old detail acknowledged a new comment")
	}
	d.Discussions[0].Notes[0].CreatedAt = row.FeedbackAt.Format(time.RFC3339)
	p.MarkSeen("one", d)
	update()
	row.Host = "one"
	if p.HasFeedback(row) || len(p.events) != 2 || p.summary().Feedback != 1 {
		t.Fatalf("unexpected feedback across hosts: %+v", p.summary())
	}
	row.FeedbackAt = now.Add(2 * time.Minute)
	update()
	if !p.HasFeedback(row) || p.summary().Feedback != 2 {
		t.Fatal("new feedback should restore the indicator")
	}
}
