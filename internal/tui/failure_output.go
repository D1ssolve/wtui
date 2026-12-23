package tui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/logutil"
	"github.com/D1ssolve/wtui/internal/task"
)

const (
	maxTaskFailures        = 32
	taskFailureOutputLines = 40
	loadTaskWorkflowOp     = "Load task workflow"
)

// taskFailure is the latest failure of one task, as E explains it.
type taskFailure struct {
	op, err, output string
	seq             uint64
	recovered       bool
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

func (m *Model) reportFailure(op string, err error, attrs ...slog.Attr) {
	cause, action := m.failureGuidance(err)
	m.logger.LogAttrs(context.Background(), slog.LevelError, "operation failed",
		append([]slog.Attr{slog.String("op", op), slog.String("err", err.Error())}, attrs...)...)
	m.outputPanel.AppendLine(op + " failed: " + cause)
	if action == "" {
		action = m.diagnosisAction()
	}
	m.outputPanel.AppendLine("Next: " + m.inContext(action))
	m.markFailureEnd()
}

func (m *Model) reportFailureNext(op string, err error, action string) {
	m.logger.Error("operation failed", "op", op, "err", err.Error())
	m.outputPanel.AppendLine(op + " failed: " + failureCause(err))
	m.outputPanel.AppendLine("Next: " + action)
	m.markFailureEnd()
}

// markFailureEnd starts the next failure's output after this one. A background failure while an
// operation runs leaves the mark alone, so it cannot cut that operation's own output.
func (m *Model) markFailureEnd() {
	if !m.opRunning {
		m.outputMark = m.outputPanel.Len()
	}
}

// failureStart is where the output of a failure reported now begins: where the operation that
// just finished started, or, while another operation runs, only the lines reported from here on.
func (m *Model) failureStart() int {
	if m.opRunning {
		return m.outputPanel.Len()
	}
	return m.outputMark
}

// reportTaskFailure reports like reportFailure and records the failure as the task's latest one.
func (m *Model) reportTaskFailure(taskID, op string, err error, attrs ...slog.Attr) {
	start := m.failureStart()
	m.reportFailure(op, err, attrs...)
	m.recordTaskFailure(taskID, op, err, start)
}

// recordTaskFailure snapshots the operation's output now, so later output or another task's
// failure cannot change what E explains for this task.
func (m *Model) recordTaskFailure(taskID, op string, err error, start int) {
	if taskID == "" {
		return
	}
	if m.taskFailures == nil {
		m.taskFailures = make(map[string]taskFailure)
	}
	if _, ok := m.taskFailures[taskID]; !ok && len(m.taskFailures) >= maxTaskFailures {
		oldest := ""
		for id, f := range m.taskFailures {
			if oldest == "" || f.seq < m.taskFailures[oldest].seq {
				oldest = id
			}
		}
		delete(m.taskFailures, oldest)
	}
	m.failureSeq++
	m.taskFailures[taskID] = taskFailure{
		op:     op,
		err:    logutil.RedactURLUserinfo(err.Error()),
		output: logutil.RedactURLUserinfo(m.outputPanel.TextSince(start, taskFailureOutputLines)),
		seq:    m.failureSeq,
	}
}

// recordTaskSuccess marks the task's latest failure recovered when the same operation has now succeeded.
func (m *Model) recordTaskSuccess(taskID, op string) {
	if f, ok := m.taskFailures[taskID]; ok && f.op == op {
		f.recovered = true
		m.taskFailures[taskID] = f
	}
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
	m.markFailureEnd()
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
	m.markFailureEnd()
}

// reportPartialFailure reports a partly failed init or add and records it for the task.
func (m *Model) reportPartialFailure(result task.PartialFailureResult, op string, err error, start int) {
	failures := partialServiceFailures(result, err)
	m.reportServiceNext(failures, "")
	if failed := serviceFailuresError(failures); failed != nil {
		err = failed
	}
	if err != nil {
		m.recordTaskFailure(result.TaskID, op, err, start)
	}
}

func serviceFailuresError(failures []serviceFailure) error {
	errs := make([]error, len(failures))
	for i, f := range failures {
		errs[i] = fmt.Errorf("%s: %w", f.name, f.err)
	}
	return errors.Join(errs...)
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
	start := m.failureStart()
	for _, line := range msg.Result.Steps {
		m.outputPanel.AppendLine(line)
	}
	switch {
	case msg.Err != nil:
		m.reportTaskFailure(msg.Result.TaskID, "Merge task MRs", msg.Err)
	case len(msg.Result.Errs) > 0:
		failures := make([]serviceFailure, 0, len(msg.Result.Errs))
		for _, name := range slices.Sorted(maps.Keys(msg.Result.Errs)) {
			cause := msg.Result.Errs[name]
			m.outputPanel.AppendLine(name + ": " + failureCause(cause))
			failures = append(failures, serviceFailure{name: name, err: cause})
		}
		m.outputPanel.AppendLine("Merge task MRs finished with errors.")
		m.reportServiceNext(failures, "")
		m.recordTaskFailure(msg.Result.TaskID, "Merge task MRs", serviceFailuresError(failures), start)
	default:
		m.recordTaskSuccess(msg.Result.TaskID, "Merge task MRs")
		m.outputPanel.AppendLine("Merge task MRs done.")
	}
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
