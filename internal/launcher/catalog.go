// Package launcher describes menu entries and plans launches without performing I/O.
package launcher

type Kind string

const (
	KindIDE      Kind = "ide"
	KindTerminal Kind = "terminal"
	KindTool     Kind = "tool"
	KindRex      Kind = "rex"
)

type Mode string

const (
	Detach     Mode = "detach"
	Foreground Mode = "foreground"
)

type Target struct {
	Dir, TaskID, Workspace, Solution string
	IsRelease                        bool
}

type Found struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Via  string `json:"via"`
}

type Proc struct {
	Name string
	Args []string
	Dir  string
	Mode Mode
}

type Entry struct {
	ID, Name          string
	Kind              Kind
	Commands, MacApps []string
	Open              func(Target, Found) Proc
}

// Catalog returns fresh entries in menu order. Rex uses the TUI session flow.
func Catalog() []Entry {
	return []Entry{
		{"vscode", "VS Code", KindIDE, []string{"code"}, []string{"Visual Studio Code.app"}, openWorkspace},
		{"vscode-insiders", "VS Code Insiders", KindIDE, []string{"code-insiders"}, []string{"Visual Studio Code - Insiders.app"}, openWorkspace},
		{"vscodium", "VSCodium", KindIDE, []string{"codium"}, []string{"VSCodium.app"}, openWorkspace},
		{"cursor", "Cursor", KindIDE, []string{"cursor"}, []string{"Cursor.app"}, openWorkspace},
		{"windsurf", "Windsurf", KindIDE, []string{"windsurf"}, []string{"Windsurf.app"}, openWorkspace},
		{"zed", "Zed", KindIDE, []string{"zed", "zeditor"}, []string{"Zed.app"}, directory("-n")},
		{"sublime", "Sublime Text", KindIDE, []string{"subl"}, []string{"Sublime Text.app"}, directory("--new-window")},
		{"rider", "Rider", KindIDE, []string{"rider"}, []string{"Rider.app"}, openSolution},
		{"goland", "GoLand", KindIDE, []string{"goland"}, []string{"GoLand.app"}, directory()},
		{"idea", "IntelliJ IDEA", KindIDE, []string{"idea"}, []string{"IntelliJ IDEA.app"}, directory()},
		{"webstorm", "WebStorm", KindIDE, []string{"webstorm"}, []string{"WebStorm.app"}, directory()},
		{"pycharm", "PyCharm", KindIDE, []string{"pycharm"}, []string{"PyCharm.app"}, directory()},
		{"ghostty", "Ghostty", KindTerminal, []string{"ghostty"}, []string{"Ghostty.app"}, workingDirectory},
		{"iterm", "iTerm2", KindTerminal, nil, []string{"iTerm.app"}, openTerminal},
		{"wezterm", "WezTerm", KindTerminal, []string{"wezterm"}, []string{"WezTerm.app"}, directory("start", "--cwd")},
		{"kitty", "kitty", KindTerminal, []string{"kitty"}, []string{"kitty.app"}, directory("--directory")},
		{"alacritty", "Alacritty", KindTerminal, []string{"alacritty"}, []string{"Alacritty.app"}, directory("--working-directory")},
		{"warp", "Warp", KindTerminal, nil, []string{"Warp.app"}, openWarp},
		{"terminal", "Terminal", KindTerminal, nil, []string{"Terminal.app"}, openTerminal},
		{"windows-terminal", "Windows Terminal", KindTerminal, []string{"wt"}, nil, directory("-d")},
		{"gnome-terminal", "GNOME Terminal", KindTerminal, []string{"gnome-terminal"}, nil, workingDirectory},
		{"konsole", "Konsole", KindTerminal, []string{"konsole"}, nil, directory("--workdir")},
		{"rex", "Rex", KindRex, []string{"rex"}, []string{"Rex.app"}, nil},
	}
}
