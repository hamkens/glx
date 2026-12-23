// Package tui implements the interactive Bubble Tea front-end for glx.
package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/hamkens/glx/internal/browser"
	"github.com/hamkens/glx/internal/forge"
	"github.com/hamkens/glx/internal/watch"
)

// watchInterval is how often watched pipelines are polled in the background.
const watchInterval = 15 * time.Second

// browserOpenedMsg reports the result of an "open in browser" action.
type browserOpenedMsg struct {
	url string
	err error
}

// view identifies which screen is active.
type view int

const (
	viewList view = iota
	viewDetail
	viewDiff
	viewPipeline
	viewJobLog
	viewWatch
)

// rootModel routes between views. enter opens the detail view for the
// selected change; d opens the diff; esc/backspace steps back one level.
type rootModel struct {
	client      forge.Forge
	vocab       forge.Vocabulary
	view        view
	watchReturn view // view to return to when leaving the watch screen
	pipeReturn  view // view to return to when leaving the pipeline screen
	mrList      mrListModel
	detail      detailModel
	diff        diffModel
	pipeline    pipelineModel
	jobLog      jobLogModel
	watchView   watchModel
	showHelp    bool
	notice      string // transient root-level status line (e.g. browser result)

	watch      *watch.Registry
	watching   bool // a background watch tick or fetch is pending
	alert      string
	publisher  *watch.Publisher
	publishErr error

	width  int
	height int
}

// inputActive reports whether a text input is currently capturing keystrokes
// in the active view, so global single-key shortcuts (like "?") shouldn't fire.
func (m rootModel) inputActive() bool {
	switch m.view {
	case viewList:
		return m.mrList.busy()
	case viewDetail:
		return m.detail.mode == modeComment
	case viewDiff:
		return m.diff.mode == diffModeComment
	default:
		return false
	}
}

// currentURL returns the provider's web URL for whatever is focused in the
// active view, or "" if nothing sensible is available.
func (m rootModel) currentURL() string {
	switch m.view {
	case viewList:
		if mr, ok := m.mrList.selected(); ok {
			return mr.WebURL
		}
	case viewDetail:
		if m.detail.detail != nil {
			return m.detail.detail.WebURL
		}
	case viewDiff:
		// No diff-specific URL stored; link to the change's diff tab.
		return m.diff.client.DiffURL(m.diff.repo, m.diff.id)
	case viewPipeline:
		if m.pipeline.pipe != nil {
			return m.pipeline.pipe.WebURL
		}
	case viewJobLog:
		return m.jobLog.job.WebURL
	}
	return ""
}

// focusedPipeline resolves the pipeline and its owning change in the current view.
func (m rootModel) focusedPipeline() (watch.Target, string, bool) {
	switch m.view {
	case viewList:
		if mr, sel := m.mrList.selected(); sel && mr.PipelineID > 0 {
			return watch.Target{Host: m.changeClient(mr).Host(), Repo: mr.Repo, PipelineID: mr.PipelineID}, mr.ID, true
		}
	case viewDetail:
		if d := m.detail.detail; d != nil && d.PipelineID > 0 {
			return watch.Target{Host: m.detail.client.Host(), Repo: m.detail.repo, PipelineID: d.PipelineID}, m.detail.id, true
		}
	case viewPipeline:
		if m.pipeline.pipe != nil {
			return watch.Target{Host: m.pipeline.client.Host(), Repo: m.pipeline.repo, PipelineID: m.pipeline.pipe.ID}, m.pipeline.changeID, true
		}
	case viewWatch:
		if e, sel := m.watchView.selected(); sel {
			return e.Target, e.ChangeID, true
		}
	}
	return watch.Target{}, "", false
}

func (m rootModel) changeClient(change forge.Change) forge.Forge {
	if client, err := clientForChange(m.client, change); err == nil {
		return client
	}
	return m.client
}

func clientForChange(client forge.Forge, change forge.Change) (forge.Forge, error) {
	if fleet, ok := client.(*forge.Fleet); ok {
		return fleet.ForChange(change)
	}
	return client, nil
}

// openCurrentCmd opens the active view's URL in the browser.
func (m rootModel) openCurrentCmd() tea.Cmd {
	url := m.currentURL()
	return func() tea.Msg {
		if url == "" {
			return browserOpenedMsg{err: fmt.Errorf("nothing to open here")}
		}
		return browserOpenedMsg{url: url, err: browser.Open(url)}
	}
}

// --- background watch poller ---

// ringBellMsg requests an audible terminal bell.
type ringBellMsg struct{}

// ringBell writes the BEL character directly to the terminal. The byte is
// non-printing, so it doesn't disturb the alt-screen rendering.
func ringBell() {
	fmt.Fprint(os.Stderr, "\a")
}

// formatWatchAlert renders a watch.Change as a discreet, colored alert line.
func formatWatchAlert(ch watch.Change) string {
	proj := shortProject(ch.Entry.Repo)
	id := fmt.Sprintf("#%d", ch.Entry.PipelineID)
	switch ch.Kind {
	case watch.PipelineFailed:
		return errStyle.Render(fmt.Sprintf("✘ %s %s failed", proj, id))
	case watch.PipelineDone:
		if ch.NewStatus == forge.StatusCanceled {
			return helpStyle.Render(fmt.Sprintf("○ %s %s canceled", proj, id))
		}
		return lipgloss.NewStyle().Foreground(colorGreen).Render(fmt.Sprintf("✓ %s %s passed", proj, id))
	case watch.JobFailed:
		return errStyle.Render(fmt.Sprintf("✘ %s %s: %s failed", proj, id, ch.JobName))
	case watch.JobFinished:
		return lipgloss.NewStyle().Foreground(colorGreen).Render(fmt.Sprintf("✓ %s %s: %s done", proj, id, ch.JobName))
	default:
		return ""
	}
}

// shortProject keeps the last two path segments of a project path for compact
// display (e.g. "group/sub/repo" -> "sub/repo").
func shortProject(p string) string {
	parts := strings.Split(p, "/")
	if len(parts) <= 2 {
		return p
	}
	return strings.Join(parts[len(parts)-2:], "/")
}

// watchTickMsg fires on the watch interval to refresh active watched pipelines.
type watchTickMsg struct{}
type watchHeartbeatMsg struct{}

type watchFetch struct {
	entry             watch.Entry
	pipeline          *forge.Pipeline // nil if the refresh failed
	started, finished time.Time
}

type watchResultMsg struct {
	fetches []watchFetch
	manual  bool
}

// watchTickCmd schedules the next background poll.
func watchTickCmd() tea.Cmd {
	return tea.Tick(watchInterval, func(time.Time) tea.Msg { return watchTickMsg{} })
}

func watchHeartbeatCmd() tea.Cmd {
	return tea.Tick(watch.Heartbeat, func(time.Time) tea.Msg { return watchHeartbeatMsg{} })
}

func (m *rootModel) publishWatches() {
	if m.publisher != nil {
		m.publishErr = m.publisher.Publish(m.watch.List(), time.Now())
	}
}

// fetchWatchesCmd fetches watches sequentially to stay gentle on the API.
// Manual refresh includes settled entries.
func (m rootModel) fetchWatchesCmd(targets []watch.Entry, manual bool) tea.Cmd {
	client := m.client
	return func() tea.Msg {
		res := watchResultMsg{manual: manual}
		for _, t := range targets {
			result := watchFetch{entry: t, started: time.Now()}
			hostClient, err := clientForChange(client, forge.Change{Host: t.Host, Repo: t.Repo})
			if err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				p, err := hostClient.PipelineWithJobs(forge.WithForceRefresh(ctx), t.Repo, t.PipelineID)
				cancel()
				if err == nil {
					result.pipeline = p
				}
			}
			result.finished = time.Now()
			res.fetches = append(res.fetches, result)
		}
		return res
	}
}

// startWatchingCmd begins the poll loop if it isn't already running and there
// is something active to watch.
func (m *rootModel) startWatchingCmd() tea.Cmd {
	if m.watching || !m.watch.HasActive() {
		return nil
	}
	m.watching = true
	return watchTickCmd()
}

// New builds the root Bubble Tea model.
func New(client forge.Forge) tea.Model {
	return newRootModel(client)
}

func newRootModel(client forge.Forge) rootModel {
	return rootModel{
		client: client,
		vocab:  forge.Vocab(client.Provider()),
		view:   viewList,
		mrList: newMRListModel(client),
		watch:  watch.New(),
	}
}

func (m rootModel) Init() tea.Cmd {
	if m.publisher != nil {
		return tea.Batch(m.mrList.spinner.Tick, m.mrList.fetchCmd(false), fetchInboxCmd(m.client, m.mrList.generation), watchHeartbeatCmd())
	}
	return m.mrList.Init()
}

func (m rootModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Track size so views opened later inherit it.
	if ws, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = ws.Width, ws.Height
	}

	// ctrl+d quits from anywhere (including text inputs).
	if key, ok := msg.(tea.KeyMsg); ok && key.String() == "ctrl+d" {
		return m, tea.Quit
	}

	if bo, ok := msg.(browserOpenedMsg); ok {
		if bo.err != nil {
			m.notice = errStyle.Render("✘ open: " + bo.err.Error())
		} else {
			m.notice = helpStyle.Render("↗ opened " + bo.url)
		}
		return m, nil
	}

	switch msg := msg.(type) {
	case inboxTickMsg:
		return m, fetchInboxCmd(m.client, m.mrList.generation)
	case inboxLoadedMsg:
		cmd := m.applyInbox(msg)
		return m, cmd
	case mrsLoadedMsg, mergedLoadedMsg, scopeSummaryLoadedMsg, mrsErrMsg:
		// List pagination and summaries continue while a change is open.
		var cmd tea.Cmd
		m.mrList, cmd = m.mrList.Update(msg)
		return m, cmd
	case watchTickMsg:
		if targets := m.watch.ActiveTargets(); len(targets) > 0 {
			return m, m.fetchWatchesCmd(targets, false)
		}
		m.watching = false
		return m, nil

	case watchHeartbeatMsg:
		m.publishWatches()
		return m, watchHeartbeatCmd()

	case watchResultMsg:
		if !msg.manual {
			m.watching = false
		}
		var bell tea.Cmd
		for _, fetch := range msg.fetches {
			ch := m.watch.Update(fetch.entry, fetch.pipeline, fetch.started, fetch.finished)
			if !msg.manual && ch.Kind != watch.ChangeNone {
				m.alert = formatWatchAlert(ch)
				if ch.Kind == watch.PipelineFailed || ch.Kind == watch.PipelineDone || ch.Kind == watch.JobFailed {
					bell = func() tea.Msg { return ringBellMsg{} }
				}
			}
		}
		m.publishWatches()
		// If the watch view is showing, refresh its rows from the registry.
		if m.view == viewWatch {
			m.watchView.reload()
		}
		// Reschedule if anything is still active.
		var cmds []tea.Cmd
		if c := m.startWatchingCmd(); c != nil {
			cmds = append(cmds, c)
		}
		if bell != nil {
			cmds = append(cmds, bell)
		}
		return m, tea.Batch(cmds...)

	case ringBellMsg:
		ringBell()
		return m, nil
	}

	// Any keypress clears lingering root-level notices/alerts. The w/W handlers
	// below re-set the alert after this, so their feedback still shows.
	if _, ok := msg.(tea.KeyMsg); ok {
		m.notice = ""
		m.alert = ""
	}

	// Help overlay: toggle with "?" (when no text input is active); while it's
	// open, "?"/esc close it and all other keys are swallowed.
	if key, ok := msg.(tea.KeyMsg); ok {
		if m.showHelp {
			switch key.String() {
			case "?", "esc", "q":
				m.showHelp = false
			case "ctrl+c":
				return m, tea.Quit
			}
			return m, nil
		}
		if key.String() == "?" && !m.inputActive() {
			m.showHelp = true
			return m, nil
		}
		// Open the focused item in a browser ("o"), unless typing into an input.
		if key.String() == "o" && !m.inputActive() {
			return m, m.openCurrentCmd()
		}
		if !m.inputActive() {
			switch key.String() {
			case "w":
				// Toggle watch on the focused pipeline.
				if target, changeID, ok := m.focusedPipeline(); ok {
					added := m.watch.Toggle(target, changeID)
					m.publishWatches()
					if m.view == viewWatch {
						m.watchView.reload()
					}
					if added {
						m.alert = helpStyle.Render(fmt.Sprintf("👁 watching #%d", target.PipelineID))
						return m, m.startWatchingCmd()
					}
					m.alert = helpStyle.Render(fmt.Sprintf("stopped watching #%d", target.PipelineID))
					return m, nil
				}
				m.alert = helpStyle.Render("no pipeline here to watch")
				return m, nil
			case "W":
				// Open the watch list view.
				if m.view != viewWatch {
					m.watchReturn = m.view
					m.watchView = newWatchModel(m.client, m.watch)
					m.view = viewWatch
					var szCmd tea.Cmd
					m.watchView, szCmd = m.watchView.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
					return m, szCmd
				}
			}
		}
	}

	switch m.view {
	case viewDetail:
		return m.updateDetail(msg)
	case viewDiff:
		return m.updateDiff(msg)
	case viewPipeline:
		return m.updatePipeline(msg)
	case viewJobLog:
		return m.updateJobLog(msg)
	case viewWatch:
		return m.updateWatch(msg)
	default:
		return m.updateList(msg)
	}
}

func (m rootModel) updateWatch(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc", "backspace", "q":
			m.view = m.watchReturn
			return m, nil
		case "r":
			return m, m.fetchWatchesCmd(m.watch.List(), true)
		case "x":
			if e, ok := m.watchView.selected(); ok {
				m.watch.Remove(e.Target)
				m.watchView.reload()
				m.publishWatches()
			}
			return m, nil
		case "enter":
			// Open the selected watched pipeline in the full pipeline view.
			if e, sel := m.watchView.selected(); sel {
				m.pipeReturn = viewWatch
				client := m.changeClient(forge.Change{Host: e.Host, Repo: e.Repo})
				m.pipeline = newPipelineModel(client, e.Repo, e.PipelineID, e.ChangeID)
				m.view = viewPipeline
				var szCmd tea.Cmd
				m.pipeline, szCmd = m.pipeline.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
				return m, tea.Batch(m.pipeline.Init(), szCmd)
			}
		}
	}

	var cmd tea.Cmd
	m.watchView, cmd = m.watchView.Update(msg)
	return m, cmd
}

func (m rootModel) updateList(msg tea.Msg) (tea.Model, tea.Cmd) {
	// When the list is capturing input (filter) or awaiting a y/N confirm,
	// let it own all keys except the hard interrupt.
	if key, ok := msg.(tea.KeyMsg); ok && !m.mrList.busy() {
		switch key.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "enter":
			if mr, ok := m.mrList.selected(); ok {
				m.detail = newDetailModel(m.changeClient(mr), mr.Repo, mr.ID)
				m.detail.fresh = m.publisher != nil && m.publisher.HasFeedback(mr)
				m.view = viewDetail
				var szCmd tea.Cmd
				m.detail, szCmd = m.detail.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
				return m, tea.Batch(m.detail.Init(), szCmd)
			}
		case "d":
			if mr, ok := m.mrList.selected(); ok {
				m.diff = newDiffModel(m.changeClient(mr), mr.Repo, mr.ID)
				m.view = viewDiff
				var szCmd tea.Cmd
				m.diff, szCmd = m.diff.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
				return m, tea.Batch(m.diff.Init(), szCmd)
			}
		case "p":
			if mr, ok := m.mrList.selected(); ok && mr.PipelineID > 0 {
				m.pipeReturn = viewList
				m.pipeline = newPipelineModel(m.changeClient(mr), mr.Repo, mr.PipelineID, mr.ID)
				m.view = viewPipeline
				var szCmd tea.Cmd
				m.pipeline, szCmd = m.pipeline.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
				return m, tea.Batch(m.pipeline.Init(), szCmd)
			}
		}
	} else if key, ok := msg.(tea.KeyMsg); ok && key.String() == "ctrl+c" {
		return m, tea.Quit
	}

	var cmd tea.Cmd
	m.mrList, cmd = m.mrList.Update(msg)
	return m, cmd
}

func (m rootModel) updateDetail(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc", "backspace":
			// Only leave the detail view when not composing a comment.
			if m.detail.mode == modeNone {
				m.view = viewList
				return m, nil
			}
		case "q":
			if m.detail.mode == modeNone {
				return m, tea.Quit
			}
		case "d":
			// Open the diff viewer for this MR.
			if m.detail.mode == modeNone {
				m.diff = newDiffModel(m.detail.client, m.detail.repo, m.detail.id)
				m.view = viewDiff
				var szCmd tea.Cmd
				m.diff, szCmd = m.diff.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
				return m, tea.Batch(m.diff.Init(), szCmd)
			}
		case "p":
			// Open the pipeline view, if this MR has a head pipeline.
			if m.detail.mode == modeNone && m.detail.detail != nil && m.detail.detail.PipelineID > 0 {
				m.pipeReturn = viewDetail
				m.pipeline = newPipelineModel(m.detail.client, m.detail.repo, m.detail.detail.PipelineID, m.detail.id)
				m.view = viewPipeline
				var szCmd tea.Cmd
				m.pipeline, szCmd = m.pipeline.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
				return m, tea.Batch(m.pipeline.Init(), szCmd)
			}
		}
	}

	if loaded, ok := msg.(detailLoadedMsg); ok {
		d := loaded.detail
		if loaded.host != m.detail.client.Host() || d.ID != m.detail.id || d.Repo != m.detail.repo {
			return m, nil
		}
		if m.publisher != nil {
			m.publisher.MarkSeen(loaded.host, d)
			m.publishWatches()
		}
	}
	var cmd tea.Cmd
	m.detail, cmd = m.detail.Update(msg)
	return m, cmd
}

func (m rootModel) updatePipeline(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc", "backspace":
			// Return to whichever view opened the pipeline (list, detail, or
			// watch). Default to detail if somehow unset.
			if m.pipeReturn == viewList || m.pipeReturn == viewWatch {
				m.view = m.pipeReturn
			} else {
				m.view = viewDetail
			}
			return m, nil
		case "q":
			return m, tea.Quit
		case "enter":
			if job, ok := m.pipeline.selectedJob(); ok {
				m.jobLog = newJobLogModel(m.pipeline.client, m.pipeline.repo, job)
				m.view = viewJobLog
				var szCmd tea.Cmd
				m.jobLog, szCmd = m.jobLog.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
				return m, tea.Batch(m.jobLog.Init(), szCmd)
			}
		}
	}

	var cmd tea.Cmd
	m.pipeline, cmd = m.pipeline.Update(msg)
	return m, cmd
}

func (m rootModel) updateJobLog(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc", "backspace":
			m.view = viewPipeline
			return m, nil
		case "q":
			return m, tea.Quit
		}
	}

	var cmd tea.Cmd
	m.jobLog, cmd = m.jobLog.Update(msg)
	return m, cmd
}

func (m rootModel) updateDiff(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc", "backspace":
			if m.diff.mode == diffModeNone {
				m.view = viewDetail
				return m, nil
			}
		case "q":
			if m.diff.mode == diffModeNone {
				return m, tea.Quit
			}
		}
	}

	var cmd tea.Cmd
	m.diff, cmd = m.diff.Update(msg)
	return m, cmd
}

func (m rootModel) View() string {
	if m.showHelp {
		return renderHelpOverlay(m.view, m.vocab, m.client.Capabilities(), m.width, m.height)
	}
	var body string
	switch m.view {
	case viewDetail:
		body = m.detail.View()
	case viewDiff:
		body = m.diff.View()
	case viewPipeline:
		body = m.pipeline.View()
	case viewJobLog:
		body = m.jobLog.View()
	case viewWatch:
		body = m.watchView.View()
	default:
		body = m.mrList.View()
	}

	// Overlay the transient notice on the bottom line (left), and the watch
	// alert pinned bottom-right, keeping total height constant.
	if m.notice != "" || m.alert != "" || m.publishErr != nil {
		lines := strings.Split(body, "\n")
		last := len(lines) - 1
		left := m.notice
		if left == "" && m.publishErr != nil {
			left = errStyle.Render("Herdr: " + m.publishErr.Error())
		}
		if left == "" {
			left = lines[last]
		}
		merged := left
		if m.alert != "" {
			gap := m.width - lipgloss.Width(left) - lipgloss.Width(m.alert) - 1
			if gap < 1 {
				gap = 1
			}
			merged = left + strings.Repeat(" ", gap) + m.alert
		}
		lines[last] = truncateToWidth(merged, max(m.width, 1))
		body = strings.Join(lines, "\n")
	}
	return body
}

// Run starts the full-screen Bubble Tea program.
func Run(client forge.Forge, snapshotPath string) error {
	model := newRootModel(client)
	if snapshotPath != "" {
		model.publisher, model.publishErr = watch.OpenPublisher(snapshotPath)
		if model.publisher != nil {
			model.publishWatches()
			defer func() {
				if err := model.publisher.Close(); err != nil {
					fmt.Fprintln(os.Stderr, "glx: Herdr:", err)
				}
			}()
		}
	}
	p := tea.NewProgram(model, tea.WithAltScreen())
	_, err := p.Run()
	return err
}
