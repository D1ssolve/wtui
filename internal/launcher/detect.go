package launcher

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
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
		if err != nil {
			return false
		}
		if strings.HasSuffix(p, ".app") {
			return info.IsDir()
		}
		return info.Mode().IsRegular()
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
				if e.Kind == KindRex {
					// Rex.app is the GUI; its session CLI lives under the user's server installation.
					p = path.Join(env.Home, "Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex")
					if env.Home == "" || !env.Exists(p) {
						return Found{}, false
					}
				}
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
	switch id {
	case "rider", "goland", "idea", "webstorm", "pycharm":
		var matches []string
		for _, dir := range dirs {
			prefix := strings.TrimSuffix(app, ".app")
			if env.Exists(path.Join(dir, app)) {
				matches = append(matches, path.Join(dir, app))
			}
			if globbed, err := env.Glob(path.Join(escapeGlobPath(dir), prefix+"*.app")); err == nil {
				matches = append(matches, globbed...)
			}
		}
		if len(matches) > 0 {
			return newestBundle(matches, path.Base(strings.TrimSuffix(app, ".app")))
		}
		return ""
	}
	for _, dir := range dirs {
		p := path.Join(dir, app)
		if env.Exists(p) {
			return p
		}
	}
	return ""
}

func escapeGlobPath(dir string) string {
	return strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, `*`, `\*`, `?`, `\?`).Replace(dir)
}

func newestBundle(matches []string, prefix string) string {
	best := matches[0]
	bestVersion := bundleVersion(best, prefix)
	for _, match := range matches[1:] {
		version := bundleVersion(match, prefix)
		if len(version) > 0 && (len(bestVersion) == 0 || compareVersions(version, bestVersion) > 0) {
			best, bestVersion = match, version
		}
	}
	return best
}

func bundleVersion(bundle, prefix string) []int {
	suffix := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(path.Base(bundle), prefix), ".app"))
	if suffix == "" {
		return nil
	}
	parts := strings.Split(suffix, ".")
	version := make([]int, len(parts))
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil
		}
		version[i] = n
	}
	return version
}

func compareVersions(a, b []int) int {
	for i := 0; i < max(len(a), len(b)); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}
