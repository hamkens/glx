package watch

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/hamkens/glx/internal/forge"
)

type Source struct {
	Host  string
	Scope forge.Scope
}

type Summary struct {
	Reviews          int  `json:"reviews"`
	Ready            int  `json:"ready"`
	Feedback         int  `json:"feedback"`
	ApprovedFeedback int  `json:"approved_feedback"`
	ChangesRequested int  `json:"changes_requested"`
	Passed           int  `json:"passed"`
	Running          int  `json:"running"`
	Failed           int  `json:"failed"`
	RefreshFailed    bool `json:"refresh_failed"`
}

type inbox struct {
	rows   map[Source]map[string]forge.Change
	failed map[Source]bool
	seen   map[string]time.Time
	dirty  bool
}

func (p *Publisher) loadInbox() error {
	p.rows = make(map[Source]map[string]forge.Change)
	p.failed = make(map[Source]bool)
	data, err := os.ReadFile(p.path + ".seen")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(data, &p.seen); err != nil {
			return err
		}
	}
	if p.seen == nil {
		p.seen = make(map[string]time.Time)
	}
	return nil
}

func changeKey(host, repo, id string) string {
	return host + "/" + repo + "#" + id
}

func (p *Publisher) MarkSeen(host string, d *forge.ChangeDetail) {
	key := changeKey(host, d.Repo, d.ID)
	if _, ok := p.seen[key]; !ok {
		return
	}
	for _, discussion := range d.Discussions {
		for _, note := range discussion.Notes {
			at, err := time.Parse(time.RFC3339Nano, note.CreatedAt)
			if err == nil && at.After(p.seen[key]) && !note.System && note.Author != d.Author {
				p.seen[key] = at
				p.dirty = true
			}
		}
	}
}

func (p *Publisher) UpdateInbox(source Source, provider forge.Provider, rows []forge.Change, now time.Time) {
	if source.Scope != forge.ScopeReviewer && source.Scope != forge.ScopeAuthored {
		return
	}
	p.failed[source] = rows == nil
	if rows == nil {
		return
	}
	prev, initialized := p.rows[source]
	next := make(map[string]forge.Change, len(rows))
	for _, row := range rows {
		key := changeKey(source.Host, row.Repo, row.ID)
		if _, duplicate := next[key]; duplicate {
			continue
		}
		old := prev[key]
		if old.LatestFeedback().After(row.LatestFeedback()) {
			row.FeedbackAt = old.FeedbackAt
			row.ApprovedFeedbackAt = old.ApprovedFeedbackAt
		}
		next[key] = row
		kind := ""
		switch source.Scope {
		case forge.ScopeReviewer:
			if pending(row) && !pending(old) {
				kind = "review_requested"
			}
		case forge.ScopeAuthored:
			if _, known := p.seen[key]; !known {
				if initialized {
					p.seen[key] = time.Time{}
				} else {
					p.seen[key] = row.LatestFeedback()
				}
				p.dirty = true
			}
			switch {
			case row.ChangesRequested && !old.ChangesRequested:
				kind = "changes_requested"
			case row.ReadyForAction() && !old.ReadyForAction():
				kind = "ready"
			case row.FeedbackAt.After(p.seen[key]) && row.FeedbackAt.After(old.LatestFeedback()):
				kind = "feedback"
			}
		}
		if initialized && kind != "" {
			p.record(snapshotEvent{
				Host: source.Host, Project: row.Repo, Change: forge.Vocab(provider).IDPrefix + row.ID,
				Title: row.Title, Kind: kind, At: now.UTC(),
			})
		}
	}
	if source.Scope == forge.ScopeAuthored {
		for key := range p.seen {
			if _, open := next[key]; !open && strings.HasPrefix(key, source.Host+"/") {
				delete(p.seen, key)
				p.dirty = true
			}
		}
	}
	p.rows[source] = next
}

func pending(c forge.Change) bool {
	return !c.Draft && c.ReviewState.Pending()
}

func (p *Publisher) HasFeedback(c forge.Change) bool {
	key := changeKey(c.Host, c.Repo, c.ID)
	row := p.rows[Source{Host: c.Host, Scope: forge.ScopeAuthored}][key]
	return row.ChangesRequested || row.LatestFeedback().After(p.seen[key])
}

func (p *Publisher) summary() *Summary {
	if len(p.failed) == 0 {
		return nil
	}
	var s Summary
	for source, failed := range p.failed {
		s.RefreshFailed = s.RefreshFailed || failed
		for key, row := range p.rows[source] {
			if source.Scope == forge.ScopeReviewer {
				if pending(row) {
					s.Reviews++
				}
				continue
			}
			if row.ReadyForAction() {
				s.Ready++
			}
			switch {
			case row.ChangesRequested:
				s.ChangesRequested++
			case row.FeedbackAt.After(p.seen[key]):
				s.Feedback++
			case row.ApprovedFeedbackAt.After(p.seen[key]):
				s.ApprovedFeedback++
			}
			switch {
			case row.Pipeline.Active():
				s.Running++
			case row.Pipeline == forge.StatusSuccess:
				s.Passed++
			case row.Pipeline == forge.StatusFailed:
				s.Failed++
			}
		}
	}
	return &s
}
