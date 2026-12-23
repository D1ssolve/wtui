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
	// tags[i] names the operation that produced lines[i]; 0 means unattributed.
	tags []uint64
	tag  uint64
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
	p.tags = append(p.tags, p.tag)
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

// SetTag attributes the lines appended from now on to operation tag (0: unattributed).
func (p *OutputPanel) SetTag(tag uint64) { p.tag = tag }

// Retag attributes every entry appended since mark to operation tag.
func (p *OutputPanel) Retag(mark int, tag uint64) {
	for i := p.index(mark); i < len(p.tags); i++ {
		p.tags[i] = tag
	}
}

// TextOf returns the entries appended since mark by operation tag, plus unattributed ones,
// without styling and cut to their last limit physical lines: one entry may hold several.
func (p *OutputPanel) TextOf(tag uint64, mark, limit int) string {
	var own []string
	for i := p.index(mark); i < len(p.lines); i++ {
		if p.tags[i] == tag || p.tags[i] == 0 {
			own = append(own, p.lines[i])
		}
	}
	text := plainText(own[max(0, len(own)-limit):])
	if physical := strings.Split(text, "\n"); len(physical) > limit {
		text = strings.Join(physical[len(physical)-limit:], "\n")
	}
	return text
}

// index converts a mark to a position in the retained entries.
func (p *OutputPanel) index(mark int) int {
	return min(len(p.lines), max(0, mark-(p.appended-len(p.lines))))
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
