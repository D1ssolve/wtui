package modal

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/tui/theme"
)

const (
	serviceFlowInto = iota
	serviceFlowThenInto

	serviceFlowSuggestionRows = 8
	serviceFlowCauseLines     = 3
	// Rows kept free above and below the dialog so a wrapped hint never pushes it off screen.
	serviceFlowMargin = 2
)

var serviceFlowLabels = [2]string{"MR into", "Then merge into (optional)"}

var _ Modal = (*ServiceFlowOverrideDialog)(nil)

// ServiceFlowOverrideDialog edits where one service's review goes for one task: the MR target
// and an optional branch that target is merged into afterwards.
type ServiceFlowOverrideDialog struct {
	taskID         string
	service        string
	defaultTargets []string
	inputs         [2]textinput.Model
	focus          int

	branches            []string
	branchesLoaded      bool
	branchesUnavailable string
	cursor              int

	saving                   bool
	failureCause, failureFix string
	width, height            int
}

func NewServiceFlowOverrideDialog(taskID, service string, saved gitflow.TaskServiceOverride, defaultTargets []string) *ServiceFlowOverrideDialog {
	d := &ServiceFlowOverrideDialog{taskID: taskID, service: service, defaultTargets: defaultTargets}
	placeholders := [2]string{"branch on the remote", "empty: no follow-up merge"}
	values := [2]string{saved.Into, saved.ThenInto}
	for i := range d.inputs {
		input := textinput.New()
		input.Prompt = ""
		input.Placeholder = placeholders[i]
		input.SetWidth(40)
		styles := input.Styles()
		styles.Focused.Placeholder = lipgloss.NewStyle().Foreground(modalColorDim)
		styles.Blurred.Placeholder = styles.Focused.Placeholder
		styles.Blurred.Text = styles.Focused.Text
		input.SetStyles(styles)
		input.SetValue(values[i])
		d.inputs[i] = input
	}
	d.inputs[serviceFlowInto].Focus()
	return d
}

func (d *ServiceFlowOverrideDialog) Title() string {
	return "Flow for " + d.service + " in " + d.taskID
}

func (d *ServiceFlowOverrideDialog) SetTerminalSize(width, height int) {
	d.width, d.height = width, height
}

func (d *ServiceFlowOverrideDialog) Target() (taskID, service string) {
	return d.taskID, d.service
}

func (d *ServiceFlowOverrideDialog) SetBranches(branches []string) {
	d.branches, d.branchesLoaded, d.branchesUnavailable, d.cursor = branches, true, "", 0
}

func (d *ServiceFlowOverrideDialog) SetBranchesUnavailable(cause string) {
	d.branches, d.branchesLoaded, d.branchesUnavailable, d.cursor = nil, true, firstLine(cause), 0
}

func (d *ServiceFlowOverrideDialog) SetSaving() {
	d.saving, d.failureCause, d.failureFix = true, "", ""
}

// ShowFailure keeps the dialog compact: the full diagnostic stays in the output panel and the log.
func (d *ServiceFlowOverrideDialog) ShowFailure(cause, fix string) {
	d.saving, d.failureCause, d.failureFix = false, firstLine(cause), fix
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

func (d *ServiceFlowOverrideDialog) Update(msg tea.Msg) (Modal, tea.Cmd) {
	key, isKey := msg.(tea.KeyPressMsg)
	if isKey && key.String() == "esc" {
		return d, func() tea.Msg { return CloseModalMsg{} }
	}
	// Frozen while saving: a rejected save must come back to the values it was given.
	if d.saving {
		return d, nil
	}
	if isKey {
		switch key.String() {
		case "enter":
			return d, d.submit()
		case "ctrl+r":
			taskID, service := d.taskID, d.service
			return d, func() tea.Msg {
				return SubmitServiceFlowOverrideMsg{TaskID: taskID, ServiceName: service, Clear: true}
			}
		case "ctrl+n":
			d.focusField(1 - d.focus)
			return d, nil
		case "tab":
			if matches := d.matchingBranches(); d.cursor < len(matches) {
				d.inputs[d.focus].SetValue(matches[d.cursor])
				d.inputs[d.focus].CursorEnd()
				d.edited()
			}
			return d, nil
		case "up":
			d.cursor = max(d.cursor-1, 0)
			return d, nil
		case "down":
			d.cursor = max(min(d.cursor+1, len(d.matchingBranches())-1), 0)
			return d, nil
		}
	}
	before := d.inputs[d.focus].Value()
	var cmd tea.Cmd
	d.inputs[d.focus], cmd = d.inputs[d.focus].Update(msg)
	if d.inputs[d.focus].Value() != before {
		d.edited()
	}
	return d, cmd
}

func (d *ServiceFlowOverrideDialog) edited() {
	d.cursor, d.failureCause, d.failureFix = 0, "", ""
}

func (d *ServiceFlowOverrideDialog) focusField(field int) {
	d.inputs[d.focus].Blur()
	d.focus, d.cursor = field, 0
	d.inputs[field].Focus()
}

// Only the missing MR target is refused here; every other rule belongs to the manager, which
// knows the task's flow and its remote.
func (d *ServiceFlowOverrideDialog) submit() tea.Cmd {
	override := gitflow.TaskServiceOverride{
		Into:     strings.TrimSpace(d.inputs[serviceFlowInto].Value()),
		ThenInto: strings.TrimSpace(d.inputs[serviceFlowThenInto].Value()),
	}
	if override.Into == "" {
		d.failureCause, d.failureFix = "MR into is empty.", "Type the branch the MR should target."
		d.focusField(serviceFlowInto)
		return nil
	}
	taskID, service := d.taskID, d.service
	return func() tea.Msg {
		return SubmitServiceFlowOverrideMsg{TaskID: taskID, ServiceName: service, Override: override}
	}
}

func (d *ServiceFlowOverrideDialog) matchingBranches() []string {
	query := strings.ToLower(strings.TrimSpace(d.inputs[d.focus].Value()))
	var matches []string
	for _, branch := range d.branches {
		if strings.Contains(strings.ToLower(branch), query) {
			matches = append(matches, branch)
		}
	}
	return matches
}

func (d *ServiceFlowOverrideDialog) View() string {
	width, suggestionRows := 48, serviceFlowSuggestionRows
	if d.width > 0 && d.height > 0 {
		width, _ = overlayContentSize(d.width, d.height)
		limit := d.height - boxStyle(0).GetVerticalFrameSize() - serviceFlowMargin
		suggestionRows = max(0, min(suggestionRows, limit-wrappedHeight(d.render(width, 0), width)))
	}
	return d.render(width, suggestionRows)
}

func (d *ServiceFlowOverrideDialog) render(width, suggestionRows int) string {
	title := lipgloss.NewStyle().Bold(true).Foreground(modalColorBorder)
	focused := lipgloss.NewStyle().Bold(true).Foreground(modalColorNormal)
	normal := lipgloss.NewStyle().Foreground(modalColorNormal)
	dim := lipgloss.NewStyle().Foreground(modalColorDim)
	danger := lipgloss.NewStyle().Foreground(modalColorDanger)

	var sb strings.Builder
	sb.WriteString(title.Render(d.Title()) + "\n")
	for i := range d.inputs {
		label := dim
		if i == d.focus {
			label = focused
		}
		sb.WriteString("\n" + label.Render(serviceFlowLabels[i]) + "\n" + d.inputs[i].View() + "\n")
		if i == d.focus {
			sb.WriteString(d.suggestions(width, suggestionRows))
		}
	}
	if len(d.defaultTargets) > 0 {
		sb.WriteString("\n" + dim.Render("default: "+strings.Join(d.defaultTargets, ", ")) + "\n")
	}
	if d.failureCause != "" {
		cause := ansi.Truncate(d.failureCause, serviceFlowCauseLines*width, "…")
		sb.WriteString("\n" + danger.Render(cause) + "\n" + normal.Render("Next: "+d.failureFix) + "\n")
	}
	// Two lines that each fit the narrowest dialog: a wrapped hint would part a key from its label.
	hint := "[Tab] accept  [↑/↓] pick  [Ctrl+N] next field\n[Enter] save  [Ctrl+R] reset  [Esc] cancel"
	if d.saving {
		hint = "Saving...  [Esc] close"
	}
	return sb.String() + "\n" + theme.HintLine(hint)
}

func (d *ServiceFlowOverrideDialog) suggestions(width, rows int) string {
	if rows <= 0 {
		return ""
	}
	dim := lipgloss.NewStyle().Foreground(modalColorDim)
	switch {
	case !d.branchesLoaded:
		return dim.Render("  Loading remote branches...") + "\n"
	case d.branchesUnavailable != "":
		note := lipgloss.NewStyle().Foreground(modalColorWarning).
			Render(ansi.Truncate("  No suggestions: "+d.branchesUnavailable, width, "…")) + "\n"
		if rows > 1 {
			note += dim.Render("  Next: type the branch name.") + "\n"
		}
		return note
	}
	matches := d.matchingBranches()
	if len(matches) == 0 {
		return dim.Render("  No remote branch matches.") + "\n"
	}
	normal := lipgloss.NewStyle().Foreground(modalColorNormal)
	selected := lipgloss.NewStyle().Bold(true).Foreground(modalColorBorder)
	start := max(0, d.cursor-rows+1)
	var sb strings.Builder
	for i := start; i < min(len(matches), start+rows); i++ {
		marker, style := "    ", normal
		if i == d.cursor {
			marker, style = "  ▸ ", selected
		}
		sb.WriteString(style.Render(ansi.Truncate(marker+matches[i], width, "…")) + "\n")
	}
	return sb.String()
}
