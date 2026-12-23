package gitlab

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/hamkens/glx/internal/forge"
)

func TestMRConnectionCapturesCurrentReviewerState(t *testing.T) {
	raw := []byte(`{
		"nodes": [{
			"iid": "42",
			"title": "review me",
			"reviewers": {
				"nodes": [
					{"username": "someone", "mergeRequestInteraction": {"reviewState": "REVIEWED"}},
					{"username": "me", "mergeRequestInteraction": {"reviewState": "REQUESTED"}}
				]
			}
		}]
	}`)

	var connection mrConnection
	if err := json.Unmarshal(raw, &connection); err != nil {
		t.Fatal(err)
	}

	page := connection.toPage("me")
	if len(page.Changes) != 1 {
		t.Fatalf("change count = %d, want 1", len(page.Changes))
	}
	if got := page.Changes[0].ReviewState; got != forge.ReviewStateRequested {
		t.Fatalf("ReviewState = %q, want %q", got, forge.ReviewStateRequested)
	}
}

func TestMROptionalApprovals(t *testing.T) {
	var conn mrConnection
	if err := json.Unmarshal([]byte(`{"nodes":[
		{"approved":true,"approvalsLeft":0,"approvedBy":{"nodes":[]}},
		{"approved":true,"approvalsLeft":0,"approvedBy":{"nodes":[{"username":"bob"}]}}
	]}`), &conn); err != nil {
		t.Fatal(err)
	}
	rows := conn.toPage("me").Changes
	if !rows[0].Approved || rows[0].HasApprovals || !rows[1].Approved || !rows[1].HasApprovals {
		t.Fatalf("unexpected approval states: %+v", rows)
	}
}

func TestMRInboxMetadata(t *testing.T) {
	var conn mrConnection
	if err := json.Unmarshal([]byte(`{"nodes":[{
		"author":{"username":"me"}, "autoMergeEnabled":true,
		"approvedBy":{"nodes":[{"username":"bob"}]},
		"reviewers":{"nodes":[{"username":"alice","mergeRequestInteraction":{"reviewState":"REQUESTED_CHANGES"}}]},
		"notes":{"nodes":[
			{"createdAt":"2026-01-01T12:01:00Z","author":{"username":"alice"}},
			{"createdAt":"2026-01-01T12:02:00Z","author":{"username":"ci","bot":true}},
			{"createdAt":"2026-01-01T12:03:00Z","author":{"username":"alice"},"system":true},
			{"createdAt":"2026-01-01T12:04:00Z","author":{"username":"me"}},
			{"createdAt":"2026-01-01T12:05:00Z","author":{"username":"bob"}}
		]}
	}]}`), &conn); err != nil {
		t.Fatal(err)
	}
	row := conn.toPage("me").Changes[0]
	if row.FeedbackAt.Minute() != 1 || row.ApprovedFeedbackAt.Minute() != 5 || !row.AutoMerge || !row.ChangesRequested {
		t.Fatalf("incorrect inbox state: %+v", row)
	}
}

func TestMRConnectionMapsCompletedFeedbackAndReReview(t *testing.T) {
	for _, tc := range []struct {
		state    string
		want     forge.ReviewState
		feedback bool
	}{
		{"REVIEWED", forge.ReviewStateReviewed, true},
		{"REQUESTED_CHANGES", forge.ReviewStateChangesRequested, true},
		{"UNREVIEWED", forge.ReviewStateRequested, false},
		{"REQUESTED", forge.ReviewStateRequested, false},
	} {
		t.Run(tc.state, func(t *testing.T) {
			raw := fmt.Sprintf(`{"nodes": [{
				"iid": "42", "draft": false, "approved": false, "approvalsLeft": 1,
				"detailedMergeStatus": "NOT_APPROVED", "approvedBy": {"nodes": []},
				"reviewers": {"nodes": [
					{"username": "someone", "mergeRequestInteraction": {"reviewState": "UNREVIEWED"}},
					{"username": "me", "mergeRequestInteraction": {"reviewState": %q}}
				]}
			}]}`, tc.state)
			var conn mrConnection
			if err := json.Unmarshal([]byte(raw), &conn); err != nil {
				t.Fatal(err)
			}
			mr := conn.toPage("me").Changes[0]
			if mr.ReviewState != tc.want || mr.ReviewState.FeedbackGiven() != tc.feedback || mr.ApprovedByMe {
				t.Fatalf("incorrect review classification: %+v", mr)
			}
		})
	}
}
