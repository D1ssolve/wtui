package task

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/tracker"
)

var ErrTrackerNotConfigured = errors.New("tracker is not configured; add a tracker: section with plugin: jira")

// A successful primary merge or selected-service close alone says nothing
// about delivery of the other services in a chained task.
func (m *manager) trackerDeliveryReady(ctx context.Context, taskID string, issue *domain.Issue) (bool, string) {
	if len(m.taskOverrides) == 0 || issue == nil || issue.Provider != domain.IssueJira {
		return true, ""
	}
	warn := func(reason string) (bool, string) {
		return false, "[tracker] " + issue.Key + ": mr_merged skipped: " + reason + "; refresh workflow and retry"
	}
	summary, err := m.TaskWorkflow(ctx, taskID)
	if err != nil {
		return warn(err.Error())
	}
	if len(summary.Services) == 0 {
		if summary.Blocker != "" {
			return warn(summary.Blocker)
		}
		return warn("no services found during delivery check")
	}
	ready := summary.Blocker == ""
	for _, row := range summary.Services {
		// TaskWorkflow converts per-service fetch and forge failures into
		// failed rows, retaining the original diagnostic in Detail.
		if row.Status == "failed" {
			return warn(row.ServiceName + ": " + row.Detail)
		}
		if row.Status != "merged" && row.Status != "none" {
			ready = false
		}
	}
	return ready, ""
}

// syncTrackerDelivery reports mr_merged once per delivered set of task heads,
// so a re-run of M after delivery does not repeat the transition. The delivery
// is recorded only after the tracker accepted it; a failure is returned as a
// warning and the next M tries again, unless the issue already sits in the
// target status: the tracker offers no transition to it, so a retry could
// never succeed.
func (m *manager) syncTrackerDelivery(ctx context.Context, taskID string, issue *domain.Issue, delivery []string) string {
	if m.tracker == nil || issue == nil || issue.Provider != domain.IssueJira {
		return ""
	}
	failed := func(err error) string {
		return "[tracker] " + issue.Key + ": mr_merged failed: " + err.Error() + "; press M again to retry the tracker update"
	}
	// reported is empty when the tracker holds the delivery, else the warning.
	reported := func() string {
		err := m.syncTracker(ctx, issue, onMRMerged, nil, nil)
		if err == nil {
			return ""
		}
		if detail, getErr := m.tracker.GetIssue(ctx, issue.Key); getErr == nil && strings.EqualFold(detail.Status, onMRMerged(m.cfg.Tracker.Transitions)) {
			return ""
		}
		return failed(err)
	}
	if len(delivery) == 0 {
		return reported()
	}
	key := strings.Join(slices.Sorted(slices.Values(delivery)), ",")
	dir := m.taskDir(taskID)
	if metadata, err := readTaskMetadata(dir); err == nil && metadata.TrackerDelivery == key {
		return ""
	}
	if warning := reported(); warning != "" {
		return warning
	}
	if err := updateTaskMetadata(dir, func(metadata *taskMetadata) { metadata.TrackerDelivery = key }); err != nil {
		return "[tracker] " + issue.Key + ": mr_merged sent but not recorded: " + err.Error() + "; the next M moves the issue again"
	}
	return ""
}

func (m *manager) ListTrackerIssues(ctx context.Context, query string) ([]tracker.Issue, error) {
	if m.tracker == nil {
		return nil, ErrTrackerNotConfigured
	}
	return m.tracker.ListIssues(ctx, query, 50)
}

func (m *manager) GetTrackerIssue(ctx context.Context, key string) (tracker.IssueDetail, error) {
	if m.tracker == nil {
		return tracker.IssueDetail{}, ErrTrackerNotConfigured
	}
	return m.tracker.GetIssue(ctx, key)
}

// syncTracker mirrors a finished wtui operation into the task's issue. It is
// best effort: the git/forge work already happened, so failures only warn;
// callers that must know whether the update landed read the returned error.
func (m *manager) syncTracker(ctx context.Context, issue *domain.Issue, pick func(config.TrackerTransitions) string, mrURLs []string, statusCh chan<- string) error {
	if m.tracker == nil || issue == nil || issue.Provider != domain.IssueJira {
		return nil
	}
	var failures []error
	warn := func(action string, err error) {
		failures = append(failures, fmt.Errorf("%s: %w", action, err))
		m.logger.WarnContext(ctx, "tracker sync failed", slog.String("issue", issue.Key), slog.String("action", action), slog.String("error", err.Error()))
		if statusCh != nil {
			sendLine(ctx, statusCh, "[tracker] "+issue.Key+": "+action+" failed: "+err.Error()+"; update the issue manually")
		}
	}
	cfg := m.cfg.Tracker
	if status := pick(cfg.Transitions); status != "" {
		if err := m.tracker.Transition(ctx, issue.Key, status); err != nil {
			warn("move to "+status, err)
		} else if statusCh != nil {
			sendLine(ctx, statusCh, "[tracker] "+issue.Key+" → "+status)
		}
	}
	if cfg.CommentMRs && len(mrURLs) > 0 {
		if err := m.tracker.Comment(ctx, issue.Key, "Merge requests:\n"+strings.Join(mrURLs, "\n")); err != nil {
			warn("comment", err)
		}
	}
	return errors.Join(failures...)
}

func onTaskCreated(t config.TrackerTransitions) string { return t.TaskCreated }
func onMROpened(t config.TrackerTransitions) string    { return t.MROpened }
func onMRMerged(t config.TrackerTransitions) string    { return t.MRMerged }
