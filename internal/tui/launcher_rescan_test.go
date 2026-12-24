package tui

import (
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/launcher"
)

type heldRescan struct {
	*stubLaunchers
	entered, release chan struct{}
}

func (s *heldRescan) Rescan() ([]launcher.Row, error) {
	close(s.entered)
	<-s.release
	return s.rescanned, nil
}

func responsiveUpdate(t *testing.T, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	done := make(chan struct{})
	var updated tea.Model
	var cmd tea.Cmd
	go func() {
		updated, cmd = m.Update(msg)
		close(done)
	}()
	select {
	case <-done:
		return updated.(Model), cmd
	case <-time.After(time.Second):
		t.Fatalf("Update blocked on %T (%v)", msg, msg)
		return m, nil
	}
}

func TestLauncherMenu_HeldRescan(t *testing.T) {
	for _, tc := range []struct {
		name   string
		key    tea.KeyPressMsg
		cancel bool
	}{
		{"cancel", sendKey("z"), true},
		{"letter", sendKey("z"), false},
		{"enter", tea.KeyPressMsg{Code: tea.KeyEnter}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &heldRescan{
				entered: make(chan struct{}), release: make(chan struct{}),
				stubLaunchers: &stubLaunchers{
					rows:      []launcher.Row{zedRow},
					rescanned: []launcher.Row{rexRow, zedRow},
				},
			}
			release := sync.OnceFunc(func() { close(svc.release) })
			defer release()
			svc.proc = func(id string, target launcher.Target) (launcher.Proc, error) {
				<-svc.release
				return launcher.Proc{Name: id, Dir: target.Dir, Mode: launcher.Detach}, nil
			}
			m, starts := launcherModel(t, svc)
			m, menu := pressOpen(t, m)
			m, request := responsiveUpdate(t, m, tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
			m, scan := responsiveUpdate(t, m, request())
			result := make(chan tea.Msg, 1)
			go func() { result <- scan() }()
			select {
			case <-svc.entered:
			case <-time.After(time.Second):
				t.Fatal("rescan did not start")
			}

			m, early := responsiveUpdate(t, m, tc.key)
			if early != nil {
				responsiveUpdate(t, m, early())
				t.Fatal("selection dispatched before rescan finished")
			}
			if tc.cancel {
				m, _ = responsiveUpdate(t, m, sendKey("esc"))
			}
			m, _ = responsiveUpdate(t, m, tea.WindowSizeMsg{Width: 110, Height: 30})
			if m.width != 110 || m.height != 30 || (m.modal == nil) != tc.cancel || m.opRunning {
				t.Fatalf("size=%dx%d modal=%T busy=%v", m.width, m.height, m.modal, m.opRunning)
			}
			release()
			select {
			case rows := <-result:
				m, choose := responsiveUpdate(t, m, rows)
				if tc.cancel {
					if choose != nil || m.modal != nil || len(svc.targets) != 0 || len(*starts) != 0 {
						t.Fatalf("late result: modal=%T command=%v starts=%v", m.modal, choose != nil, *starts)
					}
					return
				}
				m, launch := step(t, m, choose)
				if done := launchDone(t, launch); done.Err != nil || menu.Scanning() || len(*starts) != 1 || (*starts)[0].Name != "zed" || (*starts)[0].Dir != m.tasksPanel.SelectedTask().Dir {
					t.Fatalf("completion=%+v starts=%+v", done, *starts)
				}
			case <-time.After(time.Second):
				t.Fatal("rescan did not finish")
			}
		})
	}
}

func TestLauncherMenu_BufferedEnter(t *testing.T) {
	m, starts := launcherModel(t, &stubLaunchers{
		rows: []launcher.Row{zedRow}, rescanned: []launcher.Row{rexRow},
		proc: openIn("zed", launcher.Detach),
	})
	opened, load := m.Update(sendKey("o"))
	typed, early := opened.Update(sendKey("enter"))
	if early != nil {
		t.Fatal("Enter dispatched before load")
	}
	loaded, choose := typed.Update(firstMsg(t, load))
	m, launch := step(t, loaded.(Model), choose)
	m = feed(m, launchDone(t, launch))
	if len(*starts) != 1 || (*starts)[0].Name != "zed" {
		t.Fatalf("initial Enter started %+v", *starts)
	}

	m, menu := pressOpen(t, m)
	m, scan := pick(t, m, "ctrl+r")
	m = feed(m, sendKey("enter"))
	m, choose = step(t, m, scan)
	if choose != nil || m.modal != menu || len(menu.Rows()) != 1 || menu.Rows()[0] != rexRow {
		t.Fatal("Enter for a removed row must not launch its replacement")
	}
}
