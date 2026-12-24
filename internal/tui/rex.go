package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/execerr"
)

var errRexRemoteControlOff = errors.New("Rex Remote Control is off")

func rexTaskCmd(taskID, dir string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := openRexSession(ctx, taskID, dir)
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			err = launcherStartError{err}
		}
		if errors.Is(err, errRexRemoteControlOff) {
			return OutputLineMsg{
				Line: "Rex session " + taskID + " is ready; turn on Remote Control in Rex.app (Settings > General) to switch to it automatically",
				Next: func() tea.Msg {
					return CommandDoneMsg{Generation: generation, Op: "Open Rex session for " + taskID, TaskID: taskID}
				},
			}
		}
		return CommandDoneMsg{Generation: generation, Err: err, Op: "Open Rex session for " + taskID, TaskID: taskID}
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
	err := runRex(ctx, nil, "do", "session.select", "session_id="+id)
	var execErr *execerr.ExecError
	if errors.As(err, &execErr) && strings.Contains(execErr.Stderr, "not accepting actions") {
		return errRexRemoteControlOff
	}
	return err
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
