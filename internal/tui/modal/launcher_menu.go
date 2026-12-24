package modal

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/D1ssolve/wtui/internal/launcher"
	"github.com/D1ssolve/wtui/internal/tui/theme"
)

var _ Modal = (*LauncherMenu)(nil)

// LauncherTarget is what the menu opens: a task, or a release when ReleaseID is set.
type LauncherTarget struct {
	TaskID    string
	ReleaseID string
	Dir       string
}

type LaunchMsg struct {
	Menu     *LauncherMenu
	Launcher launcher.Row
	Target   LauncherTarget
}

type RescanLaunchersMsg struct{ Menu *LauncherMenu }

const (
	launcherScanningLine = "Scanning for installed tools…"
	launcherEmptyTitle   = "No launchers found."
	launcherEmptyHelp    = "Press Ctrl+R to scan again, or add your own under open.tools in the config."
)

// launcherHints are wrapped as whole segments, so a key never leaves its label.
var launcherHints = []string{"[key] open", "[↑/↓] [Enter] select", "[Ctrl+R] rescan", "[Esc] close"}

type launcherLoadState uint8

const (
	launcherLoading launcherLoadState = iota
	launcherRescanQueued
	launcherRescanning
	launcherReady
)

type LauncherMenu struct {
	target        LauncherTarget
	rows          []launcher.Row
	cursor        int
	state         launcherLoadState
	pending       string
	pendingLaunch tea.Cmd
	chosen        bool
	scanning      bool
	width         int
	height        int
}

// NewLauncherMenu starts empty and silent: the caller loads the rows and passes them to SetRows.
// A stored list arrives at once, so the menu must not claim a scan before one is known to run.
func NewLauncherMenu(target LauncherTarget) *LauncherMenu {
	return &LauncherMenu{target: target}
}

func (m *LauncherMenu) Title() string {
	if m.target.ReleaseID != "" {
		return "Open release " + m.target.ReleaseID + " in…"
	}
	return "Open " + m.target.TaskID + " in…"
}

func (m *LauncherMenu) SetTerminalSize(width, height int) {
	m.width, m.height = width, height
}

func (m *LauncherMenu) SetRows(rows []launcher.Row) tea.Cmd {
	if m.state == launcherRescanQueued {
		// Discard the cached rows before replaying any buffered selection.
		return m.rescan()
	}
	selected := ""
	if m.cursor < len(m.rows) {
		selected = m.rows[m.cursor].ID
	}
	m.rows, m.state, m.scanning = rows, launcherReady, false
	index := slices.IndexFunc(rows, func(r launcher.Row) bool { return r.ID == selected })
	m.cursor = max(0, index)
	if cmd := m.pendingLaunch; cmd != nil {
		m.pendingLaunch = nil
		return cmd
	}
	key := m.pending
	m.pending = ""
	if key == "enter" && selected != "" && index < 0 {
		return nil
	}
	return m.launchKey(key)
}

// ShowScanning says that the first rows are slow to arrive because the tools are being scanned.
func (m *LauncherMenu) ShowScanning() {
	m.scanning = m.state != launcherReady
}

func (m *LauncherMenu) rescan() tea.Cmd {
	m.state, m.scanning = launcherRescanning, true
	return func() tea.Msg { return RescanLaunchersMsg{Menu: m} }
}

func (m *LauncherMenu) Rows() []launcher.Row { return m.rows }

func (m *LauncherMenu) Scanning() bool { return m.scanning }

func (m *LauncherMenu) Update(msg tea.Msg) (Modal, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	pressed := key.String()
	switch pressed {
	case "esc":
		return nil, nil
	case "ctrl+c":
		return m, tea.Quit
	}
	if m.chosen || m.pending != "" {
		return m, nil
	}
	switch pressed {
	case "ctrl+r":
		switch m.state {
		case launcherLoading:
			m.state, m.scanning = launcherRescanQueued, true
		case launcherReady:
			return m, m.rescan()
		}
	case "up":
		m.cursor = max(m.cursor-1, 0)
	case "down":
		m.cursor = max(min(m.cursor+1, len(m.rows)-1), 0)
	default:
		if m.state != launcherReady {
			if len(m.rows) > 0 && pressed != "enter" {
				// Capture the displayed row now: a rescan can reuse its key.
				m.pendingLaunch = m.launchKey(pressed)
			} else if pressed == "enter" || len(pressed) == 1 && strings.Contains(launcher.KeyAlphabet, pressed) {
				m.pending = pressed
			}
			return m, nil
		}
		return m, m.launchKey(pressed)
	}
	return m, nil
}

func (m *LauncherMenu) launchKey(key string) tea.Cmd {
	if key == "enter" && m.cursor < len(m.rows) {
		return m.launch(m.rows[m.cursor])
	}
	for _, row := range m.rows {
		if row.Key != "" && row.Key == key {
			return m.launch(row)
		}
	}
	return nil
}

func (m *LauncherMenu) launch(row launcher.Row) tea.Cmd {
	// Claim the choice before returning the command: its message can arrive after more keys.
	m.chosen = true
	target := m.target
	return func() tea.Msg { return LaunchMsg{Menu: m, Launcher: row, Target: target} }
}

func (m *LauncherMenu) View() string {
	width, height := 48, 16
	if m.width > 0 && m.height > 0 {
		width, height = overlayContentSize(m.width, m.height)
	}
	dim := lipgloss.NewStyle().Foreground(modalColorDim)

	hints := wrapHints(width, launcherHints)
	// The list takes what the title and the hints leave; blank lines frame it only when there is room.
	body, gap := max(height-1-len(hints), 1), ""
	if body >= 8 {
		body, gap = body-2, "\n"
	}

	status := ""
	switch {
	case m.scanning && len(m.rows) > 0:
		status = "scanning…"
	case len(m.rows) > body:
		status = fmt.Sprintf("%d/%d", m.cursor+1, len(m.rows))
	}
	title := ansi.Truncate(m.Title(), max(width-lipgloss.Width(status)-1, 1), "…")
	header := lipgloss.NewStyle().Bold(true).Foreground(modalColorBorder).Render(title)
	if status != "" {
		header += strings.Repeat(" ", max(width-lipgloss.Width(title)-lipgloss.Width(status), 1)) + dim.Render(status)
	}

	var content []string
	switch {
	case len(m.rows) > 0:
		start := max(0, m.cursor-body+1)
		for i := start; i < min(len(m.rows), start+body); i++ {
			content = append(content, m.rowLine(i, width))
		}
	case m.scanning:
		content = []string{dim.Render(launcherScanningLine)}
	case m.state == launcherReady:
		content = []string{lipgloss.NewStyle().Foreground(modalColorNormal).Render(launcherEmptyTitle)}
		for _, line := range strings.Split(ansi.Wrap(launcherEmptyHelp, width, " "), "\n") {
			content = append(content, dim.Render(line))
		}
		content = content[:min(len(content), body)]
	}
	return header + "\n" + gap + strings.Join(content, "\n") + "\n" + gap + strings.Join(hints, "\n")
}

func (m *LauncherMenu) rowLine(i, width int) string {
	row := m.rows[i]
	accent := lipgloss.NewStyle().Bold(true).Foreground(modalColorBorder)
	marker, text := "  ", lipgloss.NewStyle().Foreground(modalColorNormal)
	if i == m.cursor {
		marker, text = accent.Render("▸")+" ", text.Bold(true)
	}
	label := ansi.Truncate(launcher.Label(row.Name, row.Key), max(width-2, 1), "…")
	// Label marks the key as "[z]" inside the name or in front of it; the first match is that mark.
	at := -1
	if row.Key != "" {
		for _, mark := range []string{"[" + row.Key + "]", "[" + strings.ToUpper(row.Key) + "]"} {
			if j := strings.Index(label, mark); j >= 0 && (at < 0 || j < at) {
				at = j
			}
		}
		if at < 0 && width >= 6 {
			return marker + accent.Render("["+row.Key+"]") + text.Render(ansi.Truncate(" "+row.Name, width-5, "…"))
		}
	}
	if at < 0 {
		return marker + text.Render(label)
	}
	end := at + len(row.Key) + 2
	return marker + text.Render(label[:at]) + accent.Render(label[at:end]) + text.Render(label[end:])
}

func wrapHints(width int, hints []string) []string {
	fill := func(limit int) []string {
		var lines []string
		line, used := "", 0
		for _, hint := range hints {
			part := theme.HintLine(hint)
			partWidth := lipgloss.Width(part)
			if line != "" && used+2+partWidth > limit {
				lines = append(lines, line)
				line, used = "", 0
			}
			if line != "" {
				line += "  "
				used += 2
			}
			line += part
			used += partWidth
		}
		return append(lines, line)
	}
	lines := fill(width)
	// The narrowest limit with no extra line balances the lines instead of orphaning the last hint.
	for limit := width - 1; limit > 0; limit-- {
		balanced := fill(limit)
		if len(balanced) > len(lines) {
			break
		}
		lines = balanced
	}
	return lines
}
