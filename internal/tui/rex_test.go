package tui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/execerr"
	"github.com/D1ssolve/wtui/internal/launcher"
	"github.com/D1ssolve/wtui/internal/tui/modal"
)

func fakeRex(t *testing.T, sessions string, selectExit string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake rex uses a POSIX executable script")
	}
	dir := t.TempDir()
	record := filepath.Join(dir, "calls.txt")
	script := `#!/bin/sh
echo "$PWD|$*" >> "$WTUI_TEST_REX_RECORD"
case "$1" in
  ls) printf '{"sessions":%s}' "$WTUI_TEST_REX_SESSIONS" ;;
  new) printf '{"session_id":"session:created"}' ;;
  do) echo "${WTUI_TEST_REX_SELECT_STDERR:-Rex.app is not accepting actions}" >&2; exit "$WTUI_TEST_REX_SELECT_EXIT" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "rex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WTUI_TEST_REX_RECORD", record)
	t.Setenv("WTUI_TEST_REX_SESSIONS", sessions)
	t.Setenv("WTUI_TEST_REX_SELECT_EXIT", selectExit)
	return record
}

func rexCalls(t *testing.T, record string) []string {
	t.Helper()
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i, call := range calls {
		_, args, _ := strings.Cut(call, "|")
		calls[i] = args
	}
	return calls
}

func TestLaunch_ResolvedRex(t *testing.T) {
	for _, source := range []string{"editor", "editor over PATH", "detected CLI", "open.tools"} {
		t.Run(source, func(t *testing.T) {
			record := fakeRex(t, `[]`, "0")
			command := filepath.Join(filepath.Dir(record), "rex")
			bin := t.TempDir()
			t.Setenv("PATH", bin)
			opts := launcher.Options{StateDir: t.TempDir(), Env: launcher.Env{GOOS: "linux", LookPath: exec.LookPath}}
			switch source {
			case "editor", "editor over PATH":
				opts.Editor = command
				if source == "editor over PATH" {
					if err := os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\nexit 87\n"), 0700); err != nil {
						t.Fatal(err)
					}
				}
			case "detected CLI":
				dir := filepath.Join(bin, "Rex Server.app", "Contents", "MacOS")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(command, filepath.Join(dir, "rex")); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", dir)
			case "open.tools":
				open := config.OpenConfig{Tools: []config.OpenTool{{ID: "rex", Name: "Private Rex", Command: command}}}
				opts.Extra, _ = open.Launchers(nil)
			}
			m, started := launcherModel(t, launcher.NewService(opts))
			m, menu := pressOpen(t, m)
			t.Setenv("PATH", bin)
			m, launch := pick(t, m, launcherKey(t, menu, "rex"))
			if done := launchDone(t, launch); done.Err != nil || len(*started) != 0 {
				t.Fatalf("err=%v detached=%v", done.Err, *started)
			}
			want := []string{"ls --json", "new T-1 -c " + m.tasksPanel.SelectedTask().Dir + " --window Shell --json", "do session.select session_id=session:created"}
			if got := rexCalls(t, record); !slices.Equal(got, want) {
				t.Fatalf("calls=%q want %q", got, want)
			}
		})
	}
}

func TestRexTaskCmd_SelectsExistingSessionWithoutCreating(t *testing.T) {
	record := fakeRex(t, `[{"session_id":"session:other","label":"IN-2"},{"session_id":"session:existing","label":"IN-1"}]`, "0")

	done := rexCLI("rex").sessionCmd(modal.LauncherTarget{TaskID: "IN-1", Dir: t.TempDir()}, 7)().(CommandDoneMsg)

	if done.Err != nil || done.Generation != 7 || done.Op != "Open Rex session for IN-1" {
		t.Fatalf("done = %#v", done)
	}
	want := []string{"ls --json", "do session.select session_id=session:existing"}
	if got := rexCalls(t, record); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

func TestRexTaskCmd_CreatesMissingSessionInTaskDirectory(t *testing.T) {
	record := fakeRex(t, `[{"session_id":"session:other","label":"IN-2"}]`, "0")
	dir := filepath.Join(t.TempDir(), "task dir")

	if done := rexCLI("rex").sessionCmd(modal.LauncherTarget{TaskID: "IN-1", Dir: dir}, 7)().(CommandDoneMsg); done.Err != nil {
		t.Fatal(done.Err)
	}
	want := []string{"ls --json", "new IN-1 -c " + dir + " --window Shell --json", "do session.select session_id=session:created"}
	if got := rexCalls(t, record); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

func TestRexTaskCmd_ReportsRexFailureWithStderr(t *testing.T) {
	fakeRex(t, `[]`, "3")
	t.Setenv("WTUI_TEST_REX_SELECT_STDERR", "boom")

	done := rexCLI("rex").sessionCmd(modal.LauncherTarget{TaskID: "IN-1", Dir: t.TempDir()}, 7)().(CommandDoneMsg)

	var execErr *execerr.ExecError
	if !errors.As(done.Err, &execErr) || execErr.ExitCode != 3 || !strings.Contains(execErr.Stderr, "boom") || done.TaskID != "IN-1" {
		t.Fatalf("error = %v, want rex exit 3 with stderr", done.Err)
	}
}

func TestRexTaskCmd_RemoteControlOff_ReportsHint(t *testing.T) {
	fakeRex(t, `[]`, "3")

	msg := rexCLI("rex").sessionCmd(modal.LauncherTarget{TaskID: "IN-1", Dir: t.TempDir()}, 7)()
	line, ok := msg.(OutputLineMsg)
	if !ok || line.Line == "" || line.Next == nil {
		t.Fatalf("message = %#v, want non-empty hint and completion command", msg)
	}
	msg = line.Next()
	done, ok := msg.(CommandDoneMsg)
	if !ok || done.Err != nil || done.Generation != 7 || done.TaskID != "IN-1" {
		t.Fatalf("completion = %#v, want successful task completion", msg)
	}
}
