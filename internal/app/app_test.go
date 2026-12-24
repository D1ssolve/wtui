package app

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/launcher"
)

func TestBuildDependencies_LaunchersReadXDGOnFirstOpen(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("PATH", t.TempDir())
	deps, err := BuildDependencies(&config.Config{RootDir: root, Editor: "vim"}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "state", "wtui")
	if _, err := os.Stat(filepath.Join(dir, "launchers.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("before open: %v", err)
	}
	store := launcher.Store{Dir: dir}
	if err := store.Save(launcher.State{
		Version: 1, GOOS: runtime.GOOS, ScannedAt: time.Now().UTC(),
		Launchers: []launcher.Found{{ID: "zed", Path: "/fake/zed", Via: "path"}},
		Keys:      map[string]string{"zed": "7"},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := deps.Launchers.Load()
	want := []launcher.Row{
		{ID: "editor", Name: "vim", Kind: launcher.KindIDE, Key: "v"},
		{ID: "zed", Name: "Zed", Kind: launcher.KindIDE, Key: "7"},
	}
	if err != nil || !slices.Equal(rows, want) {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
}

func TestBuildDependencies_LaunchersListOnlyConfiguredTools(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("PATH", t.TempDir())
	// A stored scan with nothing installed: the rows can only come from the config.
	store := launcher.Store{Dir: filepath.Join(root, "state", "wtui")}
	if err := store.Save(launcher.State{
		Version: 1, GOOS: runtime.GOOS, ScannedAt: time.Now().UTC(),
		Launchers: []launcher.Found{}, Keys: map[string]string{},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{RootDir: root, Editor: "vim", Open: &config.OpenConfig{
		Tools: []config.OpenTool{{ID: "nvim-term", Name: "Neovim", Command: "ghostty", Args: []string{"-e", "nvim", "{dir}"}, Mode: "detach"}},
		Keys:  map[string]string{"nvim-term": "9"},
	}}
	deps, err := BuildDependencies(cfg, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := deps.Launchers.Load()
	want := []launcher.Row{
		{ID: "editor", Name: "vim", Kind: launcher.KindIDE, Key: "v"},
		{ID: "nvim-term", Name: "Neovim", Kind: launcher.KindTool, Key: "9"},
	}
	if err != nil || !slices.Equal(rows, want) {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	proc, err := deps.Launchers.Proc("nvim-term", launcher.Target{Dir: "/work"})
	wantProc := launcher.Proc{Name: "ghostty", Args: []string{"-e", "nvim", "/work"}, Dir: "/work", Mode: launcher.Detach}
	if err != nil || !reflect.DeepEqual(proc, wantProc) {
		t.Fatalf("proc=%+v err=%v", proc, err)
	}
}

func TestBuildForgeClients_NoneAvailable_ReturnsEmptyMap(t *testing.T) {
	clients := buildForgeClients(&config.Config{RootDir: "/tmp/project"}, false, false)

	if len(clients) != 0 {
		t.Fatalf("len(clients) = %d, want 0", len(clients))
	}
}

func TestBuildForgeClients_BothAvailable_ReturnsBothProviders(t *testing.T) {
	clients := buildForgeClients(&config.Config{RootDir: "/tmp/project"}, true, true)

	if len(clients) != 2 {
		t.Fatalf("len(clients) = %d, want 2", len(clients))
	}

	if _, ok := clients[forge.ForgeProviderGitLab]; !ok {
		t.Fatal("missing gitlab client")
	}
	if _, ok := clients[forge.ForgeProviderGitHub]; !ok {
		t.Fatal("missing github client")
	}
}
