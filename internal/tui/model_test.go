package tui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tracker"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
	"github.com/D1ssolve/wtui/internal/tui/theme"
)

type mockManager struct {
	releaseEvents  []task.ReleaseEvent
	trackerIssues  []tracker.Issue
	trackerQueries []string
	trackerErr     error
	mu             sync.Mutex

	listTasksResult    []domain.Task
	listTasksErr       error
	listTasksCalls     int
	listServicesResult []domain.Service
	listServicesErr    error
	listServicesTaskID string
	listServicesCalls  int
	proposedVersions   map[string]string
	proposedVersionIDs []string
	proposedVersionErr error
	reposResult        []domain.Repo
	reposErr           error
	repoRefreshArgs    []bool

	validateTaskID string
	validateResult domain.TaskValidation
	validateErr    error

	syncTaskCalls    int
	syncTaskTaskID   string
	syncTaskStrategy task.SyncStrategy
	syncTaskErr      error
	syncServiceErr   error
	convertParams    task.ConvertHotfixParams
	convertCalls     int
	convertErr       error
	convertStatuses  []string

	listReleasesResult []domain.Release
	listReleasesErr    error
	listReleasesCalls  int

	createReleaseParams task.CreateReleaseParams
	createReleaseResult domain.Release
	createReleaseErr    error
	createReleaseCalls  int
	createReleaseDone   chan struct{}
	releasePreview      task.ReleasePreview
	finishReleaseResult domain.Release
	finishReleaseErr    error
	finishReleaseID     string
	finishReleaseCalls  int
	finishReleaseDone   chan struct{}

	pushTaskCalls       int
	pushTaskID          string
	pushTaskErr         error
	pushServiceCalls    int
	pushServiceTask     string
	pushServiceName     string
	mergeServiceTask    string
	mergeServiceName    string
	updateServiceTask   string
	updateServiceName   string
	updateTarget        string
	forgeCreateMRTitle  string
	forgeCreateMRResult task.TaskMRCreateResult

	isProtectedBranchResult map[string]bool

	cleanupPlanCalls       int
	cleanupPlanReleaseID   string
	cleanupPlanSelection   task.ReleaseCleanupSelection
	cleanupPlanResult      task.ReleaseCleanupPlan
	cleanupPlanErr         error
	cleanupExecuteCalls    int
	cleanupExecuteResult   task.ReleaseCleanupResult
	cleanupExecuteErr      error
	cleanupExecuteStatuses []string

	taskCleanupPlanCalls     int
	taskCleanupPlanTaskIDs   []string
	taskCleanupPlanRequests  []task.TaskCleanupRequest
	taskCleanupPlanResult    task.TaskCleanupPlan
	taskCleanupPlanErr       error
	taskCleanupPlanHook      func(context.Context, task.TaskCleanupRequest)
	taskCleanupExecCalls     int
	taskCleanupExecSelection []task.TaskCleanupExecutionSelection
	taskCleanupExecResult    task.TaskCleanupResult
	taskCleanupExecErr       error
	taskCleanupExecStatuses  []string

	planTaskMergeCalls          int
	planTaskMergeParams         task.CreateReleaseParams
	planTaskMergeResult         task.ReleaseTaskMergePlan
	planTaskMergeErr            error
	planTaskMergeRetryCalls     int
	planTaskMergeRetryReleaseID string
	planTaskAddTaskIDs          []string
	planTaskAddResult           task.ReleaseTaskAddPlan
	planTaskAddErr              error
	addReleaseTasksPlans        []task.ReleaseTaskAddPlan
	planTaskMergeRetryResult    task.ReleaseTaskMergePlan
	planTaskMergeRetryErr       error
	retryReleaseCalls           int
	retryTaskMergeCalls         int
	retryTaskMergeReleaseID     string
	retryTaskMergePlan          *task.ReleaseTaskMergePlan
	retryTaskMergeResult        domain.Release
	retryTaskMergeErr           error
}

var _ task.Manager = (*mockManager)(nil)

func (m *mockManager) Init(_ context.Context, _ task.InitParams) (task.PartialFailureResult, error) {
	return task.PartialFailureResult{}, nil
}

func (m *mockManager) Add(_ context.Context, _ task.AddParams) (task.PartialFailureResult, error) {
	return task.PartialFailureResult{}, nil
}

func (m *mockManager) ConvertHotfixToFeature(_ context.Context, params task.ConvertHotfixParams) error {
	m.convertParams = params
	m.convertCalls++
	for _, line := range m.convertStatuses {
		params.StatusCh <- line
	}
	return m.convertErr
}
func (m *mockManager) List(_ context.Context) ([]domain.Task, error) {
	m.listTasksCalls++
	return m.listTasksResult, m.listTasksErr
}

func (m *mockManager) ListServices(_ context.Context, taskID string) ([]domain.Service, error) {
	m.listServicesCalls++
	m.listServicesTaskID = taskID
	return m.listServicesResult, m.listServicesErr
}

func (m *mockManager) Repos(_ context.Context, refresh bool) ([]domain.Repo, error) {
	m.repoRefreshArgs = append(m.repoRefreshArgs, refresh)
	return m.reposResult, m.reposErr
}

func (m *mockManager) SyncTask(_ context.Context, taskID string, strategy task.SyncStrategy, _ chan<- string) error {
	m.syncTaskCalls++
	m.syncTaskTaskID = taskID
	m.syncTaskStrategy = strategy
	return m.syncTaskErr
}

func (m *mockManager) SyncService(_ context.Context, _, _ string, _ task.SyncStrategy, _ chan<- string) error {
	return m.syncServiceErr
}

func (m *mockManager) PushTask(_ context.Context, taskID string, _ chan<- string) error {
	m.pushTaskCalls++
	m.pushTaskID = taskID
	return m.pushTaskErr
}

func (m *mockManager) PushService(_ context.Context, taskID, serviceName string, _ chan<- string) error {
	m.pushServiceCalls++
	m.pushServiceTask = taskID
	m.pushServiceName = serviceName
	return nil
}

func (m *mockManager) StashService(_ context.Context, _, _ string, _, _ bool) error { return nil }

func (m *mockManager) RemoveService(_ context.Context, _, _ string, _ bool) error { return nil }

func (m *mockManager) TaskFlow(context.Context, string) (*gitflow.ResolvedGitFlow, error) {
	return gitflow.Resolve(nil)
}

func (m *mockManager) ServiceFlowOverrides(context.Context, string) (map[string]gitflow.TaskServiceOverride, error) {
	return nil, nil
}
func (m *mockManager) ServiceRemoteBranches(context.Context, string, string) ([]string, error) {
	return nil, nil
}
func (m *mockManager) SetServiceFlowOverride(context.Context, string, string, gitflow.TaskServiceOverride) error {
	return nil
}
func (m *mockManager) ClearServiceFlowOverride(context.Context, string, string) error {
	return nil
}

func (m *mockManager) ValidateTask(_ context.Context, taskID string) (domain.TaskValidation, error) {
	m.validateTaskID = taskID
	return m.validateResult, m.validateErr
}

func (m *mockManager) PlanCloseTask(_ context.Context, _ string) (task.ClosePlan, error) {
	return task.ClosePlan{}, nil
}

func (m *mockManager) CloseTask(_ context.Context, _ task.CloseTaskParams) (task.CloseTaskResult, error) {
	return task.CloseTaskResult{}, nil
}

func (m *mockManager) ScanPrunableTasks(_ context.Context) ([]domain.PruneCandidate, error) {
	return nil, nil
}

func (m *mockManager) ListTags(_ context.Context, _ string) ([]domain.TagInfo, error) {
	return nil, nil
}

func (m *mockManager) ProposeReleaseVersions(_ context.Context, taskIDs []string) (map[string]string, error) {
	m.proposedVersionIDs = append([]string(nil), taskIDs...)
	return m.proposedVersions, m.proposedVersionErr
}

func (m *mockManager) ForgeCreateMissingMRs(_ context.Context, _ string, title string, _ bool, descriptions ...string) (task.TaskMRCreateResult, error) {
	m.forgeCreateMRTitle = title
	return m.forgeCreateMRResult, nil
}

func (m *mockManager) ForgePipelineStatus(_ context.Context, _, _ string, _ string) ([]forge.PipelineStatus, error) {
	return nil, nil
}

func (m *mockManager) ListTrackerIssues(_ context.Context, query string) ([]tracker.Issue, error) {
	m.trackerQueries = append(m.trackerQueries, query)
	return m.trackerIssues, m.trackerErr
}

func (m *mockManager) GetTrackerIssue(_ context.Context, key string) (tracker.IssueDetail, error) {
	for _, issue := range m.trackerIssues {
		if issue.Key == key {
			return tracker.IssueDetail{Issue: issue, Description: "details of " + key}, m.trackerErr
		}
	}
	return tracker.IssueDetail{}, errors.New("issue not found: " + key)
}

func (m *mockManager) ForgeListIssues(_ context.Context, _, _ string, _ forge.ListIssuesParams) ([]forge.IssueInfo, error) {
	return nil, nil
}

func (m *mockManager) ListReleases(_ context.Context) ([]domain.Release, error) {
	m.listReleasesCalls++
	return m.listReleasesResult, m.listReleasesErr
}

func (m *mockManager) GetRelease(_ context.Context, _ string) (domain.Release, error) {
	return domain.Release{}, nil
}

func (m *mockManager) CreateRelease(_ context.Context, params task.CreateReleaseParams) (domain.Release, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.createReleaseCalls++
	m.createReleaseParams = params
	if m.createReleaseDone != nil {
		close(m.createReleaseDone)
	}
	return m.createReleaseResult, m.createReleaseErr
}

func (m *mockManager) FinalizeRelease(_ context.Context, params task.FinishReleaseParams) (domain.Release, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.finishReleaseCalls++
	m.finishReleaseID = params.ReleaseID
	if m.finishReleaseDone != nil {
		close(m.finishReleaseDone)
	}
	return m.finishReleaseResult, m.finishReleaseErr
}

func (m *mockManager) InspectTaskMerge(_ context.Context, taskID string) (task.TaskMergeInspection, error) {
	return task.TaskMergeInspection{TaskID: taskID}, nil
}

func (m *mockManager) MergeTaskMRs(_ context.Context, taskID string) (task.TaskMergeResult, error) {
	return task.TaskMergeResult{TaskID: taskID}, nil
}

func (m *mockManager) MergeServiceMR(_ context.Context, taskID, serviceName string, _ ...task.MRSelection) (task.TaskMergeResult, error) {
	m.mergeServiceTask = taskID
	m.mergeServiceName = serviceName
	return task.TaskMergeResult{TaskID: taskID, Merged: []string{serviceName}}, nil
}

func (m *mockManager) TaskWorkflow(_ context.Context, _ string) (domain.WorkflowSummary, error) {
	return domain.WorkflowSummary{}, nil
}

func (m *mockManager) PromoteRelease(_ context.Context, releaseID string, _ chan<- string) (domain.Release, error) {
	return domain.Release{ID: releaseID}, nil
}

func (m *mockManager) InspectReleaseMerge(_ context.Context, releaseID string) (task.ReleaseMergeInspection, error) {
	return task.ReleaseMergeInspection{ReleaseID: releaseID}, nil
}

func (m *mockManager) MergeReleaseMRs(_ context.Context, releaseID string, _ chan<- string) (domain.Release, task.ReleaseMergeResult, error) {
	return domain.Release{ID: releaseID}, task.ReleaseMergeResult{ReleaseID: releaseID}, nil
}

func (m *mockManager) IsProtectedBranch(_ context.Context, branch string) bool {
	if m.isProtectedBranchResult != nil {
		return m.isProtectedBranchResult[branch]
	}
	return false
}

func (m *mockManager) BuildReleasePreview(_ context.Context, _ map[string]string) (task.ReleasePreview, error) {
	return m.releasePreview, nil
}

func (m *mockManager) RetryRelease(_ context.Context, _ string) (domain.Release, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.retryReleaseCalls++
	return domain.Release{}, nil
}

func (m *mockManager) PlanReleaseTaskMerges(_ context.Context, params task.CreateReleaseParams) (task.ReleaseTaskMergePlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.planTaskMergeCalls++
	m.planTaskMergeParams = params
	return m.planTaskMergeResult, m.planTaskMergeErr
}

func (m *mockManager) PlanReleaseTaskMergeRetry(_ context.Context, releaseID string) (task.ReleaseTaskMergePlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.planTaskMergeRetryCalls++
	m.planTaskMergeRetryReleaseID = releaseID
	return m.planTaskMergeRetryResult, m.planTaskMergeRetryErr
}

func (m *mockManager) RetryReleaseTaskMerges(_ context.Context, releaseID string, plan *task.ReleaseTaskMergePlan) (domain.Release, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.retryTaskMergeCalls++
	m.retryTaskMergeReleaseID = releaseID
	m.retryTaskMergePlan = plan
	return m.retryTaskMergeResult, m.retryTaskMergeErr
}

func (m *mockManager) PlanReleaseTaskAdd(_ context.Context, _ string, taskIDs []string) (task.ReleaseTaskAddPlan, error) {
	m.planTaskAddTaskIDs = taskIDs
	return m.planTaskAddResult, m.planTaskAddErr
}

func (m *mockManager) AddReleaseTasks(_ context.Context, plan task.ReleaseTaskAddPlan, _ chan<- string) (domain.Release, error) {
	m.addReleaseTasksPlans = append(m.addReleaseTasksPlans, plan)
	return domain.Release{ID: plan.ReleaseID}, nil
}

func (m *mockManager) RejectRelease(_ context.Context, _ string) (domain.Release, error) {
	return domain.Release{}, nil
}

func (m *mockManager) RemoveRelease(_ context.Context, _ string) error { return nil }
func (m *mockManager) PlanReleaseCleanup(_ context.Context, releaseID string, selection task.ReleaseCleanupSelection) (task.ReleaseCleanupPlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupPlanCalls++
	m.cleanupPlanReleaseID = releaseID
	m.cleanupPlanSelection = selection
	return m.cleanupPlanResult, m.cleanupPlanErr
}

func (m *mockManager) ExecuteReleaseCleanup(_ context.Context, _ task.ReleaseCleanupPlan, statusCh chan<- string) (task.ReleaseCleanupResult, error) {
	m.cleanupExecuteCalls++
	for _, line := range m.cleanupExecuteStatuses {
		statusCh <- line
	}
	return m.cleanupExecuteResult, m.cleanupExecuteErr
}

func (m *mockManager) PlanTaskCleanup(ctx context.Context, request task.TaskCleanupRequest) (task.TaskCleanupPlan, error) {
	if m.taskCleanupPlanHook != nil {
		m.taskCleanupPlanHook(ctx, request)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.taskCleanupPlanCalls++
	m.taskCleanupPlanTaskIDs = append(m.taskCleanupPlanTaskIDs, request.TaskID)
	m.taskCleanupPlanRequests = append(m.taskCleanupPlanRequests, request)
	return m.taskCleanupPlanResult, m.taskCleanupPlanErr
}

func (m *mockManager) ExecuteTaskCleanup(_ context.Context, _ task.TaskCleanupPlan, statusCh chan<- string, selections ...task.TaskCleanupExecutionSelection) (task.TaskCleanupResult, error) {
	m.taskCleanupExecCalls++
	m.taskCleanupExecSelection = append(m.taskCleanupExecSelection, selections...)
	for _, line := range m.taskCleanupExecStatuses {
		statusCh <- line
	}
	return m.taskCleanupExecResult, m.taskCleanupExecErr
}

func (m *mockManager) ForceTaskCleanup(_ context.Context, taskID string, _ bool, _ chan<- string) (task.TaskCleanupResult, error) {
	return task.TaskCleanupResult{TaskID: taskID}, nil
}

func newTestConfig() *config.Config {
	cfg := &config.Config{
		RootDir:          "/tmp/wtui-test",
		TasksRoot:        "/tmp/wtui-test/.tasks",
		Editor:           "code",
		DiscoveryDepth:   4,
		OutputPanelLines: 12,
		LogLevel:         "INFO",
	}
	effective, err := cfg.Effective()
	if err != nil {
		panic(err)
	}
	return effective
}

func newTestModel(t *testing.T, mgr task.Manager) Model {
	t.Helper()
	m, err := New(newTestConfig(), mgr, slog.Default())
	if err != nil {
		t.Fatalf("tui.New: unexpected error: %v", err)
	}
	return m
}

func newTestModelWithOptions(t *testing.T, mgr task.Manager, opts Options) Model {
	t.Helper()
	m, err := NewWithOptions(newTestConfig(), mgr, slog.Default(), opts)
	if err != nil {
		t.Fatalf("tui.NewWithOptions: unexpected error: %v", err)
	}
	return m
}

func sendWindowSize(m Model, w, h int) Model {
	updated, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return updated.(Model)
}

func newLazygitUpdateTestModel(t *testing.T, mgr task.Manager) Model {
	t.Helper()
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 1000, 40)
	m.outputPanel.SetSize(1000, 12)
	return m
}

func stripANSIForModel(s string) string {
	var result strings.Builder
	inEscape := false
	for _, r := range s {
		if r == '\x1b' {
			inEscape = true
			continue
		}
		if inEscape {
			if r == 'm' {
				inEscape = false
			}
			continue
		}
		result.WriteRune(r)
	}
	return result.String()
}

func TestModelInit(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	if m.focus != FocusTasks {
		t.Errorf("initial focus: expected FocusTasks (%d), got %d", FocusTasks, m.focus)
	}
	if m.mgr == nil {
		t.Error("mgr must not be nil after construction")
	}
	if m.cfg == nil {
		t.Error("cfg must not be nil after construction")
	}
	if m.logger == nil {
		t.Error("logger must not be nil after construction")
	}
	if m.ready {
		t.Error("model must not be ready before receiving the first WindowSizeMsg")
	}
}

func TestNewWithOptions_SetsLazygitAvailable(t *testing.T) {
	m, err := NewWithOptions(newTestConfig(), &mockManager{}, slog.Default(), Options{LazygitAvailable: true})
	if err != nil {
		t.Fatalf("NewWithOptions: unexpected error: %v", err)
	}

	if !m.lazygitAvailable {
		t.Fatal("lazygitAvailable = false, want true")
	}
}

func TestNew_DefaultsLazygitUnavailable(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	if m.lazygitAvailable {
		t.Fatal("lazygitAvailable = true, want false")
	}
}

func TestNew_NilCfg_ReturnsError(t *testing.T) {
	_, err := New(nil, &mockManager{}, slog.Default())
	if err == nil {
		t.Fatal("expected error when cfg is nil, got nil")
	}
}

func TestNew_NilMgr_ReturnsError(t *testing.T) {
	_, err := New(newTestConfig(), nil, slog.Default())
	if err == nil {
		t.Fatal("expected error when mgr is nil, got nil")
	}
}

func TestNew_NilLogger_ReturnsError(t *testing.T) {
	_, err := New(newTestConfig(), &mockManager{}, nil)
	if err == nil {
		t.Fatal("expected error when logger is nil, got nil")
	}
}

func TestView_BeforeWindowSize_ReturnsLoading(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	view := m.View().Content
	if view != "Loading..." {
		t.Errorf("View() before WindowSizeMsg: expected %q, got %q", "Loading...", view)
	}
}

func TestUpdate_WindowSizeMsg_SetsReady(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	if !m.ready {
		t.Error("model should be ready after receiving WindowSizeMsg")
	}
	if m.width != 120 {
		t.Errorf("width: expected 120, got %d", m.width)
	}
	if m.height != 40 {
		t.Errorf("height: expected 40, got %d", m.height)
	}
}

func TestView_AfterWindowSize_NotLoading(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	view := m.View().Content
	if view == "Loading..." {
		t.Error("View() after WindowSizeMsg must not return 'Loading...'")
	}
}

func TestView_DoesNotRenderBackgroundColors(t *testing.T) {

	m := newTestModel(t, &mockManager{})
	m.tasksPanel.SetTasks([]domain.Task{{ID: "ITPR-209", Phase: "feature"}})
	m.servicesPanel.SetServices("ITPR-209", []domain.Service{{Name: "subsvc", Branch: "feature/ITPR-209"}})
	workflow := &domain.WorkflowSummary{
		Steps:    []domain.WorkflowStep{{Phase: domain.TaskWorkflowMR, Label: "MR", State: "now"}},
		Services: []domain.ServiceWorkflow{{ServiceName: "subsvc", Status: "ready"}},
	}
	m.servicesPanel.SetWorkflow(workflow)
	m.releasesPanel.SetReleases([]domain.Release{{ID: "release-1", Status: domain.ReleaseStatusPrepared, Version: "1.0.0"}})
	m.releasesPanel.SetWorkflow(workflow)
	m = sendWindowSize(m, 140, 40)

	// Keycaps are the only surface allowed a background (DESIGN.md §7).
	background := regexp.MustCompile(`48;2;(\d+;\d+;\d+)`)
	keycap := background.FindStringSubmatch(theme.Keycaps("x"))
	if keycap == nil {
		t.Fatal("keycap must render a background")
	}

	views := map[string]string{"services": m.View().Content}
	m.setFocus(FocusReleases)
	views["releases"] = m.View().Content
	for name, view := range views {
		for _, match := range background.FindAllStringSubmatch(view, -1) {
			if match[1] != keycap[1] {
				t.Errorf("%s view contains non-keycap ANSI background %s", name, match[1])
			}
		}
	}
}

func TestView_AfterWindowSize_RendersOnlyActiveRightPane(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 140, 40)

	view := stripANSIForModel(m.View().Content)
	if !strings.Contains(view, "SERVICES") || !strings.Contains(view, "RELEASES") {
		t.Fatalf("tab strip should show both right panes, got %q", view)
	}
	if strings.Contains(view, "No releases yet") {
		t.Fatalf("default right pane should be services only, got %q", view)
	}
	m.setFocus(FocusReleases)
	view = stripANSIForModel(m.View().Content)
	if !strings.Contains(view, "No releases yet") {
		t.Fatalf("release right pane should render, got %q", view)
	}
}

func TestRecalculateDimensions_UsesFullTerminalHeight(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	for _, height := range []int{24, 40, 60} {
		m = sendWindowSize(m, 120, height)
		view := m.View().Content
		got := lipgloss.Height(view)
		if got != height {
			t.Errorf("View() height for terminal %d = %d, want %d", height, got, height)
		}
	}
}

func TestView_WideUsesExactTerminalDimensions(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 140, 40)
	view := m.View().Content
	if got := lipgloss.Width(view); got != 140 {
		t.Fatalf("view width = %d, want 140", got)
	}
	if got := lipgloss.Height(view); got != 40 {
		t.Fatalf("view height = %d, want 40", got)
	}
}

func TestView_NarrowStacksTasksBeforeServices(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.tasksPanel.SetTasks([]domain.Task{{ID: "IIPR-596", Phase: "feature"}})
	m.servicesPanel.SetServices("IIPR-596", []domain.Service{{Name: "paymentservice"}})
	m = sendWindowSize(m, 70, 30)

	view := stripANSIForModel(m.View().Content)
	tasksAt := strings.Index(view, "TASKS")
	servicesAt := strings.Index(view, "SERVICES")
	if tasksAt < 0 || servicesAt < 0 || tasksAt >= servicesAt {
		t.Fatalf("narrow composition order = %q", view)
	}
}

func TestView_ReferenceFixturesKeepHierarchyAndDimensions(t *testing.T) {
	for _, size := range []struct {
		width  int
		height int
	}{{160, 42}, {100, 30}, {70, 26}} {
		m := newTestModelWithOptions(t, &mockManager{}, Options{Version: "v0.4.0"})
		m.tasksPanel.SetTasks([]domain.Task{{ID: "IIPR-596", Phase: "feature"}})
		m.servicesPanel.SetServices("IIPR-596", []domain.Service{{
			Name: "paymentservice", Branch: "feature/IIPR-596", RepoPath: "/dev/IIPR-596/services/paymentservice",
		}})
		m = sendWindowSize(m, size.width, size.height)

		view := m.View().Content
		if lipgloss.Width(view) != size.width || lipgloss.Height(view) != size.height {
			t.Fatalf("%dx%d fixture rendered %dx%d (header=%d tasks=%d services=%d output=%d footer=%d)",
				size.width, size.height, lipgloss.Width(view), lipgloss.Height(view),
				lipgloss.Height(renderHeader(m)), lipgloss.Height(m.tasksPanel.View()), lipgloss.Height(m.servicesPanel.View()),
				lipgloss.Height(m.outputPanel.View()), lipgloss.Height(renderFooter(m)))
		}
		plain := stripANSIForModel(view)
		for _, want := range []string{"wtui", "TASKS", "IIPR-596", "paymentservice", "OUTPUT"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("%dx%d fixture missing %q", size.width, size.height, want)
			}
		}
	}
}

func TestInit_ReturnsCmd(t *testing.T) {
	mgr := &mockManager{}
	m := newTestModel(t, mgr)

	cmd := m.Init()
	if cmd == nil {
		t.Error("Init() must return a non-nil tea.Cmd")
	}
	runBatchCommands(cmd())
	if mgr.listReleasesCalls != 1 {
		t.Fatalf("ListReleases calls = %d, want 1", mgr.listReleasesCalls)
	}
}

func TestLoadReposCmdUsesCachedReposByDefault(t *testing.T) {
	mgr := &mockManager{reposResult: []domain.Repo{{Name: "api", Path: "/repo/api"}}}
	msg := loadReposCmd(mgr, false)()
	loaded, ok := msg.(ReposLoadedMsg)
	if !ok {
		t.Fatalf("expected ReposLoadedMsg, got %T", msg)
	}
	if loaded.Err != nil {
		t.Fatalf("ReposLoadedMsg err = %v", loaded.Err)
	}
	if len(mgr.repoRefreshArgs) != 1 || mgr.repoRefreshArgs[0] {
		t.Fatalf("repo refresh args = %v, want [false]", mgr.repoRefreshArgs)
	}
}

func TestLoadReposCmdForceRefreshesRepos(t *testing.T) {
	mgr := &mockManager{reposResult: []domain.Repo{{Name: "fresh", Path: "/repo/fresh"}}}
	msg := loadReposCmd(mgr, true)()
	loaded, ok := msg.(ReposLoadedMsg)
	if !ok {
		t.Fatalf("expected ReposLoadedMsg, got %T", msg)
	}
	if loaded.Err != nil {
		t.Fatalf("ReposLoadedMsg err = %v", loaded.Err)
	}
	if len(mgr.repoRefreshArgs) != 1 || !mgr.repoRefreshArgs[0] {
		t.Fatalf("repo refresh args = %v, want [true]", mgr.repoRefreshArgs)
	}
}

func TestUpdate_QuitKey_ReturnsQuit(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("Ctrl+C must return a cmd")
	}

	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Errorf("Ctrl+C cmd must produce tea.QuitMsg, got %T", msg)
	}
}

func TestUpdate_Tab_CyclesFocusForward(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	if m.focus != FocusTasks {
		t.Fatalf("expected FocusTasks initially, got %v", m.focus)
	}

	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = updated.(Model)
	if m.focus != FocusServices {
		t.Errorf("after Tab: expected FocusServices, got %v", m.focus)
	}

	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = updated.(Model)
	if m.focus != FocusOutput {
		t.Errorf("after Tab×2: expected FocusOutput, got %v", m.focus)
	}

	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = updated.(Model)
	if m.focus != FocusTasks {
		t.Errorf("after Tab×3: expected FocusTasks, got %v", m.focus)
	}

	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = updated.(Model)
	if m.focus != FocusServices {
		t.Errorf("after Tab×4: expected FocusServices, got %v", m.focus)
	}
}

func TestUpdate_HelpKey_OpensHelpModal(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	updated, _ := m.Update(sendKey("?"))
	m = updated.(Model)
	if m.modal == nil {
		t.Fatal("'?' must open a modal")
	}
	if _, ok := m.modal.(*modal.HelpOverlay); !ok {
		t.Errorf("expected *modal.HelpOverlay, got %T", m.modal)
	}
}

func TestUpdate_KeyR_OnTasksOpensRider(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.tasksPanel.SetTasks([]domain.Task{{ID: "IN-222", Dir: "/tmp/IN-222"}})

	_, cmd := m.Update(sendKey("R"))
	if cmd == nil {
		t.Fatal("R on Tasks must return RiderTaskMsg command")
	}
	msg := cmd()
	if _, ok := msg.(panels.RiderTaskMsg); !ok {
		t.Fatalf("R on Tasks must emit RiderTaskMsg, got %T", msg)
	}
}

func releaseFolderTestModel(t *testing.T, dir string) Model {
	t.Helper()
	m := newLazygitUpdateTestModel(t, &mockManager{})
	m.tasksPanel.SetTasks([]domain.Task{{ID: "unrelated-task", Dir: t.TempDir()}})
	m.releasesPanel.SetReleases([]domain.Release{{ID: "first", Dir: t.TempDir()}, {ID: "selected", Dir: dir}})
	m.setFocus(FocusReleases)
	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	return updated.(Model)
}

func TestUpdate_ReleaseFolderActions_TargetAndDuplicateGuard(t *testing.T) {
	for _, key := range []string{"O", "R"} {
		t.Run(key, func(t *testing.T) {
			executable, record := fakeIDE(t, "rider")
			t.Setenv("PATH", filepath.Dir(executable)+string(os.PathListSeparator)+os.Getenv("PATH"))
			dir := t.TempDir()
			m := releaseFolderTestModel(t, dir)
			m.cfg.Editor = executable
			updated, dispatch := m.Update(sendKey(key))
			if dispatch == nil {
				t.Fatal("key did not dispatch release action")
			}
			m = updated.(Model)
			action := dispatch()
			updated, launch := m.Update(action)
			m = updated.(Model)
			if launch == nil || !m.opRunning {
				t.Fatal("action did not start operation")
			}
			if _, duplicate := m.Update(action); duplicate != nil {
				t.Fatal("duplicate action launched while busy")
			}
			done := runProcessTestCmd(t, launch)
			if done.Err != nil {
				t.Fatal(done.Err)
			}
			wantIDE := executable
			if key == "R" {
				wantIDE = "rider"
			}
			if !strings.Contains(done.Op, "Open "+wantIDE+" for release selected") {
				t.Fatalf("wrong executable/identity: %q", done.Op)
			}
			got, err := os.ReadFile(record)
			if err != nil || string(got) != "1\n"+dir+"\n"+dir+"\n" {
				t.Fatalf("launch record = %q, err=%v", got, err)
			}
			updated, _ = m.Update(done)
			if updated.(Model).opRunning {
				t.Fatal("completion left operation running")
			}
		})
	}
}

func TestUpdate_ReleaseFolderActions_Guards(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block func(*Model)
	}{
		{"empty", func(m *Model) { m.releasesPanel.SetReleases(nil) }},
		{"unfocused", func(m *Model) { m.setFocus(FocusOutput) }},
		{"busy", func(m *Model) { m.opRunning = true }},
		{"cleanup planning", func(m *Model) { m.releaseCleanupRequest = &releaseCleanupRequest{} }},
		{"cleanup preview", func(m *Model) { m.pendingReleaseCleanupPlan = &task.ReleaseCleanupPlan{} }},
		{"cleanup executing", func(m *Model) { m.releaseCleanupExecuting = 1 }},
		{"modal", func(m *Model) { m.modal = modal.NewHelpOverlay(nil) }},
		{"shell", func(m *Model) { m.shellInput = &shellInputState{} }},
		{"logs", func(m *Model) { m.logOverlay = NewLogOverlay("", 80, 24, "") }},
		{"pipeline", func(m *Model) { m.pipelineView = NewPipelineView("api", forge.PipelineStatus{}, 80, 24) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range []string{"O", "I"} {
				m := releaseFolderTestModel(t, t.TempDir())
				rel := *m.releasesPanel.SelectedRelease()
				tc.block(&m)
				if _, cmd := m.Update(sendKey(key)); cmd != nil {
					t.Fatalf("%s dispatched blocked key", key)
				}
				var action tea.Msg = panels.OpenReleaseEditorMsg{ReleaseID: rel.ID, ReleaseDir: rel.Dir}
				if key == "I" {
					action = panels.OpenReleaseRiderMsg{ReleaseID: rel.ID, ReleaseDir: rel.Dir}
				}
				if _, cmd := m.Update(action); cmd != nil {
					t.Fatalf("%s accepted blocked message", key)
				}
			}
		})
	}
}

func TestUpdate_ReleaseFolderActions_AllStatusesAllowManifestOnly(t *testing.T) {
	for _, status := range []domain.ReleaseStatus{
		domain.ReleaseStatusDraft, domain.ReleaseStatusValidating, domain.ReleaseStatusMerging,
		domain.ReleaseStatusBranching, domain.ReleaseStatusPushing, domain.ReleaseStatusPrepared,
		domain.ReleaseStatusAwaitingMasterMerge, domain.ReleaseStatusMasterMerged, domain.ReleaseStatusSyncingDevelop,
		domain.ReleaseStatusTagging, domain.ReleaseStatusReleased, domain.ReleaseStatusFailed, domain.ReleaseStatusRejected,
	} {
		t.Run(string(status), func(t *testing.T) {
			dir := t.TempDir()
			m := releaseFolderTestModel(t, dir)
			m.releasesPanel.SetReleases([]domain.Release{{ID: "selected", Dir: dir, Status: status}})
			updated, cmd := m.Update(panels.OpenReleaseEditorMsg{ReleaseID: "selected", ReleaseDir: dir})
			if cmd == nil || !updated.(Model).opRunning {
				t.Fatal("manifest-only release action rejected")
			}
		})
	}
}

func TestUpdate_KeyO_OnTasksPreservesWorkspaceAction(t *testing.T) {
	m := releaseFolderTestModel(t, t.TempDir())
	m.setFocus(FocusTasks)
	selected := m.tasksPanel.SelectedTask()
	_, cmd := m.Update(sendKey("O"))
	if cmd == nil {
		t.Fatal("missing task workspace action")
	}
	if got, want := cmd(), (panels.CodeWorkspaceTaskMsg{TaskID: selected.ID, TaskDir: selected.Dir}); got != want {
		t.Fatalf("action = %#v, want %#v", got, want)
	}
}

func TestUpdate_ReleaseFolderActions_StaleSelection(t *testing.T) {
	for _, key := range []string{"O", "R"} {
		for _, changeDir := range []bool{false, true} {
			m := releaseFolderTestModel(t, t.TempDir())
			_, dispatch := m.Update(sendKey(key))
			if dispatch == nil {
				t.Fatal("missing action")
			}
			action := dispatch()
			if changeDir {
				m.releasesPanel.SetReleases([]domain.Release{{ID: "selected", Dir: t.TempDir()}})
			} else {
				updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
				m = updated.(Model)
			}
			if _, cmd := m.Update(action); cmd != nil {
				t.Fatalf("accepted stale action: key=%s changedDir=%v", key, changeDir)
			}
		}
	}
}

func TestUpdate_ReleaseFolderActions_ErrorRecovery(t *testing.T) {
	for _, failure := range []string{"empty", "missing directory", "missing executable", "exit"} {
		t.Run(failure, func(t *testing.T) {
			executable, record := fakeIDE(t, "editor")
			workingExecutable := executable
			dir := t.TempDir()
			switch failure {
			case "empty":
				dir = ""
			case "missing directory":
				dir = filepath.Join(dir, "missing")
			case "missing executable":
				executable = filepath.Join(dir, "missing-editor")
			case "exit":
				t.Setenv("WTUI_TEST_IDE_EXIT", "7")
			}
			m := releaseFolderTestModel(t, dir)
			m.cfg.Editor = executable
			action := panels.OpenReleaseEditorMsg{ReleaseID: "selected", ReleaseDir: dir}
			updated, cmd := m.Update(action)
			m = updated.(Model)
			if cmd == nil || !m.opRunning {
				t.Fatal("missing launch/preflight operation")
			}
			done := runProcessTestCmd(t, cmd)
			if done.Err == nil {
				t.Fatal("expected error completion")
			}
			updated, _ = m.Update(done)
			m = updated.(Model)
			view := stripANSIForModel(m.outputPanel.View())
			for _, want := range []string{"selected", executable, dir, "failed:", done.Err.Error()} {
				if !strings.Contains(view, want) {
					t.Fatalf("output missing %q: %s", want, view)
				}
			}
			if m.opRunning || strings.Contains(view, " done.") {
				t.Fatalf("failure left busy/success state: %s", view)
			}
			if _, tick := m.Update(m.spinner.Tick()); tick != nil {
				t.Fatal("spinner kept ticking after error completion")
			}
			if _, err := os.Stat(record); failure != "exit" && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("preflight failure launched process: %v", err)
			}
			m.cfg.Editor = workingExecutable
			t.Setenv("WTUI_TEST_IDE_EXIT", "0")
			if failure == "empty" || failure == "missing directory" {
				dir = t.TempDir()
				m.releasesPanel.SetReleases([]domain.Release{{ID: "selected", Dir: dir}})
			}
			updated, dispatch := m.Update(sendKey("O"))
			m = updated.(Model)
			if dispatch == nil {
				t.Fatal("next key blocked after completion")
			}
			updated, retry := m.Update(dispatch())
			m = updated.(Model)
			if retry == nil || !m.opRunning {
				t.Fatal("next action did not start operation")
			}
			done = runProcessTestCmd(t, retry)
			if done.Err != nil {
				t.Fatalf("recovery launch failed: %v", done.Err)
			}
			updated, _ = m.Update(done)
			m = updated.(Model)
			if m.opRunning || !strings.Contains(stripANSIForModel(m.outputPanel.View()), done.Op+" done.") {
				t.Fatal("recovery completion did not report success and clear busy state")
			}
			if _, tick := m.Update(m.spinner.Tick()); tick != nil {
				t.Fatal("spinner kept ticking after recovery")
			}
			want := "1\n" + dir + "\n" + dir + "\n"
			if failure == "exit" {
				want += want
			}
			if got, err := os.ReadFile(record); err != nil || string(got) != want {
				t.Fatalf("recovery launch records = %q, err=%v, want %q", got, err, want)
			}
		})
	}
}

func TestUpdate_HelpKey_AfterResize_AllowsScrollToBottom(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 80, 10)

	updated, _ := m.Update(sendKey("?"))
	m = updated.(Model)
	if m.modal == nil {
		t.Fatal("'?' must open a modal")
	}

	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	m = updated.(Model)

	view := stripANSIForModel(m.modal.View())
	if !strings.Contains(view, hint("[Esc] or [?] to close")) {
		t.Fatalf("scrolled help view must show bottom close hint, got: %q", view)
	}
	if strings.Contains(view, "Keyboard Shortcuts") {
		t.Fatalf("scrolled help view should not contain top title, got: %q", view)
	}
}

func TestUpdate_CloseModalMsg_NilsModal(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	updated, _ := m.Update(sendKey("?"))
	m = updated.(Model)
	if m.modal == nil {
		t.Fatal("precondition failed: modal should be open")
	}

	updated, _ = m.Update(modal.CloseModalMsg{})
	m = updated.(Model)
	if m.modal != nil {
		t.Error("CloseModalMsg must set modal to nil")
	}
}

func TestUpdate_OpenInitDialogMsg_OpensInitDialog(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	m.repos = []domain.Repo{{Name: "svc1", Path: "/tmp/svc1"}}

	updated, _ := m.Update(panels.OpenInitDialogMsg{})
	m = updated.(Model)
	if m.modal == nil {
		t.Fatal("OpenInitDialogMsg must open a modal")
	}
	if _, ok := m.modal.(*modal.InitDialog); !ok {
		t.Errorf("expected *modal.InitDialog, got %T", m.modal)
	}
}

func TestNewWithOptions_InitKeyDrivesDialogAndEmptyHint(t *testing.T) {
	prev := initTaskKey
	initTaskKey = key.NewBinding(key.WithKeys("Z"))
	t.Cleanup(func() { initTaskKey = prev })

	press := func(m Model, k string) Model {
		updated, cmd := m.Update(keyMsgFor(k))
		m = updated.(Model)
		if cmd != nil {
			if msg, ok := cmd().(panels.OpenInitDialogMsg); ok {
				updated, _ = m.Update(msg)
				m = updated.(Model)
			}
		}
		return m
	}
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	m.repos = []domain.Repo{{Name: "svc1", Path: "/tmp/svc1"}}

	if view := stripANSIForModel(m.View().Content); !strings.Contains(view, "Press [Z]") || strings.Contains(view, "[i]") {
		t.Fatalf("empty Tasks panel must name the init binding, got %q", view)
	}
	if after := press(m, "i"); after.modal != nil {
		t.Fatalf("default i must not open a dialog once init is rebound, got %T", after.modal)
	}
	if _, ok := press(m, "Z").modal.(*modal.InitDialog); !ok {
		t.Fatal("the rebound init key must open the init dialog")
	}
}

func TestUpdate_OpenCloneDialogMsg_LoadsSourceServices(t *testing.T) {
	mgr := &mockManager{
		listServicesResult: []domain.Service{{Name: "api", Branch: "feature/SOURCE-1"}},
	}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(panels.OpenCloneDialogMsg{TaskID: "SOURCE-1"})
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("OpenCloneDialogMsg must return cmd to load source services")
	}
	msg := cmd()
	loaded, ok := msg.(CloneSourceServicesLoadedMsg)
	if !ok {
		t.Fatalf("expected CloneSourceServicesLoadedMsg, got %T", msg)
	}
	if loaded.SourceTaskID != "SOURCE-1" {
		t.Errorf("SourceTaskID = %q, want SOURCE-1", loaded.SourceTaskID)
	}
	if mgr.listServicesTaskID != "SOURCE-1" {
		t.Errorf("ListServices taskID = %q, want SOURCE-1", mgr.listServicesTaskID)
	}
	if !strings.Contains(m.outputPanel.View(), "Loading source task SOURCE-1 services for clone") {
		t.Fatalf("output should mention loading clone source, got %q", m.outputPanel.View())
	}
}

func TestUpdate_CloneSourceServicesLoadedMsg_OpensCloneInitDialog(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, _ := m.Update(CloneSourceServicesLoadedMsg{
		SourceTaskID: "SOURCE-1",
		Services:     []domain.Service{{Name: "api", Branch: "feature/SOURCE-1"}},
	})
	m = updated.(Model)

	d, ok := m.modal.(*modal.InitDialog)
	if !ok {
		t.Fatalf("expected clone init dialog, got %T", m.modal)
	}
	view := d.View()
	if !strings.Contains(view, "feature/SOURCE-1") {
		t.Fatalf("clone dialog should show source branch, got %q", view)
	}
}

func TestUpdate_CloneSourceServicesLoadedMsg_MismatchedBranchesShowsError(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, _ := m.Update(CloneSourceServicesLoadedMsg{
		SourceTaskID: "SOURCE-1",
		Services: []domain.Service{
			{Name: "api", Branch: "feature/SOURCE-1"},
			{Name: "worker", Branch: "feature/OTHER"},
		},
	})
	m = updated.(Model)

	if m.modal == nil {
		t.Fatal("model should still open dialog so user can choose a valid subset")
	}
	if !strings.Contains(stripANSIForModel(m.modal.View()), "selected source services must share one branch") {
		t.Fatalf("dialog should show mismatch error, got %q", m.modal.View())
	}
}

func TestUpdate_OpenInitDialogMsg_NoRepos_Pending(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(panels.OpenInitDialogMsg{})
	m = updated.(Model)
	if m.modal != nil {
		t.Fatal("modal must be nil when repos not loaded yet")
	}
	if !m.initDialogPending {
		t.Fatal("initDialogPending must be true")
	}
	if cmd == nil {
		t.Fatal("must return a cmd to load repos")
	}
	if !strings.Contains(m.outputPanel.View(), "Loading repository cache for init dialog...") {
		t.Fatalf("output should mention deferred init repo load, got %q", m.outputPanel.View())
	}
}

func TestUpdate_OpenAddServiceMsg_NoRepos_Pending(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(panels.OpenAddServiceMsg{TaskID: "IN-1", ExistingServices: []string{"api"}})
	m = updated.(Model)
	if m.modal != nil {
		t.Fatal("modal must be nil when repos are not loaded yet")
	}
	if m.addDialogPending == nil {
		t.Fatal("addDialogPending must be set")
	}
	if cmd == nil {
		t.Fatal("must return command to load repos")
	}
	if !strings.Contains(m.outputPanel.View(), "Loading repository cache for add service dialog...") {
		t.Fatalf("output should mention deferred add service repo load, got %q", m.outputPanel.View())
	}
}

func TestUpdate_ReposLoadedMsg_OpensPendingAddDialog(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.addDialogPending = &panels.OpenAddServiceMsg{TaskID: "IN-1"}

	updated, _ := m.Update(ReposLoadedMsg{Repos: []domain.Repo{{Name: "api", Path: "/repo/api"}}})
	m = updated.(Model)
	if m.addDialogPending != nil {
		t.Fatal("addDialogPending should be cleared")
	}
	if _, ok := m.modal.(*modal.AddDialog); !ok {
		t.Fatalf("expected AddDialog, got %T", m.modal)
	}
}

func TestUpdate_ReposLoadedMsg_ErrorKeepsExistingRepos(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.repos = []domain.Repo{{Name: "old", Path: "/repo/old"}}

	updated, _ := m.Update(ReposLoadedMsg{Err: &mockError{msg: "scan failed"}})
	m = updated.(Model)
	if len(m.repos) != 1 || m.repos[0].Name != "old" {
		t.Fatalf("repos should be preserved on error, got %#v", m.repos)
	}
	if !strings.Contains(m.outputPanel.View(), "scan failed") {
		t.Fatalf("output should contain refresh error, got %q", m.outputPanel.View())
	}
}

func TestUpdate_RefreshKeyStartsTaskAndRepoRefresh(t *testing.T) {
	mgr := &mockManager{}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(sendKey("r"))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("refresh key must return command")
	}
	if !strings.Contains(m.outputPanel.View(), "Refreshing tasks and repository cache...") {
		t.Fatalf("output should mention tasks and repository cache refresh, got %q", m.outputPanel.View())
	}
	runBatchCommands(cmd())
	if mgr.listReleasesCalls != 1 {
		t.Fatalf("refresh should load releases once, got %d", mgr.listReleasesCalls)
	}
}

func TestUpdate_OpenConfigModalMsg_OpensConfigModal(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	updated, _ := m.Update(panels.OpenConfigModalMsg{})
	m = updated.(Model)
	if m.modal == nil {
		t.Fatal("OpenConfigModalMsg must open a modal")
	}

	cm, ok := m.modal.(*modal.ConfigModal)
	if !ok {
		t.Fatalf("expected *modal.ConfigModal, got %T", m.modal)
	}

	view := cm.View()
	if !strings.Contains(view, m.cfg.Editor) {
		t.Errorf("config modal view should contain editor %q", m.cfg.Editor)
	}
}

func TestUpdate_FocusServicesMsg_SwitchesFocus(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	updated, _ := m.Update(panels.FocusServicesMsg{TaskID: "IN-0001"})
	m = updated.(Model)
	if m.focus != FocusServices {
		t.Errorf("FocusServicesMsg: expected FocusServices, got %v", m.focus)
	}
}

func TestUpdate_FocusTasksMsg_SwitchesFocus(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	updated, _ := m.Update(panels.FocusServicesMsg{TaskID: "IN-0001"})
	m = updated.(Model)

	updated, _ = m.Update(panels.FocusTasksMsg{})
	m = updated.(Model)
	if m.focus != FocusTasks {
		t.Errorf("FocusTasksMsg: expected FocusTasks, got %v", m.focus)
	}
}

func TestUpdate_TasksLoadedMsg_UpdatesPanel(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	tasks := []domain.Task{{ID: "IN-1111"}, {ID: "IN-2222"}}
	updated, _ := m.Update(TasksLoadedMsg{Tasks: tasks})
	m = updated.(Model)

	view := m.tasksPanel.View()
	if !strings.Contains(view, "IN-1111") {
		t.Errorf("tasks panel view should contain IN-1111 after TasksLoadedMsg")
	}
	if !strings.Contains(view, "IN-2222") {
		t.Errorf("tasks panel view should contain IN-2222 after TasksLoadedMsg")
	}
}

func TestUpdate_CommandDoneMsg_WithError_AppendsError(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.opRunning = true

	updated, _ := m.Update(CommandDoneMsg{Op: "Sync task IN-1", Err: &mockError{"something went wrong"}})
	m = updated.(Model)

	if m.opRunning {
		t.Error("opRunning must be false after CommandDoneMsg")
	}

	view := m.outputPanel.View()
	if !strings.Contains(view, "Sync task IN-1 failed: something went wrong") {
		t.Errorf("output panel should contain contextual error message after CommandDoneMsg with error, got %q", view)
	}
}

func TestUpdate_CommandDoneMsg_NoError_AppendsOperationDone(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.opRunning = true

	updated, _ := m.Update(CommandDoneMsg{Op: "Push task IN-1", Err: nil})
	m = updated.(Model)

	if m.opRunning {
		t.Error("opRunning must be false after CommandDoneMsg")
	}

	view := m.outputPanel.View()
	if !strings.Contains(view, "Push task IN-1 done.") {
		t.Errorf("output panel should contain contextual done message after successful CommandDoneMsg, got %q", view)
	}
}

func TestUpdate_QKeyInTasksFocus_IsNoOp(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.tasksPanel.SetTasks([]domain.Task{{ID: "ZA-553", Phase: "feature", ParentID: ""}})

	beforeOutput := m.outputPanel.View()
	updated, cmd := m.Update(sendKey("Q"))
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("Q in tasks focus must be no-op and return nil cmd")
	}
	if m.modal != nil {
		t.Fatalf("Q in tasks focus must not open modal, got %T", m.modal)
	}
	if got := m.outputPanel.View(); got != beforeOutput {
		t.Fatalf("Q in tasks focus must not append output, before=%q after=%q", beforeOutput, got)
	}
}

func TestUpdate_RefreshCompletionLogsTasksAndRepos(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.refreshing = true

	updated, _ := m.Update(TasksLoadedMsg{Tasks: []domain.Task{{ID: "IN-1"}}})
	m = updated.(Model)
	if !strings.Contains(m.outputPanel.View(), "Tasks refreshed.") {
		t.Fatalf("output should contain task refresh completion, got %q", m.outputPanel.View())
	}
	if !m.refreshing {
		t.Fatal("refreshing should remain true until repos load")
	}

	updated, _ = m.Update(ReposLoadedMsg{Repos: []domain.Repo{{Name: "api", Path: "/repo/api"}}})
	m = updated.(Model)
	if !strings.Contains(m.outputPanel.View(), "Repository cache refreshed.") {
		t.Fatalf("output should contain repo refresh completion, got %q", m.outputPanel.View())
	}
	if m.refreshing {
		t.Fatal("refreshing should reset after repos load")
	}
}

func TestUpdate_ReleasesLoadedMsg_UpdatesReleasesPanel(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	releases := []domain.Release{{ID: "rel-1", Status: domain.ReleaseStatusDraft, CreatedAt: time.Now().UTC()}}

	updated, _ := m.Update(ReleasesLoadedMsg{Releases: releases})
	m = updated.(Model)

	if selected := m.releasesPanel.SelectedRelease(); selected == nil || selected.ID != "rel-1" {
		t.Fatalf("expected releases panel selected rel-1, got %+v", selected)
	}
}

func TestUpdate_FocusReleasesAndNewRelease_OpensCreateReleaseDialog(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.tasks = []domain.Task{{ID: "ZA-1", Phase: "feature", Services: []domain.Service{{Name: "api"}}}}

	updated, _ := m.Update(sendKey("3"))
	m = updated.(Model)
	if m.focus != FocusReleases {
		t.Fatalf("focus = %v, want FocusReleases", m.focus)
	}

	updated, cmd := m.Update(sendKey("N"))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("N should emit open create release dialog command when releases focused")
	}
	openMsg := cmd()
	open, ok := openMsg.(panels.OpenCreateReleaseDialogMsg)
	if !ok {
		t.Fatalf("expected OpenCreateReleaseDialogMsg, got %T", openMsg)
	}

	updated, _ = m.Update(open)
	m = updated.(Model)
	if _, ok := m.modal.(*modal.CreateReleaseDialog); !ok {
		t.Fatalf("expected CreateReleaseDialog modal, got %T", m.modal)
	}
}

func TestUpdate_CreateRelease_IntegratedOverlayFlow(t *testing.T) {
	long := "\x1b[31m" + strings.Repeat("界🙂é", 30) + "\x1b[0m\n\tcontinued"
	tasks := make([]domain.Task, 100)
	versions := make(map[string]string, 40)
	for i := range tasks {
		tasks[i] = domain.Task{ID: fmt.Sprintf("TASK-%03d-%s", i, long), Phase: "feature"}
	}
	for i := range 40 {
		name := fmt.Sprintf("svc-%02d-%s", i, long)
		tasks[0].Services = append(tasks[0].Services, domain.Service{Name: name})
		versions[name] = "1.2.3"
	}
	mgr := &mockManager{proposedVersions: versions}
	m := sendWindowSize(newTestModel(t, mgr), 120, 40)
	update := func(msg tea.Msg) tea.Cmd {
		t.Helper()
		updated, cmd := m.Update(msg)
		m = updated.(Model)
		return cmd
	}
	requireView := func(wants ...string) {
		t.Helper()
		view := stripANSIForModel(m.View().Content)
		for _, want := range wants {
			if !strings.Contains(view, want) {
				t.Fatalf("Model.View missing %q: %s", want, view)
			}
		}
	}
	resizeMatrix := func(phase string) {
		t.Helper()
		for _, size := range [][2]int{{120, 40}, {80, 24}, {40, 12}, {20, 5}, {1, 1}, {0, 0}, {0, 24}, {80, 0}} {
			update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			view := m.View().Content
			if size[0] == 0 || size[1] == 0 {
				if view != "" || !m.ready {
					t.Fatalf("%s: ready zero-size view = %q, ready=%v", phase, view, m.ready)
				}
			} else if w, h := lipgloss.Size(view); view == "" || w > size[0] || h > size[1] {
				t.Fatalf("%s: Model.View %dx%d exceeds %v or is empty: %q", phase, w, h, size, view)
			}
			if size[0] < 40 || size[1] < 12 {
				for _, key := range []tea.Msg{tea.PasteMsg{Content: "changed"}, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}} {
					if cmd := update(key); cmd != nil {
						t.Fatalf("%s: tiny input emitted command", phase)
					}
				}
			}
		}
		update(tea.WindowSizeMsg{Width: 120, Height: 40})
	}
	update(TasksLoadedMsg{Tasks: tasks})
	update(sendKey("3"))
	open := update(sendKey("N"))
	if open == nil {
		t.Fatal("N did not dispatch dialog opening")
	}
	update(open())
	if _, ok := m.modal.(*modal.CreateReleaseDialog); !ok {
		t.Fatalf("modal = %T, want CreateReleaseDialog", m.modal)
	}
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	requireView("Select at least one root feature task")
	resizeMatrix("task error")
	update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	update(sendKey("/"))
	update(tea.PasteMsg{Content: "tAsK-099"})
	if cmd := update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("search Enter advanced to versions")
	}
	update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	resizeMatrix("filtered selection")
	requireView("Search: tAsK-099", "1-1/1 of 100; 2 selected", "▸ [x] TASK-099")
	update(sendKey("/"))
	update(tea.PasteMsg{Content: "-missing"})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	requireView("No matches.", "2 selected")
	wantIDs := []string{tasks[0].ID, tasks[99].ID}
	loadVersions := func() {
		t.Helper()
		cmd := update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatal("next did not request versions")
		}
		request, ok := cmd().(modal.RequestReleaseVersionsMsg)
		if !ok || !slices.Equal(request.TaskIDs, wantIDs) {
			t.Fatalf("version request = %#v, want IDs %v", request, wantIDs)
		}
		load := update(request)
		if load == nil {
			t.Fatal("Model did not load versions")
		}
		update(load())
		if !slices.Equal(mgr.proposedVersionIDs, wantIDs) {
			t.Fatalf("manager received IDs %v", mgr.proposedVersionIDs)
		}
		requireView("Enter Versions", "/40 services", "1.2.3")
	}
	loadVersions()
	update(tea.KeyPressMsg{Code: tea.KeyEsc})
	resizeMatrix("back to tasks")
	requireView("Search: tAsK-099-missing", "No matches.", "2 selected")
	update(sendKey("/"))
	if cmd := update(tea.KeyPressMsg{Code: tea.KeyEsc}); cmd != nil {
		t.Fatal("search Esc closed dialog")
	}
	requireView("▸ [x] TASK-000")
	update(sendKey("k"))
	requireView("▸ [x] TASK-099")
	update(sendKey("j"))
	requireView("▸ [x] TASK-000")
	loadVersions()
	update(tea.PasteMsg{Content: "Release 界"})
	update(tea.KeyPressMsg{Code: tea.KeyUp})
	update(tea.KeyPressMsg{Code: tea.KeyDelete})
	update(tea.PasteMsg{Content: "bad"})
	if cmd := update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("invalid version submitted")
	}
	resizeMatrix("version error")
	requireView("Title: Release 界", "▶ svc-39", "Version: bad", "Invalid semver")
	update(tea.KeyPressMsg{Code: tea.KeyDelete})
	update(tea.PasteMsg{Content: "2.0.0"})
	update(tea.KeyPressMsg{Code: tea.KeyTab})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	update(tea.PasteMsg{Content: "Description 界🙂"})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	update(tea.PasteMsg{Content: "second line"})
	resizeMatrix("description draft")
	requireView("Tag description", "second line", hint("[Ctrl+S] save"))
	update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	cmd := update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("valid versions did not submit")
	}
	submit, ok := cmd().(modal.SubmitCreateReleaseMsg)
	wantVersions := maps.Clone(versions)
	lastService := tasks[0].Services[39].Name
	wantVersions[lastService] = "2.0.0"
	if !ok || !slices.Equal(submit.TaskIDs, wantIDs) || submit.Title != "Release 界" || !maps.Equal(submit.Versions, wantVersions) ||
		!maps.Equal(submit.TagDescriptions, map[string]string{lastService: "Description 界🙂\nsecond line"}) {
		t.Fatalf("submit lost selection or edited values: %#v", submit)
	}
	update(submit)
	if _, ok := m.modal.(*modal.ReleaseExecuteConfirmDialog); !ok || m.pendingReleaseSubmit == nil || mgr.createReleaseCalls != 0 {
		t.Fatal("submit must reach confirmation without executing release")
	}
}

func TestUpdate_SubmitCreateRelease_OpensExecuteConfirmModal(t *testing.T) {
	mgr := &mockManager{
		createReleaseResult: domain.Release{ID: "rel-1", CreatedAt: time.Now().UTC()},
		releasePreview: task.ReleasePreview{Rows: []task.ReleasePreviewRow{{
			ServiceName: "api", Version: "1.2.3", Tag: "v1.2.3",
		}}},
	}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(modal.SubmitCreateReleaseMsg{
		Title:           "August release",
		TaskIDs:         []string{"ZA-1"},
		Versions:        map[string]string{"api": "1.2.3"},
		TagDescriptions: map[string]string{"api": "Fix retry after timeout"},
	})
	m = updated.(Model)

	if m.opRunning {
		t.Fatal("submit create release should not start operation before confirm")
	}
	if cmd != nil {
		t.Fatal("submit create release should not return command before confirm")
	}
	if _, ok := m.modal.(*modal.ReleaseExecuteConfirmDialog); !ok {
		t.Fatalf("expected ReleaseExecuteConfirmDialog, got %T", m.modal)
	}
	if m.pendingReleaseSubmit == nil {
		t.Fatal("pending release submit should be stored")
	}
	if view := m.modal.View(); !strings.Contains(view, "August release") || !strings.Contains(view, "Fix retry after timeout") {
		t.Fatalf("confirm modal missing release metadata: %s", view)
	}
}

func TestUpdate_ConfirmReleaseExecute_StartsOperation(t *testing.T) {
	mgr := &mockManager{
		createReleaseResult: domain.Release{ID: "rel-1", CreatedAt: time.Now().UTC()},
		createReleaseDone:   make(chan struct{}),
	}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.pendingReleaseSubmit = &modal.SubmitCreateReleaseMsg{
		Title: "August release", TaskIDs: []string{"ZA-1"}, Versions: map[string]string{"api": "1.2.3"},
		TagDescriptions: map[string]string{"api": "Fix retry after timeout"},
	}
	m.modal = modal.NewReleaseExecuteConfirmDialog("August release", []string{"ZA-1"}, map[string]string{"api": "1.2.3"}, task.ReleasePreview{})

	updated, cmd := m.Update(modal.ConfirmReleaseExecuteMsg{
		Title: "August release", TaskIDs: []string{"ZA-1"}, Versions: map[string]string{"api": "1.2.3"},
		TagDescriptions: map[string]string{"api": "Fix retry after timeout"},
	})
	m = updated.(Model)

	if !m.opRunning {
		t.Fatal("confirm release execute should set opRunning=true")
	}
	if cmd == nil {
		t.Fatal("confirm release execute should return command")
	}
	if !strings.Contains(m.outputPanel.View(), "Creating release from selected tasks") {
		t.Fatalf("output should include create release start line, got %q", m.outputPanel.View())
	}
	if m.pendingReleaseSubmit != nil {
		t.Fatal("pending release submit should be cleared after confirm")
	}

	select {
	case <-mgr.createReleaseDone:
	case <-time.After(2 * time.Second):
		t.Fatal("CreateRelease was not called")
	}

	mgr.mu.Lock()
	calls := mgr.createReleaseCalls
	params := mgr.createReleaseParams
	mgr.mu.Unlock()

	if calls != 1 {
		t.Fatalf("CreateRelease calls = %d, want 1", calls)
	}
	if !params.StartImmediately {
		t.Fatal("CreateRelease StartImmediately should be true after confirm")
	}
	if params.Title != "August release" {
		t.Fatalf("Title = %q", params.Title)
	}
	if params.ServiceTagDescriptions["api"] != "Fix retry after timeout" {
		t.Fatalf("ServiceTagDescriptions = %#v", params.ServiceTagDescriptions)
	}
}

func TestUpdate_ConfirmReleaseExecute_WithoutPendingSubmit_DoesNotExecute(t *testing.T) {
	mgr := &mockManager{createReleaseResult: domain.Release{ID: "rel-1", CreatedAt: time.Now().UTC()}}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.modal = modal.NewReleaseExecuteConfirmDialog("", []string{"ZA-1"}, map[string]string{"api": "1.2.3"}, task.ReleasePreview{})

	updated, cmd := m.Update(modal.ConfirmReleaseExecuteMsg{TaskIDs: []string{"ZA-1"}, Versions: map[string]string{"api": "1.2.3"}})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("confirm release execute without pending submit must not return command")
	}
	if m.opRunning {
		t.Fatal("confirm release execute without pending submit must not set opRunning")
	}
	if mgr.createReleaseCalls != 0 {
		t.Fatalf("create release should not execute, got calls=%d", mgr.createReleaseCalls)
	}
}

func TestUpdate_ConfirmReleaseExecute_WithWrongActiveModal_DoesNotExecute(t *testing.T) {
	mgr := &mockManager{createReleaseResult: domain.Release{ID: "rel-1", CreatedAt: time.Now().UTC()}}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.pendingReleaseSubmit = &modal.SubmitCreateReleaseMsg{TaskIDs: []string{"ZA-1"}, Versions: map[string]string{"api": "1.2.3"}}
	m.modal = nil

	updated, cmd := m.Update(modal.ConfirmReleaseExecuteMsg{TaskIDs: []string{"ZA-1"}, Versions: map[string]string{"api": "1.2.3"}})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("confirm release execute with wrong active modal must not return command")
	}
	if m.opRunning {
		t.Fatal("confirm release execute with wrong active modal must not set opRunning")
	}
	if mgr.createReleaseCalls != 0 {
		t.Fatalf("create release should not execute, got calls=%d", mgr.createReleaseCalls)
	}
}

func TestUpdate_ConfirmReleaseExecute_WithMismatchedTaskIDs_DoesNotExecute(t *testing.T) {
	mgr := &mockManager{createReleaseResult: domain.Release{ID: "rel-1", CreatedAt: time.Now().UTC()}}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.pendingReleaseSubmit = &modal.SubmitCreateReleaseMsg{TaskIDs: []string{"ZA-1"}, Versions: map[string]string{"api": "1.2.3"}}
	m.modal = modal.NewReleaseExecuteConfirmDialog("", []string{"ZA-1"}, map[string]string{"api": "1.2.3"}, task.ReleasePreview{})

	updated, cmd := m.Update(modal.ConfirmReleaseExecuteMsg{TaskIDs: []string{"ZA-2"}, Versions: map[string]string{"api": "1.2.3"}})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("confirm release execute with mismatched task IDs must not return command")
	}
	if m.opRunning {
		t.Fatal("confirm release execute with mismatched task IDs must not set opRunning")
	}
	if mgr.createReleaseCalls != 0 {
		t.Fatalf("create release should not execute, got calls=%d", mgr.createReleaseCalls)
	}
}

func TestUpdate_ConfirmReleaseExecute_WithMismatchedVersions_DoesNotExecute(t *testing.T) {
	mgr := &mockManager{createReleaseResult: domain.Release{ID: "rel-1", CreatedAt: time.Now().UTC()}}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.pendingReleaseSubmit = &modal.SubmitCreateReleaseMsg{TaskIDs: []string{"ZA-1"}, Versions: map[string]string{"api": "1.2.3"}}
	m.modal = modal.NewReleaseExecuteConfirmDialog("", []string{"ZA-1"}, map[string]string{"api": "1.2.3"}, task.ReleasePreview{})

	updated, cmd := m.Update(modal.ConfirmReleaseExecuteMsg{TaskIDs: []string{"ZA-1"}, Versions: map[string]string{"api": "1.2.4"}})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("confirm release execute with mismatched versions must not return command")
	}
	if m.opRunning {
		t.Fatal("confirm release execute with mismatched versions must not set opRunning")
	}
	if mgr.createReleaseCalls != 0 {
		t.Fatalf("create release should not execute, got calls=%d", mgr.createReleaseCalls)
	}
}

func TestUpdate_CreateReleaseDone_AppendsOutputAndRefreshesReleases(t *testing.T) {
	mgr := &mockManager{}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.opRunning = true

	updated, cmd := m.Update(CreateReleaseDoneMsg{Release: domain.Release{ID: "rel-2"}})
	m = updated.(Model)
	if m.opRunning {
		t.Fatal("create release done should clear opRunning")
	}
	if !strings.Contains(m.outputPanel.View(), "Release prepared: rel-2 — run Finish Release after regression testing.") {
		t.Fatalf("output should include create release done line, got %q", m.outputPanel.View())
	}
	if cmd == nil {
		t.Fatal("create release done should trigger releases refresh command")
	}
	_ = cmd()
	if mgr.listReleasesCalls != 1 {
		t.Fatalf("create completion should refresh releases once, got %d", mgr.listReleasesCalls)
	}
}

func TestUpdate_CreateDone_SelectsCreatedItemAfterReload(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, _ := m.Update(CreateReleaseDoneMsg{Release: domain.Release{ID: "rel-2"}})
	m = updated.(Model)
	updated, _ = m.Update(ReleasesLoadedMsg{Releases: []domain.Release{{ID: "rel-1"}, {ID: "rel-2"}}})
	m = updated.(Model)
	if got := m.releasesPanel.SelectedRelease(); got == nil || got.ID != "rel-2" {
		t.Fatalf("selected release = %+v, want rel-2", got)
	}

	m.pendingInitParams = &task.InitParams{TaskID: "T-2"}
	updated, _ = m.Update(CommandDoneMsg{Op: "Init task T-2"})
	m = updated.(Model)
	updated, _ = m.Update(TasksLoadedMsg{Tasks: []domain.Task{{ID: "T-1"}, {ID: "T-2"}}})
	m = updated.(Model)
	if got := m.tasksPanel.SelectedTask(); got == nil || got.ID != "T-2" {
		t.Fatalf("selected task = %+v, want T-2", got)
	}
}

func TestUpdate_FinishReleaseDoneMsg_Success_AppendsDoneAndReloads(t *testing.T) {
	mgr := &mockManager{}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.opRunning = true

	updated, cmd := m.Update(ReleaseActionDoneMsg{Action: "finalize", Release: domain.Release{ID: "rel-1"}})
	m = updated.(Model)

	if m.opRunning {
		t.Fatal("FinishReleaseDoneMsg should clear opRunning")
	}
	if !strings.Contains(m.outputPanel.View(), "Finalize release done: rel-1") {
		t.Fatalf("output should include finish done line, got %q", m.outputPanel.View())
	}
	if cmd == nil {
		t.Fatal("FinishReleaseDoneMsg should trigger releases refresh command")
	}
	msg := cmd()
	if _, ok := msg.(ReleasesLoadedMsg); !ok {
		t.Fatalf("expected ReleasesLoadedMsg, got %T", msg)
	}
}

func TestUpdate_FinishReleaseDoneMsg_Error_AppendsFailureAndReloads(t *testing.T) {
	mgr := &mockManager{}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.opRunning = true

	updated, cmd := m.Update(ReleaseActionDoneMsg{Action: "finalize", Release: domain.Release{ID: "rel-1"}, Err: &mockError{msg: "tag push failed"}})
	m = updated.(Model)

	if m.opRunning {
		t.Fatal("FinishReleaseDoneMsg should clear opRunning")
	}
	if !strings.Contains(m.outputPanel.View(), "Finalize release failed: tag push failed") {
		t.Fatalf("output should include finish failure line, got %q", m.outputPanel.View())
	}
	if cmd == nil {
		t.Fatal("FinishReleaseDoneMsg should trigger releases refresh command")
	}
	msg := cmd()
	if _, ok := msg.(ReleasesLoadedMsg); !ok {
		t.Fatalf("expected ReleasesLoadedMsg, got %T", msg)
	}
}

func TestUpdate_ServicesLoadedMsg_DoesNotAppendCompletionLog(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.refreshing = true

	updated, cmd := m.Update(ServicesLoadedMsg{TaskID: "IN-1", Services: []domain.Service{{Name: "api"}}})
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("services result must not trigger duplicate workflow load")
	}
	if strings.Contains(m.outputPanel.View(), "Services loaded for task IN-1.") {
		t.Fatalf("services load should not append noisy completion log, got %q", m.outputPanel.View())
	}
}

func TestUpdate_ServicesLoadedMsg_IgnoresStaleTaskAndGeneration(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	m.tasksPanel.SetTasks([]domain.Task{{ID: "TASK-2"}})
	m.servicesPanel.SetServices("TASK-2", []domain.Service{{Name: "api"}})
	m.taskWorkflowGeneration = 2

	updated, _ := m.Update(ServicesLoadedMsg{TaskID: "TASK-1", Generation: 1, Services: []domain.Service{{Name: "stale"}}})
	m = updated.(Model)
	if svc := m.servicesPanel.SelectedService(); svc != nil && svc.Name == "stale" {
		t.Fatal("stale task services must not overwrite current services")
	}

	updated, _ = m.Update(ServicesLoadedMsg{TaskID: "TASK-2", Generation: 1, Services: []domain.Service{{Name: "old-gen"}}})
	m = updated.(Model)
	if svc := m.servicesPanel.SelectedService(); svc != nil && svc.Name == "old-gen" {
		t.Fatal("old generation services for current task must not overwrite current services")
	}

	updated, _ = m.Update(ServicesLoadedMsg{TaskID: "TASK-2", Generation: 2, Services: []domain.Service{{Name: "current"}}})
	m = updated.(Model)
	if svc := m.servicesPanel.SelectedService(); svc == nil || svc.Name != "current" {
		t.Fatalf("current generation services must be applied, got %#v", svc)
	}
}

func TestUpdate_ServicesLoadedMsg_ClearSelectionClearsServices(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	m.tasksPanel.SetTasks([]domain.Task{{ID: "TASK-1"}})
	m.servicesPanel.SetServices("TASK-1", []domain.Service{{Name: "api"}})

	m.tasksPanel.SetTasks([]domain.Task{})
	updated, _ := m.Update(TasksLoadedMsg{Tasks: []domain.Task{}})
	m = updated.(Model)
	if m.servicesPanel.TaskID() != "" || len(m.servicesPanel.Services()) != 0 {
		t.Fatalf("empty selection must clear services, got taskID=%q services=%d", m.servicesPanel.TaskID(), len(m.servicesPanel.Services()))
	}
}

func TestUpdate_TaskSelectionChangedMsg_ClearsServicesImmediately(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	m.tasksPanel.SetTasks([]domain.Task{{ID: "TASK-1"}, {ID: "TASK-2"}})
	m.servicesPanel.SetServices("TASK-1", []domain.Service{{Name: "api"}})

	updated, _ := m.Update(panels.TaskSelectionChangedMsg{TaskID: "TASK-1"})
	m = updated.(Model)
	if m.servicesPanel.TaskID() != "" || len(m.servicesPanel.Services()) != 0 {
		t.Fatalf("stale selection change must keep current services, got taskID=%q services=%d", m.servicesPanel.TaskID(), len(m.servicesPanel.Services()))
	}

	updated, _ = m.Update(sendKey("j"))
	m = updated.(Model)
	updated, _ = m.Update(panels.TaskSelectionChangedMsg{TaskID: "TASK-2"})
	m = updated.(Model)
	if m.servicesPanel.TaskID() != "" || len(m.servicesPanel.Services()) != 0 {
		t.Fatalf("selection change must clear services immediately, got taskID=%q services=%d", m.servicesPanel.TaskID(), len(m.servicesPanel.Services()))
	}
}

func TestUpdate_TaskWorkflowLoadedMsg_IgnoresStaleTask(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	m.tasksPanel.SetTasks([]domain.Task{{ID: "TASK-2"}})
	m.servicesPanel.SetServices("TASK-2", []domain.Service{{Name: "api"}})

	m.taskWorkflowGeneration = 2
	updated, _ := m.Update(TaskWorkflowLoadedMsg{TaskID: "TASK-1", Generation: 1, Workflow: domain.WorkflowSummary{NextAction: "stale action"}})
	m = updated.(Model)
	if strings.Contains(m.View().Content, "stale action") {
		t.Fatal("stale workflow must not reach the view")
	}

	updated, _ = m.Update(TaskWorkflowLoadedMsg{TaskID: "TASK-2", Generation: 2, Workflow: domain.WorkflowSummary{NextAction: "merge now"}})
	m = updated.(Model)
	if !strings.Contains(m.View().Content, "merge now") {
		t.Fatal("selected task workflow must reach the workflow strip")
	}
}

func TestUpdate_ForgeMergeMRMsg_InspectsSelectedService(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	m.setFocus(FocusServices)
	m.servicesPanel.SetServices("TASK-1", []domain.Service{{Name: "api"}})

	updated, cmd := m.Update(modal.ForgeMergeMRMsg{TaskID: "TASK-1", ServiceName: "api"})
	m = updated.(Model)
	if cmd == nil || m.mergeInspection == nil || m.mergeInspection.serviceName != "api" {
		t.Fatalf("merge inspection = %#v, cmd nil = %v", m.mergeInspection, cmd == nil)
	}
}

func TestUpdate_ServiceMergeInspection_ConfirmsOnlySelectedService(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	m.setFocus(FocusServices)
	m.servicesPanel.SetServices("TASK-1", []domain.Service{{Name: "api"}, {Name: "worker"}})
	m.mergeInspectionGeneration = 1
	m.mergeInspection = &mergeInspectionRequest{generation: 1, focus: FocusServices, taskID: "TASK-1", serviceName: "api"}
	m.servicesPanel, _ = m.servicesPanel.Update(sendKey("j"))

	updated, _ := m.Update(TaskMergeInspectionMsg{TaskID: "TASK-1", Generation: 1, Inspection: task.TaskMergeInspection{
		TaskID: "TASK-1",
		Services: []task.ServiceMergeInspection{
			{ServiceName: "api", Status: "ready"},
			{ServiceName: "worker", Status: "ready"},
		},
	}})
	m = updated.(Model)
	if m.modal == nil {
		t.Fatal("service merge result was discarded after cursor moved")
	}
	view := m.modal.View()
	if !strings.Contains(view, "api") || strings.Contains(view, "worker") {
		t.Fatalf("service merge dialog = %q", view)
	}
}

func TestUpdate_ConfirmServiceMerge_StartsScopedCommand(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	pending := modal.ConfirmMergeMsg{TaskID: "TASK-1", ServiceName: "api"}
	m.pendingMerge = &pending
	m.modal = modal.NewMergeConfirmDialog("TASK-1", "", "api", nil)

	updated, cmd := m.Update(pending)
	m = updated.(Model)
	if cmd == nil || !m.opRunning || !strings.Contains(m.outputPanel.View(), "api") {
		t.Fatalf("service merge did not start: cmd nil=%v output=%q", cmd == nil, m.outputPanel.View())
	}
}

func TestUpdate_MergeKeyOnServicesDoesNothing(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.setFocus(FocusServices)
	m.servicesPanel.SetServices("TASK-1", []domain.Service{{Name: "api"}})

	updated, cmd := m.Update(sendKey("M"))
	m = updated.(Model)
	if cmd != nil || m.mergeInspection != nil {
		t.Fatalf("services M started merge: cmd=%v inspection=%#v", cmd, m.mergeInspection)
	}
}

func TestUpdate_StaleTaskMergeInspectionDoesNotOpenModalOrClearNewOperation(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	m.tasksPanel.SetTasks([]domain.Task{{ID: "TASK-1"}})

	updated, _ := m.Update(sendKey("M"))
	m = updated.(Model)
	generation := m.mergeInspectionGeneration
	m.setFocus(FocusReleases)
	m.opRunning = true

	updated, _ = m.Update(TaskMergeInspectionMsg{
		TaskID: "TASK-1", Generation: generation,
		Inspection: task.TaskMergeInspection{TaskID: "TASK-1"},
	})
	m = updated.(Model)
	if m.modal != nil {
		t.Fatalf("stale inspection opened modal %T", m.modal)
	}
	if !m.opRunning {
		t.Fatal("stale inspection cleared newer operation")
	}
}

func TestUpdate_StaleReleaseMergeInspectionDoesNotOpenModal(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	m.setFocus(FocusReleases)
	m.releasesPanel.SetReleases([]domain.Release{{ID: "rel-1", Status: domain.ReleaseStatusAwaitingMasterMerge}, {ID: "rel-2", Status: domain.ReleaseStatusAwaitingMasterMerge}})

	updated, _ := m.Update(sendKey("M"))
	m = updated.(Model)
	generation := m.mergeInspectionGeneration
	m.releasesPanel.SetFocused(true)
	m.releasesPanel, _ = m.releasesPanel.Update(sendKey("j"))

	updated, _ = m.Update(ReleaseMergeInspectionMsg{
		ReleaseID: "rel-1", Generation: generation,
		Inspection: task.ReleaseMergeInspection{ReleaseID: "rel-1"},
	})
	m = updated.(Model)
	if m.modal != nil {
		t.Fatalf("stale inspection opened modal %T", m.modal)
	}
}

func TestUpdate_ReleaseSelectionChange_RecomputesWorkflow(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	m.setFocus(FocusReleases)
	m.releasesPanel.SetReleases([]domain.Release{{ID: "rel-1"}, {ID: "rel-2", Status: domain.ReleaseStatusPrepared}})

	updated, _ := m.Update(sendKey("j"))
	m = updated.(Model)
	if !strings.Contains(m.View().Content, "press F to create master MRs") {
		t.Fatal("release selection change must update workflow")
	}
}

func TestUpdate_OutputLineMsg_AppendLine(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, _ := m.Update(OutputLineMsg{Line: "build succeeded"})
	m = updated.(Model)

	view := m.outputPanel.View()
	if !strings.Contains(view, "build succeeded") {
		t.Errorf("output panel should contain the line from OutputLineMsg")
	}
}

func TestUpdate_SubmitInitMsg_StartsOperation(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	updated, cmd := m.Update(modal.SubmitInitMsg{
		TaskID:       "IN-3333",
		Services:     []string{"svc-a"},
		BranchPrefix: "feature/",
		BaseBranch:   "main",
	})
	m = updated.(Model)

	if !m.opRunning {
		t.Error("opRunning must be true after SubmitInitMsg")
	}
	if m.modal != nil {
		t.Error("modal must be closed after SubmitInitMsg")
	}
	if cmd == nil {
		t.Error("SubmitInitMsg must return a non-nil cmd")
	}
}

func TestUpdate_OpenConvertHotfixDialogMsg_OpensModal(t *testing.T) {
	m := newTestModel(t, &mockManager{})

	updated, cmd := m.Update(panels.OpenConvertHotfixDialogMsg{TaskID: "IN-4444", TargetTaskID: "IN-9000"})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("OpenConvertHotfixDialogMsg must not return a cmd")
	}
	if _, ok := m.modal.(*modal.ConvertHotfixDialog); !ok {
		t.Fatalf("modal = %T, want *modal.ConvertHotfixDialog", m.modal)
	}
}

func TestUpdate_KeyHOnHotfixTask_OpensConvertDialog(t *testing.T) {
	flow := &gitflow.ResolvedGitFlow{BranchTypes: map[gitflow.BranchType]gitflow.BranchTypeRule{
		gitflow.BranchTypeFeature: {Prefixes: []string{"feature/"}},
		gitflow.BranchTypeHotfix:  {Prefixes: []string{"hotfix/"}},
	}}
	m := newTestModelWithOptions(t, &mockManager{}, Options{ResolvedFlow: flow})
	m.tasksPanel.SetTasks([]domain.Task{{ID: "IN-001-hotfix", Phase: "hotfix"}})

	_, cmd := m.Update(sendKey("H"))
	if cmd == nil {
		t.Fatal("H on hotfix task must open conversion dialog")
	}
	msg := cmd()
	if _, ok := msg.(panels.OpenConvertHotfixDialogMsg); !ok {
		t.Fatalf("message = %T, want panels.OpenConvertHotfixDialogMsg", msg)
	}
}

func TestUpdate_SubmitConvertHotfixMsg_StartsOperation(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.modal = modal.NewConvertHotfixDialog("IN-4444", "IN-4444")

	updated, cmd := m.Update(modal.SubmitConvertHotfixMsg{SourceTaskID: "IN-4444", TargetTaskID: "IN-9000"})
	m = updated.(Model)

	if !m.opRunning {
		t.Fatal("opRunning = false, want true")
	}
	if !m.conversionRunning {
		t.Fatal("conversionRunning = false, want true")
	}
	if m.modal != nil {
		t.Fatalf("modal = %T, want nil", m.modal)
	}
	if cmd == nil {
		t.Fatal("SubmitConvertHotfixMsg must return a cmd")
	}
}

func TestUpdate_ConversionRunningBlocksTaskMutation(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.conversionRunning = true

	updated, cmd := m.Update(panels.OpenInitDialogMsg{})
	m = updated.(Model)

	if cmd != nil || m.modal != nil {
		t.Fatalf("mutation was not blocked: cmd=%v modal=%T", cmd, m.modal)
	}
}

func TestUpdate_PendingConversionBlocksMutationButAllowsRetry(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.tasks = []domain.Task{{ID: "IN-4444", PendingConversionTargetID: "IN-9000"}}

	updated, cmd := m.Update(panels.OpenInitDialogMsg{})
	m = updated.(Model)
	if cmd != nil || m.modal != nil {
		t.Fatalf("pending mutation was not blocked: cmd=%v modal=%T", cmd, m.modal)
	}

	updated, cmd = m.Update(panels.OpenConvertHotfixDialogMsg{TaskID: "IN-4444", TargetTaskID: "IN-9000"})
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("retry dialog must not start command")
	}
	if _, ok := m.modal.(*modal.ConvertHotfixDialog); !ok {
		t.Fatalf("retry modal = %T", m.modal)
	}
}

func TestUpdate_ConvertHotfixDoneMsg_ReleasesConversionLock(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.opRunning = true
	m.conversionRunning = true

	updated, cmd := m.Update(ConvertHotfixDoneMsg{SourceTaskID: "IN-1", TargetTaskID: "IN-2"})
	m = updated.(Model)

	if m.opRunning || m.conversionRunning {
		t.Fatalf("locks remain: op=%v conversion=%v", m.opRunning, m.conversionRunning)
	}
	if cmd == nil {
		t.Fatal("completion must refresh tasks")
	}
	if !strings.Contains(m.outputPanel.View(), "Convert hotfix IN-1 to feature task IN-2 done") {
		t.Fatalf("output = %q", m.outputPanel.View())
	}
}

func TestFocusPanel_String(t *testing.T) {
	tests := []struct {
		panel FocusPanel
		want  string
	}{
		{FocusTasks, "tasks"},
		{FocusServices, "services"},
		{FocusOutput, "output"},
		{FocusReleases, "releases"},
		{FocusPanel(99), "unknown"},
	}
	for _, tc := range tests {
		if got := tc.panel.String(); got != tc.want {
			t.Errorf("FocusPanel(%d).String(): expected %q, got %q", tc.panel, tc.want, got)
		}
	}
}

func TestFocusPanel_NextPrev(t *testing.T) {
	if got := FocusTasks.Next(); got != FocusServices {
		t.Errorf("FocusTasks.Next(): expected FocusServices, got %v", got)
	}
	if got := FocusServices.Next(); got != FocusReleases {
		t.Errorf("FocusServices.Next(): expected FocusReleases, got %v", got)
	}

	if got := FocusReleases.Next(); got != FocusOutput {
		t.Errorf("FocusReleases.Next(): expected FocusOutput, got %v", got)
	}
	if got := FocusOutput.Next(); got != FocusTasks {
		t.Errorf("FocusOutput.Next(): expected FocusTasks, got %v", got)
	}

	if got := FocusServices.Prev(); got != FocusTasks {
		t.Errorf("FocusServices.Prev(): expected FocusTasks, got %v", got)
	}
	if got := FocusTasks.Prev(); got != FocusOutput {
		t.Errorf("FocusTasks.Prev(): expected FocusOutput, got %v", got)
	}

	if got := FocusReleases.Prev(); got != FocusServices {
		t.Errorf("FocusReleases.Prev(): expected FocusServices, got %v", got)
	}

	if got := FocusOutput.Prev(); got != FocusReleases {
		t.Errorf("FocusOutput.Prev(): expected FocusReleases, got %v", got)
	}
}

type mockError struct{ msg string }

func (e *mockError) Error() string { return e.msg }

func TestUpdate_ShellExecMsgOpensInput(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	updated, cmd := m.Update(panels.ShellExecMsg{TaskDir: "/tmp/.tasks/IN-001"})
	m = updated.(Model)

	if cmd != nil || m.shellInput == nil || m.shellInput.taskDir != "/tmp/.tasks/IN-001" {
		t.Fatalf("shell input = %+v, cmd = %v", m.shellInput, cmd)
	}
}

func TestUpdate_ShellInputEnterRunsCommand(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.shellInput = &shellInputState{taskDir: "/tmp/.tasks/IN-001", input: "git status", cursor: len("git status")}

	updated, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)

	if m.shellInput != nil || cmd == nil {
		t.Fatalf("shell input = %+v, cmd nil = %v", m.shellInput, cmd == nil)
	}
	if got := m.outputPanel.View(); !strings.Contains(got, "Running shell command in /tmp/.tasks/IN-001: git status") {
		t.Fatalf("output missing command: %q", got)
	}
}

func TestUpdate_ShellInputEditsRunes(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.shellInput = &shellInputState{taskDir: "/tmp/.tasks/IN-001"}

	updated, _ := m.Update(tea.PasteMsg{Content: "åβ"})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = updated.(Model)

	if m.shellInput.input != "å" || m.shellInput.cursor != 1 {
		t.Fatalf("shell input = %+v, want input å at cursor 1", m.shellInput)
	}
}

func TestUpdate_ShellInputCloseWithoutCommand(t *testing.T) {
	tests := []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{name: "empty enter", key: tea.KeyPressMsg{Code: tea.KeyEnter}},
		{name: "escape", key: tea.KeyPressMsg{Code: tea.KeyEsc}},
		{name: "control c", key: tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel(t, &mockManager{})
			m.shellInput = &shellInputState{taskDir: "/tmp/.tasks/IN-001"}

			updated, cmd := m.Update(tt.key)
			m = updated.(Model)
			if m.shellInput != nil || cmd != nil {
				t.Fatalf("shell input = %+v, cmd = %v", m.shellInput, cmd)
			}
		})
	}
}

func TestUpdate_PushTaskMsg_OpensConfirmModal(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.servicesPanel.SetServices("IN-777", []domain.Service{{Name: "svc-a", Branch: "feature/IN-777"}})

	updated, cmd := m.Update(panels.PushTaskMsg{TaskID: "IN-777"})
	m = updated.(Model)

	if m.opRunning {
		t.Error("opRunning must stay false before push confirm")
	}
	if cmd != nil {
		t.Fatal("PushTaskMsg should not return command before confirm")
	}
	if _, ok := m.modal.(*modal.PushConfirmDialog); !ok {
		t.Fatalf("expected PushConfirmDialog, got %T", m.modal)
	}
}

func TestPushTargets_ProtectedBranch_SetsProtectedTrue(t *testing.T) {
	mgr := &mockManager{isProtectedBranchResult: map[string]bool{"main": true}}
	m := newTestModel(t, mgr)
	m.servicesPanel.SetServices("IN-001", []domain.Service{{Name: "api", Branch: "main"}})

	targets := m.pushTargets("IN-001", "")
	if len(targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(targets))
	}
	if !targets[0].Protected {
		t.Fatalf("expected Protected=true for main branch, got %v", targets[0].Protected)
	}
}

func TestPushTargets_FeatureBranch_SetsProtectedFalse(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m.servicesPanel.SetServices("IN-002", []domain.Service{{Name: "api", Branch: "feature/IN-002"}})

	targets := m.pushTargets("IN-002", "")
	if len(targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(targets))
	}
	if targets[0].Protected {
		t.Fatalf("expected Protected=false for feature branch, got %v", targets[0].Protected)
	}
}

func TestUpdate_SubmitPushMsg_StartsPushOperation(t *testing.T) {
	mgr := &mockManager{}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.modal = modal.NewPushConfirmDialog("IN-001", "svc-a", nil)
	m.pendingPushSubmit = &modal.SubmitPushMsg{TaskID: "IN-001", ServiceName: "svc-a"}

	updated, cmd := m.Update(modal.SubmitPushMsg{TaskID: "IN-001", ServiceName: "svc-a"})
	m = updated.(Model)

	if !m.opRunning {
		t.Fatal("submit push should set opRunning")
	}
	if cmd == nil {
		t.Fatal("submit push should return command")
	}
	runBatchCommands(cmd())
	if mgr.pushServiceCalls != 1 || mgr.pushServiceTask != "IN-001" || mgr.pushServiceName != "svc-a" {
		t.Fatalf("push service call mismatch: calls=%d task=%q service=%q", mgr.pushServiceCalls, mgr.pushServiceTask, mgr.pushServiceName)
	}
	if !strings.Contains(m.outputPanel.View(), "Pushing service svc-a for task IN-001...") {
		t.Fatalf("output should include push start, got %q", m.outputPanel.View())
	}
}

func TestUpdate_SubmitPushMsg_WithoutActivePushModal_DoesNotExecute(t *testing.T) {
	mgr := &mockManager{}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.modal = modal.NewHelpOverlay(nil)
	m.pendingPushSubmit = &modal.SubmitPushMsg{TaskID: "IN-001", ServiceName: "svc-a"}

	updated, cmd := m.Update(modal.SubmitPushMsg{TaskID: "IN-001", ServiceName: "svc-a"})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("submit push without push modal must not return command")
	}
	if m.opRunning {
		t.Fatal("submit push without push modal must not set opRunning")
	}
	if mgr.pushTaskCalls != 0 || mgr.pushServiceCalls != 0 {
		t.Fatalf("push should not execute, got pushTask=%d pushService=%d", mgr.pushTaskCalls, mgr.pushServiceCalls)
	}
}

func TestUpdate_SubmitPushMsg_WithMismatchedPending_DoesNotExecute(t *testing.T) {
	mgr := &mockManager{}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.modal = modal.NewPushConfirmDialog("IN-001", "svc-a", nil)
	m.pendingPushSubmit = &modal.SubmitPushMsg{TaskID: "IN-001", ServiceName: "svc-b"}

	updated, cmd := m.Update(modal.SubmitPushMsg{TaskID: "IN-001", ServiceName: "svc-a"})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("submit push with mismatched pending must not return command")
	}
	if m.opRunning {
		t.Fatal("submit push with mismatched pending must not set opRunning")
	}
	if mgr.pushTaskCalls != 0 || mgr.pushServiceCalls != 0 {
		t.Fatalf("push should not execute, got pushTask=%d pushService=%d", mgr.pushTaskCalls, mgr.pushServiceCalls)
	}
}

func TestUpdate_CloseModalMsg_PushConfirm_AppendsCancelledMessage(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.modal = modal.NewPushConfirmDialog("IN-001", "", nil)
	m.pendingPushSubmit = &modal.SubmitPushMsg{TaskID: "IN-001"}

	updated, _ := m.Update(modal.CloseModalMsg{})
	m = updated.(Model)

	if m.pendingPushSubmit != nil {
		t.Fatal("pending push submit should be cleared on cancel")
	}
	if !strings.Contains(m.outputPanel.View(), "Push cancelled.") {
		t.Fatalf("output should include push cancelled, got %q", m.outputPanel.View())
	}
}

func TestUpdate_CloseModalMsg_ReleaseExecuteConfirm_ClearsPendingAndAppendsCancelled(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.pendingReleaseSubmit = &modal.SubmitCreateReleaseMsg{TaskIDs: []string{"ZA-1"}, Versions: map[string]string{"api": "1.2.3"}}
	m.modal = modal.NewReleaseExecuteConfirmDialog("", []string{"ZA-1"}, map[string]string{"api": "1.2.3"}, task.ReleasePreview{})

	updated, _ := m.Update(modal.CloseModalMsg{})
	m = updated.(Model)

	if m.pendingReleaseSubmit != nil {
		t.Fatal("pending release submit should be cleared on cancel")
	}
	if !strings.Contains(m.outputPanel.View(), "Release execution cancelled.") {
		t.Fatalf("output should include release cancellation, got %q", m.outputPanel.View())
	}
}

func TestUpdate_PartialInitDoneMsg_AppendsWarningSummary(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.opRunning = true

	updated, _ := m.Update(PartialInitDoneMsg{
		Op: "Init task IN-1",
		Result: task.PartialFailureResult{
			SucceededServices: []string{"svc-a"},
			FailedServices:    []task.FailedService{{Name: "svc-b", Cause: &mockError{msg: "clone failed"}}},
		},
	})
	m = updated.(Model)

	view := m.outputPanel.View()
	if !strings.Contains(view, "Init task IN-1 partially done.") {
		t.Fatalf("output should include partial init warning, got %q", view)
	}
	if !strings.Contains(view, "Succeeded: svc-a") || !strings.Contains(view, "Failed: svc-b (clone failed)") {
		t.Fatalf("output should include succeeded/failed services, got %q", view)
	}
}

func TestUpdate_PartialAddDoneMsg_AppendsWarningSummary(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.opRunning = true

	updated, _ := m.Update(PartialAddDoneMsg{
		Op: "Add services to IN-1",
		Result: task.PartialFailureResult{
			SucceededServices: []string{"svc-a"},
			FailedServices:    []task.FailedService{{Name: "svc-c", Cause: &mockError{msg: "branch exists"}}},
		},
	})
	m = updated.(Model)

	view := m.outputPanel.View()
	if !strings.Contains(view, "Add services to IN-1 partially done.") {
		t.Fatalf("output should include partial add warning, got %q", view)
	}
	if !strings.Contains(view, "Succeeded: svc-a") || !strings.Contains(view, "Failed: svc-c (branch exists)") {
		t.Fatalf("output should include succeeded/failed services, got %q", view)
	}
}

func TestUpdate_StashServiceMsg_Stash_StartsOperation(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(panels.StashServiceMsg{
		TaskID:      "IN-001",
		ServiceName: "svc-a",
		Pop:         false,
	})
	m = updated.(Model)

	if !m.opRunning {
		t.Error("opRunning must be true after StashServiceMsg (stash)")
	}
	if cmd == nil {
		t.Fatal("StashServiceMsg must return a non-nil cmd")
	}

	view := m.outputPanel.View()
	if !strings.Contains(view, "Stashing service svc-a for task IN-001...") {
		t.Errorf("output panel should contain stash message, got:\n%s", view)
	}
}

func TestUpdate_StashServiceMsg_Unstash_StartsOperation(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(panels.StashServiceMsg{
		TaskID:      "IN-001",
		ServiceName: "svc-a",
		Pop:         true,
	})
	m = updated.(Model)

	if !m.opRunning {
		t.Error("opRunning must be true after StashServiceMsg (unstash)")
	}
	if cmd == nil {
		t.Fatal("StashServiceMsg must return a non-nil cmd")
	}

	view := m.outputPanel.View()
	if !strings.Contains(view, "Unstashing service svc-a for task IN-001...") {
		t.Errorf("output panel should contain unstash message, got:\n%s", view)
	}
}

func TestUpdate_OpenLazygitServiceMsg_StaleService_AppendsOutputAndReturnsNoCommand(t *testing.T) {
	mgr := &mockManager{}
	m := newLazygitUpdateTestModel(t, mgr)

	updated, cmd := m.Update(panels.OpenLazygitServiceMsg{
		TaskID:       "IN-001",
		ServiceName:  "svc-a",
		WorktreePath: "/tmp/missing-svc-a",
		Stale:        true,
	})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("stale lazygit service must not return a command")
	}
	if m.opRunning {
		t.Fatal("stale lazygit service must not start operation")
	}
	assertNoManagerRefresh(t, mgr)
	view := m.outputPanel.View()
	if !strings.Contains(view, "Cannot open lazygit for service svc-a") || !strings.Contains(view, "stale") {
		t.Fatalf("output should mention stale service, got:\n%s", view)
	}
}

func TestUpdate_OpenLazygitServiceMsg_NoServiceSelected_AppendsOutputAndReturnsNoCommand(t *testing.T) {
	mgr := &mockManager{}
	m := newLazygitUpdateTestModel(t, mgr)

	updated, cmd := m.Update(panels.OpenLazygitServiceMsg{TaskID: "IN-001"})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("empty lazygit service selection must not return a command")
	}
	if m.opRunning {
		t.Fatal("empty lazygit service selection must not start operation")
	}
	assertNoManagerRefresh(t, mgr)
	if !strings.Contains(m.outputPanel.View(), "No service selected.") {
		t.Fatalf("output should mention no service selection, got:\n%s", m.outputPanel.View())
	}
}

func TestUpdate_OpenLazygitServiceMsg_EmptyWorktreePath_AppendsOutputAndReturnsNoCommand(t *testing.T) {
	mgr := &mockManager{}
	m := newLazygitUpdateTestModel(t, mgr)

	updated, cmd := m.Update(panels.OpenLazygitServiceMsg{
		TaskID:      "IN-001",
		ServiceName: "svc-a",
	})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("empty lazygit worktree path must not return a command")
	}
	if m.opRunning {
		t.Fatal("empty lazygit worktree path must not start operation")
	}
	assertNoManagerRefresh(t, mgr)
	if !strings.Contains(m.outputPanel.View(), "selected service has no worktree path") {
		t.Fatalf("output should mention empty worktree path, got:\n%s", m.outputPanel.View())
	}
}

func TestUpdate_OpenLazygitServiceMsg_MissingPath_AppendsOutputAndReturnsNoCommand(t *testing.T) {
	mgr := &mockManager{}
	m := newLazygitUpdateTestModel(t, mgr)
	missingPath := filepath.Join(t.TempDir(), "missing-service")

	updated, cmd := m.Update(panels.OpenLazygitServiceMsg{
		TaskID:       "IN-001",
		ServiceName:  "svc-a",
		WorktreePath: missingPath,
	})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("missing lazygit worktree path must not return a command")
	}
	if m.opRunning {
		t.Fatal("missing lazygit worktree path must not start operation")
	}
	assertNoManagerRefresh(t, mgr)
	view := m.outputPanel.View()
	if !strings.Contains(view, "worktree path is missing or inaccessible") || !strings.Contains(view, missingPath) {
		t.Fatalf("output should mention missing worktree path, got:\n%s", view)
	}
}

func TestUpdate_OpenLazygitServiceMsg_ValidDirectory_StartsOperation(t *testing.T) {
	m := newLazygitUpdateTestModel(t, &mockManager{})
	worktreePath := t.TempDir()

	updated, cmd := m.Update(panels.OpenLazygitServiceMsg{
		TaskID:       "IN-001",
		ServiceName:  "svc-a",
		WorktreePath: worktreePath,
	})
	m = updated.(Model)

	if cmd == nil {
		t.Fatal("valid lazygit worktree path must return a command")
	}
	if !m.opRunning {
		t.Fatal("valid lazygit worktree path must start operation")
	}
	want := "Opening lazygit for service svc-a from " + worktreePath + "..."
	if !strings.Contains(m.outputPanel.View(), want) {
		t.Fatalf("output should mention lazygit launch, want %q, got:\n%s", want, m.outputPanel.View())
	}
}

func assertNoManagerRefresh(t *testing.T, mgr *mockManager) {
	t.Helper()
	if mgr.listTasksCalls != 0 {
		t.Fatalf("validation failure List calls = %d, want 0", mgr.listTasksCalls)
	}
	if mgr.listServicesCalls != 0 {
		t.Fatalf("validation failure ListServices calls = %d, want 0", mgr.listServicesCalls)
	}
}

func TestUpdate_LazygitDoneMsg_SuccessAppendsDoneStopsOperationAndRefreshes(t *testing.T) {
	mgr := &mockManager{
		listTasksResult:    []domain.Task{{ID: "TASK-6"}},
		listServicesResult: []domain.Service{{Name: "api"}},
	}
	m := newLazygitUpdateTestModel(t, mgr)
	m.opRunning = true

	updated, cmd := m.Update(LazygitDoneMsg{TaskID: "TASK-6", ServiceName: "api", WorktreePath: "/tmp/api"})
	m = updated.(Model)

	if m.opRunning {
		t.Fatal("opRunning must be false after LazygitDoneMsg")
	}
	if !strings.Contains(m.outputPanel.View(), "Open lazygit for api done.") {
		t.Fatalf("output should contain lazygit done message, got %q", m.outputPanel.View())
	}
	assertLazygitRefreshCommands(t, cmd, mgr, "TASK-6")
}

func TestUpdate_LazygitDoneMsg_ErrorAppendsFailureStopsOperationAndRefreshes(t *testing.T) {
	mgr := &mockManager{
		listTasksResult:    []domain.Task{{ID: "TASK-6"}},
		listServicesResult: []domain.Service{{Name: "api"}},
	}
	m := newLazygitUpdateTestModel(t, mgr)
	m.opRunning = true

	updated, cmd := m.Update(LazygitDoneMsg{
		TaskID:       "TASK-6",
		ServiceName:  "api",
		WorktreePath: "/tmp/api",
		Err:          &mockError{"exit status 1"},
	})
	m = updated.(Model)

	if m.opRunning {
		t.Fatal("opRunning must be false after LazygitDoneMsg error")
	}
	if !strings.Contains(m.outputPanel.View(), "Open lazygit for api failed: exit status 1") {
		t.Fatalf("output should contain lazygit failure message, got %q", m.outputPanel.View())
	}
	assertLazygitRefreshCommands(t, cmd, mgr, "TASK-6")
}

func TestUpdate_LazygitDoneMsg_ExecutableNotFoundAppendsPathGuidance(t *testing.T) {
	m := newLazygitUpdateTestModel(t, &mockManager{})

	updated, _ := m.Update(LazygitDoneMsg{
		TaskID:      "TASK-6",
		ServiceName: "api",
		Err:         &exec.Error{Name: "lazygit", Err: exec.ErrNotFound},
	})
	m = updated.(Model)

	view := m.outputPanel.View()
	if !strings.Contains(view, "Open lazygit for api failed:") {
		t.Fatalf("output should contain lazygit failure message, got %q", view)
	}
	if !strings.Contains(view, "Next: Install lazygit or add it to PATH") {
		t.Fatalf("output should contain PATH guidance, got %q", view)
	}
}

func TestUpdate_LazygitDoneMsg_WorktreeMissingDoesNotAppendPathGuidance(t *testing.T) {
	m := newLazygitUpdateTestModel(t, &mockManager{})

	updated, _ := m.Update(LazygitDoneMsg{
		TaskID:      "TASK-6",
		ServiceName: "api",
		Err:         &os.PathError{Op: "chdir", Path: "/tmp/api", Err: os.ErrNotExist},
	})
	m = updated.(Model)

	view := m.outputPanel.View()
	if !strings.Contains(view, "Open lazygit for api failed:") {
		t.Fatalf("output should contain lazygit failure message, got %q", view)
	}
	if strings.Contains(view, "Next: Install lazygit or add it to PATH") {
		t.Fatalf("output should not contain PATH guidance for missing worktree path, got %q", view)
	}
}

func assertLazygitRefreshCommands(t *testing.T, cmd tea.Cmd, mgr *mockManager, wantTaskID string) {
	t.Helper()
	if cmd == nil {
		t.Fatal("LazygitDoneMsg must return refresh commands")
	}

	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("refresh command returned %T, want tea.BatchMsg", msg)
	}
	if len(batch) != 2 {
		t.Fatalf("refresh batch command count = %d, want 2", len(batch))
	}
	for _, refreshCmd := range batch {
		if refreshCmd == nil {
			t.Fatal("refresh batch contains nil command")
		}
		refreshCmd()
	}
	if mgr.listTasksCalls != 1 {
		t.Fatalf("List calls = %d, want 1", mgr.listTasksCalls)
	}
	if mgr.listServicesCalls != 1 {
		t.Fatalf("ListServices calls = %d, want 1", mgr.listServicesCalls)
	}
	if mgr.listServicesTaskID != wantTaskID {
		t.Fatalf("ListServices taskID = %q, want %q", mgr.listServicesTaskID, wantTaskID)
	}
}

func runBatchCommands(msg tea.Msg) {
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return
	}
	for _, cmd := range batch {
		if cmd != nil {
			runBatchCommands(cmd())
		}
	}
}

func extractValidationFromBatch(msg tea.Msg) (ValidationResultMsg, bool) {
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return ValidationResultMsg{}, false
	}
	for _, cmd := range batch {
		if cmd == nil {
			continue
		}
		if vm, ok := cmd().(ValidationResultMsg); ok {
			return vm, true
		}
	}
	return ValidationResultMsg{}, false
}

func TestUpdate_ValidationResultMsg_BlockingOpensValidationModal(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(ValidationResultMsg{Validation: domain.TaskValidation{TaskID: "IN-1", Blocking: true}})
	m = updated.(Model)
	if cmd != nil {
		t.Fatal("blocking validation should not return cmd")
	}
	if _, ok := m.modal.(*modal.ValidationErrorModal); !ok {
		t.Fatalf("expected ValidationErrorModal, got %T", m.modal)
	}
}

func TestUpdate_ValidationResultMsg_NonBlockingAppendsOutput(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, _ := m.Update(ValidationResultMsg{Validation: domain.TaskValidation{TaskID: "IN-1", Blocking: false}})
	m = updated.(Model)
	if !strings.Contains(m.outputPanel.View(), "All services clean.") {
		t.Fatalf("expected clean message in output, got %q", m.outputPanel.View())
	}
}

func TestUpdate_ClosePlanReadyMsg_OpensConfirmModal(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.tasksPanel.SetTasks([]domain.Task{{ID: "IN-1", Phase: "feature"}})

	updated, _ := m.Update(ClosePlanReadyMsg{Plan: task.ClosePlan{TaskID: "IN-1"}})
	m = updated.(Model)
	closeModal, ok := m.modal.(*modal.CloseTaskConfirmModal)
	if !ok {
		t.Fatalf("expected CloseTaskConfirmModal, got %T", m.modal)
	}
	if got := closeModal.Title(); got != "Close Feature Task: IN-1" {
		t.Fatalf("confirm title = %q", got)
	}
}

func TestUpdate_CloseTaskFinishedMsg_OpensSummaryAndReloads(t *testing.T) {
	mgr := &mockManager{listTasksResult: []domain.Task{{ID: "IN-1"}}}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)
	m.tasksPanel.SetTasks([]domain.Task{{ID: "IN-1", Phase: "hotfix", Version: "1.2.1"}})
	m.pendingCloseTask = &domain.Task{ID: "IN-1", Phase: "hotfix", Version: "1.2.1"}

	updated, cmd := m.Update(CloseTaskFinishedMsg{Result: task.CloseTaskResult{TaskID: "IN-1", Success: true}})
	m = updated.(Model)
	closeModal, ok := m.modal.(*modal.CloseTaskSummaryModal)
	if !ok {
		t.Fatalf("expected CloseTaskSummaryModal, got %T", m.modal)
	}
	if got := closeModal.Title(); got != "Close Hotfix Task: IN-1 (v1.2.1)" {
		t.Fatalf("summary title = %q", got)
	}
	if m.pendingCloseTask != nil {
		t.Fatal("pendingCloseTask should be cleared after close finishes")
	}
	if cmd == nil {
		t.Fatal("close finished should reload tasks/services")
	}
}

func TestUpdate_TagListMsg_OpensTagBrowserModal(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, _ := m.Update(TagListMsg{TaskID: "IN-1", Tags: []domain.TagInfo{{Name: "v1.0.0"}}})
	m = updated.(Model)
	if _, ok := m.modal.(*modal.TagBrowserModal); !ok {
		t.Fatalf("expected TagBrowserModal, got %T", m.modal)
	}
}

func TestUpdate_OpenForgeMenuMsg_OpensForgeMenuModal(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, _ := m.Update(panels.OpenForgeMenuMsg{TaskID: "IN-1", ServiceName: "svc-a", Provider: forge.ForgeProviderGitLab})
	m = updated.(Model)
	if _, ok := m.modal.(*modal.ForgeMenuModal); !ok {
		t.Fatalf("expected ForgeMenuModal, got %T", m.modal)
	}
}

func TestUpdate_ForgeCreateMRMsg_ForwardsCustomTitleTaskScoped(t *testing.T) {
	mgr := &mockManager{}
	m := sendWindowSize(newTestModel(t, mgr), 120, 40)

	_, cmd := m.Update(modal.ForgeCreateMRMsg{TaskID: "IN-1", Title: "Custom MR title"})
	if cmd == nil {
		t.Fatal("create MR command is nil")
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatalf("create MR command = %T, want non-empty tea.BatchMsg", msg)
	}
	batch[0]()
	if mgr.forgeCreateMRTitle != "Custom MR title" {
		t.Fatalf("title = %q, want custom title", mgr.forgeCreateMRTitle)
	}
}

func TestUpdate_CreateMissingMRsResultRendersPerServiceSummary(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	result := task.TaskMRCreateResult{TaskID: "IN-1", Services: []task.ServiceMRCreateResult{
		{ServiceName: "api", Status: "existing", MR: forge.MRInfo{URL: "https://gitlab/api/1"}},
		{ServiceName: "worker", Status: "created", MR: forge.MRInfo{URL: "https://gitlab/worker/2"}},
		{ServiceName: "broken", Status: "failed", Err: errors.New("forge unavailable")},
	}}

	updated, _ := m.Update(ForgeResultMsg{Op: "create_missing_mrs", Data: result})
	output := updated.(Model).outputPanel.View()
	for _, want := range []string{
		"api: existing https://gitlab/api/1",
		"worker: created https://gitlab/worker/2",
		"broken: failed: forge unavailable",
		"Create missing MR/PRs done: created=1, existing=1, failed=1",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("output missing %q: %s", want, output)
		}
	}
}

func TestUpdate_GitLabPipelineResultOpensFullscreenViewAndEscCloses(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)
	result := []forge.PipelineStatus{{
		ID: "42", Status: "running", Branch: "develop",
		Jobs: []forge.PipelineJob{{Name: "compile", Stage: "build", Status: "success"}},
	}}

	updated, _ := m.Update(ForgeResultMsg{
		ServiceName: "api",
		Op:          "pipeline_status",
		Provider:    forge.ForgeProviderGitLab,
		Data:        result,
	})
	m = updated.(Model)
	if m.pipelineView == nil || !strings.Contains(stripANSIForModel(m.View().Content), "compile") {
		t.Fatalf("GitLab pipeline view not opened: %#v", m.pipelineView)
	}

	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = updated.(Model)
	if m.pipelineView != nil {
		t.Fatal("Esc must close pipeline view")
	}
}

func TestUpdate_GitHubPipelineResultKeepsOutputBehavior(t *testing.T) {
	m := sendWindowSize(newTestModel(t, &mockManager{}), 120, 40)

	updated, _ := m.Update(ForgeResultMsg{
		ServiceName: "api",
		Op:          "pipeline_status",
		Provider:    forge.ForgeProviderGitHub,
		Data:        []forge.PipelineStatus{{ID: "42"}},
	})
	m = updated.(Model)
	if m.pipelineView != nil || !strings.Contains(m.outputPanel.View(), "Forge pipeline_status done for api") {
		t.Fatalf("GitHub pipeline behavior changed: view=%#v output=%q", m.pipelineView, m.outputPanel.View())
	}
}

func TestUpdate_SubmitSyncStrategyMsg_InterceptsWithValidationFirst(t *testing.T) {
	mgr := &mockManager{validateResult: domain.TaskValidation{TaskID: "IN-1", Blocking: false}}
	m := newTestModel(t, mgr)
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(modal.SubmitSyncStrategyMsg{TaskID: "IN-1", Strategy: task.SyncStrategyRebase})
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("submit sync should start validation cmd")
	}
	msg := cmd()
	vmsg, ok := extractValidationFromBatch(msg)
	if !ok {
		t.Fatalf("expected ValidationResultMsg in batch, got %T", msg)
	}
	if mgr.syncTaskCalls != 0 {
		t.Fatalf("sync should not run before validation, got calls=%d", mgr.syncTaskCalls)
	}

	updated, cmd = m.Update(vmsg)
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("non-blocking validation should continue with sync")
	}
	runBatchCommands(cmd())
	if mgr.syncTaskCalls == 0 {
		t.Fatal("expected sync task call after successful validation")
	}
}

func TestUpdate_SubmitSyncStrategyMsg_StartsOperationWithStrategy(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(modal.SubmitSyncStrategyMsg{TaskID: "IN-010", Strategy: task.SyncStrategyRebase})
	m = updated.(Model)

	if !m.opRunning {
		t.Error("opRunning must be true after SubmitSyncStrategyMsg")
	}
	if cmd == nil {
		t.Fatal("SubmitSyncStrategyMsg must return a non-nil cmd")
	}
	if !strings.Contains(m.outputPanel.View(), "Validating task IN-010 before sync...") {
		t.Errorf("output panel should contain validation-first sync message, got:\n%s", m.outputPanel.View())
	}
}

func TestUpdate_SubmitSyncStrategyMsg_NoopClosesWithoutStartingOperation(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)
	m.modal = modal.NewSyncStrategyDialog("IN-010")

	updated, cmd := m.Update(modal.SubmitSyncStrategyMsg{TaskID: "IN-010", Strategy: task.SyncStrategyNoop})
	m = updated.(Model)

	if m.opRunning {
		t.Error("opRunning must be false after noop sync strategy")
	}
	if cmd != nil {
		t.Fatal("noop sync strategy must not return a command")
	}
	if m.modal != nil {
		t.Fatal("noop sync strategy must close the modal")
	}
	if !strings.Contains(m.outputPanel.View(), "Sync cancelled for task IN-010.") {
		t.Errorf("output panel should contain sync cancellation message, got:\n%s", m.outputPanel.View())
	}
}

func TestUpdate_RiderTaskMsg_StartsOperationWithSolutionName(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	m = sendWindowSize(m, 120, 40)

	updated, cmd := m.Update(panels.RiderTaskMsg{TaskID: "IN-222", TaskDir: "/tmp/IN-222"})
	m = updated.(Model)

	if !m.opRunning {
		t.Error("opRunning must be true after RiderTaskMsg")
	}
	if cmd == nil {
		t.Fatal("RiderTaskMsg must return a non-nil cmd")
	}
	view := m.outputPanel.View()
	if !strings.Contains(view, "Opening IN-222.sln in Rider from /tmp/IN-222...") {
		t.Errorf("output panel should contain Rider task solution message, got:\n%s", view)
	}
}

func TestModel_SyncService_OpProgressLifecycle(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	updated, _ := m.Update(ServicesLoadedMsg{TaskID: "IN-001", Services: []domain.Service{{Name: "a"}, {Name: "b"}}})
	m = updated.(Model)

	updated, _ = m.Update(modal.SubmitSyncServiceStrategyMsg{TaskID: "IN-001", ServiceName: "a", Strategy: task.SyncStrategyMerge})
	m = updated.(Model)
	if m.opProgress == nil || m.opProgress.Op != "SYNC" || m.opProgress.TaskID != "IN-001" {
		t.Fatalf("opProgress = %+v, want SYNC snapshot for IN-001", m.opProgress)
	}

	updated, _ = m.Update(OutputLineMsg{Line: "[a] fetching..."})
	m = updated.(Model)
	if got := m.opProgress.Services["a"].State; got != panels.ProgressRunning {
		t.Fatalf("a state = %d, want running", got)
	}

	updated, _ = m.Update(OutputLineMsg{Line: "[a] done."})
	m = updated.(Model)
	if got := m.opProgress.Services["a"].State; got != panels.ProgressDone {
		t.Fatalf("a state = %d, want done", got)
	}

	updated, _ = m.Update(CommandDoneMsg{Generation: m.operationGeneration, Op: "Sync service a"})
	m = updated.(Model)
	if m.opProgress == nil {
		t.Fatal("opProgress must be retained after command completion")
	}

	updated, _ = m.Update(modal.SubmitSyncServiceStrategyMsg{TaskID: "IN-001", ServiceName: "b", Strategy: task.SyncStrategyMerge})
	m = updated.(Model)
	if len(m.opProgress.Services) != 0 {
		t.Fatalf("new operation must replace snapshot, got %+v", m.opProgress.Services)
	}
}

func TestModel_CloseTask_OpProgressUsesTypedSteps(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	updated, _ := m.Update(ServicesLoadedMsg{TaskID: "IN-001", Services: []domain.Service{{Name: "a"}, {Name: "b"}}})
	m = updated.(Model)

	updated, _ = m.Update(modal.SubmitCloseTaskMsg{TaskID: "IN-001"})
	m = updated.(Model)
	if m.opProgress == nil || m.opProgress.Op != "CLOSE" {
		t.Fatalf("opProgress = %+v, want CLOSE snapshot", m.opProgress)
	}

	updated, _ = m.Update(OutputLineMsg{Line: "[a:fetch] fetched origin"})
	m = updated.(Model)
	updated, _ = m.Update(OutputLineMsg{Line: "[b:fetch] fetched origin"})
	m = updated.(Model)

	updated, _ = m.Update(CloseTaskFinishedMsg{Generation: m.operationGeneration, Result: task.CloseTaskResult{
		TaskID: "IN-001",
		Steps: []task.CloseTaskStep{
			{Name: "a:fetch", Status: task.StepStatusOK},
			{Name: "b:merge:develop", Status: task.StepStatusFailed},
		},
	}})
	m = updated.(Model)
	if got := m.opProgress.Services["a"].State; got != panels.ProgressDone {
		t.Fatalf("a state = %d, want done", got)
	}
	if got := m.opProgress.Services["b"].State; got != panels.ProgressFailed {
		t.Fatalf("b state = %d, want failed", got)
	}
}

func TestModel_PushTask_OpProgressFailureFinish(t *testing.T) {
	m := newTestModel(t, &mockManager{})
	updated, _ := m.Update(ServicesLoadedMsg{TaskID: "IN-001", Services: []domain.Service{{Name: "a"}}})
	m = updated.(Model)
	m.beginOpProgress("IN-001", "PUSH")

	updated, _ = m.Update(OutputLineMsg{Line: "[a] pushing..."})
	m = updated.(Model)
	updated, _ = m.Update(CommandDoneMsg{Err: errors.New("push failed"), Op: "Push task IN-001"})
	m = updated.(Model)
	if got := m.opProgress.Services["a"].State; got != panels.ProgressFailed {
		t.Fatalf("a state = %d, want failed after errored finish", got)
	}
}

func (m *mockManager) AdvanceRelease(ctx context.Context, releaseID, _ string, statusCh chan<- string) (domain.Release, error) {
	return m.PromoteRelease(ctx, releaseID, statusCh)
}

func (m *mockManager) ReleaseEvents(r domain.Release) []task.ReleaseEvent {
	if m.releaseEvents != nil {
		return m.releaseEvents
	}
	return gitFlowReleaseEvents(r)
}

// gitFlowReleaseEvents mirrors the events of the git-flow release machine for test managers.
func gitFlowReleaseEvents(r domain.Release) []task.ReleaseEvent {
	switch r.Status {
	case domain.ReleaseStatusPrepared, domain.ReleaseStatusMasterMerged:
		return []task.ReleaseEvent{{Name: "advance", Key: "F"}}
	case domain.ReleaseStatusAwaitingMasterMerge:
		return []task.ReleaseEvent{{Name: "merge", Key: "M", Action: "merge_reviews"}}
	}
	return nil
}

func (m *mockManager) AdvanceTask(context.Context, string, string, chan<- string) error { return nil }
