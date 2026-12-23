package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/hamkens/glx/internal/forge"
)

func TestDetailMergeTrainConfirmation(t *testing.T) {
	v := forge.Vocab(forge.ProviderGitLab)
	d := &forge.ChangeDetail{State: forge.StateOpen, MergeState: forge.MergeStateMergeable, MergeViaQueue: true, Approved: true}
	m := detailModel{detail: d, vocab: v}
	if label := mergeStatusLabel(d, v); !strings.Contains(label, "ready for merge train") {
		t.Fatalf("unexpected merge status: %s", label)
	}
	key := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}}
	next, cmd := m.Update(key)
	if cmd != nil || next.mode != modeConfirmMerge || !strings.Contains(next.footer(), "merge train? [y/N]") {
		t.Fatalf("expected train confirmation: %s", next.footer())
	}
	d.ApprovalsLeft = 1
	next, _ = m.Update(key)
	if next.mode == modeConfirmMerge || !strings.Contains(next.flash, "approval") {
		t.Fatal("missing approval must still block the merge train")
	}
}
