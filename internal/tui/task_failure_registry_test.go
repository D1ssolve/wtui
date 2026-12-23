package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
)

// Gate probe TestGateOverlap: background failures delivered while B's push runs.
func TestFailureRequest_BackgroundFailuresStayOutOfARunningOperation(t *testing.T) {
	for _, tt := range []struct {
		name, leaked string
		late         func(Model, task.Manager) tea.Msg
	}{
		{"another task's service load", "A-ONLY", func(m Model, _ task.Manager) tea.Msg {
			return LoadFailedMsg{TaskID: "A", Op: loadServicesOp("A"), Generation: m.taskWorkflowGeneration, Err: errors.New("A-ONLY")}
		}},
		{"unscoped task list load", "GLOBAL-ONLY", func(m Model, mgr task.Manager) tea.Msg {
			return loadTasksCmd(mgr, m.operationGeneration)()
		}},
		{"the same task's workflow load", "WORKFLOW-ONLY", func(m Model, _ task.Manager) tea.Msg {
			return TaskWorkflowLoadedMsg{TaskID: "B", Generation: m.taskWorkflowGeneration, Err: errors.New("WORKFLOW-ONLY")}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mgr := streamManager{mockManager: &mockManager{listTasksErr: errors.New("GLOBAL-ONLY")}, pushErr: errors.New("B-ONLY")}
			assistant := &stepsAssistant{}
			m := taskFailureModelWith(t, mgr, assistant, "A", "B")
			m.tasksPanel.SelectTask("B")
			m = feed(m, panels.PushTaskMsg{TaskID: "B"})
			updated, cmd := m.Update(modal.SubmitPushMsg{TaskID: "B"})
			m = updated.(Model)
			status, ok := cmd().(tea.BatchMsg)[0]().(OutputLineMsg)
			if !ok {
				t.Fatal("the push did not stream its status first")
			}
			updated, next := m.Update(status)
			m = updated.(Model)
			if !m.opRunning {
				t.Fatal("the push must still be running")
			}
			m = feed(m, tt.late(m, mgr))
			m = feed(m, next())
			explainSelected(t, m)
			got := assistant.got
			if got.Operation != "Push task B" || got.Error != "B-ONLY" || !strings.Contains(got.Output, "B: pushing") || strings.Contains(got.Output, tt.leaked) {
				t.Fatalf("request = %+v, want only the push's own output", got)
			}
			if tt.leaked == "A-ONLY" {
				m.tasksPanel.SelectTask("A")
				if _, a := m.failureRequest(); !strings.Contains(a.Output, "A-ONLY") || strings.Contains(a.Output, "B: pushing") {
					t.Fatalf("A output = %q, want only its own lines", a.Output)
				}
			}
		})
	}
}

// Gate probe TestGatePaths: task actions whose results used to lose the task.
func TestFailureRequest_TaskActionsRecordTheirOwnFailures(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, tt := range []struct {
		name    string
		start   tea.Msg
		op, err string
	}{
		{"pipeline status", modal.ForgePipelineStatusMsg{TaskID: "A", ServiceName: "api"}, "Forge pipeline_status for api", "new forge"},
		{"list issues", modal.ForgeListIssuesMsg{TaskID: "A", ServiceName: "api"}, "Forge list_issues for api", "new forge"},
		{"hotfix conversion", modal.SubmitConvertHotfixMsg{SourceTaskID: "A", TargetTaskID: "B"}, "Convert hotfix A to feature task B", "new convert"},
		{"open task issue", panels.OpenTaskIssueMsg{TaskID: "A", Issue: &domain.Issue{URL: "https://example.invalid"}}, "Open issue of A", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mgr := &cmdManager{forgeErr: errors.New("new forge")}
			mgr.convertErr = errors.New("new convert")
			m := oldSyncFailure(t, mgr)
			m.servicesPanel.SetServices("A", []domain.Service{{Name: "api", Branch: "feature/A"}})
			m = runOp(t, m, tt.start)
			m.tasksPanel.SelectTask("A")
			if _, r := m.failureRequest(); r.Operation != tt.op || r.Error == "old" || !strings.Contains(r.Error, tt.err) {
				t.Fatalf("request = %+v, want the %q failure", r, tt.op)
			}
		})
	}
}

// Gate probe TestGateMisleadingMerge: only merging the failed service recovers it.
func TestFailureRequest_MergeRecoveryNeedsTheFailedServiceMerged(t *testing.T) {
	for _, tt := range []struct {
		name      string
		service   string
		retry     task.TaskMergeResult
		recovered bool
	}{
		{"blocked retry", "api", task.TaskMergeResult{TaskID: "A", Skipped: []string{"api"}, Steps: []string{"api: blocked"}}, false},
		{"another service merged", "web", task.TaskMergeResult{TaskID: "A", Merged: []string{"web"}, Steps: []string{"web: merged"}}, false},
		{"the failed service merged", "api", task.TaskMergeResult{TaskID: "A", Merged: []string{"api"}, Steps: []string{"api: merged"}}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mgr := &cmdManager{mergeTaskResult: tt.retry}
			m := taskFailureModelWith(t, mgr, nil, "A")
			m = feed(m, TaskMergeDoneMsg{Generation: m.operationGeneration, Result: task.TaskMergeResult{TaskID: "A", Errs: map[string]error{"api": errors.New("api-only failure")}}})
			m = feed(m, mergeServiceMRCmd(mgr, "A", tt.service, m.operationGeneration)())
			if _, r := m.failureRequest(); r.Recovered != tt.recovered || !strings.Contains(r.Error, "api-only failure") {
				t.Fatalf("request = %+v, want recovered = %t", r, tt.recovered)
			}
		})
	}
}

func TestFailureRequest_MergeScopeComesFromWhereTheMergeStarted(t *testing.T) {
	for _, tt := range []struct {
		name      string
		confirm   modal.ConfirmMergeMsg
		recovered bool
	}{
		{"task-wide merge", modal.ConfirmMergeMsg{TaskID: "A"}, true},
		{"one service merge", modal.ConfirmMergeMsg{TaskID: "A", ServiceName: "web"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mgr := &cmdManager{mergeTaskResult: task.TaskMergeResult{TaskID: "A", Merged: []string{"api", "web"}}}
			m := taskFailureModelWith(t, mgr, nil, "A")
			m = feed(m, TaskMergeDoneMsg{Generation: m.operationGeneration, Result: task.TaskMergeResult{TaskID: "A"}, Err: errors.New("forge down")})
			pending := tt.confirm
			m.pendingMerge = &pending
			m.modal = modal.NewMergeConfirmDialog(tt.confirm.TaskID, "", tt.confirm.ServiceName, nil)
			m = runOp(t, m, tt.confirm)
			if mgr.mergeTaskID != "A" && mgr.mergeServiceTask != "A" {
				t.Fatal("the confirmed merge did not run")
			}
			if _, r := m.failureRequest(); r.Recovered != tt.recovered {
				t.Fatalf("request = %+v, want recovered = %t", r, tt.recovered)
			}
		})
	}
}

// Gate probe TestGateStaleLoad: a superseded service read never becomes the latest failure.
func TestFailureRequest_SupersededServiceLoadsAreIgnored(t *testing.T) {
	t.Run("after a newer successful read", func(t *testing.T) {
		mgr := &mockManager{}
		m := taskFailureModelWith(t, mgr, nil, "A")
		first := m.loadTaskSelectionCmd("A")().(tea.BatchMsg)[0]
		second := m.loadTaskSelectionCmd("A")().(tea.BatchMsg)[0]
		m = feed(m, second())
		mgr.listServicesErr = errors.New("obsolete")
		m = feed(m, first())
		if _, r := m.failureRequest(); r.Scope != "" || strings.Contains(r.Error, "obsolete") {
			t.Fatalf("request = %+v, want no recorded failure", r)
		}
	})
	t.Run("after a newer failure", func(t *testing.T) {
		mgr := &mockManager{listServicesErr: errors.New("obsolete")}
		m := taskFailureModelWith(t, mgr, nil, "A")
		late := m.loadTaskSelectionCmd("A")().(tea.BatchMsg)[0]
		m.loadTaskSelectionCmd("A")
		m = feed(m, CommandDoneMsg{Generation: m.operationGeneration, TaskID: "A", Op: "Push task A", Err: errors.New("current")})
		m = feed(m, late())
		if _, r := m.failureRequest(); r.Operation != "Push task A" || r.Error != "current" {
			t.Fatalf("request = %+v, want the current push failure", r)
		}
	})
}

type manyLinesManager struct{ *mockManager }

func (manyLinesManager) SyncTask(_ context.Context, _ string, _ task.SyncStrategy, out chan<- string) error {
	for i := range 70 {
		out <- fmt.Sprintf("line-%03d", i)
	}
	return nil
}

func TestOrderedStatusCmd_DeliversEveryLineBeforeTheResult(t *testing.T) {
	msg, lines := runStatusCmd(t, syncTaskCmd(manyLinesManager{&mockManager{}}, "A", task.SyncStrategyMerge, 7))
	if _, ok := msg.(CommandDoneMsg); !ok || len(lines) != 70 {
		t.Fatalf("result = %T after %d lines, want CommandDoneMsg after 70", msg, len(lines))
	}
	for i, line := range lines {
		if line != fmt.Sprintf("line-%03d", i) {
			t.Fatalf("line %d = %q, out of order", i, line)
		}
	}
}
