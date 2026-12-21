package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/D1ssolve/wtui/internal/execerr"
)

func rexTaskCmd(taskID, dir string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return execProcessDoneMsg("Open Rex session for "+taskID, openRexSession(ctx, taskID, dir), generation)
	}
}

func openRexSession(ctx context.Context, label, dir string) error {
	var listed struct {
		Sessions []struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		} `json:"sessions"`
	}
	if err := runRex(ctx, &listed, "ls", "--json"); err != nil {
		return err
	}
	id := ""
	for _, s := range listed.Sessions {
		if s.Label == label {
			id = s.ID
			break
		}
	}
	if id == "" {
		var created struct {
			ID string `json:"session_id"`
		}
		if err := runRex(ctx, &created, "new", label, "-c", dir, "--window", "Shell", "--json"); err != nil {
			return err
		}
		id = created.ID
	}
	// Needs Remote Control enabled in the Rex app; the session exists either way.
	return runRex(ctx, nil, "do", "session.select", "session_id="+id)
}

func runRex(ctx context.Context, out any, args ...string) error {
	c := exec.CommandContext(ctx, "rex", args...)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	data, err := c.Output()
	if exitErr := (*exec.ExitError)(nil); errors.As(err, &exitErr) {
		return &execerr.ExecError{Argv: c.Args, ExitCode: exitErr.ExitCode(), Stderr: stderr.String()}
	}
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(data, out)
}
