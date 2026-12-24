package task

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/tracker"
)

var ErrTrackerNotConfigured = errors.New("tracker is not configured; add a tracker: section with plugin: jira")

// A successful primary merge or selected-service close alone says nothing
// about delivery of the other services in a chained task.
func (m *manager) trackerDeliveryReady(ctx context.Context, taskID string, issue *domain.Issue) ([]domain.ServiceWorkflow, bool, string) {
	if len(m.taskOverrides) == 0 || issue == nil || issue.Provider != domain.IssueJira {
		return nil, true, ""
	}
	warn := func(reason string) ([]domain.ServiceWorkflow, bool, string) {
		return nil, false, "[tracker] " + issue.Key + ": mr_merged skipped: " + reason + "; refresh workflow and retry"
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
	return summary.Services, ready, ""
}

// ListServices tolerates non-repository directories. A missing linked
// worktree in a delivery snapshot, however, is not proof of its removal.
func checkDeliveryServices(dir string, services []domain.Service, rows []domain.ServiceWorkflow) error {
	listed := make(map[string]bool, len(services))
	for _, svc := range services {
		if svc.Stale || svc.Branch == "" || svc.RepoPath == "" {
			return fmt.Errorf("cannot identify the branch of %s", svc.Name)
		}
		listed[svc.Name] = true
	}
	if rows != nil {
		verified := make(map[string]bool, len(rows))
		for _, row := range rows {
			if !listed[row.ServiceName] {
				return fmt.Errorf("cannot read service %s after delivery verification", row.ServiceName)
			}
			verified[row.ServiceName] = true
		}
		for name := range listed {
			if !verified[name] {
				return fmt.Errorf("delivery not verified for %s", name)
			}
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || listed[entry.Name()] {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, entry.Name(), ".git"))
		if errors.Is(err, os.ErrNotExist) || (err == nil && info.IsDir()) {
			continue // plain folder or standalone clone
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("cannot identify worktree %s", entry.Name())
	}
	return nil
}

// C and M hold the task lock through the receipt check and update. M supplies
// its inspected services; even a selected-service C must identify the whole task.
func (m *manager) reportTaskDelivery(ctx context.Context, taskID string, services []domain.Service, statusCh chan<- string) (bool, string) {
	deferred := func(err error) (bool, string) {
		return false, fmt.Sprintf("[tracker] %s: mr_merged deferred: %v; refresh the task and retry", taskID, err)
	}
	metadata, err := readTaskMetadata(m.taskDir(taskID))
	if err != nil {
		return deferred(err)
	}
	issue := metadata.Issue
	rows, ready, warning := m.trackerDeliveryReady(ctx, taskID, issue)
	if !ready || issue == nil || issue.Provider != domain.IssueJira || onMRMerged(m.cfg.Tracker.Transitions) == "" {
		return ready, warning
	}
	if services == nil {
		services, err = m.ListServices(ctx, taskID)
		if err != nil {
			return deferred(err)
		}
	}
	if err := checkDeliveryServices(m.taskDir(taskID), services, rows); err != nil {
		return deferred(err)
	}
	var delivery []string
	for _, svc := range services {
		head, err := m.git.ResolveRef(ctx, svc.RepoPath, "refs/heads/"+svc.Branch)
		if err != nil {
			return deferred(fmt.Errorf("resolve %s branch %s: %w", svc.Name, svc.Branch, err))
		}
		if head == "" {
			return deferred(fmt.Errorf("missing %s branch head %s", svc.Name, svc.Branch))
		}
		// Preserve M's existing receipt: one entry per review target.
		copies := 1
		if m.isMultiTargetReview(svc.Name, svc.Branch) {
			copies = len(appendUnique(nil, m.taskTrainTargets(svc)...))
		}
		for range copies {
			delivery = append(delivery, svc.Name+"@"+head)
		}
	}
	if len(delivery) == 0 {
		return deferred(errors.New("no service heads found"))
	}
	return true, m.syncTrackerDelivery(ctx, taskID, issue, delivery, statusCh)
}

// syncTrackerDelivery reports mr_merged once per delivered set of task heads.
// Record only after acceptance; a failure warns and the next C or M retries
// unless the issue already sits in the
// target status: the tracker offers no transition to it, so a retry could
// never succeed.
func (m *manager) syncTrackerDelivery(ctx context.Context, taskID string, issue *domain.Issue, delivery []string, statusCh chan<- string) string {
	if m.tracker == nil || issue == nil || issue.Provider != domain.IssueJira {
		return ""
	}
	failed := func(err error) string {
		return "[tracker] " + issue.Key + ": mr_merged failed: " + err.Error() + "; retry the task action to update the tracker"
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
	key := strings.Join(slices.Sorted(slices.Values(delivery)), ",")
	dir := m.taskDir(taskID)
	metadata, err := readTaskMetadata(dir)
	if err != nil {
		return failed(err)
	}
	// Cleanup can retire part of a delivered task. Keep the full receipt:
	// only a new service or a different head constitutes new work.
	previous := strings.Split(metadata.TrackerDelivery, ",")
	if !slices.ContainsFunc(delivery, func(head string) bool { return !slices.Contains(previous, head) }) {
		return ""
	}
	if warning := reported(); warning != "" {
		return warning
	}
	if err := updateTaskMetadata(dir, func(metadata *taskMetadata) { metadata.TrackerDelivery = key }); err != nil {
		return "[tracker] " + issue.Key + ": mr_merged sent but not recorded: " + err.Error() + "; verify the issue before retrying"
	}
	sendLine(ctx, statusCh, "[tracker] "+issue.Key+" → "+onMRMerged(m.cfg.Tracker.Transitions))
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
	var status string
	if pick != nil {
		status = pick(cfg.Transitions)
	}
	if status != "" {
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
