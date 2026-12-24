package launcher

import (
	"net/url"
	"path"
	"strings"
)

// BuildProc returns no process for Rex or a bundle on a non-macOS host.
// PATH entries keep the exact executable selected by discovery.
func BuildProc(goos string, entry Entry, found Found, target Target) Proc {
	if entry.Kind == KindRex || (found.Via == "app" && goos != "darwin") {
		return Proc{}
	}
	return entry.Open(target, found)
}

func command(t Target, f Found, args ...string) Proc {
	if f.Via == "app" {
		args = append([]string{"-na", path.Base(f.Path), "--args"}, args...)
		return Proc{"open", args, t.Dir, Detach}
	}
	return Proc{f.Path, args, t.Dir, Detach}
}

func (t Target) fileOrDir(file, extension string) string {
	if t.IsRelease {
		return t.Dir
	}
	if file != "" {
		return file
	}
	if t.TaskID != "" {
		return t.TaskID + extension
	}
	return t.Dir
}

func openWorkspace(t Target, f Found) Proc {
	return command(t, f, "--new-window", t.fileOrDir(t.Workspace, ".code-workspace"))
}

func openSolution(t Target, f Found) Proc {
	return command(t, f, t.fileOrDir(t.Solution, ".sln"))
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
	app := strings.TrimSuffix(path.Base(f.Path), ".app")
	return Proc{"open", []string{"-a", app, t.Dir}, t.Dir, Detach}
}

func openWarp(t Target, _ Found) Proc {
	uri := "warp://action/new_window?path=" + url.QueryEscape(t.Dir)
	return Proc{"open", []string{uri}, t.Dir, Detach}
}
