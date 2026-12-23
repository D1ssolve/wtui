package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/D1ssolve/wtui/internal/ai"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
)

const assistantMarker = "example.invalid"

var assistantRepairStep = []string{"git remote set-url origin https://" + assistantMarker + "/other"}

type adviceAssistant struct {
	ai.Assistant
	steps []string
	got   ai.FailureRequest
}

func (f *adviceAssistant) Explain(_ context.Context, r ai.FailureRequest) (ai.Explanation, error) {
	f.got = r
	return ai.Explanation{Cause: "Origin lookup failed. Run git remote add origin https://" + assistantMarker + "/repo.", Steps: f.steps}, nil
}

var explanationSurfaces = []struct {
	name  string
	shown func(*testing.T, Model, tea.Msg) string
}{
	{"modal", func(t *testing.T, m Model, reply tea.Msg) string {
		t.Helper()
		m = feed(m, reply)
		explanation, ok := m.modal.(*modal.ExplanationModal)
		if !ok {
			t.Fatalf("modal = %T, want the explanation", m.modal)
		}
		return ansi.Strip(explanation.View())
	}},
	{"output fallback", func(t *testing.T, m Model, reply tea.Msg) string {
		t.Helper()
		m.modal = modal.NewForceTaskCleanupModal("A")
		m = feed(m, reply)
		return m.outputPanel.RecentText(5)
	}},
}

// F4 B3, the exact recovered case: the assistant puts repair advice in the cause. A recovered
// failure shows only the locally derived recovered line on both surfaces.
func TestE2E_RecoveredExplanationShowsNoAssistantText(t *testing.T) {
	for _, answer := range []struct {
		name  string
		steps []string
	}{
		{"advice in the cause, no steps", []string{}},
		{"advice in the cause and in a step", assistantRepairStep},
	} {
		for _, surface := range explanationSurfaces {
			t.Run(answer.name+"/"+surface.name, func(t *testing.T) {
				assistant := &adviceAssistant{steps: answer.steps}
				m, reply := explainSelected(t, rexThenRecoveredWorkflow(taskFailureModel(t, assistant, "A")))
				if !assistant.got.Recovered {
					t.Fatal("fixture: the failure must be recovered before E is pressed")
				}
				shown := surface.shown(t, m, reply)
				if !strings.Contains(shown, modal.RecoveredLine(loadTaskWorkflowOp)) || strings.Contains(shown, assistantMarker) {
					t.Fatalf("shown:\n%s\nwant the recovered line and no assistant text", shown)
				}
			})
		}
	}
}

// F1 B5 / F4 B3 timing case: the request is a copy taken when E was pressed, so what happens to
// the failure while the assistant answers decides which view the answer gets.
func TestE2E_ExplanationAnswerFollowsTheFailureRecordAsItIsNow(t *testing.T) {
	type event func(Model) Model
	workflowLoad := func(err error) event {
		return func(m Model) Model {
			return feed(m, TaskWorkflowLoadedMsg{TaskID: "A", Generation: m.taskWorkflowGeneration, Err: err, Workflow: domain.WorkflowSummary{Current: domain.TaskWorkflowMR}})
		}
	}
	command := func(taskID, op string, err error) event {
		return func(m Model) Model {
			return feed(m, CommandDoneMsg{Generation: m.operationGeneration, TaskID: taskID, Op: op, Err: err})
		}
	}
	selectTask := func(taskID string) event {
		return func(m Model) Model {
			m.tasksPanel.SelectTask(taskID)
			return m
		}
	}
	loadErr, syncErr := errors.New("git remote get-url origin: exit status 2"), errors.New("sync conflict in api")
	browse := func(m Model) Model {
		for _, key := range []string{"j", "k"} {
			updated, selection := m.Update(sendKey(key))
			m = feedTasksAndSelectionReads(updated.(Model), selection())
		}
		return m
	}
	closeFails := func(m Model) Model {
		if _, r := m.failureRequest(); !r.Recovered {
			t.Error("workflow did not recover before close")
		}
		m = feed(m, panels.PlanCloseTaskMsg{TaskID: "A"})
		m = feed(m, ClosePlanReadyMsg{Generation: m.operationGeneration, Err: task.ErrValidationFailed})
		if _, r := m.failureRequest(); r.Recovered || r.Error != task.ErrValidationFailed.Error() {
			t.Errorf("expected a new close failure, got %+v", r)
		}
		return m
	}
	const sync = "Sync task"
	for _, tc := range []struct {
		name                string
		op                  string
		failed              event
		meanwhile           []event
		recoveredAtDispatch bool
		recovered           bool
		superseded          bool
	}{
		{name: "nothing happens", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr)},
		{name: "the operation succeeds", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr), meanwhile: []event{workflowLoad(nil)}, recovered: true},
		{name: "another operation of the task succeeds", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr), meanwhile: []event{command("A", "Push task A", nil)}},
		{name: "the operation fails again", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr), meanwhile: []event{browse}},
		{name: "the operation succeeds, then fails again", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr), meanwhile: []event{workflowLoad(nil), workflowLoad(loadErr)}},
		{name: "already recovered at dispatch then fails again", op: loadTaskWorkflowOp, failed: rexThenRecoveredWorkflow, meanwhile: []event{workflowLoad(loadErr)}, recoveredAtDispatch: true},
		{name: "the operation fails again, then succeeds", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr), meanwhile: []event{workflowLoad(loadErr), workflowLoad(nil)}, recovered: true},
		{name: "another operation fails", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr), meanwhile: []event{command("A", sync, loadErr)}, superseded: true},
		{name: "the operation fails differently", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr), meanwhile: []event{workflowLoad(nil), workflowLoad(errors.New("missing branch"))}, superseded: true},
		{name: "another operation fails before recovery", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr), meanwhile: []event{command("A", sync, syncErr), workflowLoad(nil)}, recovered: true},
		{name: "another operation fails after relapse", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr), meanwhile: []event{workflowLoad(nil), workflowLoad(loadErr), command("A", sync, syncErr)}, superseded: true},
		{name: "workflow recovers then close validation fails", op: loadTaskWorkflowOp, failed: workflowLoad(loadErr), meanwhile: []event{workflowLoad(nil), closeFails}, recovered: true},
		{name: "the operation succeeds after another task is selected", op: sync, failed: command("A", sync, syncErr), meanwhile: []event{selectTask("B"), command("A", sync, nil)}, recovered: true},
		{name: "only the task selected meanwhile has recovered", op: sync, failed: command("A", sync, syncErr), meanwhile: []event{command("B", sync, syncErr), command("B", sync, nil), selectTask("B")}},
	} {
		for _, surface := range explanationSurfaces {
			t.Run(tc.name+"/"+surface.name, func(t *testing.T) {
				assistant := &adviceAssistant{steps: assistantRepairStep}
				mgr := &flakyWorkflowManager{mockManager: &mockManager{}, workflowErr: errors.New(loadErr.Error())}
				m, reply := explainSelected(t, tc.failed(taskFailureModelWith(t, mgr, assistant, "A", "B")))
				if assistant.got.Operation != tc.op || assistant.got.Recovered != tc.recoveredAtDispatch {
					t.Fatalf("fixture: request = %+v, want %q recovered=%v", assistant.got, tc.op, tc.recoveredAtDispatch)
				}
				for _, happen := range tc.meanwhile {
					m = happen(m)
				}
				shown := surface.shown(t, m, reply)
				recoveredLine, assistantTexts := strings.Contains(shown, modal.RecoveredLine(tc.op)), strings.Count(shown, assistantMarker)
				if tc.superseded || tc.recovered {
					t.Logf("rendered %s:\n%s", surface.name, shown)
				}
				if tc.superseded {
					if recoveredLine || assistantTexts != 0 || !strings.Contains(shown, modal.SupersededLine(tc.op)) {
						t.Fatalf("want local notice for the superseded operation, got:\n%s", shown)
					}
					return
				}
				if tc.recovered && (!recoveredLine || assistantTexts != 0) {
					t.Fatalf("shown:\n%s\nwant the recovered line and no assistant text", shown)
				}
				if !tc.recovered && (recoveredLine || strings.Contains(shown, modal.SupersededLine(tc.op)) || assistantTexts != 1+len(assistantRepairStep)) {
					t.Fatalf("shown:\n%s\nwant the assistant's cause and step and no recovered line", shown)
				}
			})
		}
	}
}

type flakyWorkflowManager struct {
	*mockManager
	workflowErr error
}

func (f *flakyWorkflowManager) TaskWorkflow(context.Context, string) (domain.WorkflowSummary, error) {
	return domain.WorkflowSummary{Current: domain.TaskWorkflowMR}, f.workflowErr
}

func feedTasksAndSelectionReads(m Model, tasks tea.Msg) Model {
	updated, selection := m.Update(tasks)
	m = updated.(Model)
	for _, read := range selection().(tea.BatchMsg) {
		m = feed(m, read())
	}
	return m
}

// F4 B3 timing case through the real keys: E after the workflow failure, then r, and the refresh
// succeeds before the answer arrives.
func TestE2E_RefreshThatRecoversWhileEIsOutstandingShowsTheRecoveredView(t *testing.T) {
	for _, surface := range explanationSurfaces {
		t.Run(surface.name, func(t *testing.T) {
			mgr := &flakyWorkflowManager{mockManager: &mockManager{listTasksResult: []domain.Task{{ID: "A"}}}, workflowErr: errors.New("git remote get-url origin: exit status 2")}
			assistant := &adviceAssistant{steps: assistantRepairStep}
			m := sendWindowSize(newTestModelWithOptions(t, mgr, Options{Assistant: assistant}), 160, 40)
			m = feedTasksAndSelectionReads(m, TasksLoadedMsg{Tasks: mgr.listTasksResult})
			m, reply := explainSelected(t, m)
			if assistant.got.Operation != loadTaskWorkflowOp || assistant.got.Recovered {
				t.Fatalf("fixture: request = %+v, want the unrecovered workflow failure", assistant.got)
			}

			mgr.workflowErr = nil
			updated, refresh := m.Update(sendKey("r"))
			m = feedTasksAndSelectionReads(updated.(Model), refresh().(tea.BatchMsg)[0]())

			shown := surface.shown(t, m, reply)
			if !strings.Contains(shown, modal.RecoveredLine(loadTaskWorkflowOp)) || strings.Contains(shown, assistantMarker) {
				t.Fatalf("shown:\n%s\nwant the recovered line and no assistant text", shown)
			}
		})
	}
}
