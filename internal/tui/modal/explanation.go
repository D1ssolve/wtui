package modal

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/D1ssolve/wtui/internal/ai"
	"github.com/D1ssolve/wtui/internal/tui/theme"
	"github.com/charmbracelet/x/ansi"
)

var _ Modal = (*ExplanationModal)(nil)

type ExplanationModal struct {
	subject     string
	notice      string
	explanation ai.Explanation
	width       int
}

func NewExplanationModal(subject string, request ai.FailureRequest, explanation ai.Explanation) *ExplanationModal {
	if request.Recovered {
		return NewExplanationNotice(subject, RecoveredLine(request.Operation))
	}
	return &ExplanationModal{subject: subject, explanation: explanation}
}

// Notice is the local text to show instead of assistant advice in the output panel.
func (m *ExplanationModal) Notice() string { return m.notice }

func NewExplanationNotice(subject, notice string) *ExplanationModal {
	return &ExplanationModal{subject: subject, notice: notice}
}

func SupersededLine(op string) string {
	return "Superseded: " + op + " is no longer the current failure."
}

// RecoveredLine is the whole explanation of an operation that has since succeeded. It is derived
// locally: the assistant's cause and steps could only suggest repairing what works again.
func RecoveredLine(op string) string {
	return "Recovered: " + op + " has succeeded since this failure; no action needed."
}

func (m *ExplanationModal) Title() string { return "Why it failed" }

func (m *ExplanationModal) SetTerminalSize(width, _ int) { m.width = width }

func (m *ExplanationModal) Update(msg tea.Msg) (Modal, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok && (key.String() == "esc" || key.String() == "E" || key.String() == "enter") {
		return m, func() tea.Msg { return CloseModalMsg{} }
	}
	return m, nil
}

func (m *ExplanationModal) View() string {
	wrap := max(40, min(m.width-12, 100))
	title := lipgloss.NewStyle().Bold(true).Foreground(modalColorBorder)
	section := lipgloss.NewStyle().Bold(true).Foreground(modalColorNormal)
	var b strings.Builder
	b.WriteString(title.Render("Why it failed: "+m.subject) + "\n\n")
	if m.notice != "" {
		b.WriteString(ansi.Wrap(m.notice, wrap, " ") + "\n\n")
		b.WriteString(theme.HintLine("[Esc] close"))
		return b.String()
	}
	b.WriteString(ansi.Wrap(m.explanation.Cause, wrap, " ") + "\n")
	b.WriteString("\n" + section.Render("What to do") + "\n")
	for i, step := range m.explanation.Steps {
		b.WriteString(ansi.Wrap(fmt.Sprintf("%d. %s", i+1, step), wrap, " ") + "\n")
	}
	b.WriteString("\n" + lipgloss.NewStyle().Foreground(modalColorDim).Render("AI suggestion; check it before acting.") + "\n")
	b.WriteString(theme.HintLine("[Esc] close"))
	return b.String()
}
