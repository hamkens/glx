package tui

import (
	"context"
	"sort"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/hamkens/glx/internal/forge"
	"github.com/hamkens/glx/internal/watch"
)

const inboxInterval = 30 * time.Second

type inboxTickMsg struct{}

type inboxResult struct {
	source   watch.Source
	provider forge.Provider
	rows     []forge.Change
}

type inboxLoadedMsg struct {
	started    time.Time
	generation uint64
	results    []inboxResult
}

func fetchInboxCmd(client forge.Forge, generation uint64) tea.Cmd {
	members := []forge.Forge{client}
	if fleet, ok := client.(*forge.Fleet); ok {
		members = fleet.Members()
	}
	return func() tea.Msg {
		msg := inboxLoadedMsg{started: time.Now(), generation: generation, results: make([]inboxResult, len(members)*2)}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for i, member := range members {
			for j, scope := range []forge.Scope{forge.ScopeReviewer, forge.ScopeAuthored} {
				wg.Go(func() {
					request := forge.WithForceRefresh(ctx)
					size := 100
					if scope == forge.ScopeAuthored {
						request = forge.WithFeedback(ctx)
						size = 25
					}
					rows := loadScope(request, member, scope, size)
					for k := range rows {
						rows[k].Host = member.Host()
					}
					msg.results[i*2+j] = inboxResult{
						source:   watch.Source{Host: member.Host(), Scope: scope},
						provider: member.Provider(), rows: rows,
					}
				})
			}
		}
		wg.Wait()
		return msg
	}
}

func (m *rootModel) applyInbox(msg inboxLoadedMsg) tea.Cmd {
	now := time.Now()
	for _, r := range msg.results {
		m.publisher.UpdateInbox(r.source, r.provider, r.rows, now)
	}
	m.publishWatches()
	for _, scope := range []forge.Scope{forge.ScopeReviewer, forge.ScopeAuthored} {
		var rows []forge.Change
		complete := true
		for _, r := range msg.results {
			if r.source.Scope == scope {
				complete = complete && r.rows != nil
				rows = append(rows, r.rows...)
			}
		}
		if !complete {
			continue
		}
		list := &m.mrList
		list.summaries[scope] = summarizeScope(scope, rows, now)
		if list.scope() == scope && list.generation == msg.generation && !list.busy() && !list.loading && !list.loadingMore && list.err == nil {
			if list.multiHost() {
				sort.SliceStable(rows, func(i, j int) bool { return rows[i].UpdatedAt > rows[j].UpdatedAt })
			}
			list.mrs, list.hasNext, list.cursor = rows, false, ""
			list.lastSynced = nowHM()
			list.rebuildRows()
		}
	}
	return tea.Tick(time.Until(msg.started.Add(inboxInterval)), func(time.Time) tea.Msg { return inboxTickMsg{} })
}
