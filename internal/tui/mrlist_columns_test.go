package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/hamkens/glx/internal/forge"
)

func TestChangeRowsAlignColumns(t *testing.T) {
	m := mrListModel{
		width: 100,
		vocab: forge.Vocab(forge.ProviderGitLab),
		rows: []mrRow{
			{mr: forge.Change{ID: "1", Title: "First title", ApprovalsLeft: 3}},
			{mr: forge.Change{ID: "22", Title: "Second title", ApprovalsLeft: 29}},
			{mr: forge.Change{ID: "333", Title: "Third title", ApprovalsLeft: 100}},
			{mr: forge.Change{ID: "4444", Title: "Merged title", MergedAt: time.Now().Add(-2 * time.Hour).Format(time.RFC3339)}},
		},
	}

	var idColumn, titleColumn int
	for i, row := range m.rows {
		line := m.renderRow(i, "")
		idIndex := strings.Index(line, "!"+row.mr.ID)
		titleIndex := strings.Index(line, row.mr.Title)
		if idIndex < 0 || titleIndex < 0 {
			t.Fatalf("row %d missing ID or title: %q", i, line)
		}
		idPos, titlePos := lipgloss.Width(line[:idIndex]), lipgloss.Width(line[:titleIndex])
		if i == 0 {
			idColumn, titleColumn = idPos, titlePos
		} else if idPos != idColumn || titlePos != titleColumn {
			t.Errorf("row %d: ID and title at %d, %d; want %d, %d", i, idPos, titlePos, idColumn, titleColumn)
		}
	}
}
