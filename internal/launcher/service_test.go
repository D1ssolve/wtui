package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestService_LoadRepairsCacheOnce(t *testing.T) {
	const valid = `{"version":1,"goos":"linux","scanned_at":"2026-12-24T10:00:00Z","launchers":[],"keys":{}}`
	for _, tc := range []struct{ name, data string }{
		{"missing", ""}, {"malformed", "{"},
		{"version", strings.Replace(valid, `"version":1`, `"version":2`, 1)},
		{"goos", strings.Replace(valid, "linux", "darwin", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.data != "" {
				if err := os.WriteFile(filepath.Join(dir, "launchers.json"), []byte(tc.data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			env := Env{GOOS: "linux", LookPath: func(name string) (string, error) {
				calls++
				if name == "zed" {
					return "/bin/zed", nil
				}
				return "", os.ErrNotExist
			}}
			opts := Options{Env: env, StateDir: dir}
			want := []Row{{"zed", "Zed", KindIDE, "z"}}
			for i := range 2 {
				calls = 0
				s := NewService(opts)
				if calls != 0 {
					t.Fatal(calls)
				}
				rows, err := s.Load()
				if err != nil || !slices.Equal(rows, want) || (calls == 0) != (i == 1) {
					t.Fatalf("load=%d calls=%d rows=%+v err=%v", i, calls, rows, err)
				}
			}
		})
	}
}

func TestService_RescanPreservesKeysAndDropsStaleCommands(t *testing.T) {
	bin := map[string]bool{"codium": true, "rex": true}
	env := Env{GOOS: "linux", LookPath: func(name string) (string, error) {
		if bin[name] {
			return "/bin/" + name, nil
		}
		return "", os.ErrNotExist
	}}
	s := NewService(Options{StateDir: t.TempDir(), Env: env})
	rows, err := s.Load()
	if err != nil || !slices.Equal(rows, []Row{{"vscodium", "VSCodium", KindIDE, "v"}, {"rex", "Rex", KindRex, "r"}}) {
		t.Fatalf("%+v %v", rows, err)
	}
	bin["code"] = true
	delete(bin, "rex")
	rows, err = s.Rescan()
	if err != nil || !slices.Equal(rows, []Row{{"vscode", "VS Code", KindIDE, "s"}, {"vscodium", "VSCodium", KindIDE, "v"}}) {
		t.Fatalf("%+v %v", rows, err)
	}
	if _, err := s.Proc("rex", Target{}); !errors.Is(err, ErrNotListed) {
		t.Fatal(err)
	}
}

func TestService_ReconcileCurrentConfig(t *testing.T) {
	dir := t.TempDir()
	env := Env{GOOS: "linux", LookPath: func(name string) (string, error) {
		if name == "code" || name == "zed" {
			return "/bin/" + name, nil
		}
		return "", os.ErrNotExist
	}}
	target := Target{Dir: "/work", TaskID: "T"}
	override := Entry{ID: "zed", Name: "Custom", Kind: KindTool, Commands: []string{"other"}, Open: func(t Target, f Found) Proc { return Proc{f.Path, []string{"custom", t.Dir}, t.Dir, Detach} }}
	for _, tc := range []struct {
		name, editor string
		extra        []Entry
		first        Row
		proc         Proc
		count        int
	}{
		{"match", "zed", nil, Row{"zed", "Zed", KindIDE, "x"}, Proc{"/bin/zed", []string{"-n", "/work"}, "/work", Detach}, 2},
		{"override", "zed", []Entry{override}, Row{"zed", "Custom", KindTool, "x"}, Proc{"other", []string{"custom", "/work"}, "/work", Detach}, 2},
		{"absolute", "/opt/zed", nil, Row{"zed", "Zed", KindIDE, "x"}, Proc{"/opt/zed", []string{"-n", "/work"}, "/work", Detach}, 2},
		{"absent", "cursor", nil, Row{"cursor", "Cursor", KindIDE, "c"}, Proc{"cursor", []string{"--new-window", "T.code-workspace"}, "/work", Detach}, 3},
		{"custom", "/opt/nvim", nil, Row{"editor", "nvim", KindIDE, "n"}, Proc{"/opt/nvim", []string{"/work"}, "/work", Foreground}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewService(Options{StateDir: dir, Env: env, Editor: tc.editor, Extra: tc.extra, Pins: map[string]string{"zed": "x"}})
			rows, err := s.Load()
			if err != nil || len(rows) != tc.count || rows[0] != tc.first {
				t.Fatalf("%+v %v", rows, err)
			}
			got, err := s.Proc(tc.first.ID, target)
			if err != nil || !reflect.DeepEqual(got, tc.proc) {
				t.Fatalf("%+v %v", got, err)
			}
			state, ok := (Store{Dir: dir}).Load("linux")
			if !ok || !slices.Equal(state.Launchers, []Found{{"vscode", "/bin/code", "path"}, {"zed", "/bin/zed", "path"}}) || state.Keys[tc.first.ID] != tc.first.Key {
				t.Fatalf("%+v", state)
			}
		})
	}
}

func TestService_WriteFailureKeepsProc(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	env := Env{GOOS: "linux", LookPath: func(string) (string, error) { return "", os.ErrNotExist }}
	s := NewService(Options{StateDir: dir, Env: env, Editor: "vim"})
	rows, err := s.Load()
	var pe *os.PathError
	if !errors.Is(err, syscall.ENOTDIR) || !errors.As(err, &pe) || pe.Path != filepath.Join(dir, "launchers.json") || !slices.Equal(rows, []Row{{"editor", "vim", KindIDE, "v"}}) {
		t.Fatalf("%+v %v", rows, err)
	}
	if proc, err := s.Proc("editor", Target{Dir: "/work"}); err != nil || proc.Name != "vim" {
		t.Fatalf("%+v %v", proc, err)
	}
}
