package launcher

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

type Env struct {
	GOOS     string
	LookPath func(string) (string, error)
	Exists   func(string) bool
	Glob     func(string) ([]string, error)
	Home     string
}

func SystemEnv() Env {
	home, _ := os.UserHomeDir()
	return Env{GOOS: runtime.GOOS, Home: home, LookPath: exec.LookPath, Glob: filepath.Glob, Exists: func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && info.IsDir()
	}}
}

// Detect prefers the first available CLI over a macOS bundle. Configured
// commands need not be installed and never require a PATH lookup.
func Detect(env Env, catalog, extra []Entry) []Found {
	found := make([]Found, 0)
	for _, e := range catalog {
		if f, ok := env.find(e); ok {
			found = append(found, f)
		}
	}
	for _, e := range extra {
		found = withCommand(found, e.ID, e.Commands[0])
	}
	return found
}

func withCommand(found []Found, id, command string) []Found {
	f := Found{ID: id, Path: command, Via: "config"}
	if i := slices.IndexFunc(found, func(v Found) bool { return v.ID == id }); i >= 0 {
		found[i] = f
		return found
	}
	return append(found, f)
}

func (env Env) find(e Entry) (Found, bool) {
	for _, name := range e.Commands {
		switch name {
		case "wt":
			if env.GOOS != "windows" {
				continue
			}
		case "gnome-terminal", "konsole", "zeditor":
			if env.GOOS != "linux" {
				continue
			}
		}
		if p, err := env.LookPath(name); err == nil {
			return Found{ID: e.ID, Path: p, Via: "path"}, true
		}
	}
	if env.GOOS == "darwin" {
		for _, app := range e.MacApps {
			if p := env.bundle(e.ID, app); p != "" {
				return Found{ID: e.ID, Path: p, Via: "app"}, true
			}
		}
	}
	return Found{}, false
}

func (env Env) bundle(id, app string) string {
	dirs := []string{"/Applications"}
	if env.Home != "" {
		dirs = append(dirs, path.Join(env.Home, "Applications"))
	}
	for _, dir := range dirs {
		p := path.Join(dir, app)
		if env.Exists(p) {
			return p
		}
		switch id {
		case "rider", "goland", "idea", "webstorm", "pycharm":
			if matches, err := env.Glob(strings.TrimSuffix(p, ".app") + "*.app"); err == nil && len(matches) > 0 {
				return matches[0]
			}
		}
	}
	return ""
}
