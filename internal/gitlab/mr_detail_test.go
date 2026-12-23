package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hamkens/glx/internal/forge"
)

func TestDetailRebaseAndMergeTrain(t *testing.T) {
	for _, tc := range []struct {
		name, status, strategy string
		queue                  bool
	}{
		{"immediate train", "MERGEABLE", "merge_train", true},
		{"only after checks", "MERGEABLE", "add_to_merge_train_when_checks_pass", false},
		{"regular merge", "MERGEABLE", "merge_when_pipeline_succeeds", false},
		{"required rebase", "NEED_REBASE", "merge_train", false},
		{"missing approval", "NOT_APPROVED", "merge_train", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Query string }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !strings.Contains(req.Query, "availableAutoMergeStrategies") {
					t.Error("detail query must request available merge strategies")
				}
				fmt.Fprintf(w, `{"data":{"project":{"mergeRequest":{
					"iid":"42","state":"opened","shouldBeRebased":true,
					"mergeStatusEnum":"CAN_BE_MERGED","detailedMergeStatus":%q,
					"availableAutoMergeStrategies":[%q]
				}}}}`, tc.status, tc.strategy)
			}))
			defer server.Close()
			client, err := New("gitlab.example.com", "token")
			if err != nil {
				t.Fatal(err)
			}
			client.gqlURL = server.URL
			d, err := client.ChangeDetail(context.Background(), "team/project", "42")
			if err != nil {
				t.Fatal(err)
			}
			if d.MergeViaQueue != tc.queue || d.NeedsUpdate == tc.queue || d.MergeState != forge.ParseGitLabMergeState(tc.status) {
				t.Fatalf("unexpected merge state: %+v", d)
			}
		})
	}
}
