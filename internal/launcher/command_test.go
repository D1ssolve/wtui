package launcher

import (
	"reflect"
	"slices"
	"testing"
)

func TestProc_CatalogTargets(t *testing.T) {
	entries := map[string]Entry{}
	for _, e := range Catalog() {
		entries[e.ID] = e
	}
	const dir = "/a b/+&"
	for _, target := range []struct {
		name, workspace, solution string
		release                   bool
	}{
		{"task", "T.code-workspace", "T.sln", false}, {"release", dir, dir, true},
	} {
		dst := Target{Dir: dir, TaskID: "T", IsRelease: target.release}
		ws := []string{"--new-window", target.workspace}
		folder := []string{dir}
		cwd := []string{"--working-directory=" + dir}
		for _, tc := range []struct {
			id, cli, app string
			args         []string
		}{
			{"vscode", "code", "Visual Studio Code", ws},
			{"vscode-insiders", "code-insiders", "Visual Studio Code - Insiders", ws},
			{"vscodium", "codium", "VSCodium", ws},
			{"cursor", "cursor", "Cursor", ws},
			{"windsurf", "windsurf", "Windsurf", ws},
			{"zed", "zed", "Zed", []string{"-n", dir}},
			{"zed", "zeditor", "", []string{"-n", dir}},
			{"sublime", "subl", "Sublime Text", []string{"--new-window", dir}},
			{"rider", "rider", "Rider", []string{target.solution}},
			{"goland", "goland", "GoLand", folder},
			{"idea", "idea", "IntelliJ IDEA", folder},
			{"webstorm", "webstorm", "WebStorm", folder},
			{"pycharm", "pycharm", "PyCharm", folder},
			{"ghostty", "ghostty", "Ghostty", cwd},
			{"iterm", "", "iTerm", []string{"-a", "iTerm", dir}},
			{"wezterm", "wezterm", "WezTerm", []string{"start", "--cwd", dir}},
			{"kitty", "kitty", "kitty", []string{"--directory", dir}},
			{"alacritty", "alacritty", "Alacritty", []string{"--working-directory", dir}},
			{"warp", "", "Warp", []string{"warp://action/new_window?path=%2Fa+b%2F%2B%26"}},
			{"terminal", "", "Terminal", []string{"-a", "Terminal", dir}},
			{"windows-terminal", "wt", "", []string{"-d", dir}},
			{"gnome-terminal", "gnome-terminal", "", cwd},
			{"konsole", "konsole", "", []string{"--workdir", dir}},
			{"rex", "rex", "", nil},
		} {
			e, ok := entries[tc.id]
			if !ok {
				t.Fatalf("missing %s", tc.id)
			}
			check := func(os string, f Found, want Proc) {
				t.Run(target.name+"/"+tc.id+"/"+os+"/"+f.Via+"/"+tc.cli, func(t *testing.T) {
					got := BuildProc(os, e, f, dst)
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("got %#v, want %#v", got, want)
					}
				})
			}
			if tc.cli != "" {
				if !slices.Contains(e.Commands, tc.cli) {
					t.Fatalf("%s: %v", tc.id, e.Commands)
				}
				systems := []string{"darwin", "linux", "windows"}
				switch tc.cli {
				case "wt":
					systems = []string{"windows"}
				case "gnome-terminal", "konsole", "zeditor":
					systems = []string{"linux"}
				}
				for _, os := range systems {
					path := "/bin/" + tc.cli
					if os == "windows" {
						path = `C:\Apps\` + tc.cli + ".exe"
					}
					want := Proc{path, tc.args, dir, Detach}
					if tc.id == "rex" {
						want = Proc{}
					}
					check(os, Found{ID: tc.id, Via: "path", Path: path}, want)
				}
			}
			if tc.app != "" {
				bundle := tc.app + ".app"
				if !slices.Contains(e.MacApps, bundle) {
					t.Fatalf("%s: %v", tc.id, e.MacApps)
				}
				if tc.id == "rider" {
					bundle = "Rider 2026.3.app"
				}
				args := tc.args
				if tc.cli != "" {
					args = append([]string{"-na", bundle, "--args"}, args...)
				}
				check("darwin", Found{ID: tc.id, Via: "app", Path: "/Applications/" + bundle}, Proc{"open", args, dir, Detach})
			}
		}
	}
}

func TestProc_ExplicitFiles(t *testing.T) {
	for _, e := range Catalog() {
		for _, tc := range []struct {
			id   string
			args []string
		}{
			{"rider", []string{"custom.sln"}}, {"cursor", []string{"--new-window", "custom.code-workspace"}},
		} {
			if e.ID != tc.id {
				continue
			}
			dst := Target{Dir: "/t", TaskID: "T", Workspace: "custom.code-workspace", Solution: "custom.sln"}
			got := BuildProc("linux", e, Found{Via: "path", Path: e.ID}, dst)
			if !slices.Equal(got.Args, tc.args) {
				t.Errorf("%s: %v", e.ID, got)
			}
		}
	}
}
