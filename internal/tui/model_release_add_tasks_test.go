package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
)

func addTasksModel(t *testing.T, mgr *mockManager, release domain.Release) Model {
	t.Helper()
	m := sendWindowSize(newTestModel(t, mgr), 120, 40)
	m.tasks = []domain.Task{{ID: "APP-1", Phase: "feature"}, {ID: "APP-2", Phase: "feature"}, {ID: "APP-3", Phase: "feature", ParentID: "APP-2"}}
	m.setFocus(FocusReleases)
	m.releasesPanel.SetReleases([]domain.Release{release})
	return m
}

func runModalKey(t *testing.T, m Model, key tea.Msg) (Model, tea.Msg) {
	t.Helper()
	updated, cmd := m.Update(key)
	m = updated.(Model)
	if cmd == nil {
		return m, nil
	}
	return m, cmd()
}

func TestAddReleaseTasks_SelectPlanConfirm_ExecutesReviewedPlan(t *testing.T) {
	prepared := time.Now()
	plan := task.ReleaseTaskAddPlan{ReleaseID: "rel-1", TaskIDs: []string{"APP-2"}, Services: []task.ReleaseTaskAddService{{
		ServiceName: "api", ReleaseBranch: "release/1.0.0", ReleaseTipSHA: "aaaa1111",
		Branches: []task.ReleaseTaskAddBranch{{TaskID: "APP-2", Branch: "feature/APP-2", HeadSHA: "bbbb2222"}},
	}}}
	mgr := &mockManager{planTaskAddResult: plan}
	m := addTasksModel(t, mgr, domain.Release{ID: "rel-1", Status: domain.ReleaseStatusPrepared, PreparedAt: &prepared, TaskIDs: []string{"APP-1"}})

	updated, _ := m.Update(sendKey("A"))
	m = updated.(Model)
	if _, ok := m.modal.(*modal.AddReleaseTasksDialog); !ok {
		t.Fatalf("A opened %T, want AddReleaseTasksDialog", m.modal)
	}
	m, _ = runModalKey(t, m, sendKey(" "))
	m, submit := runModalKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, ok := submit.(modal.SubmitAddReleaseTasksMsg); !ok {
		t.Fatalf("enter emitted %T, want SubmitAddReleaseTasksMsg", submit)
	}
	updated, cmd := m.Update(submit)
	m = updated.(Model)
	ready := findMsgInBatch(t, cmd)
	if !slices.Equal(mgr.planTaskAddTaskIDs, []string{"APP-2"}) {
		t.Fatalf("planned tasks = %v, want only APP-2 (APP-1 is in the release, APP-3 is a child)", mgr.planTaskAddTaskIDs)
	}
	updated, _ = m.Update(ready)
	m = updated.(Model)
	if dlg, ok := m.modal.(*modal.AddReleaseTasksDialog); !ok || dlg.Plan() == nil {
		t.Fatalf("plan result left modal %T without a plan", m.modal)
	}

	m, confirm := runModalKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, ok := confirm.(modal.ConfirmAddReleaseTasksMsg); !ok {
		t.Fatalf("enter on a ready plan emitted %T, want ConfirmAddReleaseTasksMsg", confirm)
	}
	updated, cmd = m.Update(confirm)
	m = updated.(Model)
	if m.modal != nil || !m.opRunning {
		t.Fatalf("after confirm modal=%T opRunning=%v, want closed modal and running op", m.modal, m.opRunning)
	}
	if done, ok := findMsgInBatch(t, cmd).(ReleaseActionDoneMsg); !ok || done.Err != nil {
		t.Fatalf("add tasks finished with %+v", done)
	}
	if len(mgr.addReleaseTasksPlans) != 1 || !slices.Equal(mgr.addReleaseTasksPlans[0].TaskIDs, []string{"APP-2"}) || mgr.addReleaseTasksPlans[0].Services[0].ReleaseTipSHA != "aaaa1111" {
		t.Fatalf("AddReleaseTasks plans = %+v, want the reviewed plan once", mgr.addReleaseTasksPlans)
	}
}

func TestAddReleaseTasks_BlockedPlanCannotBeConfirmed(t *testing.T) {
	prepared := time.Now()
	mgr := &mockManager{planTaskAddResult: task.ReleaseTaskAddPlan{ReleaseID: "rel-1", TaskIDs: []string{"APP-2"}, Blockers: []string{"api/APP-2: conflict"}, Services: []task.ReleaseTaskAddService{{ServiceName: "api"}}}}
	m := addTasksModel(t, mgr, domain.Release{ID: "rel-1", Status: domain.ReleaseStatusPrepared, PreparedAt: &prepared})
	updated, _ := m.Update(sendKey("A"))
	m = updated.(Model)
	m, _ = runModalKey(t, m, sendKey(" "))
	m, submit := runModalKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	updated, cmd := m.Update(submit)
	m = updated.(Model)
	updated, _ = m.Update(findMsgInBatch(t, cmd))
	m = updated.(Model)

	if _, confirm := runModalKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter}); confirm != nil {
		t.Fatalf("enter on a blocked plan emitted %T", confirm)
	}
	if len(mgr.addReleaseTasksPlans) != 0 {
		t.Fatal("blocked plan reached AddReleaseTasks")
	}
}

func planFirstAddableTask(t *testing.T, m Model) Model {
	t.Helper()
	updated, _ := m.Update(sendKey("A"))
	m, _ = runModalKey(t, updated.(Model), sendKey(" "))
	m, submit := runModalKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	updated, cmd := m.Update(submit)
	updated, _ = updated.(Model).Update(findMsgInBatch(t, cmd))
	return updated.(Model)
}

func TestAddReleaseTasks_PlanListsServicesSkippedByTaskOverride(t *testing.T) {
	prepared := time.Now()
	skip := task.ReleaseOverrideSkip{TaskID: "APP-1", Service: "billing", Into: "hotfix/x", ThenInto: "release/3.5.0"}
	for _, tc := range []struct {
		name    string
		skipped []task.ReleaseOverrideSkip
	}{
		{"task override delivers one service", []task.ReleaseOverrideSkip{skip}},
		{"no task overrides", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr := &mockManager{planTaskAddResult: task.ReleaseTaskAddPlan{ReleaseID: "rel-1", TaskIDs: []string{"APP-1"}, Skipped: tc.skipped, Services: []task.ReleaseTaskAddService{{
				ServiceName: "api", ReleaseBranch: "release/1.0.0", ReleaseTipSHA: "aaaa1111",
				Branches: []task.ReleaseTaskAddBranch{{TaskID: "APP-1", Branch: "feature/APP-1", HeadSHA: "bbbb2222"}},
			}}}}
			m := planFirstAddableTask(t, addTasksModel(t, mgr, domain.Release{ID: "rel-1", Status: domain.ReleaseStatusPrepared, PreparedAt: &prepared}))

			dlg, ok := m.modal.(*modal.AddReleaseTasksDialog)
			if !ok || dlg.Plan() == nil || !dlg.Plan().Ready() {
				t.Fatalf("modal = %T, want the add dialog with a plan that can be confirmed", m.modal)
			}
			view := strings.Join(strings.Fields(stripANSIForModel(dlg.View())), "")
			for _, name := range []string{skip.Service, skip.Into, skip.ThenInto} {
				if got := strings.Contains(view, name); got != (tc.skipped != nil) {
					t.Fatalf("plan shows %q = %v, want %v:\n%s", name, got, tc.skipped != nil, stripANSIForModel(dlg.View()))
				}
			}
		})
	}
}

func TestAddReleaseTasks_AllOverridden_ReportsSkippedServicesWithOneNextStep(t *testing.T) {
	prepared := time.Now()
	skipped := []task.ReleaseOverrideSkip{
		{TaskID: "APP-1", Service: "billing", Into: "hotfix/x", ThenInto: "release/3.5.0"},
		{TaskID: "APP-1", Service: "ledger", Into: "hotfix/y"},
	}
	planErr := fmt.Errorf("%w: APP-1 %s; APP-1 %s; nothing is left to add to release rel-1", task.ErrReleaseTasksAllOverridden, skipped[0], skipped[1])
	mgr := &mockManager{planTaskAddResult: task.ReleaseTaskAddPlan{ReleaseID: "rel-1", TaskIDs: []string{"APP-1"}, Skipped: skipped}, planTaskAddErr: planErr}
	m := planFirstAddableTask(t, addTasksModel(t, mgr, domain.Release{ID: "rel-1", Status: domain.ReleaseStatusPrepared, PreparedAt: &prepared}))

	if m.modal != nil || m.opRunning || len(mgr.addReleaseTasksPlans) != 0 {
		t.Fatalf("modal=%T opRunning=%v executed=%d, want a closed dialog and nothing added", m.modal, m.opRunning, len(mgr.addReleaseTasksPlans))
	}
	output := m.outputPanel.RecentText(10)
	if !strings.Contains(output, task.ErrReleaseTasksAllOverridden.Error()) {
		t.Fatalf("output lacks the cause:\n%s", output)
	}
	for _, skip := range skipped {
		for _, name := range []string{skip.TaskID, skip.Service, skip.Into, skip.ThenInto} {
			if !strings.Contains(output, name) {
				t.Fatalf("output lacks %q of skipped service %s:\n%s", name, skip.Service, output)
			}
		}
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, skipped[0].Service) && strings.Contains(line, skipped[1].Service) {
			t.Fatalf("skipped services share a line the viewport clips:\n%s", output)
		}
	}
	_, next := m.failureNext(planErr)
	if next == m.diagnosisAction() || strings.Count(output, next) != 1 {
		t.Fatalf("output must give this failure's own next step %q once:\n%s", next, output)
	}
}

func TestAddReleaseTasks_UnpreparedReleaseOpensNothing(t *testing.T) {
	m := addTasksModel(t, &mockManager{}, domain.Release{ID: "rel-1", Status: domain.ReleaseStatusDraft})
	updated, _ := m.Update(sendKey("A"))
	if updated.(Model).modal != nil {
		t.Fatalf("A on an unprepared release opened %T", updated.(Model).modal)
	}
}
