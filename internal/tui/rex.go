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
	"github.com/D1ssolve/wtui/internal/tui/modal"
)

var errRexRemoteControlOff = errors.New("Rex Remote Control is off")

func rexSessionCmd(target modal.LauncherTarget, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		label := target.TaskID
		if target.ReleaseID != "" {
			// Task labels are single directory names, so they cannot contain a slash.
			label = "release/" + target.ReleaseID
		}
		done := CommandDoneMsg{Generation: generation, Op: "Open Rex session for " + launchSubject(target), TaskID: target.TaskID}
		err := openRexSession(ctx, label, target.Dir)
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			err = launcherStartError{err}
		}
		if errors.Is(err, errRexRemoteControlOff) {
			return OutputLineMsg{
				Line: "Rex session " + label + " is ready; turn on Remote Control in Rex.app (Settings > General) to switch to it automatically",
				Next: func() tea.Msg { return done },
			}
		}
		done.Err = err
		return done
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
