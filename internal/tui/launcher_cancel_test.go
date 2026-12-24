package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/launcher"
)

func TestLauncherMenu_CancelInvalidatesCommands(t *testing.T) {
	for _, tc := range []struct {
		name  string
		key   tea.KeyPressMsg
		focus FocusPanel
	}{
		{"same task", sendKey("z"), FocusTasks},
		{"different target", sendKey("z"), FocusReleases},
		{"rescan", tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}, FocusReleases},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubLaunchers{rows: []launcher.Row{zedRow}, proc: openIn("zed", launcher.Detach)}
			m, started := launcherModel(t, svc)
			m, _ = pressOpen(t, m)
			selected, late := m.Update(tc.key)
			closed, closeCmd := selected.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
			m = closed.(Model)
			if closeCmd != nil || m.modal != nil {
				t.Fatalf("cancel: modal=%T pending=%v", m.modal, closeCmd != nil)
			}
			m.setFocus(tc.focus)
			m, current := pressOpen(t, m)
			m, cmd := step(t, m, late)
			if cmd != nil || m.modal != current || m.opRunning {
				t.Fatalf("late %s: dispatched=%v replaced=%v busy=%v", tc.key, cmd != nil, m.modal != current, m.opRunning)
			}
			_, launch := pick(t, m, "z")
			dir := m.tasksPanel.SelectedTask().Dir
			if tc.focus == FocusReleases {
				dir = m.releasesPanel.SelectedRelease().Dir
			}
			if done := launchDone(t, launch); done.Err != nil || len(*started) != 1 || (*started)[0].Dir != dir {
				t.Fatalf("retry: %+v starts=%+v", done, *started)
			}
		})
	}
}
