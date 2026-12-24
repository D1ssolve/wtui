package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/launcher"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
)

// Launchers is the launcher service behind the o menu: the stored rows, a rescan, and the
// process that opens a target in one of those rows.
type Launchers interface {
	Load() ([]launcher.Row, error)
	Rescan() ([]launcher.Row, error)
	Proc(id string, target launcher.Target) (launcher.Proc, error)
}

var (
	// errLauncherStart marks a listed launcher that could not be started: the stored menu no
	// longer matches the machine, so the next step is a rescan.
	errLauncherStart     = errors.New("launcher did not start")
	errLauncherNoCommand = errors.New("no command for this folder")
	errLaunchNoFolder    = errors.New("no folder is recorded for it")
	errLaunchNotFolder   = errors.New("not a folder")
)

const launcherRescanNext = "Press o, then Ctrl+R to rescan the installed tools."

// A stored list loads within a frame. Only a load that outlasts this delay is a scan worth
// announcing; announcing every load would flash a false scanning line on each open.
const launcherScanNoticeDelay = 200 * time.Millisecond

type launcherStillLoadingMsg struct{ menu *modal.LauncherMenu }

type launcherStartError struct{ cause error }

// Error is the system's own message with the reason before the path: the output panel clips
// long lines, and the path is the long part.
func (e launcherStartError) Error() string {
	var path *fs.PathError
	if errors.As(e.cause, &path) {
		return path.Err.Error() + ": " + path.Path
	}
	return e.cause.Error()
}

func (e launcherStartError) Unwrap() []error { return []error{errLauncherStart, e.cause} }

type launchersLoadedMsg struct {
	menu *modal.LauncherMenu
	rows []launcher.Row
	err  error
}

func loadLaunchersCmd(menu *modal.LauncherMenu, load func() ([]launcher.Row, error)) tea.Cmd {
	return func() tea.Msg {
		rows, err := load()
		return launchersLoadedMsg{menu: menu, rows: rows, err: err}
	}
}

// Both panels return a pure message for o. Install the modal before the next
// key can reach global bindings; only the row load runs asynchronously.
func (m Model) dispatchPanelKey(key tea.KeyPressMsg, cmd tea.Cmd) (Model, tea.Cmd) {
	if key.String() == "o" && cmd != nil {
		return m.handle(cmd())
	}
	return m, cmd
}

func (m Model) openLauncherMenu(msg panels.OpenLauncherMenuMsg) (Model, tea.Cmd) {
	if m.launchers == nil || m.opRunning || m.modal != nil || m.shellInput != nil || m.logOverlay != nil || m.pipelineView != nil {
		return m, nil
	}
	if msg.ReleaseID != "" {
		selected := m.releasesPanel.SelectedRelease()
		if m.focus != FocusReleases || m.releaseMutationBlocked() || selected == nil || selected.ID != msg.ReleaseID || selected.Dir != msg.Dir {
			return m, nil
		}
	} else if selected := m.tasksPanel.SelectedTask(); m.focus != FocusTasks || selected == nil || selected.ID != msg.TaskID || selected.Dir != msg.Dir {
		return m, nil
	}
	menu := modal.NewLauncherMenu(modal.LauncherTarget{TaskID: msg.TaskID, ReleaseID: msg.ReleaseID, Dir: msg.Dir})
	menu.SetTerminalSize(m.width, m.height)
	m.modal = menu
	stillLoading := tea.Tick(launcherScanNoticeDelay, func(time.Time) tea.Msg { return launcherStillLoadingMsg{menu} })
	return m, tea.Batch(loadLaunchersCmd(menu, m.launchers.Load), stillLoading)
}

func (m Model) showLaunchers(msg launchersLoadedMsg) (Model, tea.Cmd) {
	if m.modal != msg.menu {
		return m, nil
	}
	if msg.rows == nil && msg.err != nil {
		// The report goes to the output panel, which the menu covers.
		m.modal = nil
		m.reportFailure("Load the launcher menu", msg.err)
		return m, nil
	}
	if msg.err != nil {
		m.logger.Warn("launcher menu not saved", "err", msg.err.Error())
		m.outputPanel.AppendLine("Warning: the launcher menu was not saved: " + msg.err.Error() + ". Make that folder writable, or wtui scans again on every o.")
	}
	return m, msg.menu.SetRows(msg.rows)
}

func launchSubject(target modal.LauncherTarget) string {
	if target.ReleaseID != "" {
		return "release " + target.ReleaseID
	}
	return target.TaskID
}

func launchOp(msg modal.LaunchMsg) string {
	return "Open " + launchSubject(msg.Target) + " in " + msg.Launcher.Name
}

// launchTarget resolves the folder a launcher opens. It must exist and be absolute: an app
// bundle does not inherit a working directory, and an empty path would resolve to wtui's own.
func launchTarget(from modal.LauncherTarget) (launcher.Target, error) {
	if from.Dir == "" {
		return launcher.Target{}, errLaunchNoFolder
	}
	dir, err := filepath.Abs(from.Dir)
	if err != nil {
		return launcher.Target{}, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return launcher.Target{}, err
	}
	if !info.IsDir() {
		return launcher.Target{}, fmt.Errorf("%s: %w", dir, errLaunchNotFolder)
	}
	if from.ReleaseID != "" {
		return launcher.Target{Dir: dir, IsRelease: true}, nil
	}
	return launcher.Target{
		Dir:       dir,
		TaskID:    from.TaskID,
		Workspace: filepath.Join(dir, from.TaskID+".code-workspace"),
		Solution:  filepath.Join(dir, from.TaskID+".sln"),
	}, nil
}

func (m Model) launch(msg modal.LaunchMsg) (Model, tea.Cmd) {
	menu, openMenu := m.modal.(*modal.LauncherMenu)
	// Each open creates a new menu generation, even for the same target.
	if !openMenu || menu != msg.Menu || m.opRunning {
		return m, nil
	}
	listed := slices.ContainsFunc(menu.Rows(), func(row launcher.Row) bool { return row.ID == msg.Launcher.ID })
	m.modal = nil
	m.opRunning = true
	m.operationGeneration++
	op := launchOp(msg)
	m.outputPanel.AppendLine("Opening " + launchSubject(msg.Target) + " in " + msg.Launcher.Name + " from " + msg.Target.Dir + "...")
	open := func() tea.Msg {
		failed := CommandDoneMsg{Generation: m.operationGeneration, Op: op, TaskID: msg.Target.TaskID}
		if !listed {
			failed.Err = launcherStartError{fmt.Errorf("%w: %s", launcher.ErrNotListed, msg.Launcher.ID)}
			return failed
		}
		target, err := launchTarget(msg.Target)
		if err != nil {
			failed.Err = err
			return failed
		}
		if msg.Launcher.Kind == launcher.KindRex {
			label := msg.Target.TaskID
			if target.IsRelease {
				label = msg.Target.ReleaseID
			}
			return rexTaskCmd(label, target.Dir, m.operationGeneration)()
		}
		proc, err := m.launcherProc(msg.Launcher, target)
		if err != nil {
			failed.Err = err
			return failed
		}
		return m.launchCmd(proc, msg.Target.TaskID, op)()
	}
	return m, tea.Batch(open, m.spinner.Tick)
}

func (m Model) launcherProc(row launcher.Row, target launcher.Target) (launcher.Proc, error) {
	proc, err := m.launchers.Proc(row.ID, target)
	if err == nil && proc.Name == "" {
		err = fmt.Errorf("%s: %w", row.Name, errLauncherNoCommand)
	}
	if err != nil {
		return launcher.Proc{}, launcherStartError{err}
	}
	return proc, nil
}

func (m Model) launchCmd(proc launcher.Proc, taskID, op string) tea.Cmd {
	generation := m.operationGeneration
	if proc.Mode == launcher.Foreground {
		return execProcessCmd(proc, taskID, op, generation)
	}
	start := m.startDetached
	return func() tea.Msg {
		err := start(proc)
		if err != nil {
			err = launcherStartError{err}
		}
		return CommandDoneMsg{Generation: generation, Err: err, Op: op, TaskID: taskID}
	}
}
