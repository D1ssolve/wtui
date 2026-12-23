package panels

import (
	"image/color"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/D1ssolve/wtui/internal/logutil"
	uitheme "github.com/D1ssolve/wtui/internal/tui/theme"
)

var (
	outColorDim    = colorDim
	outColorNormal = colorNormal
)

type OutputPanel struct {
	viewport viewport.Model
	lines    []string
	// appended counts every AppendLine call; marks stay valid even if lines are ever trimmed.
	appended int
	focused  bool
	width    int
	height   int
	now      func() time.Time
}

func NewOutputPanel(width, height int) OutputPanel {
	inner := innerDimensions(width, height)
	vpHeight := max(0, inner.h-1)
	vp := viewport.New(viewport.WithWidth(inner.w), viewport.WithHeight(vpHeight))
	return OutputPanel{
		viewport: vp,
		width:    width,
		height:   height,
		now:      time.Now,
	}
}

func (p *OutputPanel) AppendLine(line string) {
	line = logutil.RedactURLUserinfo(line)
	now := time.Now
	if p.now != nil {
		now = p.now
	}
	symbol, color := outputSymbol(line)
	dimStyle := lipgloss.NewStyle().Foreground(outColorDim)
	formatted := dimStyle.Render(now().Format("15:04:05")+"   ") +
		lipgloss.NewStyle().Foreground(color).Render(symbol+"  ") +
		lipgloss.NewStyle().Foreground(outColorNormal).Render(line)
	p.lines = append(p.lines, formatted)
	p.appended++
	p.rebuildContent()
	p.viewport.GotoBottom()
}

// RecentText returns up to n last output lines without styling.
func (p *OutputPanel) RecentText(n int) string {
	return plainText(p.lines[max(0, len(p.lines)-n):])
}

// Len counts the entries appended so far; it never decreases, so it works as a mark.
func (p *OutputPanel) Len() int {
	return p.appended
}

// TextSince returns the entries appended after mark without styling, cut to their last limit
// physical lines: one entry may hold several lines. Entries no longer retained are absent.
func (p *OutputPanel) TextSince(mark, limit int) string {
	retainedFrom := p.appended - len(p.lines)
	lines := p.lines[min(len(p.lines), max(0, mark-retainedFrom)):]
	text := plainText(lines[max(0, len(lines)-limit):])
	if physical := strings.Split(text, "\n"); len(physical) > limit {
		text = strings.Join(physical[len(physical)-limit:], "\n")
	}
	return text
}

func plainText(lines []string) string {
	plain := make([]string, len(lines))
	for i, line := range lines {
		plain[i] = ansi.Strip(line)
	}
	return strings.Join(plain, "\n")
}

func (p *OutputPanel) SetSize(width, height int) {
	p.width = width
	p.height = height
	inner := innerDimensions(width, height)
	vpHeight := max(0, inner.h-1)
	p.viewport.SetWidth(inner.w)
	p.viewport.SetHeight(vpHeight)
	p.rebuildContent()
}

func (p *OutputPanel) SetFocused(focused bool) {
	p.focused = focused
}

func (p OutputPanel) Update(msg tea.Msg) (OutputPanel, tea.Cmd) {
	if !p.focused {
		return p, nil
	}

	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "j", "down":
			p.viewport.ScrollDown(1)
			return p, nil

		case "k", "up":
			p.viewport.ScrollUp(1)
			return p, nil

		case "g":
			p.viewport.GotoTop()
			return p, nil

		case "G":
			p.viewport.GotoBottom()
			return p, nil

		case "esc":
			return p, func() tea.Msg { return FocusTasksMsg{} }
		}
	}

	var cmd tea.Cmd
	p.viewport, cmd = p.viewport.Update(msg)
	return p, cmd
}

func (p OutputPanel) View() string {
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(panelColorPrimary)
	title := titleStyle.Render("▣  OUTPUT")

	content := lipgloss.JoinVertical(lipgloss.Left,
		title,
		p.viewport.View(),
	)

	return renderPanelFrame(p.focused, p.width, p.height, title, content)
}

func outputSymbol(line string) (string, color.Color) {
	lower := strings.ToLower(line)
	switch {
	case strings.Contains(lower, "failed=0"):
		return "✓", uitheme.Success
	case strings.Contains(lower, "failed"), strings.Contains(lower, "error"), strings.Contains(lower, "cancelled"):
		return "✗", uitheme.Danger
	case strings.Contains(lower, "warning"), strings.Contains(lower, "dirty"), strings.Contains(lower, "modified"):
		return "!", uitheme.Warning
	case strings.Contains(lower, "clean"), strings.Contains(lower, "complete"), strings.Contains(lower, "created"), strings.Contains(lower, "merged"):
		return "✓", uitheme.Success
	default:
		return "›", uitheme.TextMuted
	}
}

func (p *OutputPanel) rebuildContent() {
	if len(p.lines) == 0 {
		p.viewport.SetContent("")
		return
	}
	p.viewport.SetContent(strings.Join(p.lines, "\n"))
}

func (p *OutputPanel) ScrollUp(lines int) {
	p.viewport.ScrollUp(lines)
}

func (p *OutputPanel) ScrollDown(lines int) {
	p.viewport.ScrollDown(lines)
}
