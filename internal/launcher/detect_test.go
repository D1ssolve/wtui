package launcher

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"testing"
)

func TestDetect_PlatformAndPrecedence(t *testing.T) {
	const rider = "/Applications/Rider 2026.3.app"
	const idea = "/home/me/Applications/IntelliJ IDEA Ultimate.app"
	const zed = "/home/me/Applications/Zed.app"
	const rexApp = "/Applications/Rex.app"
	const rexCLI = "/home/me/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"
	for _, tc := range []struct {
		name, goos     string
		home           string
		commands, apps []string
		extra          []Entry
		want           []Found
	}{
		{"rexSystemApp", "darwin", "/home/me", nil, []string{rexApp, rexCLI}, nil, []Found{{"rex", rexCLI, "app"}}},
		{"rexUserApp", "darwin", "/home/me", nil, []string{"/home/me/Applications/Rex.app", rexCLI}, nil, []Found{{"rex", rexCLI, "app"}}},
		{"rexMissingCLI", "darwin", "/home/me", nil, []string{rexApp}, nil, nil},
		{"rexMissingApp", "darwin", "/home/me", nil, []string{rexCLI}, nil, nil},
		{"rexPathWins", "darwin", "/home/me", []string{"rex"}, []string{rexApp, rexCLI}, nil, []Found{{"rex", "/bin/rex", "path"}}},
		{"rexNonDarwin", "linux", "/home/me", nil, []string{rexApp, rexCLI}, nil, nil},
		{"bundles", "darwin", "/home/me", nil, []string{zed, rider, idea, "/Applications/Cursor Beta.app"}, nil,
			[]Found{{"zed", zed, "app"}, {"rider", rider, "app"}, {"idea", idea, "app"}}},
		{"cliWins", "darwin", "/home/me", []string{"rider"}, []string{rider}, nil, []Found{{"rider", "/bin/rider", "path"}}},
		{"linux", "linux", "/home/me", []string{"zed", "zeditor", "konsole", "wt"}, nil, nil, []Found{{"zed", "/bin/zed", "path"}, {"konsole", "/bin/konsole", "path"}}},
		{"alias", "linux", "/home/me", []string{"zeditor"}, nil, nil, []Found{{"zed", "/bin/zeditor", "path"}}},
		{"windows", "windows", "/home/me", []string{"wt", "gnome-terminal"}, nil, nil, []Found{{"windows-terminal", "/bin/wt", "path"}}},
		{"override", "linux", "/home/me", []string{"zed"}, nil, []Entry{{ID: "zed", Commands: []string{"custom"}}}, []Found{{"zed", "custom", "config"}}},
		{"newestNumericVersion", "darwin", "/home/me", nil,
			[]string{"/Applications/Rider 2025.3.app", "/Applications/Rider 2026.3.app"}, nil,
			[]Found{{"rider", "/Applications/Rider 2026.3.app", "app"}}},
		{"versionTenBeatsTwo", "darwin", "/home/me", nil,
			[]string{"/Applications/Rider 2026.2.app", "/Applications/Rider 2026.10.app"}, nil,
			[]Found{{"rider", "/Applications/Rider 2026.10.app", "app"}}},
		{"versionBeatsUnversioned", "darwin", "/home/me", nil,
			[]string{"/Applications/Rider.app", "/Applications/Rider 2026.10.app"}, nil,
			[]Found{{"rider", "/Applications/Rider 2026.10.app", "app"}}},
		{"globVersionBeatsUnversioned", "darwin", "/home/me", nil,
			[]string{"/Applications/Rider.app", "/Applications/Rider 2026.10.app"}, nil,
			[]Found{{"rider", "/Applications/Rider 2026.10.app", "app"}}},
		{"bracketInHomePath", "darwin", "/Users/test[x]", nil,
			[]string{"/Users/test[x]/Applications/Rider 2026.10.app"}, nil,
			[]Found{{"rider", "/Users/test[x]/Applications/Rider 2026.10.app", "app"}}},
		{"starInHomePath", "darwin", "/Users/test*", nil,
			[]string{"/Users/test-other/Applications/Rider 2026.10.app", "/Users/test*/Applications/Rider 2026.10.app"}, nil,
			[]Found{{"rider", "/Users/test*/Applications/Rider 2026.10.app", "app"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := Env{GOOS: tc.goos, Home: tc.home, LookPath: func(name string) (string, error) {
				if slices.Contains(tc.commands, name) {
					return "/bin/" + name, nil
				}
				return "", os.ErrNotExist
			}}
			if tc.goos == "darwin" {
				env.Exists = func(p string) bool {
					return tc.name != "globVersionBeatsUnversioned" && slices.Contains(tc.apps, p)
				}
				env.Glob = func(pattern string) ([]string, error) {
					matches := make([]string, 0)
					for _, app := range tc.apps {
						if ok, err := path.Match(pattern, app); err != nil {
							return nil, err
						} else if ok {
							matches = append(matches, app)
						}
					}
					return matches, nil
				}
			}
			if got := Detect(env, Catalog(), tc.extra); !slices.Equal(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDetect_BundleGlobEscapesHomePath(t *testing.T) {
	for _, tc := range []struct {
		name, home, decoy string
	}{
		{"brackets", "home[x]", "homex"},
		{"asterisk", "home*", "home-decoy"},
		{"question", "home?", "home-decoy"},
		{"backslash", `home\path`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			home := filepath.Join(root, tc.home)
			want := filepath.Join(home, "Applications", "Rider 2026.10.app")
			if err := os.MkdirAll(want, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.decoy != "" {
				decoy := filepath.Join(root, tc.decoy, "Applications", "Rider 2026.10.app")
				if err := os.MkdirAll(decoy, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			env := Env{
				GOOS: "darwin",
				Home: home,
				LookPath: func(string) (string, error) {
					return "", os.ErrNotExist
				},
				Exists: func(string) bool { return false },
				Glob:   filepath.Glob,
			}
			got := Detect(env, Catalog(), nil)
			if !slices.Contains(got, Found{ID: "rider", Path: want, Via: "app"}) {
				t.Fatalf("got %+v, want Rider at %s", got, want)
			}
		})
	}
}
