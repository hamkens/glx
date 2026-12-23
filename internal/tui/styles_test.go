package tui

import (
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/hamkens/glx/internal/forge"
)

func TestApprovalGlyphByScope(t *testing.T) {
	previous := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
	lipgloss.SetColorProfile(termenv.ANSI)

	optional := forge.Change{Approved: true, Draft: true}
	approved := forge.Change{Approved: true, HasApprovals: true}
	partial := forge.Change{HasApprovals: true, ApprovedByMe: true, ApprovalsLeft: 1}
	for _, tc := range []struct {
		scope forge.Scope
		mr    forge.Change
		color lipgloss.Color
		glyph string
	}{
		{forge.ScopeAuthored, optional, colorGreen, "-"},
		{forge.ScopeAuthored, approved, colorGreen, "✓"},
		{forge.ScopeAuthored, partial, colorYellow, "1"},
		{forge.ScopeAuthored, forge.Change{}, colorSubtle, "-"},
		{forge.ScopeReviewer, optional, colorGreen, "-"},
		{forge.ScopeReviewer, approved, "15", "✓"},
		{forge.ScopeReviewer, partial, colorGreen, "✓"},
		{forge.ScopeAssigned, optional, colorGreen, "-"},
		{forge.ScopeAssigned, approved, "15", "✓"},
		{forge.ScopeAssigned, partial, colorGreen, "✓"},
	} {
		want := lipgloss.NewStyle().Foreground(tc.color).Render(tc.glyph)
		if got := approvalGlyph(tc.scope, tc.mr); got != want {
			t.Errorf("%s: got %q, want %q", tc.scope, got, want)
		}
	}
}
