package modal

import (
	"fmt"
	"github.com/D1ssolve/wtui/internal/tui/theme"
	"sort"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/D1ssolve/wtui/internal/task"
)

var _ Modal = (*ReleaseExecuteConfirmDialog)(nil)

type ReleaseExecuteConfirmDialog struct {
	description string
	title       string
	taskIDs     []string
	versions    map[string]string
	preview     task.ReleasePreview
	width       int
	height      int
	viewport    viewport.Model

	hasTaskMerge        bool
	taskMergeRows       []task.ReleaseTaskMergeRow
	taskMergeGeneration uint64
	narrowRows          bool

	// skipped services ship through task overrides: read-only rows, no version.
	skipped []task.ReleaseOverrideSkip
}

func NewReleaseExecuteConfirmDialog(title string, taskIDs []string, versions map[string]string, preview task.ReleasePreview, descriptions ...string) *ReleaseExecuteConfirmDialog {
	clonedVersions := make(map[string]string, len(versions))
	for k, v := range versions {
		clonedVersions[k] = v
	}

	clonedTaskIDs := append([]string(nil), taskIDs...)
	sort.Strings(clonedTaskIDs)

	dialog := &ReleaseExecuteConfirmDialog{
		title:    strings.TrimSpace(title),
		taskIDs:  clonedTaskIDs,
		versions: clonedVersions,
		preview:  preview,
		viewport: viewport.New(viewport.WithWidth(1), viewport.WithHeight(1)),
	}
	if len(descriptions) > 0 {
		dialog.description = descriptions[0]
	}
	return dialog
}

func NewReleaseExecuteConfirmDialogWithTaskMerge(title string, taskIDs []string, versions map[string]string, preview task.ReleasePreview, rows []task.ReleaseTaskMergeRow, generation uint64, descriptions ...string) *ReleaseExecuteConfirmDialog {
	dialog := NewReleaseExecuteConfirmDialog(title, taskIDs, versions, preview, descriptions...)
	dialog.hasTaskMerge = true
	dialog.taskMergeRows = append([]task.ReleaseTaskMergeRow(nil), rows...)
	dialog.taskMergeGeneration = generation
	return dialog
}

func (d *ReleaseExecuteConfirmDialog) TaskMergeGeneration() uint64 { return d.taskMergeGeneration }

// SetSkipped lists the services the release leaves to their task overrides.
func (d *ReleaseExecuteConfirmDialog) SetSkipped(skipped []task.ReleaseOverrideSkip) {
	d.skipped = append([]task.ReleaseOverrideSkip(nil), skipped...)
}

func (d *ReleaseExecuteConfirmDialog) canConfirm() bool {
	if d.preview.Err != nil {
		return false
	}
	if !d.hasTaskMerge {
		return true
	}
	if len(d.taskMergeRows) == 0 {
		return false
	}
	for _, row := range d.taskMergeRows {
		if !row.Ready {
			return false
		}
	}
	return true
}

func (d *ReleaseExecuteConfirmDialog) Title() string { return "Confirm Release Execution" }

func (d *ReleaseExecuteConfirmDialog) SetTerminalSize(width, height int) {
	d.width = width
	d.height = height
	contentWidth, _ := overlayContentSize(width, height)
	d.viewport.SetWidth(max(1, contentWidth))
	d.viewport.SetHeight(max(1, height*70/100-1))
	d.narrowRows = width > 0 && (width < 120 || taskMergeTableWidth(d.taskMergeRows) > contentWidth)
	d.viewport.SetContent(ansi.Wrap(d.content(), d.viewport.Width(), " "))
}

func (d *ReleaseExecuteConfirmDialog) Update(msg tea.Msg) (Modal, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return d, nil
	}

	if d.preview.Err != nil {
		switch keyMsg.String() {
		case "esc", "n":
			return d, func() tea.Msg { return CloseModalMsg{} }
		default:
			return d, nil
		}
	}

	switch keyMsg.String() {
	case "enter", "y":
		if !d.canConfirm() {
			return d, nil
		}
		return d, func() tea.Msg {
			versions := make(map[string]string, len(d.versions))
			for k, v := range d.versions {
				versions[k] = v
			}
			descriptions := make(map[string]string)
			for _, row := range d.preview.Rows {
				if row.TagDescription != "" {
					descriptions[row.ServiceName] = row.TagDescription
				}
			}
			return ConfirmReleaseExecuteMsg{Title: d.title, Description: d.description, TaskIDs: append([]string(nil), d.taskIDs...), Versions: versions, TagDescriptions: descriptions, Generation: d.taskMergeGeneration}
		}
	case "esc", "n":
		return d, func() tea.Msg { return CloseModalMsg{} }
	case "j", "down":
		d.viewport.ScrollDown(1)
		return d, nil
	case "k", "up":
		d.viewport.ScrollUp(1)
		return d, nil
	case "g", "home":
		d.viewport.GotoTop()
		return d, nil
	case "G", "end":
		d.viewport.GotoBottom()
		return d, nil
	default:
		d.viewport.SetContent(d.content())
		var cmd tea.Cmd
		d.viewport, cmd = d.viewport.Update(msg)
		return d, cmd
	}
}

func (d *ReleaseExecuteConfirmDialog) View() string {
	if d.width <= 0 || d.height <= 0 {
		return d.content()
	}
	d.viewport.SetContent(ansi.Wrap(d.content(), d.viewport.Width(), " "))
	return d.viewport.View()
}

func (d *ReleaseExecuteConfirmDialog) content() string {
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(modalColorBorder)
	normalStyle := lipgloss.NewStyle().Foreground(modalColorNormal)
	dimStyle := lipgloss.NewStyle().Foreground(modalColorDim)
	warnStyle := lipgloss.NewStyle().Foreground(modalColorWarning)

	var b strings.Builder
	b.WriteString(titleStyle.Render("Release Execute Confirmation"))
	b.WriteString("\n\n")
	if d.title != "" {
		b.WriteString(normalStyle.Render("Title: " + d.title))
		b.WriteString("\n")
	}
	if d.description != "" {
		b.WriteString(normalStyle.Render("Description: " + d.description))
		b.WriteString("\n")
	}

	b.WriteString(normalStyle.Render("Selected tasks: " + strings.Join(d.taskIDsOrFallback(), ", ")))
	b.WriteString("\n\n")

	if d.preview.Err != nil {
		b.WriteString(warnStyle.Render("Cannot preview release: " + d.preview.Err.Error()))
		b.WriteString("\n")
		b.WriteString(theme.HintLine("[Esc/n] cancel"))
		return b.String()
	}

	b.WriteString(normalStyle.Render("Affected services:"))
	b.WriteString("\n")
	b.WriteString(dimStyle.Render("Service | Version | Release Branch | Tag"))
	b.WriteString("\n")
	for _, row := range d.preview.Rows {
		b.WriteString(normalStyle.Render(fmt.Sprintf("%s | %s | %s | %s", row.ServiceName, row.Version, row.ReleaseBranch, row.Tag)))
		b.WriteString("\n")
		if row.TagDescription != "" {
			const prefix = "  Tag description: "
			description := strings.ReplaceAll(row.TagDescription, "\n", "\n"+strings.Repeat(" ", len(prefix)))
			b.WriteString(dimStyle.Render(prefix + description))
			b.WriteString("\n")
		}
	}
	for _, skip := range d.skipped {
		b.WriteString(dimStyle.Render(skip.String()))
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(normalStyle.Render("Push settings:"))
	b.WriteString("\n")
	b.WriteString(normalStyle.Render("- integration branch: " + d.preview.IntegrationBranch))
	b.WriteString("\n")
	b.WriteString(normalStyle.Render(fmt.Sprintf("- push integration: %t", d.preview.PushIntegration)))
	b.WriteString("\n")
	b.WriteString(normalStyle.Render(fmt.Sprintf("- push release branches: %t", d.preview.PushReleaseBranches)))
	b.WriteString("\n")
	b.WriteString(normalStyle.Render(fmt.Sprintf("- push tags: %t", d.preview.PushTags)))
	b.WriteString("\n")

	if d.hasTaskMerge {
		b.WriteString("\n")
		b.WriteString(normalStyle.Render("Task MR merges:"))
		b.WriteString("\n")
		renderTaskMergeRows(&b, d.taskMergeRows, d.narrowRows)
	}

	b.WriteString("\n")
	if d.hasTaskMerge {
		b.WriteString(warnStyle.Bold(true).Render("⚠ Stage 1: This will merge confirmed ready reviews sequentially into the integration branch, create release branches, and push release branches if enabled."))
	} else {
		b.WriteString(warnStyle.Bold(true).Render("⚠ Stage 1: This will verify feature branches are merged into the integration branch, create release branches, and push release branches if enabled."))
	}
	b.WriteString("\n")
	b.WriteString(warnStyle.Bold(true).Render("Tags are NOT created yet. Use \"Finish Release\" after regression testing."))
	b.WriteString("\n")
	if d.canConfirm() {
		b.WriteString(theme.HintLine("[Enter/y] execute [Esc/n] cancel"))
	} else {
		b.WriteString(warnStyle.Render("Resolve blocked task MRs before executing."))
		b.WriteString("\n")
		b.WriteString(theme.HintLine("[Esc/n] cancel"))
	}
	return b.String()
}

func (d *ReleaseExecuteConfirmDialog) taskIDsOrFallback() []string {
	if len(d.taskIDs) == 0 {
		return []string{"none"}
	}
	return append([]string(nil), d.taskIDs...)
}
