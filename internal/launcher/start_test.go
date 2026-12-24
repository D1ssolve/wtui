package launcher

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestStartDetached_MissingBinary(t *testing.T) {
	dir := t.TempDir()
	p := Proc{Name: filepath.Join(dir, "missing"), Dir: dir, Mode: Detach}
	if err := StartDetached(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("start %q: %v", p.Name, err)
	}
}

func TestStartDetached_RemovedBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix open shim")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "open"), []byte("#!/bin/sh\n[ -d \"$2\" ] || exit 17\n"), 0700); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(dir, "Zed.app")
	if err := os.Mkdir(bundle, 0700); err != nil {
		t.Fatal(err)
	}
	state := State{Version: stateVersion, GOOS: "darwin", ScannedAt: time.Now(),
		Launchers: []Found{{ID: "zed", Via: "app", Path: bundle}}, Keys: map[string]string{"zed": "z"}}
	if err := (Store{Dir: dir}).Save(state); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(bundle); err != nil {
		t.Fatal(err)
	}
	s := NewService(Options{StateDir: dir, Env: Env{GOOS: "darwin"}})
	if _, err := s.Load(); err != nil {
		t.Fatal(err)
	}
	p, err := s.Proc("zed", Target{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := StartDetached(p); !errors.As(err, &exit) || exit.ExitCode() != 17 {
		t.Fatalf("removed bundle: %v", err)
	}
	if err := os.Mkdir(bundle, 0700); err != nil {
		t.Fatal(err)
	}
	if err := StartDetached(p); err != nil {
		t.Fatal(err)
	}
}
