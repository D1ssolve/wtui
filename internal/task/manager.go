// Package task orchestrates task lifecycle and release workflows.
package task

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"

	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/git"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/tracker"
	"github.com/D1ssolve/wtui/internal/validation"
)

type Resolver interface {
	Resolve(ctx context.Context, token string) (string, error)
	FindAll(ctx context.Context) ([]domain.Repo, error)
}

type RefreshingResolver interface {
	Refresh(ctx context.Context) ([]domain.Repo, error)
}

type SlnGenerator interface {
	Generate(ctx context.Context, taskDir, taskID string, services []domain.Service) error
}

type InitParams struct {
	TaskID       string
	Issue        *domain.Issue
	Services     []string
	BranchType   string
	BranchPrefix string
	BaseBranch   string

	// FromRemoteBranch imports the existing configured remote branch BranchPrefix+TaskID
	// from every discovered repository that has it; Services is ignored.
	FromRemoteBranch bool

	StatusCh chan<- string

	RemoteBranchStrategies map[string]RemoteBranchStrategy

	BranchSuffixes map[string]string
}

type AddParams struct {
	TaskID     string
	Services   []string
	BranchType string

	StatusCh chan<- string

	RemoteBranchStrategies map[string]RemoteBranchStrategy

	BranchSuffixes map[string]string
}

type ConvertHotfixParams struct {
	SourceTaskID string
	TargetTaskID string
	StatusCh     chan<- string
}

type CreateReleaseParams struct {
	Title                  string
	Description            string
	TaskIDs                []string
	ServiceVersions        map[string]string
	ServiceTagDescriptions map[string]string
	ConfirmedTaskMergePlan *ReleaseTaskMergePlan
	StartImmediately       bool
	StatusCh               chan<- string
}

// FinishReleaseParams carries release finalization inputs.
type FinishReleaseParams struct {
	// ReleaseID is the master-merged release to finalize. Required.
	ReleaseID string

	// StatusCh, when non-nil, receives human-readable progress lines streamed
	// from the finalization pipeline (mirrors CreateReleaseParams.StatusCh). The
	// channel is never closed by the manager; the caller owns it.
	StatusCh chan<- string
}

type Manager interface {
	Init(ctx context.Context, params InitParams) (PartialFailureResult, error)

	Add(ctx context.Context, params AddParams) (PartialFailureResult, error)
	ConvertHotfixToFeature(ctx context.Context, params ConvertHotfixParams) error

	List(ctx context.Context) ([]domain.Task, error)

	ListServices(ctx context.Context, taskID string) ([]domain.Service, error)

	Repos(ctx context.Context, refresh bool) ([]domain.Repo, error)

	SyncTask(ctx context.Context, taskID string, strategy SyncStrategy, lineCh chan<- string) error

	SyncService(ctx context.Context, taskID, serviceName string, strategy SyncStrategy, lineCh chan<- string) error

	PushTask(ctx context.Context, taskID string, lineCh chan<- string) error

	PushService(ctx context.Context, taskID, serviceName string, lineCh chan<- string) error

	StashService(ctx context.Context, taskID, serviceName string, pop bool, includeUntracked bool) error

	RemoveService(ctx context.Context, taskID string, serviceName string, removeBranch bool) error

	TaskFlow(ctx context.Context, taskID string) (*gitflow.ResolvedGitFlow, error)

	// ServiceFlowOverrides reads the task's per-service review redirects; none gives nil.
	ServiceFlowOverrides(ctx context.Context, taskID string) (map[string]gitflow.TaskServiceOverride, error)
	ServiceRemoteBranches(ctx context.Context, taskID, service string) ([]string, error)
	SetServiceFlowOverride(ctx context.Context, taskID, service string, o gitflow.TaskServiceOverride) error
	ClearServiceFlowOverride(ctx context.Context, taskID, service string) error

	ValidateTask(ctx context.Context, taskID string) (domain.TaskValidation, error)

	PlanCloseTask(ctx context.Context, taskID string) (ClosePlan, error)

	CloseTask(ctx context.Context, params CloseTaskParams) (CloseTaskResult, error)
	InspectTaskMerge(ctx context.Context, taskID string) (TaskMergeInspection, error)
	MergeTaskMRs(ctx context.Context, taskID string) (TaskMergeResult, error)
	MergeServiceMR(ctx context.Context, taskID, serviceName string, selection ...MRSelection) (TaskMergeResult, error)
	TaskWorkflow(ctx context.Context, taskID string) (domain.WorkflowSummary, error)
	// AdvanceTask fires a workflow event of the task's machine; an empty event re-checks its wait or retries a failed run state.
	AdvanceTask(ctx context.Context, taskID, event string, statusCh chan<- string) error

	ListReleases(ctx context.Context) ([]domain.Release, error)

	GetRelease(ctx context.Context, releaseID string) (domain.Release, error)

	CreateRelease(ctx context.Context, params CreateReleaseParams) (domain.Release, error)
	PromoteRelease(ctx context.Context, releaseID string, statusCh chan<- string) (domain.Release, error)
	// AdvanceRelease fires a workflow event of the release's current state; an empty event re-checks its wait condition.
	AdvanceRelease(ctx context.Context, releaseID, event string, statusCh chan<- string) (domain.Release, error)
	ReleaseEvents(release domain.Release) []ReleaseEvent
	InspectReleaseMerge(ctx context.Context, releaseID string) (ReleaseMergeInspection, error)
	MergeReleaseMRs(ctx context.Context, releaseID string, statusCh chan<- string) (domain.Release, ReleaseMergeResult, error)

	FinalizeRelease(ctx context.Context, params FinishReleaseParams) (domain.Release, error)

	// IsProtectedBranch reports whether branch is protected under the resolved
	// workflow. A branch is protected if it exactly equals the production or
	// integration branch, OR if it has the prefix of the release type or of a
	// task type marked shared.
	// Pure in-memory computation; performs no git I/O.
	IsProtectedBranch(ctx context.Context, branch string) bool

	// BuildReleasePreview computes display-only release execute facts from the
	// configured git-flow policy and release settings.
	BuildReleasePreview(ctx context.Context, versions map[string]string) (ReleasePreview, error)
	PlanReleaseTaskMerges(ctx context.Context, params CreateReleaseParams) (ReleaseTaskMergePlan, error)

	RetryRelease(ctx context.Context, releaseID string) (domain.Release, error)
	PlanReleaseTaskMergeRetry(ctx context.Context, releaseID string) (ReleaseTaskMergePlan, error)
	RetryReleaseTaskMerges(ctx context.Context, releaseID string, confirmed *ReleaseTaskMergePlan) (domain.Release, error)

	RejectRelease(ctx context.Context, releaseID string) (domain.Release, error)
	// PlanReleaseTaskAdd pins and checks the tasks to add to a prepared release; AddReleaseTasks executes that plan.
	PlanReleaseTaskAdd(ctx context.Context, releaseID string, taskIDs []string) (ReleaseTaskAddPlan, error)
	AddReleaseTasks(ctx context.Context, plan ReleaseTaskAddPlan, statusCh chan<- string) (domain.Release, error)

	RemoveRelease(ctx context.Context, releaseID string) error
	PlanReleaseCleanup(ctx context.Context, releaseID string, selection ReleaseCleanupSelection) (ReleaseCleanupPlan, error)
	ExecuteReleaseCleanup(ctx context.Context, plan ReleaseCleanupPlan, statusCh chan<- string) (ReleaseCleanupResult, error)

	// PlanTaskCleanup builds a read-only cleanup plan for a completed task.
	// Blocked plans carry reasons and authorize nothing.
	PlanTaskCleanup(ctx context.Context, request TaskCleanupRequest) (TaskCleanupPlan, error)
	// ExecuteTaskCleanup revalidates and executes a planned task cleanup.
	ExecuteTaskCleanup(ctx context.Context, plan TaskCleanupPlan, statusCh chan<- string, selections ...TaskCleanupExecutionSelection) (TaskCleanupResult, error)
	// ForceTaskCleanup removes task-owned local resources without completion checks.
	// Protected or non-task-owned branches remain untouched.
	ForceTaskCleanup(ctx context.Context, taskID string, deleteRemoteBranches bool, statusCh chan<- string) (TaskCleanupResult, error)

	ScanPrunableTasks(ctx context.Context) ([]domain.PruneCandidate, error)

	ListTags(ctx context.Context, taskID string) ([]domain.TagInfo, error)
	ProposeReleaseVersions(ctx context.Context, taskIDs []string) (map[string]string, error)

	ForgeCreateMissingMRs(ctx context.Context, taskID, title string, force bool, descriptions ...string) (TaskMRCreateResult, error)

	ForgePipelineStatus(ctx context.Context, taskID, serviceName string, branch string) ([]forge.PipelineStatus, error)

	ForgeListIssues(ctx context.Context, taskID, serviceName string, params forge.ListIssuesParams) ([]forge.IssueInfo, error)

	ListTrackerIssues(ctx context.Context, query string) ([]tracker.Issue, error)
	GetTrackerIssue(ctx context.Context, key string) (tracker.IssueDetail, error)
}

type manager struct {
	cfg          *config.Config
	git          git.Client
	discoverer   Resolver
	slnMgr       SlnGenerator
	validator    *validation.TaskValidator
	flow         *gitflow.ResolvedGitFlow
	forgeClients map[forge.ForgeProvider]forge.ForgeClient
	tracker      tracker.Tracker
	logger       *slog.Logger

	taskOverrides map[string]gitflow.TaskServiceOverride // Raw inputs on the operation-local copy only.
}

func New(
	cfg *config.Config,
	gitClient git.Client,
	disc Resolver,
	slnMgr SlnGenerator,
	validator *validation.TaskValidator,
	flow *gitflow.ResolvedGitFlow,
	forgeClients map[forge.ForgeProvider]forge.ForgeClient,
	logger *slog.Logger,
) Manager {
	var trk tracker.Tracker
	if cfg != nil && cfg.Tracker != nil {
		trk = tracker.NewPluginClient(tracker.BinaryName(cfg.Tracker.Plugin))
	}
	return &manager{
		cfg:          cfg,
		git:          gitClient,
		discoverer:   disc,
		slnMgr:       slnMgr,
		validator:    validator,
		flow:         flow,
		forgeClients: forgeClients,
		tracker:      trk,
		logger:       logger,
	}
}

func (m *manager) Repos(ctx context.Context, refresh bool) ([]domain.Repo, error) {
	if refresh {
		if refreshing, ok := m.discoverer.(RefreshingResolver); ok {
			return refreshing.Refresh(ctx)
		}
	}

	return m.discoverer.FindAll(ctx)
}

func (m *manager) taskDir(taskID string) string {
	return filepath.Join(m.cfg.TasksRoot, taskID)
}

// taskCleanupBranchCandidates returns exact task branches under configured
// git-flow rules. Cleanup must never delete a similarly named foreign branch.
func (m *manager) taskCleanupBranchCandidates(taskID string) map[string]gitflow.BranchType {
	candidates := make(map[string]gitflow.BranchType)
	if m.flow == nil || taskID == "" {
		return candidates
	}
	for branchType, rule := range m.flow.BranchTypes {
		for _, prefix := range rule.Prefixes {
			if prefix != "" {
				candidates[prefix+taskID] = branchType
			}
		}
	}
	return candidates
}

func (m *manager) isCleanupProtectedBranch(ctx context.Context, branch, taskID string) bool {
	branch = strings.TrimSpace(branch)
	if branch == "" || branch == "HEAD" || (strings.HasPrefix(branch, "(") && strings.HasSuffix(branch, ")")) {
		return true
	}
	exact, _ := m.protectedBranchPolicy()
	for _, protected := range exact {
		if protected == branch {
			return true
		}
	}
	if m.flow != nil {
		if rule, ok := m.flow.BranchTypes[gitflow.BranchTypeRelease]; ok {
			for _, prefix := range rule.Prefixes {
				if prefix != "" && strings.HasPrefix(branch, prefix) {
					return true
				}
			}
		}
	}
	_, owned := m.taskCleanupBranchCandidates(taskID)[branch]
	return !owned
}

func (m *manager) concurrency() int {
	if m == nil || m.cfg == nil || m.cfg.Concurrency <= 0 {
		return 4
	}

	return m.cfg.Concurrency
}

func validateTaskID(taskID string) error {
	if taskID == "" {
		return fmt.Errorf("%w: task ID must not be empty", ErrTaskNotFound)
	}
	if taskID == "." {
		return fmt.Errorf("invalid task ID %q: single dot is not allowed", taskID)
	}

	const banned = `/\<>:"|?*`
	for _, ch := range banned {
		if strings.ContainsRune(taskID, ch) {
			return fmt.Errorf("invalid task ID %q: contains forbidden character %q", taskID, string(ch))
		}
	}

	if strings.Contains(taskID, "..") {
		return fmt.Errorf("invalid task ID %q: contains path traversal sequence", taskID)
	}

	return nil
}

func (m *manager) ListTags(ctx context.Context, taskID string) ([]domain.TagInfo, error) {
	services, err := m.ListServices(ctx, taskID)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]domain.TagInfo)
	for _, svc := range services {
		tags, listErr := m.git.ListTags(ctx, svc.RepoPath)
		if listErr != nil {
			return nil, fmt.Errorf("list tags for service %s: %w", svc.Name, listErr)
		}

		for _, tag := range tags {
			if _, ok := seen[tag.Name]; !ok {
				seen[tag.Name] = tag
			}
		}
	}

	aggregated := make([]domain.TagInfo, 0, len(seen))
	for _, tag := range seen {
		aggregated = append(aggregated, tag)
	}

	slices.SortStableFunc(aggregated, func(a, b domain.TagInfo) int {
		switch {
		case a.IsSemver && b.IsSemver:
			return b.Version.Compare(a.Version)
		case a.IsSemver:
			return -1
		case b.IsSemver:
			return 1
		default:
			return strings.Compare(a.Name, b.Name)
		}
	})

	return aggregated, nil
}

func (m *manager) BuildReleasePreview(ctx context.Context, versions map[string]string) (ReleasePreview, error) {
	if m.cfg == nil {
		return ReleasePreview{}, fmt.Errorf("release preview: config is nil")
	}
	return BuildReleasePreview(*m.cfg, versions)
}
