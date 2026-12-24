package tui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/logutil"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
)

const (
	maxTaskFailures        = 32
	taskFailureOutputLines = 40
	loadTaskWorkflowOp     = "Load task workflow"
)

// taskFailure records a task operation's failure and any subsequent recovery.
type taskFailure struct {
	taskID          string
	op, err, output string
	// services the failure is about; nil means the whole operation.
	services  []string
	seq       uint64
	recovered bool
}

func (f *taskFailure) matches(op taskOp) bool {
	return f != nil && f.taskID == op.taskID && f.op == op.name
}

// taskOp is the registry entry that attributes output, failures and successes to one operation.
// update gives every foreground operation one when it starts and every other message its own, so
// the lines of one operation never enter another's failure snapshot.
type taskOp struct {
	tag        uint64 // output lines of this operation carry it
	start      int    // output position where its window begins
	generation uint64 // operationGeneration of a foreground operation
	taskID     string
	name       string
	service    string
	// covers lists the services the operation was started for (nil: the whole task); its
	// failures are about them and only its full success covers them.
	covers   []string
	declared bool // identity declared where the operation started (beginTaskOp)
	stale    bool // a superseded read: never recorded, never recovers
}

// beginTaskOp declares the identity of the foreground operation the current message starts,
// for results that cannot carry it themselves.
func (m *Model) beginTaskOp(taskID, name string, covers ...string) {
	m.startingOp = &taskOp{taskID: taskID, name: name, covers: covers, declared: true}
}

// serviceLoadStale reports whether a service read is older than one already handled; reads
// are numbered when issued, so a late answer of an earlier read is stale.
func (m *Model) serviceLoadStale(load uint64) bool {
	if load == 0 {
		return false
	}
	if load < m.servicesLoadSeen {
		return true
	}
	m.servicesLoadSeen = load
	return false
}

func (m *Model) newOp(start int) taskOp {
	m.opTags++
	return taskOp{tag: m.opTags, start: start}
}

// startForeground registers the foreground operation started by the message just handled and
// claims the lines that message printed.
func (m *Model) startForeground(start int) {
	op := m.newOp(start)
	op.generation = m.operationGeneration
	if s := m.startingOp; s != nil {
		op.taskID, op.name, op.covers, op.declared = s.taskID, s.name, s.covers, true
	}
	m.foreground = op
	m.outputPanel.Retag(start, op.tag)
}

// completion attributes the result of a foreground operation to the registered operation that
// started at generation. A result fed without its start gets a window of unattributed output
// since the previous failure.
func (m *Model) completion(generation uint64, taskID, name, service string) taskOp {
	op := m.foreground
	if op.tag == 0 || op.generation != generation {
		op = m.newOp(m.outputMark)
	}
	if op.taskID == "" {
		op.taskID = taskID
	}
	if op.service == "" {
		op.service = service
	}
	op.name = name
	return op
}

// own attributes a message that is not part of a running foreground operation: only the lines it
// prints itself are its output.
func (m *Model) own(taskID, name, service string) taskOp {
	op := m.newOp(m.outputPanel.Len())
	op.taskID, op.name, op.service = taskID, name, service
	return op
}

// attribute is the single table of which operation, task and service a message belongs to.
func (m *Model) attribute(msg tea.Msg) taskOp {
	switch msg := msg.(type) {
	case OutputLineMsg:
		// Status lines arrive only from the running operation's ordered stream.
		if m.opRunning && m.foreground.tag != 0 {
			return m.foreground
		}
		return taskOp{}
	case CommandDoneMsg:
		return m.completion(msg.Generation, msg.TaskID, msg.Op, "")
	case PartialInitDoneMsg:
		return m.completion(msg.Generation, msg.Result.TaskID, msg.Op, "")
	case PartialAddDoneMsg:
		return m.completion(msg.Generation, msg.Result.TaskID, msg.Op, "")
	case ConvertHotfixDoneMsg:
		return m.completion(msg.Generation, msg.SourceTaskID, convertHotfixOp(msg.SourceTaskID, msg.TargetTaskID), "")
	case TaskAdvanceDoneMsg:
		return m.completion(msg.Generation, msg.TaskID, "Task "+msg.TaskID+" workflow", "")
	case TaskMergeDoneMsg:
		return m.completion(msg.Generation, msg.Result.TaskID, "Merge task MRs", "")
	case CloseTaskFinishedMsg:
		return m.completion(msg.Generation, m.closeTaskID(msg.Result.TaskID), "Close task", "")
	case ClosePlanReadyMsg:
		return m.completion(msg.Generation, m.closeTaskID(msg.Plan.TaskID), "Plan close task", "")
	case ValidationResultMsg:
		return m.completion(msg.Generation, msg.TaskID, "Validate task "+msg.TaskID, "")
	case TagListMsg:
		return m.completion(msg.Generation, msg.TaskID, "List tags", "")
	case ForgeResultMsg:
		return m.completion(msg.Generation, msg.TaskID, forgeOpName(msg.Op, msg.TaskID, msg.ServiceName), msg.ServiceName)
	case LazygitDoneMsg:
		return m.completion(msg.Generation, msg.TaskID, lazygitOp(msg.ServiceName), msg.ServiceName)
	case TaskMergeInspectionMsg:
		return m.completion(m.operationGeneration, msg.TaskID, "Inspect task MRs", "")
	case TaskCleanupPlanReadyMsg:
		return m.completion(msg.OperationGeneration, msg.TaskID, "Plan task cleanup for "+msg.TaskID, "")
	case TaskCleanupDoneMsg:
		return m.completion(msg.OperationGeneration, msg.TaskID, "Task cleanup for "+msg.TaskID, "")
	case ServiceFlowOverrideDoneMsg:
		return m.completion(msg.Generation, msg.TaskID, serviceFlowOp(msg.ServiceName, msg.Cleared), msg.ServiceName)
	// Task actions that can fail before their command starts.
	case modal.ForgeMergeMRMsg:
		return m.own(msg.TaskID, "Inspect task MRs", msg.ServiceName)
	case modal.ForgePipelineStatusMsg:
		return m.own(msg.TaskID, forgeOpName("pipeline_status", msg.TaskID, msg.ServiceName), msg.ServiceName)
	case modal.ForgeListIssuesMsg:
		return m.own(msg.TaskID, forgeOpName("list_issues", msg.TaskID, msg.ServiceName), msg.ServiceName)
	case panels.OpenLazygitServiceMsg:
		return m.own(msg.TaskID, lazygitOp(msg.ServiceName), msg.ServiceName)
	case panels.OpenServiceFlowDialogMsg:
		return m.own(msg.TaskID, openServiceFlowOp(msg.ServiceName), msg.ServiceName)
	case modal.LaunchMsg:
		return m.own(msg.Target.TaskID, launchOp(msg), "")
	// Background reads of one task; a superseded read is stale.
	case TaskWorkflowLoadedMsg:
		op := m.own(msg.TaskID, loadTaskWorkflowOp, "")
		op.stale = msg.Generation != m.taskWorkflowGeneration
		return op
	case ServicesLoadedMsg:
		op := m.own(msg.TaskID, loadServicesOp(msg.TaskID), "")
		op.stale = m.serviceLoadStale(msg.Load) || msg.Generation != m.taskWorkflowGeneration
		return op
	case LoadFailedMsg:
		op := m.own(msg.TaskID, msg.Op, "")
		op.stale = m.serviceLoadStale(msg.Load) || msg.TaskID != "" && msg.Generation != m.taskWorkflowGeneration
		return op
	case CloneSourceServicesLoadedMsg:
		return m.own(msg.SourceTaskID, "Load source task "+msg.SourceTaskID, "")
	}
	return m.own("", "", "")
}

func (m *Model) closeTaskID(fromResult string) string {
	if m.pendingCloseTask != nil {
		return m.pendingCloseTask.ID
	}
	return fromResult
}

func forgeOpName(op, taskID, serviceName string) string {
	if op == "create_missing_mrs" {
		return "Create missing MR/PRs for " + taskID
	}
	return "Forge " + op + " for " + serviceName
}

func lazygitOp(serviceName string) string { return "Open lazygit for " + serviceName }

func convertHotfixOp(source, target string) string {
	return "Convert hotfix " + source + " to feature task " + target
}

// noteFailure records err as the latest failure of the task the handled message belongs to, with
// a redacted snapshot of that operation's own output taken now.
func (m *Model) noteFailure(err error, services []string) {
	op := m.attributed
	defer func() { m.outputMark = m.outputPanel.Len() }()
	if op.taskID == "" || op.stale {
		return
	}
	if services == nil {
		services = op.scope()
	}
	if m.taskFailures == nil {
		m.taskFailures = make(map[string]*taskFailure)
	}
	if _, ok := m.taskFailures[op.taskID]; !ok && len(m.taskFailures) >= maxTaskFailures {
		oldest := ""
		for id, f := range m.taskFailures {
			if oldest == "" || f.seq < m.taskFailures[oldest].seq {
				oldest = id
			}
		}
		delete(m.taskFailures, oldest)
	}
	m.failureSeq++
	m.taskFailures[op.taskID] = &taskFailure{
		taskID:   op.taskID,
		op:       op.name,
		err:      logutil.RedactURLUserinfo(err.Error()),
		output:   logutil.RedactURLUserinfo(m.outputPanel.TextOf(op.tag, op.start, taskFailureOutputLines)),
		services: services,
		seq:      m.failureSeq,
	}
	// Follow the requested operation even if a different failure later takes the task slot.
	if m.pendingFailure.matches(op) {
		m.pendingFailure = m.taskFailures[op.taskID]
	}
}

// noteSuccess marks the latest or pending failure recovered when the handled message reports full
// success of the same operation covering every failed service; covered nil means the whole
// operation. Partial, skipped, blocked or waiting results must not call it.
func (m *Model) noteSuccess(covered []string) {
	op := m.attributed
	if op.taskID == "" || op.stale {
		return
	}
	if covered == nil {
		covered = op.scope()
	}
	f := m.taskFailures[op.taskID]
	if !f.matches(op) {
		if !m.pendingFailure.matches(op) {
			return
		}
		f = m.pendingFailure
	}
	if covered != nil && (f.services == nil || slices.ContainsFunc(f.services, func(s string) bool { return !slices.Contains(covered, s) })) {
		return
	}
	f.recovered = true
}

// Recovery belongs to the operation. Advice additionally requires the same current error.
func (m Model) explanationView(msg ExplanationMsg, pending *taskFailure) *modal.ExplanationModal {
	if msg.TaskID != "" {
		msg.Request.Recovered = pending != nil && pending.recovered
		current := m.taskFailures[msg.TaskID]
		sameFailure := current != nil && logutil.RedactURLUserinfo(current.op) == msg.Request.Operation && current.err == msg.Request.Error
		if !msg.Request.Recovered && !sameFailure {
			return modal.NewExplanationNotice(msg.Subject, modal.SupersededLine(msg.Request.Operation))
		}
	}
	return modal.NewExplanationModal(msg.Subject, msg.Request, msg.Explanation)
}

// scope is the services an operation is about: those declared at its start, else the service its
// result names; nil is the whole task.
func (op taskOp) scope() []string {
	if op.covers != nil {
		return op.covers
	}
	if op.service != "" {
		return []string{op.service}
	}
	return nil
}

// Used instead of global key hints while the confirmation dialog has the keyboard.
const forceCleanupNext = "Decide in the Confirm Force Cleanup dialog whether to remove the remaining local files."

func (m Model) diagnosisAction() string {
	if m.assistant != nil {
		if probe, ok := m.assistant.(interface{ Available() bool }); !ok || probe.Available() {
			return "Press E to ask AI why it failed."
		}
	}
	return diagnosticAction(m.logPath != "", "the diagnostic.")
}

func diagnosticAction(fileLog bool, detail string) string {
	if fileLog {
		return "Press L to read " + detail
	}
	return "Check stderr for " + detail
}

func (m Model) failureGuidance(err error) (cause, action string) {
	return guidance(err, guidanceContext{flow: m.flow != nil, fileLog: m.logPath != ""})
}

// failureNext is the cause and the next step reportFailure prints for err.
func (m Model) failureNext(err error) (cause, next string) {
	cause, action := m.failureGuidance(err)
	if action == "" {
		action = m.diagnosisAction()
	}
	return cause, m.inContext(action)
}

func (m *Model) reportFailure(op string, err error, attrs ...slog.Attr) {
	cause, next := m.failureNext(err)
	m.logger.LogAttrs(context.Background(), slog.LevelError, "operation failed",
		append([]slog.Attr{slog.String("op", op), slog.String("err", err.Error())}, attrs...)...)
	line := op + " failed: " + cause
	if errors.Is(err, errLauncherStart) {
		// The viewport clips the right edge. Keep the unbounded launcher label last.
		line = "Failed: " + cause + " — " + op
	}
	m.outputPanel.AppendLine(line)
	m.outputPanel.AppendLine("Next: " + next)
	m.noteFailure(err, nil)
}

func (m *Model) reportFailureNext(op string, err error, action string) {
	m.logger.Error("operation failed", "op", op, "err", err.Error())
	m.outputPanel.AppendLine(op + " failed: " + failureCause(err))
	m.outputPanel.AppendLine("Next: " + action)
	m.noteFailure(err, nil)
}

// reportReleaseTaskAddFailure reports why adding tasks to a release could not be planned. When
// task overrides deliver every selected service, the error joins them into one line that the
// viewport clips, so each skipped service gets its own line between the cause and the next step.
func (m *Model) reportReleaseTaskAddFailure(plan task.ReleaseTaskAddPlan, err error) {
	const op = "Plan adding tasks to release"
	if !errors.Is(err, task.ErrReleaseTasksAllOverridden) {
		m.reportFailure(op, err)
		return
	}
	cause, next := m.failureNext(task.ErrReleaseTasksAllOverridden)
	m.logger.Error("operation failed", "op", op, "err", err.Error())
	m.outputPanel.AppendLine(op + " failed: " + cause)
	for _, skip := range plan.Skipped {
		m.outputPanel.AppendLine(skip.TaskID + ": " + skip.String())
	}
	m.outputPanel.AppendLine("Next: " + next)
	m.noteFailure(err, nil)
}

func workflowGuidance(w *domain.WorkflowSummary) string {
	lines := []string{w.NextAction}
	for _, s := range w.Services {
		lines = append(lines, strings.TrimSpace(s.ServiceName+": "+s.Status+" "+s.Detail))
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func (m *Model) reportNext(err error) {
	_, action := m.failureGuidance(err)
	m.logger.Error("operation failed", "err", err.Error())
	if action == "" {
		action = m.diagnosisAction()
	}
	m.outputPanel.AppendLine("Next: " + m.inContext(action))
	m.noteFailure(err, nil)
}

func (m Model) inContext(action string) string {
	rest, isKey := strings.CutPrefix(action, "Press ")
	switch {
	case !isKey:
		return action
	case m.modal != nil:
		return "Press Esc to close the dialog, then press " + rest
	case m.focus == FocusTasks && m.tasksPanel.FilterActive(), m.focus == FocusServices && m.servicesPanel.FilterActive():
		return "Press Esc to leave the filter, then press " + rest
	default:
		return action
	}
}

type serviceFailure struct {
	name string
	err  error
}

func (m *Model) reportServiceNext(failures []serviceFailure, fallback string) {
	if len(failures) == 0 {
		return
	}
	if fallback == "" {
		fallback = m.diagnosisAction()
	}
	var order []string
	services := make(map[string][]string)
	for _, f := range failures {
		_, action := m.failureGuidance(f.err)
		if action == "" {
			action = fallback
		}
		m.logger.Error("service operation failed", "service", f.name, "err", f.err.Error())
		if _, seen := services[action]; !seen {
			order = append(order, action)
		}
		services[action] = append(services[action], f.name)
	}
	for _, action := range order {
		// The viewport clips long lines. Never make a service list hide the action.
		scope := strings.Join(services[action], ", ")
		if len(services[action]) > 1 && len(services[action]) == len(failures) {
			scope = "all failed services"
		}
		m.outputPanel.AppendLine("Next: " + m.inContext(action) + " (for " + scope + ")")
	}
	errs := make([]error, len(failures))
	names := make([]string, len(failures))
	for i, f := range failures {
		errs[i], names[i] = fmt.Errorf("%s: %w", f.name, f.err), f.name
	}
	m.noteFailure(errors.Join(errs...), names)
}

// closeStepFailure reports the failed steps of a close that continued past errors and returned none.
func closeStepFailure(result task.CloseTaskResult) error {
	var errs []error
	for _, step := range result.Steps {
		if step.Status == task.StepStatusFailed {
			errs = append(errs, errors.New(step.Name+": "+step.Message))
		}
	}
	return errors.Join(errs...)
}

func partialServiceFailures(result task.PartialFailureResult, fallback error) []serviceFailure {
	var failures []serviceFailure
	for _, service := range result.FailedServices {
		err := service.Cause
		if err == nil {
			err = fallback
		}
		if err != nil {
			failures = append(failures, serviceFailure{name: service.Name, err: err})
		}
	}
	return failures
}

func failureCause(err error) string {
	cause, _ := guidance(err, guidanceContext{})
	return cause
}

func (m *Model) reportTaskMerge(msg TaskMergeDoneMsg) {
	for _, line := range msg.Result.Steps {
		m.outputPanel.AppendLine(line)
	}
	switch {
	case msg.Err != nil:
		m.reportFailure("Merge task MRs", msg.Err)
	case len(msg.Result.Errs) > 0:
		failures := make([]serviceFailure, 0, len(msg.Result.Errs))
		for _, name := range slices.Sorted(maps.Keys(msg.Result.Errs)) {
			cause := msg.Result.Errs[name]
			m.outputPanel.AppendLine(name + ": " + failureCause(cause))
			failures = append(failures, serviceFailure{name: name, err: cause})
		}
		m.outputPanel.AppendLine("Merge task MRs finished with errors.")
		m.reportServiceNext(failures, "")
	default:
		if len(msg.Result.Skipped) == 0 {
			m.noteSuccess(m.mergeCoverage(msg.Result))
		}
		m.outputPanel.AppendLine("Merge task MRs done.")
	}
}

// mergeCoverage is what a fully successful merge covers: the whole task for a task merge declared
// at its start, else only the services it merged or queued.
func (m *Model) mergeCoverage(result task.TaskMergeResult) []string {
	if op := m.attributed; op.declared && op.covers == nil {
		return nil
	}
	return append(append(make([]string, 0, len(result.Merged)+len(result.Queued)), result.Merged...), result.Queued...)
}

func (m *Model) reportReleaseMerge(msg ReleaseMergeDoneMsg) {
	failed, skipped := msg.Result.Failed, msg.Result.Skipped
	if len(failed) > 0 {
		m.outputPanel.AppendLine("Merge release MRs finished with errors.")
		failures := make([]serviceFailure, 0, len(failed))
		for _, name := range failed {
			cause := msg.Result.Errs[name]
			if cause == nil {
				cause = errors.New("no cause reported")
			}
			m.outputPanel.AppendLine(name + ": " + failureCause(cause))
			failures = append(failures, serviceFailure{name: name, err: cause})
		}
		retry := ""
		if msg.Err == nil && slices.ContainsFunc(m.mgr.ReleaseEvents(msg.Release), func(ev task.ReleaseEvent) bool {
			return ev.Action == gitflow.EventActionMergeReviews && ev.Key == "M"
		}) {
			retry = "Fix the causes shown above, then press M on the release to merge again."
		}
		m.reportServiceNext(failures, retry)
	}
	switch {
	case msg.Err != nil:
		m.reportFailure("Merge release MRs", msg.Err)
	case len(skipped) > 0:
		m.outputPanel.AppendLine("Merge release MRs skipped: " + strings.Join(skipped, ", "))
	case len(failed) == 0:
		m.outputPanel.AppendLine("Merge release MRs done: " + msg.Release.ID)
	}
}
