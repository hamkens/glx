package watch

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const (
	Heartbeat     = 10 * time.Second
	eventLimit    = 64
	snapshotLimit = 1 << 20 // Herdr's readTextFile limit
)

type snapshotTarget struct {
	Host       string `json:"host"`
	Project    string `json:"project"`
	PipelineID string `json:"pipeline_id"`
}

func snapshotIdentity(target Target) snapshotTarget {
	return snapshotTarget{Host: target.Host, Project: target.Repo, PipelineID: strconv.FormatInt(target.PipelineID, 10)}
}

type snapshotWatch struct {
	snapshotTarget
	Status        string     `json:"status"`
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
	RefreshFailed bool       `json:"refresh_failed"`
}

type snapshotEvent struct {
	snapshotTarget
	ID   uint64    `json:"id"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
}

type snapshot struct {
	Version   int             `json:"version"`
	SessionID string          `json:"session_id"`
	UpdatedAt time.Time       `json:"updated_at"`
	Stopped   bool            `json:"stopped"`
	Watches   []snapshotWatch `json:"watches"`
	Events    []snapshotEvent `json:"events"`
}

// Publisher writes the watch feed from the TUI event loop. It owns the snapshot
// path for the lifetime of the glx process.
type Publisher struct {
	path    string
	lock    *os.File
	session string
	events  []snapshotEvent
	lastID  uint64
}

func OpenPublisher(path string) (*Publisher, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("herdr_snapshot must be an absolute path")
	}
	path = filepath.Clean(path)
	dir := filepath.Dir(path)
	if dir == path {
		return nil, fmt.Errorf("herdr_snapshot must name a file")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	lock, err := lockSnapshot(dir, path+".lock")
	if err != nil {
		return nil, err
	}
	return &Publisher{path: path, lock: lock, session: hex.EncodeToString(id[:]), events: make([]snapshotEvent, 0, eventLimit)}, nil
}

// Record saves an already-detected pipeline transition for the next snapshot.
func (p *Publisher) Record(change Change, at time.Time) {
	switch change.Kind {
	case PipelineDone, PipelineFailed:
		p.lastID++
		if len(p.events) == eventLimit {
			copy(p.events, p.events[1:])
			p.events = p.events[:eventLimit-1]
		}
		p.events = append(p.events, snapshotEvent{
			snapshotTarget: snapshotIdentity(change.Entry.Target),
			ID:             p.lastID, At: at.UTC(), Kind: "pipeline_" + change.NewStatus.String(),
		})
	}
}

func (p *Publisher) Publish(entries []Entry, at time.Time) error {
	watches := make([]snapshotWatch, 0, len(entries))
	for _, entry := range entries {
		w := snapshotWatch{
			snapshotTarget: snapshotIdentity(entry.Target),
			Status:         entry.Status.String(), RefreshFailed: entry.RefreshFailed,
		}
		if w.Status == "" {
			w.Status = "unknown"
		}
		if entry.Fetched() {
			at := entry.LastSuccessAt.UTC()
			w.LastSuccessAt = &at
		}
		watches = append(watches, w)
	}
	return p.write(snapshot{UpdatedAt: at.UTC(), Watches: watches, Events: p.events})
}

func (p *Publisher) Close() error {
	err := p.write(snapshot{
		UpdatedAt: time.Now().UTC(), Stopped: true,
		Watches: []snapshotWatch{}, Events: p.events,
	})
	closeErr := p.lock.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (p *Publisher) write(s snapshot) error {
	s.Version, s.SessionID = 1, p.session
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(data) > snapshotLimit {
		return fmt.Errorf("snapshot exceeds %d bytes", snapshotLimit)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p.path), ".glx-watch-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), p.path)
}
