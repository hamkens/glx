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
	Host    string    `json:"host"`
	Project string    `json:"project"`
	Change  string    `json:"change"`
	Title   string    `json:"title"`
	ID      uint64    `json:"id"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
}

type snapshot struct {
	Version   int             `json:"version"`
	SessionID string          `json:"session_id"`
	UpdatedAt time.Time       `json:"updated_at"`
	Stopped   bool            `json:"stopped"`
	Watches   []snapshotWatch `json:"watches"`
	Inbox     *Summary        `json:"inbox"`
	Events    []snapshotEvent `json:"events"`
}

// Publisher writes the watch feed from the TUI event loop. It owns the snapshot
// path for the lifetime of the glx process.
type Publisher struct {
	inbox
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
	p := &Publisher{path: path, lock: lock, session: hex.EncodeToString(id[:]), events: make([]snapshotEvent, 0, eventLimit)}
	if err := p.loadInbox(); err != nil {
		lock.Close()
		return nil, fmt.Errorf("load feedback state: %w", err)
	}
	return p, nil
}

func (p *Publisher) record(event snapshotEvent) {
	p.lastID++
	event.ID = p.lastID
	if len(p.events) == eventLimit {
		p.events = p.events[1:]
	}
	p.events = append(p.events, event)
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
	if p.dirty {
		if err := writeJSON(p.path+".seen", p.seen); err != nil {
			return err
		}
		p.dirty = false
	}
	s.Version, s.SessionID, s.Inbox = 2, p.session, p.summary()
	return writeJSON(p.path, s)
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > snapshotLimit {
		return fmt.Errorf("snapshot exceeds %d bytes", snapshotLimit)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".glx-watch-")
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
	return os.Rename(tmp.Name(), path)
}
