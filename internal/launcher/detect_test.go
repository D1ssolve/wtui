package launcher

import (
	"os"
	"path"
	"slices"
	"testing"
)

func TestDetect_PlatformAndPrecedence(t *testing.T) {
	const rider = "/Applications/Rider 2026.3.app"
	const idea = "/home/me/Applications/IntelliJ IDEA Ultimate.app"
	const zed = "/home/me/Applications/Zed.app"
	for _, tc := range []struct {
		name, goos     string
		commands, apps []string
		extra          []Entry
		want           []Found
	}{
		{"bundles", "darwin", nil, []string{zed, rider, idea, "/Applications/Cursor Beta.app"}, nil,
			[]Found{{"zed", zed, "app"}, {"rider", rider, "app"}, {"idea", idea, "app"}}},
		{"cliWins", "darwin", []string{"rider"}, []string{rider}, nil, []Found{{"rider", "/bin/rider", "path"}}},
		{"linux", "linux", []string{"zed", "zeditor", "konsole", "wt"}, nil, nil, []Found{{"zed", "/bin/zed", "path"}, {"konsole", "/bin/konsole", "path"}}},
		{"alias", "linux", []string{"zeditor"}, nil, nil, []Found{{"zed", "/bin/zeditor", "path"}}},
		{"windows", "windows", []string{"wt", "gnome-terminal"}, nil, nil, []Found{{"windows-terminal", "/bin/wt", "path"}}},
		{"override", "linux", []string{"zed"}, nil, []Entry{{ID: "zed", Commands: []string{"custom"}}}, []Found{{"zed", "custom", "config"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := Env{GOOS: tc.goos, Home: "/home/me", LookPath: func(name string) (string, error) {
				if slices.Contains(tc.commands, name) {
					return "/bin/" + name, nil
				}
				return "", os.ErrNotExist
			}}
			if tc.goos == "darwin" {
				env.Exists = func(p string) bool { return slices.Contains(tc.apps, p) }
				env.Glob = func(pattern string) ([]string, error) {
					for _, app := range tc.apps {
						if ok, err := path.Match(pattern, app); err != nil {
							return nil, err
						} else if ok {
							return []string{app}, nil
						}
					}
					return nil, nil
				}
			}
			if got := Detect(env, Catalog(), tc.extra); !slices.Equal(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
