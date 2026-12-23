package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/logutil"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
)

type flowSet struct {
	taskID, service string
	override        gitflow.TaskServiceOverride
}

type flowManager struct {
	*mockManager
	global       *gitflow.ResolvedGitFlow
	overrides    map[string]gitflow.TaskServiceOverride
	overridesErr error
	branches     []string
	branchesErr  error
	setErr       error
	clearErr     error
	flowErr      error
	sets         []flowSet
	clears       []string
	branchReads  []string
}

func (f *flowManager) ServiceFlowOverrides(context.Context, string) (map[string]gitflow.TaskServiceOverride, error) {
	return maps.Clone(f.overrides), f.overridesErr
}

func (f *flowManager) ServiceRemoteBranches(_ context.Context, _, service string) ([]string, error) {
	f.branchReads = append(f.branchReads, service)
	return f.branches, f.branchesErr
}

func (f *flowManager) SetServiceFlowOverride(_ context.Context, taskID, service string, o gitflow.TaskServiceOverride) error {
	f.sets = append(f.sets, flowSet{taskID, service, o})
	if f.setErr != nil {
		return f.setErr
	}
	if f.overrides == nil {
		f.overrides = map[string]gitflow.TaskServiceOverride{}
	}
	f.overrides[service] = o
	return nil
}

func (f *flowManager) ClearServiceFlowOverride(_ context.Context, _, service string) error {
	f.clears = append(f.clears, service)
	if f.clearErr != nil {
		return f.clearErr
	}
	delete(f.overrides, service)
	return nil
}

func (f *flowManager) TaskFlow(context.Context, string) (*gitflow.ResolvedGitFlow, error) {
	if f.flowErr != nil {
		return nil, f.flowErr
	}
	types := make(map[string]gitflow.BranchType, len(f.overrides))
	for service := range f.overrides {
		types[service] = gitflow.BranchTypeFeature
	}
	return f.global.WithTaskOverrides(f.overrides, types)
}

var flowTestServices = []domain.Service{
	{Name: "svc-a", Branch: "feature/T-1"},
	{Name: "svc-b", Branch: "feature/T-1"},
}

func flowTestOverride() gitflow.TaskServiceOverride {
	return gitflow.TaskServiceOverride{Into: "hotfix/x", ThenInto: "release/3.5.0"}
}

func serviceFlowModel(t *testing.T, mgr *flowManager) Model {
	t.Helper()
	flow, err := gitflow.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.global = flow
	if mgr.mockManager == nil {
		mgr.mockManager = &mockManager{}
	}
	mgr.listServicesResult = flowTestServices
	m := sendWindowSize(newTestModelWithOptions(t, mgr, Options{ResolvedFlow: flow}), 120, 40)
	m.tasksPanel.SetTasks([]domain.Task{{ID: "T-1", Phase: "feature"}, {ID: "T-2", Phase: "feature"}})
	m.servicesPanel.SetServices("T-1", flowTestServices)
	m.setFocus(FocusServices)
	m = feed(m, sendKey("j"))
	if selected := m.servicesPanel.SelectedService(); selected == nil || selected.Name != "svc-b" {
		t.Fatalf("fixture must select svc-b, got %+v", selected)
	}
	return m
}

func pressW(m Model) Model {
	updated, open := m.Update(sendKey("w"))
	m = updated.(Model)
	if open == nil {
		return m
	}
	updated, branches := m.Update(open())
	m = updated.(Model)
	if branches == nil {
		return m
	}
	return feed(m, branches())
}

func openFlowDialog(t *testing.T, m Model) (Model, *modal.ServiceFlowOverrideDialog) {
	t.Helper()
	m = pressW(m)
	dialog, ok := m.modal.(*modal.ServiceFlowOverrideDialog)
	if !ok {
		t.Fatalf("w opened %T, want the service flow dialog", m.modal)
	}
	return m, dialog
}

func saveFlow(m Model, submit modal.SubmitServiceFlowOverrideMsg) Model {
	updated, save := m.Update(submit)
	if save == nil {
		return updated.(Model)
	}
	return finishSave(updated.(Model), save)
}

func finishSave(m Model, save tea.Cmd) Model {
	updated, reload := m.Update(save().(tea.BatchMsg)[0]())
	m = updated.(Model)
	if reload == nil {
		return m
	}
	for _, read := range reload().(tea.BatchMsg) {
		m = feed(m, read())
	}
	return m
}

func typeInModel(m Model, text string) Model {
	for _, r := range text {
		m = feed(m, sendKey(string(r)))
	}
	return m
}

func pendingSubmit(m Model, key tea.KeyPressMsg) (Model, modal.SubmitServiceFlowOverrideMsg, bool) {
	updated, cmd := m.Update(key)
	m = updated.(Model)
	if cmd == nil {
		return m, modal.SubmitServiceFlowOverrideMsg{}, false
	}
	submit, ok := cmd().(modal.SubmitServiceFlowOverrideMsg)
	return m, submit, ok
}

func reportedNextStep(m Model) string {
	_, step, _ := strings.Cut(m.outputPanel.RecentText(1), ": ")
	return strings.TrimSpace(step)
}

var (
	flowEnter = tea.KeyPressMsg{Code: tea.KeyEnter}
	flowTab   = tea.KeyPressMsg{Code: tea.KeyTab}
	flowNext  = tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl}
	flowReset = tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}
)

func TestServiceFlow_W_OpensDialogPrefilledWithSuggestionsAndDefault(t *testing.T) {
	mgr := &flowManager{
		overrides: map[string]gitflow.TaskServiceOverride{"svc-b": flowTestOverride()},
		branches:  []string{"develop", "hotfix/x", "hotfix/x-suggested", "release/3.5.0"},
	}
	m, dialog := openFlowDialog(t, serviceFlowModel(t, mgr))

	if taskID, service := dialog.Target(); taskID != "T-1" || service != "svc-b" {
		t.Fatalf("dialog target = %s/%s, want T-1/svc-b", taskID, service)
	}
	if len(mgr.branchReads) != 1 || mgr.branchReads[0] != "svc-b" {
		t.Fatalf("branch reads = %v, want one for svc-b", mgr.branchReads)
	}
	if _, submit, ok := pendingSubmit(m, flowEnter); !ok || submit.Override != flowTestOverride() {
		t.Fatalf("enter on the untouched dialog submits %+v, want the saved override", submit)
	}
	view := ansi.Strip(dialog.View())
	if !strings.Contains(view, "hotfix/x-suggested") || !strings.Contains(view, "default: "+strings.Join(m.flow.RuleFor("svc-b", gitflow.BranchTypeFeature).ReviewTargets, ", ")) {
		t.Fatalf("dialog must list the matching remote branches and the default review targets:\n%s", view)
	}
}

func TestServiceFlow_W_SuggestionsFilterAndTabAccepts(t *testing.T) {
	mgr := &flowManager{branches: []string{"develop", "hotfix/x", "release/3.5.0"}}
	m, _ := openFlowDialog(t, serviceFlowModel(t, mgr))

	m = feed(typeInModel(m, "hot"), flowTab)
	m = feed(m, flowNext)
	m = feed(typeInModel(m, "REL"), flowTab)

	if _, submit, ok := pendingSubmit(m, flowEnter); !ok || submit.Override != flowTestOverride() {
		t.Fatalf("submit = %+v, want the accepted suggestions %+v", submit, flowTestOverride())
	}
}

func TestServiceFlow_Enter_CallsSetWithTrimmedValuesAndReportsOnlyAfterSuccess(t *testing.T) {
	mgr := &flowManager{}
	m, _ := openFlowDialog(t, serviceFlowModel(t, mgr))
	m = typeInModel(m, " hotfix/x ")
	m = feed(m, flowNext)
	m = typeInModel(m, " release/3.5.0 ")

	m, submit, ok := pendingSubmit(m, flowEnter)
	if !ok {
		t.Fatal("enter must submit")
	}
	updated, save := m.Update(submit)
	m = updated.(Model)
	if !m.opRunning || len(mgr.sets) != 0 || m.modal == nil || strings.Contains(m.outputPanel.RecentText(10), "release/3.5.0") {
		t.Fatalf("before the manager answers nothing is saved or reported: running=%t sets=%v modal=%T", m.opRunning, mgr.sets, m.modal)
	}

	m = finishSave(m, save)
	want := flowSet{"T-1", "svc-b", flowTestOverride()}
	if len(mgr.sets) != 1 || mgr.sets[0] != want {
		t.Fatalf("sets = %+v, want exactly %+v", mgr.sets, want)
	}
	if m.modal != nil || m.opRunning {
		t.Fatalf("a saved override must close the dialog and end the operation: modal=%T running=%t", m.modal, m.opRunning)
	}
	output := m.outputPanel.RecentText(10)
	for _, value := range []string{"svc-b", "hotfix/x", "release/3.5.0"} {
		if !strings.Contains(output, value) {
			t.Fatalf("output must name %q:\n%s", value, output)
		}
	}
	if selected := m.servicesPanel.SelectedService(); selected == nil || selected.Name != "svc-b" {
		t.Fatalf("the refresh must keep the cursor on the edited service, got %+v", selected)
	}
	if m.taskWorkflowPending || m.selectedTaskFlow() == nil {
		t.Fatal("a saved override must reload the task workflow and its flow")
	}
}

func TestServiceFlow_CtrlR_CallsClearAndClosesDialog(t *testing.T) {
	mgr := &flowManager{overrides: map[string]gitflow.TaskServiceOverride{"svc-b": flowTestOverride()}}
	m, _ := openFlowDialog(t, serviceFlowModel(t, mgr))

	m, submit, ok := pendingSubmit(m, flowReset)
	if !ok || !submit.Clear {
		t.Fatalf("ctrl+r submit = %+v, want a clear", submit)
	}
	m = saveFlow(m, submit)

	if len(mgr.clears) != 1 || mgr.clears[0] != "svc-b" || len(mgr.sets) != 0 {
		t.Fatalf("clears = %v, sets = %v, want one clear of svc-b", mgr.clears, mgr.sets)
	}
	if m.modal != nil || !strings.Contains(m.outputPanel.RecentText(10), "svc-b") {
		t.Fatalf("a cleared override must close the dialog and be reported: modal=%T", m.modal)
	}
}

func TestServiceFlow_RejectedSave_KeepsDialogValuesAndRecordsTaskFailure(t *testing.T) {
	tests := []struct {
		name     string
		clear    bool
		err      error
		fieldFix bool
	}{
		{name: "missing remote branch", fieldFix: true, err: fmt.Errorf("%w: CAUSE-TOKEN on origin for svc-b", task.ErrRemoteBranchNotFound)},
		{name: "target is a task branch", fieldFix: true, err: fmt.Errorf("%w: CAUSE-TOKEN for svc-b", task.ErrServiceFlowOverrideTaskBranch)},
		{name: "same follow-up target", fieldFix: true, err: fmt.Errorf("CAUSE-TOKEN svc-b: %w", gitflow.ErrTaskOverrideSameTarget)},
		{name: "source branch removed by policy", fieldFix: true, err: fmt.Errorf("CAUSE-TOKEN svc-b: %w: needed", gitflow.ErrTaskOverrideRemovesSource)},
		{name: "multi-target rule", fieldFix: true, err: fmt.Errorf("CAUSE-TOKEN svc-b: %w", gitflow.ErrTaskOverrideMultiTarget)},
		{name: "machine task type", fieldFix: true, err: fmt.Errorf("CAUSE-TOKEN svc-b: %w", gitflow.ErrTaskOverrideMachine)},
		{name: "conflicting MR", err: fmt.Errorf("%w: CAUSE-TOKEN already exists; close it or keep the default flow", task.ErrServiceFlowOverrideMRConflict)},
		{name: "unexpected failure", err: errors.New("CAUSE-TOKEN metadata disk is full")},
		{name: "rejected clear", clear: true, err: errors.New("CAUSE-TOKEN metadata disk is full")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr := &flowManager{setErr: tt.err, clearErr: tt.err}
			m, dialog := openFlowDialog(t, serviceFlowModel(t, mgr))
			m = typeInModel(m, "nope-branch")
			m = feed(m, flowNext)
			m = typeInModel(m, "release/3.5.0")
			typed := gitflow.TaskServiceOverride{Into: "nope-branch", ThenInto: "release/3.5.0"}
			_, genericNext := m.failureNext(tt.err)

			key := flowEnter
			if tt.clear {
				key = flowReset
			}
			m, submit, _ := pendingSubmit(m, key)
			m = saveFlow(m, submit)

			if m.modal != modal.Modal(dialog) || m.opRunning {
				t.Fatalf("a rejected save must leave the dialog open and end the operation: modal=%T running=%t", m.modal, m.opRunning)
			}
			next := reportedNextStep(m)
			if view := ansi.Strip(dialog.View()); next == "" || !strings.Contains(view, "CAUSE-TOKEN") || !strings.Contains(view, next) {
				t.Fatalf("the dialog must show the cause and the reported next step %q:\n%s", next, view)
			}
			if specific := next != genericNext; specific != tt.fieldFix {
				t.Fatalf("next step %q, generic %q: want a step for the dialog's own field = %t", next, genericNext, tt.fieldFix)
			}
			if _, again, ok := pendingSubmit(m, flowEnter); !ok || again.Override != typed {
				t.Fatalf("values after the rejection = %+v, want the typed %+v", again.Override, typed)
			}
			failure, recorded := m.taskFailures["T-1"]
			if !recorded || failure.op != serviceFlowOp("svc-b", tt.clear) || failure.recovered || len(failure.services) != 1 || failure.services[0] != "svc-b" {
				t.Fatalf("task failure = %+v (recorded %t), want the rejected save for svc-b", failure, recorded)
			}
			if len(mgr.overrides) != 0 {
				t.Fatalf("a rejected save stored %+v", mgr.overrides)
			}
		})
	}
}

func TestServiceFlow_SuccessAfterRejection_MarksTheFailureRecovered(t *testing.T) {
	mgr := &flowManager{setErr: errors.New("metadata disk is full")}
	m, _ := openFlowDialog(t, serviceFlowModel(t, mgr))
	m, submit, _ := pendingSubmit(typeInModel(m, "hotfix/x"), flowEnter)
	m = saveFlow(m, submit)
	if _, r := m.failureRequest(); r.Operation != serviceFlowOp("svc-b", false) || r.Recovered {
		t.Fatalf("request after the rejection = %+v", r)
	}

	mgr.setErr = nil
	m, submit, _ = pendingSubmit(m, flowEnter)
	m = saveFlow(m, submit)
	if _, r := m.failureRequest(); !r.Recovered {
		t.Fatalf("a later successful save must mark the failure recovered: %+v", r)
	}
}

func TestServiceFlow_Reopen_ShowsSavedValuesAndResetClearsThem(t *testing.T) {
	mgr := &flowManager{}
	m, _ := openFlowDialog(t, serviceFlowModel(t, mgr))
	m = typeInModel(m, "hotfix/x")
	m = feed(m, flowNext)
	m, submit, _ := pendingSubmit(typeInModel(m, "release/3.5.0"), flowEnter)
	m = saveFlow(m, submit)

	m, _ = openFlowDialog(t, m)
	m, reopened, ok := pendingSubmit(m, flowEnter)
	if !ok || reopened.Override != flowTestOverride() {
		t.Fatalf("reopened dialog holds %+v, want the saved %+v", reopened.Override, flowTestOverride())
	}

	m, reset, _ := pendingSubmit(m, flowReset)
	m = saveFlow(m, reset)
	m, _ = openFlowDialog(t, m)
	if _, _, submits := pendingSubmit(m, flowEnter); submits {
		t.Fatal("after a reset the reopened dialog must be empty and refuse to save")
	}
}

func TestServiceFlow_SavedOverride_SupersedesOlderReadsOfTheTask(t *testing.T) {
	mgr := &flowManager{}
	m, _ := openFlowDialog(t, serviceFlowModel(t, mgr))
	readBeforeSave := loadTaskWorkflowCmd(mgr, "T-1", m.taskWorkflowGeneration)()

	m, submit, _ := pendingSubmit(typeInModel(m, "hotfix/x"), flowEnter)
	m = saveFlow(m, submit)
	m = feed(m, readBeforeSave)

	flow := m.selectedTaskFlow()
	if flow == nil {
		t.Fatal("the flow read after the save must stay loaded")
	}
	if _, overridden := flow.TaskOverride("svc-b"); !overridden {
		t.Fatal("a read that started before the save must not replace the flow loaded after it")
	}
}

func TestServiceFlow_ClosedWhileSaving_StillReportsTheResult(t *testing.T) {
	for name, setErr := range map[string]error{"saved": nil, "rejected": errors.New("CAUSE-TOKEN")} {
		t.Run(name, func(t *testing.T) {
			mgr := &flowManager{setErr: setErr}
			m, _ := openFlowDialog(t, serviceFlowModel(t, mgr))
			m, submit, _ := pendingSubmit(typeInModel(m, "hotfix/x"), flowEnter)
			updated, save := m.Update(submit)
			m = feed(updated.(Model), modal.CloseModalMsg{})

			m = feed(m, save().(tea.BatchMsg)[0]())
			if m.modal != nil || m.opRunning {
				t.Fatalf("a closed dialog must stay closed and the operation must end: modal=%T running=%t", m.modal, m.opRunning)
			}
			if _, failed := m.taskFailures["T-1"]; failed != (setErr != nil) {
				t.Fatalf("failure recorded = %t, want %t", failed, setErr != nil)
			}
			if !strings.Contains(m.outputPanel.RecentText(4), "svc-b") {
				t.Fatalf("the result must reach the output panel:\n%s", m.outputPanel.RecentText(4))
			}
		})
	}
}

func TestServiceFlow_OpenFailure_ReportsAndDoesNotOpen(t *testing.T) {
	mgr := &flowManager{overridesErr: errors.New("corrupt .wtui-task.json")}
	m := pressW(serviceFlowModel(t, mgr))

	if m.modal != nil || len(mgr.branchReads) != 0 {
		t.Fatalf("unreadable overrides must not open the dialog: modal=%T reads=%v", m.modal, mgr.branchReads)
	}
	if failure, ok := m.taskFailures["T-1"]; !ok || failure.op != openServiceFlowOp("svc-b") {
		t.Fatalf("task failure = %+v (recorded %t)", failure, ok)
	}
}

func TestServiceFlow_BranchesUnavailable_DialogStaysUsable(t *testing.T) {
	mgr := &flowManager{branchesErr: errors.New("CAUSE-TOKEN https://user:secret@host/repo")}
	m, dialog := openFlowDialog(t, serviceFlowModel(t, mgr))

	view := ansi.Strip(dialog.View())
	if !strings.Contains(view, "CAUSE-TOKEN") || strings.Contains(view, "secret") {
		t.Fatalf("the dialog must show the redacted cause:\n%s", view)
	}
	if _, submit, ok := pendingSubmit(typeInModel(m, "hotfix/x"), flowEnter); !ok || submit.Override.Into != "hotfix/x" {
		t.Fatalf("typed names must still be saved without suggestions: %+v", submit)
	}
}

func TestServiceFlow_StaleResults_AreIgnored(t *testing.T) {
	mgr := &flowManager{}
	m, dialog := openFlowDialog(t, serviceFlowModel(t, mgr))

	m = feed(m, ServiceBranchesLoadedMsg{TaskID: "T-1", ServiceName: "svc-a", Branches: []string{"foreign-branch"}})
	m = feed(m, ServiceBranchesLoadedMsg{TaskID: "T-2", ServiceName: "svc-b", Branches: []string{"foreign-branch"}})
	if strings.Contains(ansi.Strip(dialog.View()), "foreign-branch") {
		t.Fatal("branches of another service or task must not reach the dialog")
	}

	m = feed(m, ServiceFlowOverrideDoneMsg{Generation: m.operationGeneration + 1, TaskID: "T-1", ServiceName: "svc-b", Override: flowTestOverride()})
	if m.modal != modal.Modal(dialog) || strings.Contains(m.outputPanel.RecentText(5), "release/3.5.0") {
		t.Fatal("a result of another operation must neither close the dialog nor be reported")
	}

	m = feed(m, modal.SubmitServiceFlowOverrideMsg{TaskID: "T-1", ServiceName: "svc-a", Override: flowTestOverride()})
	if m.opRunning || len(mgr.sets) != 0 {
		t.Fatal("a submit that is not from the open dialog must not start a save")
	}
}

func TestServiceFlow_BusyGuard_BlocksOpenAndSubmit(t *testing.T) {
	for _, msg := range []tea.Msg{panels.OpenServiceFlowDialogMsg{}, modal.SubmitServiceFlowOverrideMsg{}} {
		if !releaseCleanupMutatingMessage(msg) {
			t.Errorf("%T must wait for a running operation", msg)
		}
	}
	mgr := &flowManager{}
	m := serviceFlowModel(t, mgr)
	m.opRunning = true
	if m = pressW(m); m.modal != nil || len(mgr.branchReads) != 0 {
		t.Fatalf("w during an operation opened %T", m.modal)
	}
}

func TestServiceFlow_HelpAndFooterOfferW(t *testing.T) {
	m := serviceFlowModel(t, &flowManager{})
	var registered action
	for _, a := range actionRegistry {
		if a.scope == scopeServices && len(a.keys) == 1 && a.keys[0] == "w" {
			registered = a
		}
	}
	if registered.help == "" || registered.short == "" {
		t.Fatal("the Services scope must register w with a help row and a footer label")
	}

	sections := helpSections(m)
	listed := false
	for _, row := range sections[0].Rows {
		listed = listed || row.Key == "w" && row.Desc == registered.help
	}
	if sections[0].Title != string(scopeServices)+" (current)" || !listed {
		t.Fatalf("the Services help must list w: %+v", sections[0])
	}
	if !hasHint(footerHints(m), "w", registered.short) {
		t.Fatalf("the Services footer must offer w: %+v", footerHints(m))
	}
	m.servicesPanel.SetServices("T-1", nil)
	if hasHint(footerHints(m), "w", registered.short) {
		t.Fatal("w needs a selected service")
	}
}

func loadedTaskFlow(m Model, mgr task.Manager, taskID string) Model {
	return feed(m, loadTaskWorkflowCmd(mgr, taskID, m.taskWorkflowGeneration)())
}

func TestFailureRequest_TaskCarriesItsTaskFlowDescription(t *testing.T) {
	mgr := &flowManager{overrides: map[string]gitflow.TaskServiceOverride{"svc-b": flowTestOverride()}}
	m := loadedTaskFlow(serviceFlowModel(t, mgr), mgr, "T-1")
	layered, err := mgr.TaskFlow(context.Background(), "T-1")
	if err != nil {
		t.Fatal(err)
	}
	global := logutil.RedactURLUserinfo(m.flow.Describe())

	_, r := m.failureRequest()
	if r.Workflow != logutil.RedactURLUserinfo(layered.Describe()) || r.Workflow == global {
		t.Fatalf("task request must carry the layered flow, got:\n%s", r.Workflow)
	}
	for _, target := range []string{"hotfix/x", "release/3.5.0"} {
		if !strings.Contains(r.Workflow, target) {
			t.Fatalf("task flow description must name %q:\n%s", target, r.Workflow)
		}
	}

	m.tasksPanel.SelectTask("T-2")
	if _, other := m.failureRequest(); other.Workflow != global {
		t.Fatal("a task whose flow is not loaded must fall back to the configured flow")
	}
	m.tasksPanel.SelectTask("T-1")
	m.setFocus(FocusReleases)
	m.releasesPanel.SetReleases([]domain.Release{{ID: "rel-1", Status: domain.ReleaseStatusFailed}})
	if _, release := m.failureRequest(); release.Workflow != global {
		t.Fatal("a release request must keep the configured flow")
	}
}

func TestFailureRequest_TaskFlowError_FallsBackToConfiguredFlow(t *testing.T) {
	mgr := &flowManager{flowErr: errors.New("read task T-1 flow overrides: corrupt")}
	m := loadedTaskFlow(serviceFlowModel(t, mgr), mgr, "T-1")

	if _, r := m.failureRequest(); r.Workflow != logutil.RedactURLUserinfo(m.flow.Describe()) {
		t.Fatalf("request must fall back to the configured flow, got:\n%s", r.Workflow)
	}
}

func TestFailureRequest_EKeySendsTheTaskFlowToTheAssistant(t *testing.T) {
	mgr := &flowManager{overrides: map[string]gitflow.TaskServiceOverride{"svc-b": flowTestOverride()}}
	assistant := &stepsAssistant{}
	m := serviceFlowModel(t, mgr)
	m.assistant = assistant
	m = loadedTaskFlow(m, mgr, "T-1")
	layered, err := mgr.TaskFlow(context.Background(), "T-1")
	if err != nil {
		t.Fatal(err)
	}

	explainSelected(t, m)
	if assistant.got.Workflow != logutil.RedactURLUserinfo(layered.Describe()) {
		t.Fatalf("the assistant must receive the task flow, got:\n%s", assistant.got.Workflow)
	}
}

func TestServiceFlow_WOverlay_ListsOnlyOverriddenServices(t *testing.T) {
	mgr := &flowManager{overrides: map[string]gitflow.TaskServiceOverride{"svc-b": flowTestOverride()}}
	m := loadedTaskFlow(serviceFlowModel(t, mgr), mgr, "T-1")

	m = feed(m, sendKey("W"))
	overlay, ok := m.modal.(*modal.FlowOverlay)
	if !ok {
		t.Fatalf("W opened %T", m.modal)
	}
	view := ansi.Strip(overlay.View())
	if !strings.Contains(view, "Task overrides:") || !strings.Contains(view, "svc-b: ") || !strings.Contains(view, "hotfix/x") || !strings.Contains(view, "release/3.5.0") {
		t.Fatalf("overlay must list the overridden service with its targets:\n%s", view)
	}
	if strings.Contains(view, "svc-a: ") {
		t.Fatalf("overlay must not list a service without an override:\n%s", view)
	}
}

func TestServiceFlow_WOverlay_WithoutOverridesHasNoTaskSection(t *testing.T) {
	for name, mgr := range map[string]*flowManager{
		"no overrides":      {},
		"flow not readable": {overrides: map[string]gitflow.TaskServiceOverride{"svc-b": flowTestOverride()}, flowErr: errors.New("corrupt")},
	} {
		t.Run(name, func(t *testing.T) {
			m := loadedTaskFlow(serviceFlowModel(t, mgr), mgr, "T-1")
			m = feed(m, sendKey("W"))
			overlay, ok := m.modal.(*modal.FlowOverlay)
			if !ok || strings.Contains(ansi.Strip(overlay.View()), "Task overrides:") {
				t.Fatalf("overlay (%T) must have no task override section", m.modal)
			}
		})
	}
}

func TestServiceFlow_FollowUpRowAt80Columns_KeepsStatusAndShortensDetail(t *testing.T) {
	const detail = "hotfix/3.4.6-agreement-event-key -> release/3.5.0"
	for _, status := range []string{"follow-up needed", "waiting for follow-up MR !12"} {
		t.Run(status, func(t *testing.T) {
			m := sendWindowSize(newTestModel(t, &mockManager{}), 80, 24)
			m.tasksPanel.SetTasks([]domain.Task{{ID: "ITPR-804"}})
			m.servicesPanel.SetServices("ITPR-804", []domain.Service{{Name: "mxagreementservice", Branch: "feature/ITPR-804", WorktreePath: "/Users/x/dev/.tasks/ITPR-804/mxagreementservice"}})
			m.servicesPanel.SetWorkflow(&domain.WorkflowSummary{Services: []domain.ServiceWorkflow{{ServiceName: "mxagreementservice", Status: status, Detail: detail}}})
			m.recalculateDimensions()
			paneWidth := calculateLayout(80, 24, m.preferredOutputHeight(), m.workflowStripHeight()).rightWidth

			pane := m.servicesPanel.View()
			view := ansi.Strip(pane)
			if !strings.Contains(view, status) || !strings.Contains(view, "mxagreementservice") {
				t.Fatalf("the card must keep the whole status and the service name:\n%s", view)
			}
			if !strings.Contains(view, "hotfix/3.4.") || strings.Contains(view, detail) || strings.Contains(view, "……") {
				t.Fatalf("the detail must be shown shortened with one ellipsis:\n%s", view)
			}
			for i, line := range strings.Split(pane, "\n") {
				if lipgloss.Width(line) > paneWidth {
					t.Errorf("line %d is %d cells wide, pane is %d:\n%s", i, lipgloss.Width(line), paneWidth, view)
				}
			}
		})
	}
}
