package modal

import (
	"gopkg.in/yaml.v3"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/task"
)

func cleanupPreview(selection task.ReleaseCleanupSelection, blockers ...string) task.ReleaseCleanupPreview {
	return task.ReleaseCleanupPreview{
		ReleaseID: "rel-1",
		Selection: selection,
		Tasks:     []string{"TASK-1", "TASK-2"},
		Services: []task.ReleaseCleanupServicePreview{{
			Name:          "api",
			RepoPath:      "/repos/api",
			TaskBranches:  []string{"feature/TASK-1"},
			ReleaseBranch: "release/1.2.3",
			Worktrees:     []string{"/tasks/TASK-1/api", "/releases/rel-1/services/api"},
		}},
		Blockers: blockers,
	}
}

func TestReleaseCleanupChecklist_ExposesRemoteBranchDeletionToggles(t *testing.T) {
	m := NewReleaseCleanupChecklistModal(cleanupPreview(task.DefaultReleaseCleanupSelection()))
	selection := m.Selection()
	if selection.DeleteRemoteTaskBranches || selection.DeleteRemoteReleaseBranches {
		t.Fatalf("branch deletion flags set: %+v", selection)
	}
	if !selection.RemoveTasks || !selection.RemoveRelease {
		t.Fatalf("resource scopes not preselected: %+v", selection)
	}
	view := stripAnsi(m.View())
	for _, text := range []string{"rel-1", "TASK-1", "TASK-2", "api", "/repos/api", "/tasks/TASK-1/api", "feature/TASK-1", "release/1.2.3"} {
		if !strings.Contains(view, text) {
			t.Fatalf("view missing %q: %s", text, view)
		}
	}
	if !strings.Contains(view, "removed") {
		t.Fatalf("local branch deletion explanation missing: %s", view)
	}
	for _, want := range []string{"Delete remote task branches", "Delete remote release branches"} {
		if !strings.Contains(view, want) {
			t.Fatalf("remote deletion toggle missing %q: %s", want, view)
		}
	}
}

func TestReleaseDeletionChecklist_PreservesFixedScopeAndBlockers(t *testing.T) {
	m := NewReleaseCleanupChecklistModal(cleanupPreview(task.ReleaseDeletionSelection(), "api worktree is dirty"))
	for _, key := range []tea.KeyPressMsg{sendKey("j"), sendKey(" "), sendKey("k")} {
		m.Update(key)
	}
	if m.Selection() != task.ReleaseDeletionSelection() {
		t.Fatalf("deletion scope changed: %+v", m.Selection())
	}
	if _, cmd := m.Update(sendSpecialKey(tea.KeyEnter)); cmd != nil {
		t.Fatal("blocked deletion submitted")
	}
	if !strings.Contains(stripAnsi(m.View()), "api worktree is dirty") {
		t.Fatal("deletion blocker missing")
	}
}

func TestReleaseDeletionConfirm_RendersScopeAndFitsTerminal(t *testing.T) {
	preview := cleanupPreview(task.ReleaseDeletionSelection())
	preview.Services[0].Tag = "v1.2.3"
	for _, name := range []string{"origin", "upstream"} {
		if name != "origin" {
			if err := yaml.Unmarshal([]byte(name), &preview.Remote); err != nil {
				t.Fatal(err)
			}
		}
		for _, remote := range []bool{false, true} {
			for _, size := range []struct{ w, h int }{{120, 40}, {60, 24}, {40, 20}} {
				var m Modal = NewReleaseCleanupConfirmModal(preview, 7)
				if remote {
					m = NewReleaseCleanupRemoteConfirmModal(preview, 7)
				}
				m.SetTerminalSize(size.w, size.h)
				view := stripAnsi(m.View())
				assertViewFitsContent(t, m.View(), size.w, size.h)
				for _, want := range []string{"Delete release", name, "tags", "retained", "task branches", "integration/production", "cancel"} {
					if !strings.Contains(strings.ReplaceAll(view, "\n", " "), want) {
						t.Fatalf("%dx%d remote=%v missing %q:\n%s", size.w, size.h, remote, want, view)
					}
				}
				if size.w == 120 && (!strings.Contains(view, "release/1.2.3") || !strings.Contains(view, "v1.2.3")) {
					t.Fatalf("exact deletion refs missing:\n%s", view)
				}
			}
		}
	}
}

func TestReleaseDeletionConfirm_TooSmallCannotConfirm(t *testing.T) {
	for _, m := range []Modal{
		NewReleaseCleanupConfirmModal(cleanupPreview(task.ReleaseDeletionSelection()), 7),
		NewReleaseCleanupRemoteConfirmModal(cleanupPreview(task.ReleaseDeletionSelection()), 7),
	} {
		m.SetTerminalSize(24, 10)
		if _, cmd := m.Update(sendSpecialKey(tea.KeyEnter)); cmd != nil {
			t.Fatal("too-small deletion confirmation submitted")
		}
		if _, cmd := m.Update(sendSpecialKey(tea.KeyEsc)); cmd == nil {
			t.Fatal("too-small deletion confirmation cannot cancel")
		}
	}
}

func TestReleaseCleanupChecklist_LocalBranchFlagsNeverToggle(t *testing.T) {
	m := NewReleaseCleanupChecklistModal(cleanupPreview(task.DefaultReleaseCleanupSelection()))
	initial := m.Selection()
	for range len(m.rows) {
		updated, _ := m.Update(sendKey("j"))
		m = updated.(*ReleaseCleanupChecklistModal)
		updated, _ = m.Update(sendKey(" "))
		m = updated.(*ReleaseCleanupChecklistModal)
		selection := m.Selection()
		if selection.DeleteLocalTaskBranches != initial.DeleteLocalTaskBranches || selection.DeleteLocalReleaseBranches != initial.DeleteLocalReleaseBranches {
			t.Fatalf("toggling changed local branch selection: %+v", selection)
		}
	}
}

func TestReleaseCleanupChecklist_EmptyScopeCannotSubmit(t *testing.T) {
	m := NewReleaseCleanupChecklistModal(cleanupPreview(task.ReleaseCleanupSelection{}))
	if _, cmd := m.Update(sendSpecialKey(tea.KeyEnter)); cmd != nil {
		t.Fatal("empty scope submitted")
	}
	m = NewReleaseCleanupChecklistModal(cleanupPreview(task.DefaultReleaseCleanupSelection()))
	updated, _ := m.Update(sendKey(" "))
	m = updated.(*ReleaseCleanupChecklistModal)
	updated, _ = m.Update(sendKey("j"))
	m = updated.(*ReleaseCleanupChecklistModal)
	updated, _ = m.Update(sendKey(" "))
	m = updated.(*ReleaseCleanupChecklistModal)
	if m.Selection().RemoveTasks || m.Selection().RemoveRelease {
		t.Fatalf("scopes not cleared: %+v", m.Selection())
	}
	if _, cmd := m.Update(sendSpecialKey(tea.KeyEnter)); cmd != nil {
		t.Fatal("fully deselected scope submitted")
	}
}

func TestReleaseCleanupChecklist_BlockedUnchangedSelectionCannotSubmitButChangedCanReplan(t *testing.T) {
	m := NewReleaseCleanupChecklistModal(cleanupPreview(task.DefaultReleaseCleanupSelection(), "api worktree is dirty"))
	if _, cmd := m.Update(sendSpecialKey(tea.KeyEnter)); cmd != nil {
		t.Fatal("blocked unchanged plan submitted")
	}
	if !strings.Contains(stripAnsi(m.View()), "api worktree is dirty") {
		t.Fatal("blocker missing from view")
	}

	m.selectedIndex = 1
	updated, _ := m.Update(sendKey(" "))
	m = updated.(*ReleaseCleanupChecklistModal)
	_, cmd := m.Update(sendSpecialKey(tea.KeyEnter))
	msg, ok := execCmd(cmd).(SubmitReleaseCleanupMsg)
	if !ok || msg.ReleaseID != "rel-1" || msg.Selection.RemoveRelease {
		t.Fatalf("replan submit = %#v", execCmd(cmd))
	}
}

func TestReleaseCleanupModals_CancelAndTwoStageConfirm(t *testing.T) {
	preview := cleanupPreview(task.ReleaseCleanupSelection{RemoveTasks: true, DeleteRemoteTaskBranches: true})
	if err := yaml.Unmarshal([]byte("upstream"), &preview.Remote); err != nil {
		t.Fatal(err)
	}
	confirm := NewReleaseCleanupConfirmModal(preview, 7)
	_, cmd := confirm.Update(sendSpecialKey(tea.KeyEnter))
	msg, ok := execCmd(cmd).(ConfirmReleaseCleanupMsg)
	if !ok || msg.ReleaseID != "rel-1" || msg.Generation != 7 {
		t.Fatalf("normal confirm = %#v", execCmd(cmd))
	}
	if !strings.Contains(stripAnsi(confirm.View()), "Review cleanup") {
		t.Fatal("normal confirmation copy missing")
	}

	remote := NewReleaseCleanupRemoteConfirmModal(preview, 7)
	for _, stage := range []Modal{confirm, remote} {
		for _, width := range []int{120, 40} {
			stage.SetTerminalSize(width, 20)
			v := stripAnsi(stage.Title() + "\n" + stage.View())
			if !strings.Contains(v, "upstream") || strings.Contains(v, "unsupported") || !strings.Contains(v, "feature/TASK-1") || strings.Contains(v, "release/1.2.3") {
				t.Errorf("wrong confirmation scope: %s", v)
			}
		}
	}
	remoteView := stripAnsi(remote.View())
	for _, want := range []string{"Remote branches", "feature/TASK-1", "delete remote branches"} {
		if !strings.Contains(remoteView, want) {
			t.Fatalf("remote view missing %q: %s", want, remoteView)
		}
	}
	_, cmd = remote.Update(sendSpecialKey(tea.KeyEnter))
	if _, ok := execCmd(cmd).(ConfirmRemoteReleaseCleanupMsg); !ok {
		t.Fatalf("remote confirm = %T", execCmd(cmd))
	}
	_, cmd = remote.Update(sendSpecialKey(tea.KeyEsc))
	if _, ok := execCmd(cmd).(CloseModalMsg); !ok {
		t.Fatalf("cancel = %T", execCmd(cmd))
	}
}

func TestReleaseCleanupConfirmView_RendersOnlySelectedGroupsAndRemoteCopy(t *testing.T) {
	selection := task.ReleaseCleanupSelection{
		RemoveTasks:              true,
		DeleteRemoteTaskBranches: true,
		RemoveRelease:            true,
	}
	view := stripAnsi(NewReleaseCleanupConfirmModal(cleanupPreview(selection), 1).View())
	for _, want := range []string{"Task worktrees and task directories", "Remote task branches", "Release worktrees and manifest", "Remote branches"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing selected group %q: %s", want, view)
		}
	}
	for _, unwanted := range []string{"Local task branches", "Local release branches", "selected local resources", "one more confirmation"} {
		if strings.Contains(view, unwanted) {
			t.Fatalf("view contains unselected/misleading text %q: %s", unwanted, view)
		}
	}
}

func TestReleaseCleanupRemoteConfirmView_ListsExactRemoteGroups(t *testing.T) {
	for _, tc := range []struct {
		name      string
		selection task.ReleaseCleanupSelection
		want      []string
		unwanted  string
	}{
		{name: "task", selection: task.ReleaseCleanupSelection{RemoveTasks: true, DeleteRemoteTaskBranches: true}, want: []string{"feature/TASK-1"}, unwanted: "release/1.2.3"},
		{name: "release", selection: task.ReleaseCleanupSelection{RemoveRelease: true, DeleteRemoteReleaseBranches: true}, want: []string{"release/1.2.3"}, unwanted: "feature/TASK-1"},
		{name: "both", selection: task.ReleaseCleanupSelection{RemoveTasks: true, DeleteRemoteTaskBranches: true, RemoveRelease: true, DeleteRemoteReleaseBranches: true}, want: []string{"feature/TASK-1", "release/1.2.3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := stripAnsi(NewReleaseCleanupRemoteConfirmModal(cleanupPreview(tc.selection), 1).View())
			for _, want := range tc.want {
				if !strings.Contains(view, want) {
					t.Fatalf("view missing %q: %s", want, view)
				}
			}
			if tc.unwanted != "" && strings.Contains(view, tc.unwanted) {
				t.Fatalf("view contains %q: %s", tc.unwanted, view)
			}
		})
	}
}

func cleanupOverrideRows() []task.ReleaseCleanupOverride {
	return []task.ReleaseCleanupOverride{
		{TaskID: "ITPR-804", Service: "billing", Into: "hotfix/x", ThenInto: "release/3.5.0", Pending: true},
		{TaskID: "ITPR-805", Service: "ledger", Into: "hotfix/y", Pending: true, Blocker: "primary MR is missing"},
		{TaskID: "ITPR-900", Service: "audit", Into: "hotfix/z"},
	}
}

func TestReleaseCleanup_TaskOverridesListedOnChecklistAndCountedOnConfirms(t *testing.T) {
	selection := task.ReleaseCleanupSelection{RemoveTasks: true, DeleteLocalTaskBranches: true, DeleteRemoteTaskBranches: true}
	preview := cleanupPreview(selection)
	preview.Overrides = cleanupOverrideRows()
	rows := []string{"ITPR-804", "billing", "release/3.5.0", "ITPR-805", "ledger", "primary MR is missing", "ITPR-900", "audit", "hotfix/z"}
	count := stripAnsi(cleanupOverrideSummary(preview.Overrides))
	for _, tc := range []struct {
		name      string
		listsRows bool
		build     func(task.ReleaseCleanupPreview) Modal
	}{
		{"checklist", true, func(p task.ReleaseCleanupPreview) Modal { return NewReleaseCleanupChecklistModal(p) }},
		{"confirm", false, func(p task.ReleaseCleanupPreview) Modal { return NewReleaseCleanupConfirmModal(p, 7) }},
		{"remote confirm", false, func(p task.ReleaseCleanupPreview) Modal { return NewReleaseCleanupRemoteConfirmModal(p, 7) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := stripAnsi(tc.build(preview).View())
			without := stripAnsi(tc.build(cleanupPreview(selection)).View())
			for _, name := range rows {
				if got := strings.Contains(view, name); got != tc.listsRows {
					t.Fatalf("row value %q shown = %v, want %v:\n%s", name, got, tc.listsRows, view)
				}
				if strings.Contains(without, name) {
					t.Fatalf("view without overrides shows %q:\n%s", name, without)
				}
			}
			if got := strings.Contains(view, count); got == tc.listsRows {
				t.Fatalf("counted line shown = %v, want it exactly where the rows are not listed:\n%s", got, view)
			}
			if strings.Contains(without, count) {
				t.Fatalf("view without overrides shows the counted line:\n%s", without)
			}
		})
	}
}

func TestCleanupOverrideCounts_KeptAreThePendingRows(t *testing.T) {
	rows := cleanupOverrideRows()
	for _, tc := range []struct {
		name        string
		overrides   []task.ReleaseCleanupOverride
		kept, total int
	}{
		{"no overrides", nil, 0, 0},
		{"follow-up pending", rows[:1], 1, 1},
		{"delivery not proven", rows[1:2], 1, 1},
		{"delivered", rows[2:], 0, 1},
		{"mixed", rows, 2, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kept, total := cleanupOverrideCounts(tc.overrides)
			if kept != tc.kept || total != tc.total {
				t.Fatalf("counts = %d of %d, want %d of %d", kept, total, tc.kept, tc.total)
			}
			if shown := cleanupOverrideSummary(tc.overrides) != ""; shown != (tc.total > 0) {
				t.Fatalf("counted line shown = %v for %d overrides", shown, tc.total)
			}
		})
	}
}

func TestReleaseCleanupConfirm_TaskOverridesKeepHintAndBorderInsideTerminal(t *testing.T) {
	everyGroup := task.ReleaseCleanupSelection{
		RemoveTasks: true, DeleteLocalTaskBranches: true, DeleteRemoteTaskBranches: true,
		RemoveRelease: true, DeleteLocalReleaseBranches: true, DeleteRemoteReleaseBranches: true,
	}
	confirm := func(p task.ReleaseCleanupPreview) Modal { return NewReleaseCleanupConfirmModal(p, 7) }
	remote := func(p task.ReleaseCleanupPreview) Modal { return NewReleaseCleanupRemoteConfirmModal(p, 7) }
	for _, tc := range []struct {
		name      string
		selection task.ReleaseCleanupSelection
		build     func(task.ReleaseCleanupPreview) Modal
	}{
		{"confirm with local groups", task.DefaultReleaseCleanupSelection(), confirm},
		{"confirm with every group", everyGroup, confirm},
		{"remote confirm with every group", everyGroup, remote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			without := cleanupPreview(tc.selection)
			without.Services = append(without.Services, task.ReleaseCleanupServicePreview{Name: "worker", RepoPath: "/repos/worker", TaskBranches: []string{"feature/TASK-2"}, ReleaseBranch: "release/2.0.0"})
			with := without
			with.Overrides = cleanupOverrideRows()
			overlay := func(p task.ReleaseCleanupPreview, w, h int) []string {
				m := tc.build(p)
				m.SetTerminalSize(w, h)
				return strings.Split(stripAnsi(OverlayView(m.View(), w, h)), "\n")
			}
			lastRow := func(lines []string, marker string) int {
				for i := len(lines) - 1; i >= 0; i-- {
					if strings.Contains(lines[i], marker) {
						return i
					}
				}
				return -1
			}

			lines := overlay(with, 80, 24)
			enter, esc, border := lastRow(lines, "Enter"), lastRow(lines, "Esc"), lastRow(lines, "┗")
			if len(lines) > 24 || enter < 0 || esc < enter || border <= esc {
				t.Fatalf("80x24: %d lines, Enter key on row %d, Esc key on row %d, bottom border on row %d; want all inside 24 rows:\n%s", len(lines), enter+1, esc+1, border+1, strings.Join(lines, "\n"))
			}
			for _, size := range []struct{ w, h int }{{120, 40}, {80, 24}, {40, 16}, {40, 12}} {
				if got, want := len(overlay(with, size.w, size.h)), len(overlay(without, size.w, size.h)); got != want {
					t.Fatalf("%dx%d: %d lines with overrides, %d without; the counted line must not add a row", size.w, size.h, got, want)
				}
			}
		})
	}
}

func TestReleaseCleanupChecklist_TaskOverrideRowsStayReachableWhenSized(t *testing.T) {
	preview := cleanupPreview(task.DefaultReleaseCleanupSelection())
	preview.Overrides = []task.ReleaseCleanupOverride{
		{TaskID: "ITPR-804", Service: "billing", Into: "hotfix/x", ThenInto: "release/3.5.0", Pending: true},
		{TaskID: "ITPR-900", Service: "audit", Into: "hotfix/z"},
	}
	for _, size := range []struct{ w, h int }{{120, 40}, {80, 24}} {
		m := NewReleaseCleanupChecklistModal(preview)
		m.SetTerminalSize(size.w, size.h)
		assertViewFitsContent(t, m.View(), size.w, size.h)
		m.Update(sendKey("G"))
		assertViewFitsContent(t, m.View(), size.w, size.h)
		bottom := strings.Join(strings.Fields(stripAnsi(m.View())), "")
		for _, name := range []string{"ITPR-900", "audit", "hotfix/z"} {
			if !strings.Contains(bottom, name) {
				t.Fatalf("%dx%d: scrolled checklist lacks %q of the last override row:\n%s", size.w, size.h, name, stripAnsi(m.View()))
			}
		}
	}
}

func TestReleaseCleanupChecklist_ViewFitsContentSize(t *testing.T) {
	preview := cleanupPreview(task.DefaultReleaseCleanupSelection(), "api worktree is dirty", "manifest version mismatch across services")
	for _, size := range []struct{ w, h int }{{80, 24}, {40, 12}} {
		m := NewReleaseCleanupChecklistModal(preview)
		m.SetTerminalSize(size.w, size.h)
		assertViewFitsContent(t, m.View(), size.w, size.h)
	}
}

func TestReleaseCleanupChecklist_BlockedFooterKeepsSelectionControlsAndIndentedRows(t *testing.T) {
	m := NewReleaseCleanupChecklistModal(cleanupPreview(task.DefaultReleaseCleanupSelection(), "blocked"))
	m.SetTerminalSize(40, 20)
	view := stripAnsi(m.View())
	for _, want := range []string{hint("[j/k] navigate"), hint("[Space] toggle"), "Change selection to replan", "\n      task directories", "\n      manifest"} {
		if !strings.Contains(view, want) {
			t.Fatalf("narrow blocked view missing %q:\n%s", want, view)
		}
	}
}

func TestReleaseCleanupChecklist_TooSmallBlocksConfirmation(t *testing.T) {
	m := NewReleaseCleanupChecklistModal(cleanupPreview(task.DefaultReleaseCleanupSelection()))
	m.SetTerminalSize(30, 8)
	assertViewFitsContent(t, m.View(), 30, 8)
	if _, cmd := m.Update(sendSpecialKey(tea.KeyEnter)); cmd != nil {
		t.Fatal("enter submitted from too-small checklist")
	}
	if _, cmd := m.Update(sendSpecialKey(tea.KeyEsc)); cmd == nil {
		t.Fatal("esc must close too-small checklist")
	}
}

func TestReleaseCleanupChecklist_ScrollKeepsContentBoundedAndSelectionVisible(t *testing.T) {
	preview := cleanupPreview(task.DefaultReleaseCleanupSelection(), "b1", "b2", "b3", "b4", "b5", "b6")
	m := NewReleaseCleanupChecklistModal(preview)
	m.SetTerminalSize(40, 20)

	updated, _ := m.Update(sendKey("G"))
	m = updated.(*ReleaseCleanupChecklistModal)
	view := stripAnsi(m.View())
	assertViewFitsContent(t, m.View(), 40, 20)
	if !strings.Contains(view, "b6") {
		t.Fatalf("bottom scroll missing last blocker:\n%s", view)
	}

	updated, _ = m.Update(sendKey("j"))
	m = updated.(*ReleaseCleanupChecklistModal)
	view = stripAnsi(m.View())
	if !strings.Contains(view, "Remove release worktrees") {
		t.Fatalf("selected row scrolled out of view:\n%s", view)
	}
}
