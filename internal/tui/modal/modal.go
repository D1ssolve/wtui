package modal

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/cellbuf"

	"github.com/D1ssolve/wtui/internal/tui/theme"
)

type Modal interface {
	Update(msg tea.Msg) (Modal, tea.Cmd)
	View() string
	Title() string

	SetTerminalSize(width, height int)
}

var (
	modalColorBorder  = theme.Primary
	modalColorDim     = theme.TextMuted
	modalColorNormal  = theme.Text
	modalColorWarning = theme.Warning
	modalColorDanger  = theme.Danger
	modalColorSuccess = theme.Success
	modalColorInfo    = theme.Info
)

func boxStyle(innerWidth int) lipgloss.Style {
	return theme.FocusedGlassBorder(modalColorBorder).
		Width(innerWidth+2).
		Padding(0, 1)
}

func overlayContentSize(termW, termH int) (int, int) {
	style := boxStyle(0)
	width := min(max(termW*50/100, 50), max(termW-4, 0)) - style.GetHorizontalPadding()
	return max(0, min(width, termW-style.GetHorizontalFrameSize())),
		max(0, min(max(termH*70/100, 10), termH-style.GetVerticalFrameSize()))
}

func wrappedHeight(s string, width int) int {
	return strings.Count(ansi.Wrap(s, max(1, width), " "), "\n") + 1
}

func OverlayView(content string, termW, termH int) string {
	width := min(max(termW*50/100, 50), max(termW-4, 1))
	height := min(max(termH*70/100, 10), termH-2)
	// Keep keycap padding with its label: Lip Gloss v2 wraps styled spaces as ordinary breaks.
	style := boxStyle(width).Height(height + 2)
	content = cellbuf.Wrap(content, width-style.GetHorizontalPadding(), "")
	boxed := style.Render(content)
	return lipgloss.Place(termW, termH, lipgloss.Center, lipgloss.Center, boxed)
}
