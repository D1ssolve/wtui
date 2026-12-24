package modal

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/D1ssolve/wtui/internal/launcher"
	"github.com/D1ssolve/wtui/internal/tui/theme"
)

var launcherTestTarget = LauncherTarget{TaskID: "IN-1", Dir: "/tasks/IN-1"}

func launcherTestRows() []launcher.Row {
	return []launcher.Row{
		{ID: "zed", Name: "Zed", Kind: launcher.KindIDE, Key: "z"},
		{ID: "wezterm", Name: "WezTerm", Kind: launcher.KindTerminal, Key: "e"},
		{ID: "archiver", Name: "Archiver", Kind: launcher.KindTool, Key: "7"},
		{ID: "extra", Name: "Extra", Kind: launcher.KindTool},
	}
}

func loadedLauncherMenu(rows []launcher.Row) *LauncherMenu {
	m := NewLauncherMenu(launcherTestTarget)
	m.SetRows(rows)
	return m
}

func launcherMenuView(m *LauncherMenu) string {
	return stripAnsi(m.View())
}

func TestLauncherMenu_Keys(t *testing.T) {
	rows := launcherTestRows()
	launch := func(i int) tea.Msg { return LaunchMsg{Launcher: rows[i], Target: launcherTestTarget} }
	up, down, enter := sendSpecialKey(tea.KeyUp), sendSpecialKey(tea.KeyDown), sendSpecialKey(tea.KeyEnter)
	for _, tc := range []struct {
		name string
		keys []tea.KeyPressMsg
		want tea.Msg
	}{
		{"letter", []tea.KeyPressMsg{sendKey("z")}, launch(0)},
		{"letter inside the name", []tea.KeyPressMsg{sendKey("e")}, launch(1)},
		{"digit", []tea.KeyPressMsg{sendKey("7")}, launch(2)},
		{"enter opens the first row", []tea.KeyPressMsg{enter}, launch(0)},
		{"down selects the next row", []tea.KeyPressMsg{down, enter}, launch(1)},
		{"arrows reach the row without a key", []tea.KeyPressMsg{down, down, down, enter}, launch(3)},
		{"down stops at the last row", []tea.KeyPressMsg{down, down, down, down, down, enter}, launch(3)},
		{"up stops at the first row", []tea.KeyPressMsg{up, enter}, launch(0)},
		{"up returns", []tea.KeyPressMsg{down, down, up, enter}, launch(1)},
		{"uppercase is not a key", []tea.KeyPressMsg{sendKey("Z")}, nil},
		{"unlisted letter", []tea.KeyPressMsg{sendKey("q")}, nil},
		{"esc closes", []tea.KeyPressMsg{sendSpecialKey(tea.KeyEsc)}, nil},
		{"ctrl+r rescans", []tea.KeyPressMsg{{Code: 'r', Mod: tea.ModCtrl}}, RescanLaunchersMsg{}},
		{"ctrl+c quits", []tea.KeyPressMsg{{Code: 'c', Mod: tea.ModCtrl}}, tea.QuitMsg{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := loadedLauncherMenu(rows)
			switch want := tc.want.(type) {
			case LaunchMsg:
				want.Menu = m
				tc.want = want
			case RescanLaunchersMsg:
				tc.want = RescanLaunchersMsg{Menu: m}
			}
			var cmd tea.Cmd
			for _, key := range tc.keys {
				var next Modal
				next, cmd = m.Update(key)
				if (next == nil) != (key.Code == tea.KeyEsc) {
					t.Fatalf("key=%v next=%T", key, next)
				}
			}
			if got := execCmd(cmd); got != tc.want {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestLauncherMenu_TruncatedKey(t *testing.T) {
	m := loadedLauncherMenu([]launcher.Row{{Name: "Development Environment for the Production Support Queue", Key: "q"}})
	for _, size := range [][2]int{{80, 24}, {50, 10}} {
		m.SetTerminalSize(size[0], size[1])
		view := launcherMenuView(m)
		if !strings.Contains(strings.ToLower(view), "[q]") || !strings.Contains(view, "Development") {
			t.Errorf("%dx%d:\n%s", size[0], size[1], view)
		}
	}
}

func TestLauncherMenu_RowLabels(t *testing.T) {
	view := launcherMenuView(loadedLauncherMenu(launcherTestRows()))
	lines := strings.Split(view, "\n")
	for _, tc := range []struct{ label, absent string }{
		{"[Z]ed", ""},
		{"W[e]zTerm", ""},
		{"[7] Archiver", ""},
		{"Extra", "[E]xtra"},
	} {
		found := false
		for _, line := range lines {
			found = found || strings.HasSuffix(strings.TrimRight(line, " "), " "+tc.label)
		}
		if !found {
			t.Errorf("no row line ends with %q:\n%s", tc.label, view)
		}
		if tc.absent != "" && strings.Contains(view, tc.absent) {
			t.Errorf("row without a key rendered %q:\n%s", tc.absent, view)
		}
	}
}

func TestLauncherMenu_TitleNamesTheTarget(t *testing.T) {
	for _, tc := range []struct {
		target LauncherTarget
		want   string
	}{
		{LauncherTarget{TaskID: "IN-1", Dir: "/tasks/IN-1"}, "IN-1"},
		{LauncherTarget{ReleaseID: "rel-7", Dir: "/releases/rel-7"}, "rel-7"},
	} {
		m := NewLauncherMenu(tc.target)
		if first, _, _ := strings.Cut(launcherMenuView(m), "\n"); !strings.Contains(first, tc.want) {
			t.Errorf("title %q does not name %q", first, tc.want)
		}
	}
}

func TestLauncherMenu_ScanningState(t *testing.T) {
	m := NewLauncherMenu(launcherTestTarget)
	if view := launcherMenuView(m); m.Scanning() || strings.Contains(view, launcherScanningLine) || strings.Contains(view, launcherEmptyTitle) {
		t.Fatalf("a menu waiting for its rows must not claim a scan or an empty list:\n%s", view)
	}
	for _, key := range []tea.KeyPressMsg{sendKey("z"), sendSpecialKey(tea.KeyEnter), sendSpecialKey(tea.KeyDown), {Code: 'r', Mod: tea.ModCtrl}} {
		if _, cmd := m.Update(key); cmd != nil {
			t.Fatalf("%q acted before the first rows arrived: %#v", key.String(), cmd())
		}
	}

	m.ShowScanning()
	if view := launcherMenuView(m); !m.Scanning() || !strings.Contains(view, launcherScanningLine) || strings.Contains(view, launcherEmptyTitle) {
		t.Fatalf("a slow first load must show that it is scanning:\n%s", view)
	}

	if got := execCmd(m.SetRows(launcherTestRows())); got != (LaunchMsg{Menu: m, Launcher: launcherTestRows()[0], Target: launcherTestTarget}) {
		t.Fatalf("buffered launch = %#v", got)
	}
	if view := launcherMenuView(m); m.Scanning() || strings.Contains(view, launcherScanningLine) || !strings.Contains(view, "[Z]ed") {
		t.Fatalf("loaded rows must replace the scanning line:\n%s", view)
	}
	if m.ShowScanning(); m.Scanning() {
		t.Fatal("a late notice must not claim a scan after the rows arrived")
	}

	rescan := tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}
	if _, cmd := m.Update(rescan); cmd != nil || m.Scanning() {
		t.Fatal("rescan overtook the buffered choice")
	}
	m = loadedLauncherMenu(launcherTestRows())
	if _, cmd := m.Update(rescan); execCmd(cmd) != (RescanLaunchersMsg{Menu: m}) || !m.Scanning() {
		t.Fatal("ctrl+r must start a rescan")
	}
	if _, cmd := m.Update(rescan); cmd != nil {
		t.Fatal("ctrl+r during a rescan must not start another one")
	}
	if view := launcherMenuView(m); !strings.Contains(view, "[Z]ed") {
		t.Fatalf("rows must stay visible during a rescan:\n%s", view)
	}
	m.ShowScanning()
	if !m.Scanning() {
		t.Fatal("late load notice cleared a running rescan")
	}
	if _, cmd := m.Update(sendKey("z")); cmd != nil {
		t.Fatal("selection dispatched before rescan finished")
	}
	if cmd := m.SetRows(launcherTestRows()); execCmd(cmd) != (LaunchMsg{Menu: m, Launcher: launcherTestRows()[0], Target: launcherTestTarget}) {
		t.Fatal("a listed row must stay usable during a rescan")
	}
	if _, cmd := m.Update(sendSpecialKey(tea.KeyEnter)); cmd != nil {
		t.Fatal("second launch after rescan")
	}
}

func TestLauncherMenu_SetRows_KeepsSelectedLauncher(t *testing.T) {
	rows := launcherTestRows()
	added := launcher.Row{ID: "kitty", Name: "kitty", Kind: launcher.KindTerminal, Key: "k"}
	for _, tc := range []struct {
		name string
		next []launcher.Row
		want launcher.Row
	}{
		{"moved down by a new row", append([]launcher.Row{added}, rows...), rows[1]},
		{"removed", []launcher.Row{rows[0], rows[2]}, rows[0]},
		{"nothing left", []launcher.Row{}, launcher.Row{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := loadedLauncherMenu(rows)
			m.Update(sendSpecialKey(tea.KeyDown))
			m.SetRows(tc.next)
			_, cmd := m.Update(sendSpecialKey(tea.KeyEnter))
			var want tea.Msg
			if tc.want.ID != "" {
				want = LaunchMsg{Menu: m, Launcher: tc.want, Target: launcherTestTarget}
			}
			if got := execCmd(cmd); got != want {
				t.Fatalf("got %#v, want %#v", got, want)
			}
		})
	}
}

func TestLauncherMenu_EmptyState(t *testing.T) {
	for _, token := range []string{"Ctrl+R", "open.tools"} {
		if !strings.Contains(launcherEmptyHelp, token) {
			t.Fatalf("the empty state must name %s", token)
		}
	}
	for _, size := range [][2]int{{80, 24}, {50, 10}} {
		m := loadedLauncherMenu([]launcher.Row{})
		m.SetTerminalSize(size[0], size[1])
		view := strings.Join(strings.Fields(launcherMenuView(m)), " ")
		for _, want := range []string{launcherEmptyTitle, launcherEmptyHelp} {
			if !strings.Contains(view, want) {
				t.Errorf("%dx%d: empty menu is missing %q:\n%s", size[0], size[1], want, launcherMenuView(m))
			}
		}
		if strings.Contains(view, launcherScanningLine) {
			t.Errorf("%dx%d: a finished scan still shows the scanning line", size[0], size[1])
		}
		for _, key := range []tea.KeyPressMsg{sendSpecialKey(tea.KeyEnter), sendSpecialKey(tea.KeyDown), sendSpecialKey(tea.KeyUp), sendKey("z")} {
			if _, cmd := m.Update(key); cmd != nil {
				t.Fatalf("%q acted on an empty menu", key.String())
			}
		}
	}
}

func TestLauncherMenu_FitsTheOverlayAndKeepsHintsVisible(t *testing.T) {
	var rows []launcher.Row
	for i := range 40 {
		row := launcher.Row{ID: fmt.Sprintf("tool-%d", i), Name: fmt.Sprintf("Tool %02d with a name far longer than the menu is wide", i)}
		if i < len(launcher.KeyAlphabet) {
			row.Key = launcher.KeyAlphabet[i : i+1]
		}
		rows = append(rows, row)
	}
	first, last := launcher.Label(rows[0].Name, rows[0].Key)[:11], "Tool 39"
	for _, size := range [][2]int{{80, 24}, {50, 10}, {160, 50}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m := loadedLauncherMenu(rows)
			m.SetTerminalSize(size[0], size[1])
			width, height := overlayContentSize(size[0], size[1])
			check := func(when, visible, hidden string) {
				t.Helper()
				view := launcherMenuView(m)
				lines := strings.Split(view, "\n")
				if len(lines) > height {
					t.Fatalf("%s: %d lines exceed the overlay height %d:\n%s", when, len(lines), height, view)
				}
				for i, line := range lines {
					if lipgloss.Width(line) > width {
						t.Fatalf("%s: line %d exceeds the overlay width %d: %q", when, i, width, line)
					}
				}
				if frame := OverlayView(m.View(), size[0], size[1]); lipgloss.Height(frame) > size[1] || lipgloss.Width(frame) > size[0] {
					t.Fatalf("%s: overlay is %dx%d on a %dx%d terminal", when, lipgloss.Width(frame), lipgloss.Height(frame), size[0], size[1])
				}
				for _, hint := range launcherHints {
					if !strings.Contains(view, stripAnsi(theme.HintLine(hint))) {
						t.Fatalf("%s: hint %q is not visible:\n%s", when, hint, view)
					}
				}
				if !strings.Contains(view, visible) || strings.Contains(view, hidden) {
					t.Fatalf("%s: want %q visible and %q scrolled away:\n%s", when, visible, hidden, view)
				}
			}
			check("top", first, last)
			for range rows {
				m.Update(sendSpecialKey(tea.KeyDown))
			}
			check("bottom", last, first)
			for range rows {
				m.Update(sendSpecialKey(tea.KeyUp))
			}
			check("back at the top", first, last)
		})
	}
}

func TestLauncherMenu_HintsWrapWithoutOrphan(t *testing.T) {
	width, _ := overlayContentSize(80, 24)
	lines := wrapHints(width, launcherHints)
	if len(lines) != 2 {
		t.Fatalf("hints take %d lines at width %d: %q", len(lines), width, lines)
	}
	for i, line := range lines {
		count := 0
		for _, hint := range launcherHints {
			if strings.Contains(stripAnsi(line), stripAnsi(theme.HintLine(hint))) {
				count++
			}
		}
		if lipgloss.Width(line) > width || count < 2 {
			t.Errorf("line %d holds %d hints in %d columns: %q", i, count, lipgloss.Width(line), stripAnsi(line))
		}
	}
}
