package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/launcher"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
	"github.com/D1ssolve/wtui/internal/tui/theme"
)

var (
	zedRow = launcher.Row{ID: "zed", Name: "Zed", Kind: launcher.KindIDE, Key: "z"}
	rexRow = launcher.Row{ID: "rex", Name: "Rex", Kind: launcher.KindRex, Key: "x"}
)

type stubLaunchers struct {
	rows, rescanned []launcher.Row
	loadErr         error
	proc            func(id string, target launcher.Target) (launcher.Proc, error)
	loads, rescans  int
	targets         []launcher.Target
}

func (s *stubLaunchers) Load() ([]launcher.Row, error) {
	s.loads++
	return s.rows, s.loadErr
}

func (s *stubLaunchers) Rescan() ([]launcher.Row, error) {
	s.rescans++
	s.rows = s.rescanned
	return s.rows, s.loadErr
}

func (s *stubLaunchers) Proc(id string, target launcher.Target) (launcher.Proc, error) {
	s.targets = append(s.targets, target)
	return s.proc(id, target)
}

func openIn(name string, mode launcher.Mode) func(string, launcher.Target) (launcher.Proc, error) {
	return func(_ string, target launcher.Target) (launcher.Proc, error) {
		return launcher.Proc{Name: name, Args: []string{target.Dir}, Dir: target.Dir, Mode: mode}, nil
	}
}

type recordingLaunchers struct {
	Launchers
	procs []launcher.Proc
}

func (r *recordingLaunchers) Proc(id string, target launcher.Target) (launcher.Proc, error) {
	proc, err := r.Launchers.Proc(id, target)
	r.procs = append(r.procs, proc)
	return proc, err
}

// pathLaunchers is the real launcher service on a machine whose PATH holds only commands.
func pathLaunchers(stateDir, editor string, commands map[string]bool) *launcher.Service {
	return launcher.NewService(launcher.Options{
		StateDir: stateDir,
		Editor:   editor,
		Env: launcher.Env{GOOS: "linux", LookPath: func(name string) (string, error) {
			if commands[name] {
				return "/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		}},
	})
}

// launcherModel selects task T-1 and release rel-1 and records detached starts instead of running them.
func launcherModel(t *testing.T, svc Launchers) (Model, *[]launcher.Proc) {
	t.Helper()
	m := sendWindowSize(newTestModelWithOptions(t, &mockManager{}, Options{Launchers: svc}), 120, 40)
	m.tasksPanel.SetTasks([]domain.Task{{ID: "T-1", Dir: t.TempDir()}})
	m.releasesPanel.SetReleases([]domain.Release{{ID: "rel-1", Dir: t.TempDir()}})
	started := new([]launcher.Proc)
	m.startDetached = func(p launcher.Proc) error {
		*started = append(*started, p)
		return nil
	}
	return m, started
}

func step(t *testing.T, m Model, cmd tea.Cmd) (Model, tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command")
	}
	updated, next := m.Update(cmd())
	return updated.(Model), next
}

// firstMsg runs the first command of a batch: the work itself, without the timers beside it.
func firstMsg(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatalf("command produced %T, want a batch", cmd())
	}
	return batch[0]()
}

// pressOpen presses o, then delivers the loaded rows.
func pressOpen(t *testing.T, m Model) (Model, *modal.LauncherMenu) {
	t.Helper()
	updated, cmd := m.Update(sendKey("o"))
	m = feed(updated.(Model), firstMsg(t, cmd))
	menu, ok := m.modal.(*modal.LauncherMenu)
	if !ok {
		t.Fatalf("modal = %T, want the launcher menu", m.modal)
	}
	return m, menu
}

func pick(t *testing.T, m Model, key string) (Model, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(sendKey(key))
	return step(t, updated.(Model), cmd)
}

func launcherKey(t *testing.T, menu *modal.LauncherMenu, id string) string {
	t.Helper()
	for _, row := range menu.Rows() {
		if row.ID == id {
			return row.Key
		}
	}
	t.Fatalf("launcher %q is not listed: %+v", id, menu.Rows())
	return ""
}

func launchDone(t *testing.T, launch tea.Cmd) CommandDoneMsg {
	t.Helper()
	msg := firstMsg(t, launch)
	done, ok := msg.(CommandDoneMsg)
	if !ok {
		t.Fatalf("launch produced %T, want CommandDoneMsg", msg)
	}
	return done
}

func TestLauncherMenu_Typeahead(t *testing.T) {
	for _, tc := range []struct {
		key, want string
		cancel    bool
	}{
		{"q", "support", false},
		{"z", "zed", false},
		{"j", "", false},
		{"q", "", true},
	} {
		t.Run(fmt.Sprintf("%s/cancel=%v", tc.key, tc.cancel), func(t *testing.T) {
			svc := &stubLaunchers{
				rows: []launcher.Row{zedRow, {ID: "support", Name: "Quick", Key: "q"}},
				proc: func(id string, target launcher.Target) (launcher.Proc, error) {
					return launcher.Proc{Name: id, Dir: target.Dir, Mode: launcher.Detach}, nil
				},
			}
			m, started := launcherModel(t, svc)
			opened, load := m.Update(sendKey("o"))
			typed, cmd := opened.Update(sendKey(tc.key))
			m = typed.(Model)
			if cmd != nil || m.modal == nil || m.waitRefresh.closing || svc.loads != 0 {
				t.Fatalf("o%s: modal=%T closing=%v command=%v loads=%d", tc.key, m.modal, m.waitRefresh.closing, cmd != nil, svc.loads)
			}
			if tc.cancel {
				m = feed(m, sendKey("esc"))
			}
			loaded, choose := m.Update(firstMsg(t, load))
			m = loaded.(Model)
			if tc.want == "" {
				if choose != nil || (m.modal == nil) != tc.cancel || len(svc.targets) != 0 {
					t.Fatalf("modal=%T command=%v targets=%v", m.modal, choose != nil, svc.targets)
				}
				return
			}
			m, launch := step(t, m, choose)
			launchDone(t, launch)
			if m.modal != nil || len(*started) != 1 || (*started)[0].Name != tc.want || (*started)[0].Dir != m.tasksPanel.SelectedTask().Dir {
				t.Fatalf("modal=%T started=%+v", m.modal, *started)
			}
		})
	}
}

func TestLauncherMenu_FirstChoiceWins(t *testing.T) {
	for _, tc := range []struct {
		first, second, want string
	}{
		{"z", "enter", "/bin/zed"},
		{"enter", "z", "/bin/code"},
	} {
		t.Run(tc.first, func(t *testing.T) {
			m, starts := launcherModel(t, pathLaunchers(t.TempDir(), "code", map[string]bool{"code": true, "zed": true}))
			m, menu := pressOpen(t, m)
			selected, first := m.Update(sendKey(tc.first))
			updated, second := selected.Update(sendKey(tc.second))
			m = updated.(Model)
			before := menu.View()
			updated, arrow := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
			if arrow != nil || menu.View() != before {
				t.Error("cursor changed after selection")
			}
			m = updated.(Model)
			if first == nil || second != nil {
				t.Errorf("choices dispatched: first=%v second=%v", first != nil, second != nil)
			}
			// Deliver the later choice first, before the original command returns.
			for _, choice := range []tea.Cmd{second, first} {
				if choice != nil {
					var launch tea.Cmd
					m, launch = step(t, m, choice)
					if launch != nil {
						m = feed(m, launchDone(t, launch))
					}
				}
			}
			if m.modal != nil || len(*starts) != 1 || (*starts)[0].Name != tc.want {
				t.Fatalf("modal=%T starts=%+v want %s", m.modal, *starts, tc.want)
			}
		})
	}
}

func TestLaunch_RexSameID(t *testing.T) {
	const taskSession = `{"session_id":"session:task","label":"T-1"}`
	record := fakeRex(t, `[`+taskSession+`]`, "0")
	m, _ := launcherModel(t, &stubLaunchers{rows: []launcher.Row{rexRow}, proc: openIn("rex", launcher.Detach)})
	dir := t.TempDir()
	m.releasesPanel.SetReleases([]domain.Release{{ID: "T-1", Dir: dir}})
	open := func(focus FocusPanel, taskID string) {
		t.Helper()
		m.setFocus(focus)
		m, _ = pressOpen(t, m)
		var launch tea.Cmd
		m, launch = pick(t, m, rexRow.Key)
		done := launchDone(t, launch)
		if done.Err != nil || done.TaskID != taskID {
			t.Errorf("completion=%+v want taskID=%q", done, taskID)
		}
		m = feed(m, done)
	}
	open(FocusReleases, "")
	t.Setenv("WTUI_TEST_REX_SESSIONS", `[`+taskSession+`,{"session_id":"session:created","label":"release/T-1"}]`)
	open(FocusReleases, "")
	open(FocusTasks, "T-1")
	want := []string{
		"ls --json", "new release/T-1 -c " + dir + " --window Shell --json", "do session.select session_id=session:created",
		"ls --json", "do session.select session_id=session:created",
		"ls --json", "do session.select session_id=session:task",
	}
	if got := rexCalls(t, record); !slices.Equal(got, want) {
		t.Fatalf("calls=%q want %q", got, want)
	}
}

func TestLaunch_RemovedRexRescans(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m, _ := launcherModel(t, &stubLaunchers{rows: []launcher.Row{rexRow}, proc: openIn("rex", launcher.Detach)})
	m, _ = pressOpen(t, m)
	m, launch := pick(t, m, "x")
	done := launchDone(t, launch)
	m = feed(m, done)
	out := ansi.Strip(m.outputPanel.View())
	if !errors.Is(done.Err, exec.ErrNotFound) || !strings.Contains(out, exec.ErrNotFound.Error()) ||
		strings.Count(out, "Next: ") != 1 || !strings.Contains(out, launcherRescanNext) {
		t.Fatalf("err=%v output:\n%s", done.Err, out)
	}
}

func TestLaunch_VisibleCause(t *testing.T) {
	row := launcher.Row{ID: "support", Name: "Development Environment for the Production Support Queue", Key: "q"}
	m, _ := launcherModel(t, &stubLaunchers{rows: []launcher.Row{row}, proc: openIn("support", launcher.Detach)})
	m = sendWindowSize(m, 80, 24)
	m.startDetached = func(launcher.Proc) error { return &exec.Error{Name: "support", Err: exec.ErrNotFound} }
	m, _ = pressOpen(t, m)
	m, launch := pick(t, m, "q")
	m = feed(m, launchDone(t, launch))
	if out := ansi.Strip(m.outputPanel.View()); !strings.Contains(out, exec.ErrNotFound.Error()) || !strings.Contains(out, launcherRescanNext) {
		t.Fatalf("80x24:\n%s", out)
	}
}

func TestLauncherMenu_OpensForTheSelectedTaskOrRelease(t *testing.T) {
	for _, release := range []bool{false, true} {
		svc := &stubLaunchers{rows: []launcher.Row{zedRow}}
		m, _ := launcherModel(t, svc)
		want := modal.LauncherTarget{TaskID: "T-1", Dir: m.tasksPanel.SelectedTask().Dir}
		if release {
			m.setFocus(FocusReleases)
			want = modal.LauncherTarget{ReleaseID: "rel-1", Dir: m.releasesPanel.SelectedRelease().Dir}
		}

		updated, load := m.Update(sendKey("o"))
		if load == nil {
			t.Fatalf("release=%v: o did nothing", release)
		}
		m = updated.(Model)
		menu, ok := m.modal.(*modal.LauncherMenu)
		if !ok || menu.Scanning() || svc.loads != 0 || m.opRunning {
			t.Fatalf("release=%v: modal=%T loads=%d busy=%v, want a silent menu before the rows load", release, m.modal, svc.loads, m.opRunning)
		}
		if feed(m, firstMsg(t, load)); menu.Scanning() || !slices.Equal(menu.Rows(), svc.rows) || svc.loads != 1 || svc.rescans != 0 {
			t.Fatalf("release=%v: rows=%+v loads=%d rescans=%d", release, menu.Rows(), svc.loads, svc.rescans)
		}
		_, choose := menu.Update(sendKey("z"))
		if got := choose().(modal.LaunchMsg).Target; got != want {
			t.Fatalf("release=%v: target=%+v, want %+v", release, got, want)
		}
	}
}

func TestLauncherMenu_OnlyALoadThatIsStillRunningShowsScanning(t *testing.T) {
	svc := &stubLaunchers{rows: []launcher.Row{zedRow}}
	m, _ := launcherModel(t, svc)
	updated, load := m.Update(sendKey("o"))
	m = updated.(Model)
	menu := m.modal.(*modal.LauncherMenu)
	if scheduled := load().(tea.BatchMsg); len(scheduled) != 2 {
		t.Fatalf("open scheduled %d commands, want the load and the still-loading notice", len(scheduled))
	}

	closed := modal.NewLauncherMenu(modal.LauncherTarget{TaskID: "T-9"})
	if m = feed(m, launcherStillLoadingMsg{closed}); menu.Scanning() || closed.Scanning() {
		t.Fatal("a notice for a menu that is no longer open must be ignored")
	}
	if m = feed(m, launcherStillLoadingMsg{menu}); !menu.Scanning() {
		t.Fatal("a load that is still running must show that it is scanning")
	}
	if m = feed(m, firstMsg(t, load)); menu.Scanning() || !slices.Equal(menu.Rows(), svc.rows) {
		t.Fatalf("the rows must end the scanning state: %+v", menu.Rows())
	}
	if feed(m, launcherStillLoadingMsg{menu}); menu.Scanning() {
		t.Fatal("a late notice must not claim a scan after the rows arrived")
	}
}

func TestLauncherMenu_ReopenIgnoresPreviousLoad(t *testing.T) {
	svc := &stubLaunchers{rows: []launcher.Row{zedRow}}
	m, _ := launcherModel(t, svc)
	updated, load := m.Update(sendKey("o"))
	m = updated.(Model)
	late := firstMsg(t, load)
	m = feed(m, sendKey("esc"))

	svc.rows = []launcher.Row{rexRow}
	m, menu := pressOpen(t, m)
	m = feed(m, late)
	if m.modal != menu || svc.loads != 2 || !slices.Equal(menu.Rows(), svc.rows) {
		t.Fatalf("modal=%T loads=%d rows=%+v, want the second load only", m.modal, svc.loads, menu.Rows())
	}
}

func TestLauncherMenu_LetterStartsTheLauncher(t *testing.T) {
	workspace := func(dir string) []string { return []string{"--new-window", filepath.Join(dir, "T-1.code-workspace")} }
	for _, tc := range []struct {
		name    string
		release bool
		id      string
		command string
		args    func(dir string) []string
	}{
		{"task in Zed", false, "zed", "/bin/zed", func(dir string) []string { return []string{"-n", dir} }},
		{"task in VS Code", false, "vscode", "/bin/code", workspace},
		{"task in Rider", false, "rider", "/bin/rider", func(dir string) []string { return []string{filepath.Join(dir, "T-1.sln")} }},
		{"task in WezTerm", false, "wezterm", "/bin/wezterm", func(dir string) []string { return []string{"start", "--cwd", dir} }},
		{"release in Zed", true, "zed", "/bin/zed", func(dir string) []string { return []string{"-n", dir} }},
		{"release in VS Code", true, "vscode", "/bin/code", func(dir string) []string { return []string{"--new-window", dir} }},
		{"release in Rider", true, "rider", "/bin/rider", func(dir string) []string { return []string{dir} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := pathLaunchers(t.TempDir(), "", map[string]bool{"zed": true, "code": true, "rider": true, "wezterm": true})
			m, started := launcherModel(t, svc)
			dir, taskID := m.tasksPanel.SelectedTask().Dir, "T-1"
			if tc.release {
				m.setFocus(FocusReleases)
				dir, taskID = m.releasesPanel.SelectedRelease().Dir, ""
			}

			m, menu := pressOpen(t, m)
			m, launch := pick(t, m, launcherKey(t, menu, tc.id))
			if m.modal != nil || !m.opRunning {
				t.Fatalf("modal=%T busy=%v, want a closed menu and a running launch", m.modal, m.opRunning)
			}
			done := launchDone(t, launch)

			want := []launcher.Proc{{Name: tc.command, Args: tc.args(dir), Dir: dir, Mode: launcher.Detach}}
			if !reflect.DeepEqual(*started, want) {
				t.Fatalf("started %+v, want %+v", *started, want)
			}
			if done.Err != nil || done.TaskID != taskID || done.Generation != m.operationGeneration {
				t.Fatalf("completion = %+v", done)
			}
			if m = feed(m, done); m.opRunning {
				t.Fatal("completion left the launch running")
			}
		})
	}
}

func TestLauncherMenu_EnterStartsTheSelectedRow(t *testing.T) {
	m, started := launcherModel(t, pathLaunchers(t.TempDir(), "", map[string]bool{"zed": true, "wezterm": true}))
	dir := m.tasksPanel.SelectedTask().Dir
	m, _ = pressOpen(t, m)
	m = feed(m, tea.KeyPressMsg{Code: tea.KeyDown})
	updated, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, launch := step(t, updated.(Model), cmd)
	launchDone(t, launch)

	want := []launcher.Proc{{Name: "/bin/wezterm", Args: []string{"start", "--cwd", dir}, Dir: dir, Mode: launcher.Detach}}
	if !reflect.DeepEqual(*started, want) {
		t.Fatalf("started %+v, want %+v", *started, want)
	}
}

func TestLauncherMenu_ConfiguredEditorIsListedAndKeepsItsTarget(t *testing.T) {
	folder := func(dir string) []string { return []string{dir} }
	newZed := func(dir string) []string { return []string{"-n", dir} }
	workspace := func(dir string) []string { return []string{"--new-window", filepath.Join(dir, "T-1.code-workspace")} }
	newWindow := func(dir string) []string { return []string{"--new-window", dir} }
	solution := func(dir string) []string { return []string{filepath.Join(dir, "T-1.sln")} }
	for _, tc := range []struct {
		editor        string
		mode          launcher.Mode
		task, release func(dir string) []string
	}{
		{"zed", launcher.Detach, newZed, newZed},
		{"zed.exe", launcher.Detach, newZed, newZed},
		{"code", launcher.Detach, workspace, newWindow},
		{"code.exe", launcher.Detach, workspace, newWindow},
		{"code-insiders", launcher.Detach, workspace, newWindow},
		{"codium", launcher.Detach, workspace, newWindow},
		{"cursor", launcher.Detach, workspace, newWindow},
		{"rider", launcher.Detach, solution, folder},
		{"custom editor", launcher.Foreground, folder, folder},
	} {
		for _, release := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/release_%v", tc.editor, release), func(t *testing.T) {
				editor := filepath.Join(t.TempDir(), tc.editor)
				svc := &recordingLaunchers{Launchers: pathLaunchers(t.TempDir(), editor, nil)}
				m, started := launcherModel(t, svc)
				dir, args := m.tasksPanel.SelectedTask().Dir, tc.task
				if release {
					m.setFocus(FocusReleases)
					dir, args = m.releasesPanel.SelectedRelease().Dir, tc.release
				}

				m, menu := pressOpen(t, m)
				if len(menu.Rows()) != 1 {
					t.Fatalf("rows = %+v, want only the configured editor", menu.Rows())
				}
				_, launch := pick(t, m, menu.Rows()[0].Key)
				if len(svc.procs) != 0 || len(*started) != 0 {
					t.Fatal("Update resolved or started the process before the command ran")
				}
				result := firstMsg(t, launch)

				want := launcher.Proc{Name: editor, Args: args(dir), Dir: dir, Mode: tc.mode}
				if len(svc.procs) != 1 || !reflect.DeepEqual(svc.procs[0], want) {
					t.Fatalf("process = %+v, want %+v", svc.procs, want)
				}
				if tc.mode == launcher.Foreground {
					if result == nil || len(*started) != 0 {
						t.Fatalf("a foreground editor must run in the terminal, started detached: %+v", *started)
					}
					return
				}
				if done, ok := result.(CommandDoneMsg); !ok || done.Err != nil || !reflect.DeepEqual(*started, []launcher.Proc{want}) {
					t.Fatalf("started %+v, want %+v", *started, want)
				}
			})
		}
	}
}

func TestLauncherMenu_EscStartsNothing(t *testing.T) {
	svc := &stubLaunchers{rows: []launcher.Row{zedRow}, proc: openIn("/bin/zed", launcher.Detach)}
	m, started := launcherModel(t, svc)
	m, _ = pressOpen(t, m)

	updated, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = updated.(Model)
	if m.modal != nil || cmd != nil || m.opRunning || len(*started) != 0 || len(svc.targets) != 0 {
		t.Fatalf("esc: modal=%T busy=%v started=%+v asked=%+v", m.modal, m.opRunning, *started, svc.targets)
	}
}

func TestRemovedOpenKeys_StartNothing(t *testing.T) {
	for _, focus := range []FocusPanel{FocusTasks, FocusReleases} {
		for _, key := range []string{"O", "R", "t"} {
			svc := &stubLaunchers{rows: []launcher.Row{zedRow, rexRow}, proc: openIn("/bin/zed", launcher.Detach)}
			m, started := launcherModel(t, svc)
			m.setFocus(focus)

			updated, cmd := m.Update(sendKey(key))
			m = updated.(Model)
			if cmd != nil {
				if msg := cmd(); msg != nil {
					m = feed(m, msg)
				}
			}
			if m.modal != nil || m.opRunning || svc.loads != 0 || len(*started) != 0 || len(svc.targets) != 0 {
				t.Fatalf("%s on %s: modal=%T busy=%v loads=%d started=%+v", key, focus, m.modal, m.opRunning, svc.loads, *started)
			}
		}
	}
}

func TestLauncherMenu_CtrlRFindsNewToolsAndKeepsLetters(t *testing.T) {
	commands := map[string]bool{"zed": true, "wezterm": true}
	m, _ := launcherModel(t, pathLaunchers(t.TempDir(), "", commands))
	m, menu := pressOpen(t, m)
	before := slices.Clone(menu.Rows())

	commands["kitty"] = true
	updated, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if !menu.Scanning() {
		t.Fatal("ctrl+r must show that the menu is scanning")
	}
	m, cmd = step(t, updated.(Model), cmd)
	if _, _ = step(t, m, cmd); menu.Scanning() {
		t.Fatal("the rescan result must end the scanning state")
	}

	after := menu.Rows()
	if len(after) != len(before)+1 {
		t.Fatalf("rows = %+v, want %+v and kitty", after, before)
	}
	for _, row := range before {
		if !slices.Contains(after, row) {
			t.Errorf("%s changed after the rescan: %+v", row.ID, after)
		}
	}
	if key := launcherKey(t, menu, "kitty"); key == "" || slices.ContainsFunc(before, func(r launcher.Row) bool { return r.Key == key }) {
		t.Errorf("kitty got key %q, want a new one: %+v", key, after)
	}
}

func TestLauncherMenu_StoredMenuOpensWithoutScanning(t *testing.T) {
	stateDir := t.TempDir()
	first, _ := launcherModel(t, pathLaunchers(stateDir, "", map[string]bool{"zed": true, "wezterm": true}))
	_, menu := pressOpen(t, first)
	stored := slices.Clone(menu.Rows())
	file := filepath.Join(stateDir, "launchers.json")
	written, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}

	lookups := 0
	restarted := launcher.NewService(launcher.Options{StateDir: stateDir, Env: launcher.Env{GOOS: "linux", LookPath: func(string) (string, error) {
		lookups++
		return "", exec.ErrNotFound
	}}})
	second, _ := launcherModel(t, restarted)
	_, menu = pressOpen(t, second)

	kept, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if lookups != 0 || !slices.Equal(menu.Rows(), stored) || !os.SameFile(written, kept) {
		t.Fatalf("lookups=%d rows=%+v want %+v, rewritten=%v", lookups, menu.Rows(), stored, !os.SameFile(written, kept))
	}
}

func TestLauncherMenu_NothingInstalledNamesRescanAndConfig(t *testing.T) {
	m, _ := launcherModel(t, pathLaunchers(t.TempDir(), "", nil))
	_, menu := pressOpen(t, m)
	if len(menu.Rows()) != 0 || menu.Scanning() {
		t.Fatalf("rows=%+v scanning=%v, want a finished empty menu", menu.Rows(), menu.Scanning())
	}
	view := ansi.Strip(menu.View())
	for _, want := range []string{"open.tools", ansi.Strip(theme.Keycaps("Ctrl+R"))} {
		if !strings.Contains(view, want) {
			t.Errorf("empty menu does not name %q:\n%s", want, view)
		}
	}
}

func TestLaunchTarget(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	dir := filepath.Join(root, "task dir")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "manifest.json")
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	var belowFile error = syscall.ENOTDIR
	if runtime.GOOS == "windows" {
		belowFile = fs.ErrNotExist
	}
	for _, tc := range []struct {
		name string
		from modal.LauncherTarget
		want launcher.Target
		err  error
	}{
		{"task", modal.LauncherTarget{TaskID: "T-1", Dir: dir}, launcher.Target{Dir: dir, TaskID: "T-1", Workspace: filepath.Join(dir, "T-1.code-workspace"), Solution: filepath.Join(dir, "T-1.sln")}, nil},
		{"release", modal.LauncherTarget{ReleaseID: "rel-1", Dir: dir}, launcher.Target{Dir: dir, IsRelease: true}, nil},
		{"relative folder", modal.LauncherTarget{ReleaseID: "rel-1", Dir: "./task dir/../task dir/."}, launcher.Target{Dir: dir, IsRelease: true}, nil},
		{"no folder", modal.LauncherTarget{TaskID: "T-1"}, launcher.Target{}, errLaunchNoFolder},
		{"missing folder", modal.LauncherTarget{TaskID: "T-1", Dir: filepath.Join(root, "missing")}, launcher.Target{}, fs.ErrNotExist},
		{"file", modal.LauncherTarget{ReleaseID: "rel-1", Dir: file}, launcher.Target{}, errLaunchNotFolder},
		{"below a file", modal.LauncherTarget{ReleaseID: "rel-1", Dir: filepath.Join(file, "child")}, launcher.Target{}, belowFile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := launchTarget(tc.from)
			if got != tc.want || (err == nil) != (tc.err == nil) || !errors.Is(err, tc.err) {
				t.Fatalf("got %+v, %v; want %+v, %v", got, err, tc.want, tc.err)
			}
			for _, other := range []error{errLaunchNoFolder, errLaunchNotFolder, fs.ErrNotExist, belowFile} {
				if other != tc.err && errors.Is(err, other) {
					t.Fatalf("%v also reports %v", err, other)
				}
			}
		})
	}
}

func TestLauncherProc_UnusableRowIsAStartFailure(t *testing.T) {
	target := launcher.Target{Dir: "/work"}
	for _, tc := range []struct {
		name string
		proc func(string, launcher.Target) (launcher.Proc, error)
		err  error
	}{
		{"not listed", func(id string, _ launcher.Target) (launcher.Proc, error) {
			return launcher.Proc{}, fmt.Errorf("%w: %s", launcher.ErrNotListed, id)
		}, launcher.ErrNotListed},
		{"no command", func(string, launcher.Target) (launcher.Proc, error) { return launcher.Proc{}, nil }, errLauncherNoCommand},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := launcherModel(t, &stubLaunchers{proc: tc.proc})
			proc, err := m.launcherProc(zedRow, target)
			if !reflect.DeepEqual(proc, launcher.Proc{}) || !errors.Is(err, tc.err) || !errors.Is(err, errLauncherStart) {
				t.Fatalf("got %+v, %v; want %v as a start failure", proc, err, tc.err)
			}
			for _, other := range []error{launcher.ErrNotListed, errLauncherNoCommand} {
				if other != tc.err && errors.Is(err, other) {
					t.Fatalf("%v also reports %v", err, other)
				}
			}
		})
	}

	m, _ := launcherModel(t, &stubLaunchers{proc: openIn("/bin/zed", launcher.Detach)})
	want := launcher.Proc{Name: "/bin/zed", Args: []string{"/work"}, Dir: "/work", Mode: launcher.Detach}
	if proc, err := m.launcherProc(zedRow, target); err != nil || !reflect.DeepEqual(proc, want) {
		t.Fatalf("got %+v, %v; want %+v", proc, err, want)
	}
}

func TestLauncherStartError_ShowsTheReasonBeforeThePath(t *testing.T) {
	gone := &fs.PathError{Op: "fork/exec", Path: "/opt/tools/zed", Err: syscall.ENOENT}
	err := launcherStartError{gone}
	reason, path := strings.Index(err.Error(), gone.Err.Error()), strings.Index(err.Error(), gone.Path)
	if reason < 0 || path < reason {
		t.Fatalf("message %q must show the reason, then the path", err.Error())
	}
	if !errors.Is(err, errLauncherStart) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%v must stay a start failure caused by a missing file", err)
	}

	plain := errors.New("boom")
	if got := (launcherStartError{plain}).Error(); got != plain.Error() {
		t.Fatalf("message %q, want the cause unchanged", got)
	}
}

func TestLaunch_FailureReportsCauseAndOneNextStep(t *testing.T) {
	gone := &fs.PathError{Op: "fork/exec", Path: "/bin/zed", Err: syscall.ENOENT}
	notListed := fmt.Errorf("%w: zed", launcher.ErrNotListed)
	missing := filepath.Join(t.TempDir(), "missing")
	_, missingErr := os.Stat(missing)
	file := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	working := openIn("/bin/zed", launcher.Detach)
	for _, tc := range []struct {
		name   string
		proc   func(string, launcher.Target) (launcher.Proc, error)
		start  error
		dir    *string
		cause  string
		rescan bool
	}{
		{name: "tool gone since the scan", proc: working, start: gone, cause: launcherStartError{gone}.Error(), rescan: true},
		{name: "not listed any more", proc: func(string, launcher.Target) (launcher.Proc, error) { return launcher.Proc{}, notListed }, cause: notListed.Error(), rescan: true},
		{name: "no command", proc: func(string, launcher.Target) (launcher.Proc, error) { return launcher.Proc{}, nil }, cause: errLauncherNoCommand.Error(), rescan: true},
		{name: "no folder", proc: working, dir: new(string), cause: errLaunchNoFolder.Error()},
		{name: "missing folder", proc: working, dir: &missing, cause: missingErr.Error()},
		{name: "folder is a file", proc: working, dir: &file, cause: errLaunchNotFolder.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubLaunchers{rows: []launcher.Row{zedRow}, proc: tc.proc}
			m, started := launcherModel(t, svc)
			record, taskDir := m.startDetached, m.tasksPanel.SelectedTask().Dir
			if tc.start != nil {
				m.startDetached = func(launcher.Proc) error { return tc.start }
			}
			if tc.dir != nil {
				m.tasksPanel.SetTasks([]domain.Task{{ID: "T-1", Dir: *tc.dir}})
			}

			m, _ = pressOpen(t, m)
			m, launch := pick(t, m, "z")
			failed := launchDone(t, launch)
			if failed.Err == nil || failed.Generation != m.operationGeneration || failed.TaskID != "T-1" {
				t.Fatalf("failed launch completion = %+v", failed)
			}
			if tc.start != nil {
				if !errors.Is(failed.Err, errLauncherStart) || !errors.Is(failed.Err, tc.start) || failed.Err.Error() != tc.cause {
					t.Fatalf("completion error = %v, want %v as a start failure", failed.Err, tc.start)
				}
			}
			m = feed(m, failed)

			out := m.outputPanel.RecentText(10)
			if m.opRunning || m.modal != nil || len(*started) != 0 {
				t.Fatalf("busy=%v modal=%T started=%+v after the failure", m.opRunning, m.modal, *started)
			}
			if !strings.Contains(out, tc.cause) || strings.Count(out, "Next: ") != 1 || strings.Contains(out, "Next: "+launcherRescanNext) != tc.rescan {
				t.Fatalf("report must show the cause %q and one next step (rescan=%v):\n%s", tc.cause, tc.rescan, out)
			}
			failure := m.taskFailures["T-1"]
			if failure == nil || failure.recovered || !strings.Contains(failure.err, tc.cause) {
				t.Fatalf("task failure = %+v, want the launch failure", failure)
			}
			if _, tick := m.Update(m.spinner.Tick()); tick != nil {
				t.Fatal("spinner kept ticking after the failure")
			}

			svc.proc, m.startDetached = working, record
			m.tasksPanel.SetTasks([]domain.Task{{ID: "T-1", Dir: taskDir}})
			m, _ = pressOpen(t, m)
			m, launch = pick(t, m, "z")
			done := launchDone(t, launch)
			if m = feed(m, done); done.Err != nil || m.opRunning || len(*started) != 1 || !m.taskFailures["T-1"].recovered {
				t.Fatalf("retry: err=%v busy=%v started=%+v failure=%+v", done.Err, m.opRunning, *started, m.taskFailures["T-1"])
			}
			if done.TaskID != "T-1" || done.Op == "" || !strings.Contains(m.outputPanel.RecentText(1), done.Op) {
				t.Fatalf("retry did not report success:\n%s", m.outputPanel.RecentText(3))
			}
			if _, tick := m.Update(m.spinner.Tick()); tick != nil {
				t.Fatal("spinner kept ticking after the retry")
			}
		})
	}
}

func TestLaunch_ForegroundToolRunsInTheFolderUntilItExits(t *testing.T) {
	executable, record := fakeIDE(t, "fake editor")
	root := t.TempDir()
	t.Chdir(root)
	dir := "release space ; $(touch injected) & 'quoted'"
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(root, dir)
	for _, tc := range []struct {
		name, exit string
		missing    bool
	}{
		{name: "exit 0", exit: "0"},
		{name: "exit 7", exit: "7"},
		{name: "missing executable", exit: "0", missing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WTUI_TEST_IDE_EXIT", tc.exit)
			name := executable
			if tc.missing {
				name = filepath.Join(root, "missing-editor")
			}
			svc := &stubLaunchers{rows: []launcher.Row{zedRow}, proc: openIn(name, launcher.Foreground)}
			m, started := launcherModel(t, svc)
			m.releasesPanel.SetReleases([]domain.Release{{ID: "rel-123", Dir: "./" + dir + "/../" + dir + "/."}})
			m.setFocus(FocusReleases)

			m, _ = pressOpen(t, m)
			m, launch := pick(t, m, "z")
			done := runProcessTestCmd(t, launch)

			if want := []launcher.Target{{Dir: wantDir, IsRelease: true}}; !slices.Equal(svc.targets, want) {
				t.Fatalf("target = %+v, want %+v", svc.targets, want)
			}
			if len(*started) != 0 || done.TaskID != "" || done.Generation != m.operationGeneration {
				t.Fatalf("started detached %+v, completion %+v", *started, done)
			}
			var exit *exec.ExitError
			switch {
			case tc.missing:
				if !errors.Is(done.Err, os.ErrNotExist) || !errors.Is(done.Err, errLauncherStart) {
					t.Fatalf("error = %v, want a missing executable as a start failure", done.Err)
				}
			case tc.exit != "0":
				if !errors.As(done.Err, &exit) || exit.ExitCode() != 7 || errors.Is(done.Err, errLauncherStart) {
					t.Fatalf("error = %v, want exit 7 from a tool that did start", done.Err)
				}
			case done.Err != nil:
				t.Fatal(done.Err)
			}
			m = feed(m, done)
			if out := m.outputPanel.RecentText(10); m.opRunning || strings.Contains(out, "Next: "+launcherRescanNext) != tc.missing {
				t.Fatalf("busy=%v, rescan step expected=%v:\n%s", m.opRunning, tc.missing, out)
			}
		})
	}
	got, err := os.ReadFile(record)
	if want := strings.Repeat("1\n"+wantDir+"\n"+wantDir+"\n", 2); err != nil || string(got) != want {
		t.Fatalf("launch records = %q, err=%v, want %q", got, err, want)
	}
	for _, injected := range []string{filepath.Join(root, "injected"), filepath.Join(wantDir, "injected")} {
		if _, err := os.Stat(injected); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the folder name was interpreted by a shell: %s exists (%v)", injected, err)
		}
	}
}

func TestLaunch_RexRowUsesTheSessionFlow(t *testing.T) {
	for _, tc := range []struct {
		name    string
		release bool
		stderr  string
		failed  bool
	}{
		{name: "task with Remote Control off"},
		{name: "release with Remote Control off", release: true},
		{name: "task with another error", stderr: "boom", failed: true},
		{name: "release with another error", release: true, stderr: "boom", failed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := fakeRex(t, `[]`, "3")
			if tc.stderr != "" {
				t.Setenv("WTUI_TEST_REX_SELECT_STDERR", tc.stderr)
			}
			svc := &stubLaunchers{rows: []launcher.Row{zedRow, rexRow}, proc: openIn("rex", launcher.Detach)}
			m, started := launcherModel(t, svc)
			label, dir, taskID := "T-1", m.tasksPanel.SelectedTask().Dir, "T-1"
			if tc.release {
				m.setFocus(FocusReleases)
				label, dir, taskID = "release/rel-1", m.releasesPanel.SelectedRelease().Dir, ""
			}

			m, _ = pressOpen(t, m)
			m, launch := pick(t, m, rexRow.Key)
			if m.modal != nil || !m.opRunning || len(svc.targets) != 0 {
				t.Fatalf("modal=%T busy=%v, want a closed menu and a running session command", m.modal, m.opRunning)
			}
			msg := launch().(tea.BatchMsg)[0]()
			if hint, ok := msg.(OutputLineMsg); ok != !tc.failed {
				t.Fatalf("message = %#v, Remote Control hint expected=%v", msg, !tc.failed)
			} else if ok {
				updated, next := m.Update(hint)
				m, msg = updated.(Model), next()
			}
			done, ok := msg.(CommandDoneMsg)
			if !ok || (done.Err != nil) != tc.failed || done.Generation != m.operationGeneration {
				t.Fatalf("completion = %#v, failure expected=%v", msg, tc.failed)
			}
			m = feed(m, done)
			if done.TaskID != taskID || m.opRunning {
				t.Fatalf("taskID=%q busy=%v", done.TaskID, m.opRunning)
			}
			if tc.release && len(m.taskFailures) != 0 || !tc.release && (m.taskFailures[taskID] != nil) != tc.failed {
				t.Fatalf("taskID=%q busy=%v failures=%+v", done.TaskID, m.opRunning, m.taskFailures)
			}

			want := []string{"ls --json", "new " + label + " -c " + dir + " --window Shell --json", "do session.select session_id=session:created"}
			if got := rexCalls(t, record); !slices.Equal(got, want) {
				t.Fatalf("rex calls = %q, want %q", got, want)
			}
			if len(*started) != 0 || len(svc.targets) != 1 || svc.targets[0].Dir != dir || svc.targets[0].IsRelease != tc.release {
				t.Fatalf("Rex resolution: started=%+v asked=%+v", *started, svc.targets)
			}
		})
	}
}

func TestLauncherMenu_BlockedStates(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block func(*Model)
		tasks bool
	}{
		{"empty", func(m *Model) { m.releasesPanel.SetReleases(nil); m.tasksPanel.SetTasks(nil) }, true},
		{"unfocused", func(m *Model) { m.setFocus(FocusOutput) }, true},
		{"busy", func(m *Model) { m.opRunning = true }, true},
		{"cleanup planning", func(m *Model) { m.releaseCleanupRequest = &releaseCleanupRequest{} }, false},
		{"cleanup preview", func(m *Model) { m.pendingReleaseCleanupPlan = &task.ReleaseCleanupPlan{} }, false},
		{"cleanup executing", func(m *Model) { m.releaseCleanupExecuting = 1 }, false},
		{"modal", func(m *Model) { m.modal = modal.NewHelpOverlay(nil) }, true},
		{"shell", func(m *Model) { m.shellInput = &shellInputState{} }, true},
		{"logs", func(m *Model) { m.logOverlay = NewLogOverlay("", 80, 24, "") }, true},
		{"pipeline", func(m *Model) { m.pipelineView = NewPipelineView("api", forge.PipelineStatus{}, 80, 24) }, true},
	} {
		for _, focus := range []FocusPanel{FocusReleases, FocusTasks} {
			if focus == FocusTasks && !tc.tasks {
				continue
			}
			t.Run(tc.name+"/"+focus.String(), func(t *testing.T) {
				svc := &stubLaunchers{rows: []launcher.Row{zedRow}}
				m, _ := launcherModel(t, svc)
				m.setFocus(focus)
				var action tea.Msg = panels.OpenLauncherMenuMsg{TaskID: "T-1", Dir: m.tasksPanel.SelectedTask().Dir}
				if focus == FocusReleases {
					action = panels.OpenLauncherMenuMsg{ReleaseID: "rel-1", Dir: m.releasesPanel.SelectedRelease().Dir}
				}
				tc.block(&m)

				updated, cmd := m.Update(sendKey("o"))
				if focus == FocusReleases && cmd != nil {
					t.Fatalf("o dispatched %#v on a blocked release", cmd())
				}
				m = updated.(Model)
				if cmd != nil {
					if msg := cmd(); msg != nil {
						m = feed(m, msg)
					}
				}
				updated, cmd = m.Update(action)
				if _, open := updated.(Model).modal.(*modal.LauncherMenu); open || cmd != nil || svc.loads != 0 {
					t.Fatalf("blocked menu opened: modal=%T loads=%d", updated.(Model).modal, svc.loads)
				}
			})
		}
	}
}

func TestLauncherMenu_EveryReleaseStatusOpens(t *testing.T) {
	for _, status := range []domain.ReleaseStatus{
		domain.ReleaseStatusDraft, domain.ReleaseStatusValidating, domain.ReleaseStatusMerging,
		domain.ReleaseStatusBranching, domain.ReleaseStatusPushing, domain.ReleaseStatusPrepared,
		domain.ReleaseStatusAwaitingMasterMerge, domain.ReleaseStatusMasterMerged, domain.ReleaseStatusSyncingDevelop,
		domain.ReleaseStatusTagging, domain.ReleaseStatusReleased, domain.ReleaseStatusFailed, domain.ReleaseStatusRejected,
	} {
		t.Run(string(status), func(t *testing.T) {
			m, _ := launcherModel(t, &stubLaunchers{rows: []launcher.Row{zedRow}})
			dir := t.TempDir()
			m.releasesPanel.SetReleases([]domain.Release{{ID: "rel-1", Dir: dir, Status: status}})
			m.setFocus(FocusReleases)
			updated, cmd := m.Update(panels.OpenLauncherMenuMsg{ReleaseID: "rel-1", Dir: dir})
			if _, open := updated.(Model).modal.(*modal.LauncherMenu); !open || cmd == nil {
				t.Fatalf("modal = %T, want the launcher menu and its load", updated.(Model).modal)
			}
		})
	}
}

func TestLauncherMenu_StaleSelectionIsIgnored(t *testing.T) {
	for _, tc := range []struct {
		name   string
		focus  FocusPanel
		change func(*testing.T, *Model)
	}{
		{"release selection moved", FocusReleases, func(_ *testing.T, m *Model) { *m = feed(*m, tea.KeyPressMsg{Code: tea.KeyUp}) }},
		{"release folder changed", FocusReleases, func(t *testing.T, m *Model) {
			m.releasesPanel.SetReleases([]domain.Release{{ID: "selected", Dir: t.TempDir()}})
		}},
		{"task replaced", FocusTasks, func(t *testing.T, m *Model) { m.tasksPanel.SetTasks([]domain.Task{{ID: "T-2", Dir: t.TempDir()}}) }},
		{"task folder changed", FocusTasks, func(t *testing.T, m *Model) { m.tasksPanel.SetTasks([]domain.Task{{ID: "T-1", Dir: t.TempDir()}}) }},
		{"focus left the panel", FocusTasks, func(_ *testing.T, m *Model) { m.setFocus(FocusOutput) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubLaunchers{rows: []launcher.Row{zedRow}}
			m, _ := launcherModel(t, svc)
			m.releasesPanel.SetReleases([]domain.Release{{ID: "first", Dir: t.TempDir()}, {ID: "selected", Dir: t.TempDir()}})
			m.setFocus(tc.focus)
			if tc.focus == FocusReleases {
				m = feed(m, tea.KeyPressMsg{Code: tea.KeyDown})
			}
			var dispatch tea.Cmd
			if tc.focus == FocusReleases {
				_, dispatch = m.releasesPanel.Update(sendKey("o"))
			} else {
				_, dispatch = m.tasksPanel.Update(sendKey("o"))
			}
			if dispatch == nil {
				t.Fatal("missing action")
			}
			action := dispatch()
			tc.change(t, &m)
			updated, cmd := m.Update(action)
			if updated.(Model).modal != nil || cmd != nil || svc.loads != 0 {
				t.Fatalf("stale %#v opened the menu", action)
			}
		})
	}
}

func TestLaunch_IgnoredWithoutTheMenuOrWhileBusy(t *testing.T) {
	svc := &stubLaunchers{rows: []launcher.Row{zedRow}, proc: openIn("/bin/zed", launcher.Detach)}
	m, started := launcherModel(t, svc)
	launch := modal.LaunchMsg{Launcher: zedRow, Target: modal.LauncherTarget{TaskID: "T-1", Dir: m.tasksPanel.SelectedTask().Dir}}

	if updated, cmd := m.Update(launch); cmd != nil || updated.(Model).opRunning {
		t.Fatal("a launch without the menu must be ignored")
	}
	if _, cmd := m.Update(modal.RescanLaunchersMsg{}); cmd != nil || svc.rescans != 0 {
		t.Fatal("a rescan without the menu must be ignored")
	}

	m, launch.Menu = pressOpen(t, m)
	updated, first := m.Update(launch)
	if m = updated.(Model); first == nil || !m.opRunning {
		t.Fatal("the launch did not start")
	}
	if _, duplicate := m.Update(launch); duplicate != nil {
		t.Fatal("a duplicate launch started while busy")
	}
	if launchDone(t, first); len(*started) != 1 {
		t.Fatalf("started %+v, want one process", *started)
	}
}

func TestLaunchersLoaded_SaveFailureKeepsTheRowsAndWarnsOnce(t *testing.T) {
	saveErr := &os.PathError{Op: "save", Path: "/state/wtui/launchers.json", Err: syscall.EACCES}
	svc := &stubLaunchers{rows: []launcher.Row{zedRow}, loadErr: saveErr, proc: openIn("/bin/zed", launcher.Detach)}
	m, started := launcherModel(t, svc)
	before := m.outputPanel.Len()

	m, menu := pressOpen(t, m)
	if !slices.Equal(menu.Rows(), svc.rows) {
		t.Fatalf("rows = %+v, want %+v", menu.Rows(), svc.rows)
	}
	if lines := m.outputPanel.Len() - before; lines != 1 || !strings.Contains(m.outputPanel.RecentText(1), saveErr.Error()) {
		t.Fatalf("%d lines, want one warning with %q:\n%s", lines, saveErr, m.outputPanel.RecentText(lines))
	}
	_, launch := pick(t, m, "z")
	if launchDone(t, launch); len(*started) != 1 {
		t.Fatalf("started %+v, want the unsaved row to stay usable", *started)
	}
}

func TestLaunchersLoaded_FailureClosesTheMenuAndReports(t *testing.T) {
	loadErr := fmt.Errorf("%w: zed", launcher.ErrDuplicateID)
	m, _ := launcherModel(t, &stubLaunchers{loadErr: loadErr})

	updated, cmd := m.Update(sendKey("o"))
	m = feed(updated.(Model), firstMsg(t, cmd))
	if out := m.outputPanel.RecentText(5); m.modal != nil || !strings.Contains(out, loadErr.Error()) || strings.Count(out, "Next: ") != 1 {
		t.Fatalf("modal=%T, want a closed menu and a report with one next step:\n%s", m.modal, out)
	}
}

func TestOpenAction_ReplacesTheRemovedKeysInFooterHelpAndPalette(t *testing.T) {
	removed := []string{"O", "R", "t"}
	for _, tc := range []struct {
		focus FocusPanel
		scope actionScope
	}{{FocusTasks, scopeTasks}, {FocusReleases, scopeReleases}} {
		m, _ := launcherModel(t, &stubLaunchers{})
		m.setFocus(tc.focus)

		for _, a := range actionRegistry {
			if a.scope == tc.scope && slices.ContainsFunc(a.keys, func(k string) bool { return slices.Contains(removed, k) }) {
				t.Errorf("%s still registers %q", tc.scope, a.keys)
			}
		}

		hints := footerHints(m)
		if !slices.ContainsFunc(hints, func(h footerHint) bool { return h.key == "o" }) {
			t.Errorf("%s footer has no o: %+v", tc.scope, hints)
		}
		if slices.ContainsFunc(hints, func(h footerHint) bool { return slices.Contains(removed, h.key) }) {
			t.Errorf("%s footer still shows a removed key: %+v", tc.scope, hints)
		}

		var keys []string
		for _, section := range helpSections(m) {
			if strings.HasPrefix(section.Title, string(tc.scope)) {
				for _, row := range section.Rows {
					keys = append(keys, row.Key)
				}
			}
		}
		if !slices.Contains(keys, "o") || slices.ContainsFunc(keys, func(k string) bool { return slices.Contains(removed, k) }) {
			t.Errorf("%s help keys = %q, want o and none of %q", tc.scope, keys, removed)
		}

		keys = nil
		for _, item := range paletteItems(m) {
			if actionRegistry[item.ID].scope == tc.scope {
				keys = append(keys, item.Key)
			}
		}
		if !slices.Contains(keys, "o") || slices.ContainsFunc(keys, func(k string) bool { return slices.Contains(removed, k) }) {
			t.Errorf("%s palette keys = %q, want o and none of %q", tc.scope, keys, removed)
		}
	}
}
