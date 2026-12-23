package modal

import (
	"fmt"
	"github.com/D1ssolve/wtui/internal/tui/theme"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/D1ssolve/wtui/internal/task"
)

type cleanupOption uint8

const (
	cleanupTasks cleanupOption = iota
	cleanupRelease
	cleanupRemoteTaskBranches
	cleanupRemoteReleaseBranches
)

type releaseCleanupRow struct {
	option cleanupOption
	label  string
}

var releaseCleanupRows = []releaseCleanupRow{
	{cleanupTasks, "Remove task worktrees and task directories"},
	{cleanupRelease, "Remove release worktrees and manifest"},
	{cleanupRemoteTaskBranches, "Delete remote task branches"},
	{cleanupRemoteReleaseBranches, "Delete remote release branches"},
}

type ReleaseCleanupChecklistModal struct {
	preview       task.ReleaseCleanupPreview
	selection     task.ReleaseCleanupSelection
	rows          []releaseCleanupRow
	selectedIndex int
	width         int
	height        int
	contentWidth  int
	contentHeight int
	viewport      viewport.Model
	scrollable    bool
}

const (
	releaseCleanupMinWidth  = 40
	releaseCleanupMinHeight = 16
)

func NewReleaseCleanupChecklistModal(preview task.ReleaseCleanupPreview) *ReleaseCleanupChecklistModal {
	selection := task.ReleaseCleanupSelection{
		DeleteRelease:               preview.Selection.DeleteRelease,
		RemoveTasks:                 preview.Selection.RemoveTasks,
		DeleteLocalTaskBranches:     preview.Selection.DeleteLocalTaskBranches,
		DeleteRemoteTaskBranches:    preview.Selection.DeleteRemoteTaskBranches,
		RemoveRelease:               preview.Selection.RemoveRelease,
		DeleteLocalReleaseBranches:  preview.Selection.DeleteLocalReleaseBranches,
		DeleteRemoteReleaseBranches: preview.Selection.DeleteRemoteReleaseBranches,
	}
	rows := append([]releaseCleanupRow(nil), releaseCleanupRows...)
	if preview.Selection.DeleteRelease {
		rows = nil
	}
	return &ReleaseCleanupChecklistModal{
		preview:   preview,
		selection: selection,
		rows:      rows,
		viewport:  viewport.New(viewport.WithWidth(1), viewport.WithHeight(1)),
	}
}

func (m *ReleaseCleanupChecklistModal) Title() string {
	if m.selection.DeleteRelease {
		return "Release Deletion"
	}
	return "Release Cleanup"
}
func (m *ReleaseCleanupChecklistModal) ReleaseID() string { return m.preview.ReleaseID }
func (m *ReleaseCleanupChecklistModal) Selection() task.ReleaseCleanupSelection {
	return m.selection
}

func (m *ReleaseCleanupChecklistModal) SetTerminalSize(width, height int) {
	m.width = width
	m.height = height
	contentWidth, contentHeight := overlayContentSize(width, height)
	m.contentWidth = max(1, contentWidth)
	m.contentHeight = max(1, contentHeight)
	m.viewport.SetWidth(m.contentWidth)
	m.refreshViewport()
}

func (m *ReleaseCleanupChecklistModal) usable() bool {
	return m.width <= 0 || (m.width >= releaseCleanupMinWidth && m.height >= releaseCleanupMinHeight)
}

func (m *ReleaseCleanupChecklistModal) refreshViewport() {
	if !m.usable() {
		return
	}
	headerH := wrappedHeight(m.header(), m.contentWidth)
	footerH := wrappedHeight(m.footer(true), m.contentWidth)
	m.viewport.SetHeight(max(1, m.contentHeight-headerH-footerH))
	wrapped := ansi.Wrap(m.body(), m.viewport.Width(), "/")
	m.scrollable = strings.Count(wrapped, "\n")+1 > m.viewport.Height()
	m.viewport.SetContent(wrapped)
	if len(m.preview.Blockers) > 0 {
		m.viewport.GotoBottom()
	}
}

func (m *ReleaseCleanupChecklistModal) Update(msg tea.Msg) (Modal, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch keyMsg.String() {
	case "up", "k":
		if len(m.rows) == 0 {
			break
		}
		m.selectedIndex = (m.selectedIndex - 1 + len(m.rows)) % len(m.rows)
		return m, nil
	case "down", "j":
		if len(m.rows) == 0 {
			break
		}
		m.selectedIndex = (m.selectedIndex + 1) % len(m.rows)
		return m, nil
	case "space":
		if len(m.rows) == 0 {
			return m, nil
		}
		m.toggle(m.rows[m.selectedIndex].option)
		m.refreshViewport()
		return m, nil
	case "enter":
		if !m.usable() {
			return m, nil
		}
		selection := m.Selection()
		if !selection.RemoveTasks && !selection.RemoveRelease {
			return m, nil
		}
		if len(m.preview.Blockers) > 0 && selection == m.planSelection() {
			return m, nil
		}
		msg := SubmitReleaseCleanupMsg{ReleaseID: m.preview.ReleaseID, Selection: selection}
		return m, func() tea.Msg { return msg }
	case "esc":
		return m, func() tea.Msg { return CloseModalMsg{} }
	case "g", "home":
		m.viewport.GotoTop()
		return m, nil
	case "G", "end":
		m.viewport.GotoBottom()
		return m, nil
	default:
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}
	if m.selection.DeleteRelease {
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *ReleaseCleanupChecklistModal) planSelection() task.ReleaseCleanupSelection {
	return m.preview.Selection
}

func (m *ReleaseCleanupChecklistModal) toggle(option cleanupOption) {
	switch option {
	case cleanupTasks:
		m.selection.RemoveTasks = !m.selection.RemoveTasks
	case cleanupRelease:
		m.selection.RemoveRelease = !m.selection.RemoveRelease
	case cleanupRemoteTaskBranches:
		m.selection.DeleteRemoteTaskBranches = !m.selection.DeleteRemoteTaskBranches
	case cleanupRemoteReleaseBranches:
		m.selection.DeleteRemoteReleaseBranches = !m.selection.DeleteRemoteReleaseBranches
	}
}

func (m *ReleaseCleanupChecklistModal) selected(option cleanupOption) bool {
	switch option {
	case cleanupTasks:
		return m.selection.RemoveTasks
	case cleanupRelease:
		return m.selection.RemoveRelease
	case cleanupRemoteTaskBranches:
		return m.selection.DeleteRemoteTaskBranches
	case cleanupRemoteReleaseBranches:
		return m.selection.DeleteRemoteReleaseBranches
	default:
		return false
	}
}

func (m *ReleaseCleanupChecklistModal) View() string {
	if m.width <= 0 || m.height <= 0 {
		return m.header() + m.body() + m.footer(false)
	}
	if !m.usable() {
		return m.tooSmallNotice()
	}
	return ansi.Wrap(m.header(), m.contentWidth, " ") +
		m.viewport.View() +
		ansi.Wrap(m.footer(m.scrollable), m.contentWidth, " ")
}

func (m *ReleaseCleanupChecklistModal) header() string {
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(modalColorBorder)
	normalStyle := lipgloss.NewStyle().Foreground(modalColorNormal)

	var b strings.Builder
	title := "Cleanup release "
	if m.selection.DeleteRelease {
		title = "Delete release "
	}
	b.WriteString(titleStyle.Render(title + m.preview.ReleaseID))
	b.WriteString("\n")
	for i, row := range m.rows {
		cursor := "  "
		if i == m.selectedIndex {
			cursor = "> "
		}
		checked := "[ ]"
		if m.selected(row.option) {
			checked = "[x]"
		}
		prefix := cursor + checked + " "
		label := row.label
		if m.width > 0 {
			indent := lipgloss.Width(prefix)
			label = ansi.Wrap(label, max(1, m.contentWidth-indent), " ")
			label = strings.ReplaceAll(label, "\n", "\n"+strings.Repeat(" ", indent))
		}
		b.WriteString(normalStyle.Render(prefix + label))
		b.WriteString("\n")
	}
	return b.String()
}

func (m *ReleaseCleanupChecklistModal) body() string {
	normalStyle := lipgloss.NewStyle().Foreground(modalColorNormal)
	dimStyle := lipgloss.NewStyle().Foreground(modalColorDim)
	dangerStyle := lipgloss.NewStyle().Foreground(modalColorDanger)

	var b strings.Builder
	b.WriteString(renderCleanupOwnership(m.preview, normalStyle, dimStyle))
	b.WriteString(renderCleanupOverrides(m.preview.Overrides))
	b.WriteString("\n")
	if m.selection.DeleteRelease {
		b.WriteString(dimStyle.Render(releaseDeletionScope(m.preview)))
	} else {
		b.WriteString(dimStyle.Render("Local task and release branches are removed. Remote deletion requires a separate confirmation."))
	}
	b.WriteString("\n")
	if len(m.preview.Blockers) > 0 {
		b.WriteString("\n")
		b.WriteString(dangerStyle.Bold(true).Render("Blockers:"))
		b.WriteString("\n")
		for _, blocker := range m.preview.Blockers {
			b.WriteString(dangerStyle.Render("- " + blocker))
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m *ReleaseCleanupChecklistModal) footer(withScrollHint bool) string {
	status := "[Enter] review  [Esc] cancel"
	switch {
	case !m.selection.RemoveTasks && !m.selection.RemoveRelease:
		status = "Select at least one cleanup scope, or [Esc] cancel"
	case len(m.preview.Blockers) > 0 && m.Selection() == m.planSelection():
		status = "Change selection to replan, or [Esc] cancel"
	}
	footer := "[j/k] navigate  [Space] toggle\n" + status
	if m.selection.DeleteRelease {
		if len(m.preview.Blockers) > 0 {
			status = "Deletion blocked. [Esc] cancel"
		}
		footer = status
	}
	if withScrollHint {
		footer += "\n[g/G] details"
	}
	return "\n" + theme.HintLine(footer)
}

func (m *ReleaseCleanupChecklistModal) tooSmallNotice() string {
	warningStyle := lipgloss.NewStyle().Bold(true).Foreground(modalColorDanger)
	dimStyle := lipgloss.NewStyle().Foreground(modalColorDim)
	notice := warningStyle.Render("RELEASE CLEANUP BLOCKED") + "\n\n" +
		dimStyle.Render("Terminal too small to review safely.") + "\n\n" +
		theme.HintLine("[Esc] cancel")
	lines := strings.Split(ansi.Wrap(notice, m.contentWidth, " "), "\n")
	if len(lines) > m.contentHeight {
		lines = lines[:m.contentHeight]
	}
	return strings.Join(lines, "\n")
}

func renderCleanupOwnership(preview task.ReleaseCleanupPreview, normalStyle, dimStyle lipgloss.Style) string {
	var b strings.Builder
	b.WriteString(normalStyle.Bold(true).Render("Owned resources"))
	b.WriteString("\n")
	b.WriteString(dimStyle.Render("Tasks: " + valueList(preview.Tasks)))
	b.WriteString("\n")
	for _, service := range preview.Services {
		b.WriteString(normalStyle.Render(fmt.Sprintf("Service: %s  Repo: %s", service.Name, service.RepoPath)))
		b.WriteString("\n")
		b.WriteString(dimStyle.Render("  Worktrees: " + valueList(service.Worktrees)))
		b.WriteString("\n")
		b.WriteString(dimStyle.Render("  Task branches: " + valueList(service.TaskBranches)))
		b.WriteString("\n")
		b.WriteString(dimStyle.Render("  Release branch: " + valueOrNone(service.ReleaseBranch)))
		b.WriteString("\n")
		if preview.Selection.DeleteRelease {
			b.WriteString(dimStyle.Render("  Tag: " + valueOrNone(service.Tag)))
			b.WriteString("\n")
		}
	}
	return b.String()
}

// renderCleanupOverrides lists the removed tasks' services that task overrides deliver. A kept
// row means its task directory stays, so it stands out from the delivered ones.
func renderCleanupOverrides(overrides []task.ReleaseCleanupOverride) string {
	if len(overrides) == 0 {
		return ""
	}
	headingStyle := lipgloss.NewStyle().Bold(true).Foreground(modalColorNormal)
	deliveredStyle := lipgloss.NewStyle().Foreground(modalColorDim)
	keptStyle := lipgloss.NewStyle().Foreground(modalColorWarning)

	var b strings.Builder
	b.WriteString("\n")
	b.WriteString(headingStyle.Render("Task overrides"))
	b.WriteString("\n")
	for _, override := range overrides {
		style := deliveredStyle
		if override.Pending {
			style = keptStyle
		}
		b.WriteString(style.Render("- " + override.String()))
		b.WriteString("\n")
	}
	return b.String()
}

// cleanupOverrideCounts reports how many override rows keep their task, out of how many.
func cleanupOverrideCounts(overrides []task.ReleaseCleanupOverride) (kept, total int) {
	for _, override := range overrides {
		if override.Pending {
			kept++
		}
	}
	return kept, len(overrides)
}

// cleanupOverrideSummary is the confirmations' one-line count of the task overrides; the rows
// are on the checklist. It has no line break: it fills the line that is blank without overrides,
// so a confirmation never grows and its key hint stays inside the terminal. Keep it within the
// 34 cells a 40-column terminal leaves, or it wraps and adds a row.
func cleanupOverrideSummary(overrides []task.ReleaseCleanupOverride) string {
	kept, total := cleanupOverrideCounts(overrides)
	if total == 0 {
		return ""
	}
	style := lipgloss.NewStyle().Foreground(modalColorDim)
	if kept > 0 {
		style = lipgloss.NewStyle().Foreground(modalColorWarning)
	}
	return style.Render(fmt.Sprintf("Task overrides: %d of %d kept", kept, total))
}

func valueList(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}

func valueOrNone(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

type ReleaseCleanupConfirmModal struct {
	preview    task.ReleaseCleanupPreview
	generation uint64
	deletion   *releaseDeletionReview
}

func NewReleaseCleanupConfirmModal(preview task.ReleaseCleanupPreview, generation uint64) *ReleaseCleanupConfirmModal {
	return &ReleaseCleanupConfirmModal{preview: preview, generation: generation, deletion: newReleaseDeletionReview(preview, false)}
}

func (m *ReleaseCleanupConfirmModal) Title() string {
	if m.deletion != nil {
		return "Confirm Release Deletion"
	}
	return "Confirm Release Cleanup"
}
func (m *ReleaseCleanupConfirmModal) SetTerminalSize(w, h int) {
	if m.deletion != nil {
		m.deletion.setSize(w, h)
	}
}
func (m *ReleaseCleanupConfirmModal) ReleaseID() string  { return m.preview.ReleaseID }
func (m *ReleaseCleanupConfirmModal) Generation() uint64 { return m.generation }
func (m *ReleaseCleanupConfirmModal) Update(msg tea.Msg) (Modal, tea.Cmd) {
	if keyMsg, ok := msg.(tea.KeyPressMsg); ok {
		switch keyMsg.String() {
		case "enter", "y":
			if m.deletion != nil && !m.deletion.usable() {
				return m, nil
			}
			result := ConfirmReleaseCleanupMsg{ReleaseID: m.preview.ReleaseID, Generation: m.generation}
			return m, func() tea.Msg { return result }
		case "esc", "n":
			return m, func() tea.Msg { return CloseModalMsg{} }
		}
	}
	if m.deletion != nil {
		return m, m.deletion.update(msg)
	}
	return m, nil
}
func (m *ReleaseCleanupConfirmModal) View() string {
	if m.deletion != nil {
		return m.deletion.view()
	}
	warning := "Review cleanup for selected groups."
	if cleanupHasRemoteSelection(m.preview.Selection) {
		warning += " Selected remote branches require separate confirmation."
	}
	return cleanupConfirmView(m.preview, warning, "[Enter/y] confirm  [Esc/n] cancel", false)
}

type ReleaseCleanupRemoteConfirmModal struct {
	preview    task.ReleaseCleanupPreview
	generation uint64
	deletion   *releaseDeletionReview
}

func NewReleaseCleanupRemoteConfirmModal(preview task.ReleaseCleanupPreview, generation uint64) *ReleaseCleanupRemoteConfirmModal {
	return &ReleaseCleanupRemoteConfirmModal{preview: preview, generation: generation, deletion: newReleaseDeletionReview(preview, true)}
}

func (m *ReleaseCleanupRemoteConfirmModal) Title() string {
	if m.deletion != nil {
		return "Confirm Release Deletion on " + m.preview.Remote.String()
	}
	return "Confirm Remote Branch Deletion"
}
func (m *ReleaseCleanupRemoteConfirmModal) SetTerminalSize(w, h int) {
	if m.deletion != nil {
		m.deletion.setSize(w, h)
	}
}
func (m *ReleaseCleanupRemoteConfirmModal) ReleaseID() string  { return m.preview.ReleaseID }
func (m *ReleaseCleanupRemoteConfirmModal) Generation() uint64 { return m.generation }
func (m *ReleaseCleanupRemoteConfirmModal) Update(msg tea.Msg) (Modal, tea.Cmd) {
	if keyMsg, ok := msg.(tea.KeyPressMsg); ok {
		switch keyMsg.String() {
		case "enter", "y":
			if m.deletion != nil && !m.deletion.usable() {
				return m, nil
			}
			result := ConfirmRemoteReleaseCleanupMsg{ReleaseID: m.preview.ReleaseID, Generation: m.generation}
			return m, func() tea.Msg { return result }
		case "esc", "n":
			return m, func() tea.Msg { return CloseModalMsg{} }
		}
	}
	if m.deletion != nil {
		return m, m.deletion.update(msg)
	}
	return m, nil
}
func (m *ReleaseCleanupRemoteConfirmModal) View() string {
	if m.deletion != nil {
		return m.deletion.view()
	}
	return cleanupConfirmView(m.preview, "Remote branches below will be deleted.", "[Enter/y] delete remote branches  [Esc/n] cancel", true)
}

func cleanupConfirmView(preview task.ReleaseCleanupPreview, warning, footer string, danger bool) string {
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(modalColorBorder)
	normalStyle := lipgloss.NewStyle().Foreground(modalColorNormal)
	warningStyle := lipgloss.NewStyle().Bold(true).Foreground(modalColorWarning)
	if danger {
		warningStyle = warningStyle.Foreground(modalColorDanger)
	}
	var b strings.Builder
	b.WriteString(titleStyle.Render("Release cleanup: " + preview.ReleaseID))
	b.WriteString("\n\n")
	b.WriteString(warningStyle.Render(warning))
	b.WriteString("\n\n")
	b.WriteString(renderCleanupSelection(preview.Selection, normalStyle))
	b.WriteString(cleanupOverrideSummary(preview.Overrides))
	if cleanupHasRemoteSelection(preview.Selection) {
		b.WriteString("\n")
		b.WriteString(normalStyle.Bold(true).Render("Remote branches on " + preview.Remote.String()))
		b.WriteString("\n")
		b.WriteString(normalStyle.Render(remoteReleaseBranches(preview)))
	}
	b.WriteString("\n")
	b.WriteString(theme.HintLine(footer))
	return b.String()
}

func renderCleanupSelection(selection task.ReleaseCleanupSelection, style lipgloss.Style) string {
	groups := make([]string, 0, len(releaseCleanupRows))
	if selection.RemoveTasks {
		groups = append(groups, "Task worktrees and task directories")
	}
	if selection.DeleteLocalTaskBranches {
		groups = append(groups, "Local task branches")
	}
	if selection.DeleteRemoteTaskBranches {
		groups = append(groups, "Remote task branches")
	}
	if selection.RemoveRelease {
		groups = append(groups, "Release worktrees and manifest")
	}
	if selection.DeleteLocalReleaseBranches {
		groups = append(groups, "Local release branches")
	}
	if selection.DeleteRemoteReleaseBranches {
		groups = append(groups, "Remote release branches")
	}
	var b strings.Builder
	b.WriteString(style.Bold(true).Render("Selected cleanup groups"))
	b.WriteString("\n")
	for _, group := range groups {
		b.WriteString(style.Render("- " + group))
		b.WriteString("\n")
	}
	return b.String()
}

func remoteReleaseBranches(preview task.ReleaseCleanupPreview) string {
	var branches []string
	for _, service := range preview.Services {
		if preview.Selection.DeleteRemoteTaskBranches {
			branches = append(branches, service.TaskBranches...)
		}
		if preview.Selection.DeleteRemoteReleaseBranches && service.ReleaseBranch != "" {
			branches = append(branches, service.ReleaseBranch)
		}
	}
	return valueList(branches)
}

func cleanupHasRemoteSelection(selection task.ReleaseCleanupSelection) bool {
	return selection.DeleteRemoteTaskBranches || selection.DeleteRemoteReleaseBranches
}
