package tui

import (
	"os/exec"
	"runtime"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
)

func taskIssueURL(cfg *config.Config, taskID string, issue *domain.Issue) string {
	if issue != nil && issue.URL != "" {
		return issue.URL
	}
	if parsed, _ := forge.ParseIssue(taskID, cfg.Issues, cfg.Forge); parsed != nil {
		return parsed.URL
	}
	return ""
}

func openURLCmd(url, taskID, op string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		var c *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			c = exec.Command("open", url)
		case "windows":
			c = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
		default:
			c = exec.Command("xdg-open", url)
		}
		return CommandDoneMsg{Generation: generation, Err: c.Run(), Op: op, TaskID: taskID}
	}
}
