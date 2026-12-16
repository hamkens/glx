//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package watch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hamkens/glx/internal/forge"
)

func TestPublisherLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	path := filepath.Join(dir, "watch.json")
	p, err := OpenPublisher(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.lock.Close() })
	if other, err := OpenPublisher(path); err == nil {
		defer other.lock.Close()
		t.Fatal("two publishers acquired the same snapshot")
	}

	var data snapshot
	load := func() {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data = snapshot{}
		if err := json.Unmarshal(b, &data); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Unix(100, 0)
	if err := p.Publish(nil, now); err != nil {
		t.Fatal(err)
	}
	load()
	session := data.SessionID
	if data.Version != 1 || session == "" || data.Stopped || data.Events == nil || data.Watches == nil {
		t.Fatalf("invalid initial snapshot: %+v", data)
	}
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	target := Target{Host: "github.com", Repo: "owner/repo", PipelineID: 9007199254740993}
	entry := Entry{Target: target, fetched: true, Status: forge.StatusFailed, LastSuccessAt: now, RefreshFailed: true}
	p.Record(Change{Kind: JobFailed, Entry: entry, NewStatus: forge.StatusFailed}, now)
	p.Record(Change{Kind: PipelineFailed, Entry: entry, NewStatus: forge.StatusFailed}, now)
	p.Record(Change{Kind: PipelineDone, Entry: entry, NewStatus: forge.StatusCanceled}, now)
	if err := p.Publish([]Entry{entry}, now.Add(Heartbeat)); err != nil {
		t.Fatal(err)
	}
	load()
	if len(data.Watches) != 1 || data.Watches[0].PipelineID != "9007199254740993" ||
		!data.Watches[0].RefreshFailed || data.Watches[0].Status != "failed" {
		t.Fatalf("unexpected watch snapshot: %+v", data.Watches)
	}
	if len(data.Events) != 2 || data.Events[0].ID != 1 || data.Events[0].Kind != "pipeline_failed" ||
		data.Events[1].ID != 2 || data.Events[1].Kind != "pipeline_canceled" {
		t.Fatalf("unexpected transition events: %+v", data.Events)
	}
	oldInfo, err := old.Stat()
	if err != nil {
		t.Fatal(err)
	}
	newInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(oldInfo, newInfo) || newInfo.Mode().Perm() != 0o600 {
		t.Fatalf("replacement must be atomic and private, mode %o", newInfo.Mode().Perm())
	}
	for range eventLimit {
		p.Record(Change{Kind: PipelineDone, Entry: entry, NewStatus: forge.StatusSuccess}, now)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	load()
	if !data.Stopped || data.SessionID != session || len(data.Events) != eventLimit || data.Events[0].ID != 3 {
		t.Fatalf("unexpected shutdown snapshot: %+v", data)
	}
	p2, err := OpenPublisher(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p2.lock.Close()
	if err := p2.Publish(nil, now); err != nil {
		t.Fatal(err)
	}
	load()
	if data.SessionID == session || data.Stopped || len(data.Events) != 0 {
		t.Fatalf("unexpected restart snapshot: %+v", data)
	}
}
