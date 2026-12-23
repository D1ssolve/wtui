package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
)

type streamManager struct {
	*mockManager
	syncLine         string
	syncErr, pushErr error
}

func (s streamManager) SyncTask(_ context.Context, _ string, _ task.SyncStrategy, out chan<- string) error {
	out <- s.syncLine
	return s.syncErr
}

func (s streamManager) PushTask(_ context.Context, _ string, out chan<- string) error {
	out <- "B: pushing"
	return s.pushErr
}

func (streamManager) MergeTaskMRs(context.Context, string) (task.TaskMergeResult, error) {
	return task.TaskMergeResult{}, errors.New("new inspection failure")
}

// runOp feeds msg, then the messages of the operation it starts in Bubble Tea's delivery order,
// until that operation's result has been handled.
func runOp(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	for started := false; ; {
		updated, cmd := m.Update(msg)
		m = updated.(Model)
		started = started || m.opRunning
		if cmd == nil || (started && !m.opRunning) {
			return m
		}
		msg = cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			msg = batch[0]()
		}
	}
}

// runStatusChain feeds a status command's messages to the model in the order Bubble Tea delivers them.
func runStatusChain(m Model, cmd tea.Cmd) Model {
	for {
		msg := cmd()
		m = feed(m, msg)
		line, ok := msg.(OutputLineMsg)
		if !ok {
			return m
		}
		cmd = line.Next
	}
}

func oldSyncFailure(t *testing.T, mgr task.Manager) Model {
	t.Helper()
	m := taskFailureModelWith(t, mgr, nil, "A", "B")
	return feed(m, CommandDoneMsg{Generation: m.operationGeneration, TaskID: "A", Op: "Sync task A", Err: errors.New("old")})
}

func TestFailureRequest_EveryTaskPathReplacesTheOldFailure(t *testing.T) {
	newErr := errors.New("new")
	for _, tt := range []struct {
		name, op string
		apply    func(Model) Model
	}{
		{"validation", "Validate task A", func(m Model) Model {
			return feed(m, ValidationResultMsg{TaskID: "A", Generation: m.operationGeneration, Err: newErr})
		}},
		{"close preview", "Plan close task", func(m Model) Model {
			m = feed(m, panels.PlanCloseTaskMsg{TaskID: "A"})
			return feed(m, ClosePlanReadyMsg{Generation: m.operationGeneration, Err: newErr})
		}},
		{"partial merge", "Merge task MRs", func(m Model) Model {
			return feed(m, TaskMergeDoneMsg{Generation: m.operationGeneration, Result: task.TaskMergeResult{TaskID: "A", Errs: map[string]error{"api": newErr}}})
		}},
		{"merge command with an empty result", "Merge task MRs", func(m Model) Model {
			return feed(m, mergeTaskMRsCmd(m.mgr, "A", m.operationGeneration)())
		}},
		{"forge", "Create missing MR/PRs for A", func(m Model) Model {
			return feed(m, ForgeResultMsg{Generation: m.operationGeneration, TaskID: "A", Op: "create_missing_mrs", Err: newErr})
		}},
		{"lazygit", "Open lazygit for api", func(m Model) Model {
			return feed(m, LazygitDoneMsg{Generation: m.operationGeneration, TaskID: "A", ServiceName: "api", Err: newErr})
		}},
		{"tags", "List tags", func(m Model) Model {
			return feed(m, TagListMsg{Generation: m.operationGeneration, TaskID: "A", Err: newErr})
		}},
		{"load services", loadServicesOp("A"), func(m Model) Model {
			return feed(m, LoadFailedMsg{TaskID: "A", Op: loadServicesOp("A"), Generation: m.taskWorkflowGeneration, Err: newErr})
		}},
		{"partial init", "Init task A", func(m Model) Model {
			return feed(m, PartialInitDoneMsg{Generation: m.operationGeneration, Op: "Init task A", Err: errors.New("partial"),
				Result: task.PartialFailureResult{TaskID: "A", SucceededServices: []string{"web"}, FailedServices: []task.FailedService{{Name: "api", Cause: newErr}}}})
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.apply(oldSyncFailure(t, streamManager{mockManager: &mockManager{}}))
			m.tasksPanel.SelectTask("A")
			_, r := m.failureRequest()
			if r.Operation != tt.op || strings.Contains(r.Error, "old") || !strings.Contains(r.Error, "new") || r.Recovered {
				t.Fatalf("request = %+v, want the new %q failure", r, tt.op)
			}
		})
	}
}

func TestFailureRequest_ValidationAndPreviewSuccessesRecoverTheirOwnFailures(t *testing.T) {
	for _, tt := range []struct {
		name          string
		fail, succeed func(Model) Model
	}{
		{"validation", func(m Model) Model {
			return feed(m, ValidationResultMsg{TaskID: "A", Generation: m.operationGeneration, Err: errors.New("new")})
		}, func(m Model) Model {
			return feed(m, ValidationResultMsg{TaskID: "A", Generation: m.operationGeneration})
		}},
		{"close preview", func(m Model) Model {
			m = feed(m, panels.PlanCloseTaskMsg{TaskID: "A"})
			return feed(m, ClosePlanReadyMsg{Generation: m.operationGeneration, Err: errors.New("new")})
		}, func(m Model) Model {
			m = feed(m, panels.PlanCloseTaskMsg{TaskID: "A"})
			return feed(m, ClosePlanReadyMsg{Generation: m.operationGeneration, Plan: task.ClosePlan{TaskID: "A"}})
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.fail(taskFailureModel(t, nil, "A"))
			if _, r := m.failureRequest(); r.Recovered {
				t.Fatal("recovered before the retry")
			}
			if _, r := tt.succeed(m).failureRequest(); !r.Recovered {
				t.Fatal("a successful retry of the same operation must mark recovery")
			}
		})
	}
}

func TestFailureRequest_CloseRetryWithFailedStepsIsANewFailure(t *testing.T) {
	m := taskFailureModel(t, nil, "A")
	closeDone := func(m Model, result task.CloseTaskResult, err error) Model {
		result.TaskID = "A"
		return feed(m, CloseTaskFinishedMsg{Generation: m.operationGeneration, Result: result, Err: err})
	}
	m = closeDone(m, task.CloseTaskResult{}, errors.New("old close"))
	m = closeDone(m, task.CloseTaskResult{Steps: []task.CloseTaskStep{{Name: "api:fetch", Status: task.StepStatusFailed, Message: "new fetch error"}}}, nil)
	if _, r := m.failureRequest(); r.Recovered || !strings.Contains(r.Error, "new fetch error") || strings.Contains(r.Error, "old close") {
		t.Fatalf("request = %+v, want the failed steps as the latest failure", r)
	}
	m = closeDone(m, task.CloseTaskResult{Waiting: true}, nil)
	if _, r := m.failureRequest(); r.Recovered {
		t.Fatal("a waiting close is not a success")
	}
	m = closeDone(m, task.CloseTaskResult{Success: true}, nil)
	if _, r := m.failureRequest(); !r.Recovered {
		t.Fatal("a fully successful close must mark recovery")
	}
}

func TestFailureRequest_OutputIsAtMost40PhysicalLines(t *testing.T) {
	m := taskFailureModel(t, nil, "A")
	m = feed(m, OutputLineMsg{Line: strings.Repeat("x\n", 45) + "end"})
	m = feed(m, CommandDoneMsg{Generation: m.operationGeneration, TaskID: "A", Op: "Push task A", Err: errors.New("new")})
	_, r := m.failureRequest()
	if n := strings.Count(r.Output, "\n") + 1; n > taskFailureOutputLines || !strings.Contains(r.Output, "Push task A failed") {
		t.Fatalf("output has %d lines, want at most %d including the failure", n, taskFailureOutputLines)
	}
}

func TestFailureRequest_AnotherTasksStatusLinesStayOutOfTheSnapshot(t *testing.T) {
	t.Run("failed sync delivered in order", func(t *testing.T) {
		mgr := streamManager{mockManager: &mockManager{}, syncLine: "[api] fetch error: A-only", syncErr: errors.New("A-only")}
		m := taskFailureModelWith(t, mgr, nil, "A", "B")
		m = runStatusChain(m, syncTaskCmd(mgr, "A", task.SyncStrategyMerge, m.operationGeneration))
		m.tasksPanel.SelectTask("B")
		m = feed(m, CommandDoneMsg{Generation: m.operationGeneration, TaskID: "B", Op: "Push task B", Err: errors.New("B-only")})
		if _, r := m.failureRequest(); strings.Contains(r.Output, "A-only") || !strings.Contains(r.Output, "B-only") {
			t.Fatalf("B output = %q", r.Output)
		}
	})
	t.Run("successful sync then failed push, both started through the UI", func(t *testing.T) {
		mgr := streamManager{mockManager: &mockManager{}, syncLine: "[api] note: A-only", pushErr: errors.New("B-only")}
		m := taskFailureModelWith(t, mgr, nil, "A", "B")
		m = runOp(t, m, modal.SubmitSyncStrategyMsg{TaskID: "A", Strategy: task.SyncStrategyMerge})
		if !strings.Contains(m.outputPanel.RecentText(10), "A-only") {
			t.Fatal("the sync status line was not delivered")
		}
		m = feed(m, panels.PushTaskMsg{TaskID: "B"})
		m = runOp(t, m, modal.SubmitPushMsg{TaskID: "B"})
		m.tasksPanel.SelectTask("B")
		if _, r := m.failureRequest(); r.Operation != "Push task B" || strings.Contains(r.Output, "A-only") || !strings.Contains(r.Output, "B: pushing") {
			t.Fatalf("B request = %+v", r)
		}
	})
}

func TestFailureRequest_StateOnlyFromTheSelectedTasksWorkflowAndRedacted(t *testing.T) {
	m := oldSyncFailure(t, &mockManager{})
	m.setServicesWorkflow("B", &domain.WorkflowSummary{NextAction: "B-only"})
	if _, r := m.failureRequest(); r.Guidance != "" || r.State != "" {
		t.Fatalf("request = %+v, want no state from another task's workflow", r)
	}
	m.setServicesWorkflow("A", &domain.WorkflowSummary{NextAction: "https://u:p@host/x", Services: []domain.ServiceWorkflow{{ServiceName: "api", Status: "failed", Detail: "https://u:p@host/y"}}})
	if _, r := m.failureRequest(); strings.Contains(r.Guidance, "u:p") || !strings.Contains(r.Guidance, "https://***@host/x") || !strings.Contains(r.Guidance, "api: failed https://***@host/y") {
		t.Fatalf("guidance = %q, want the redacted current workflow", r.Guidance)
	}
	m = feed(m, CommandDoneMsg{Generation: m.operationGeneration + 1, TaskID: "A", Op: "Sync task A"})
	if _, r := m.failureRequest(); r.Recovered {
		t.Fatal("a stale-generation success must not mark recovery")
	}
}
