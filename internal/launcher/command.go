package launcher

import (
	"net/url"
	"path"
	"strings"
)

// BuildProc returns no process for Rex or a bundle on a non-macOS host.
// Bundle launches require an absolute target directory: LaunchServices
// does not propagate the working directory of open to the application.
func BuildProc(goos string, entry Entry, found Found, target Target) Proc {
	if entry.Kind == KindRex || (found.Via == "app" && (goos != "darwin" || !path.IsAbs(target.Dir))) {
		return Proc{}
	}
	return entry.Open(target, found)
}

func command(t Target, f Found, args ...string) Proc {
	if f.Via == "app" {
		args = append([]string{"-na", f.Path, "--args"}, args...)
		return Proc{"open", args, t.Dir, Detach}
	}
	return Proc{f.Path, args, t.Dir, Detach}
}

func (t Target) fileOrDir(f Found, file, extension string) string {
	if t.IsRelease {
		return t.Dir
	}
	if file == "" && t.TaskID != "" {
		file = t.TaskID + extension
	}
	if file == "" {
		return t.Dir
	}
	if f.Via == "app" && !path.IsAbs(file) {
		return path.Join(t.Dir, file)
	}
	return file
}

func openWorkspace(t Target, f Found) Proc {
	return command(t, f, "--new-window", t.fileOrDir(f, t.Workspace, ".code-workspace"))
}

func openSolution(t Target, f Found) Proc {
	return command(t, f, t.fileOrDir(f, t.Solution, ".sln"))
}

func directory(flags ...string) func(Target, Found) Proc {
	return func(t Target, f Found) Proc {
		args := append([]string(nil), flags...)
		return command(t, f, append(args, t.Dir)...)
	}
}

func workingDirectory(t Target, f Found) Proc {
	return command(t, f, "--working-directory="+t.Dir)
}

func openTerminal(t Target, f Found) Proc {
	return Proc{"open", []string{"-a", f.Path, t.Dir}, t.Dir, Detach}
}

func openWarp(t Target, _ Found) Proc {
	escaped := strings.ReplaceAll(url.QueryEscape(t.Dir), "+", "%20")
	uri := "warp://action/new_window?path=" + strings.ReplaceAll(escaped, "%2F", "/")
	return Proc{"open", []string{uri}, t.Dir, Detach}
}
