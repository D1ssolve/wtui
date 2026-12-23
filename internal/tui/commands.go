package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/ai"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/logutil"
	"github.com/D1ssolve/wtui/internal/shell"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tracker"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
)

type TasksLoadedMsg struct{ Tasks []domain.Task }

type ReposLoadedMsg struct {
	Repos []domain.Repo
	Err   error
}

type ServicesLoadedMsg struct {
	TaskID     string
	Generation uint64
	// Load numbers the read when it was issued (0: not numbered); see serviceLoads.
	Load     uint64
	Services []domain.Service
}

type CloneSourceServicesLoadedMsg struct {
	SourceTaskID string
	Services     []domain.Service
	Err          error
}

type OutputLineMsg struct {
	Line string
	Next tea.Cmd
}

type CommandDoneMsg struct {
	Generation uint64
	Err        error
	Op         string
	// TaskID names the task the command ran for; empty for commands without one.
	TaskID string
}

type PartialInitDoneMsg struct {
	Generation uint64
	Result     task.PartialFailureResult
	Err        error
	Op         string
}

type PartialAddDoneMsg struct {
	Generation uint64
	Result     task.PartialFailureResult
	Err        error
	Op         string
}

type LazygitDoneMsg struct {
	Generation   uint64
	TaskID       string
	ServiceName  string
	WorktreePath string
	Err          error
}

type ServiceBranchesLoadedMsg struct {
	TaskID      string
	ServiceName string
	Branches    []string
	Err         error
}

type ServiceFlowOverrideDoneMsg struct {
	Generation  uint64
	TaskID      string
	ServiceName string
	Override    gitflow.TaskServiceOverride
	Cleared     bool
	Err         error
}

type LoadFailedMsg struct {
	Err    error
	Op     string
	TaskID string
	// Generation is the task-selection generation of a task read; a superseded read is stale.
	Generation uint64
	Load       uint64
}

func loadTasksCmd(mgr task.Manager, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		tasks, err := mgr.List(ctx)
		if err != nil {
			return LoadFailedMsg{Err: err, Op: "Load tasks"}
		}
		return TasksLoadedMsg{Tasks: tasks}
	}
}

// serviceLoads numbers service reads in the order they are issued, so a late answer of an earlier
// read for the same selection is recognised as superseded.
var serviceLoads atomic.Uint64

func loadServicesCmd(mgr task.Manager, taskID string, generation, opGeneration uint64) tea.Cmd {
	load := serviceLoads.Add(1)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 30*time.Second)
		defer cancel()
		services, err := mgr.ListServices(ctx, taskID)
		if err != nil {

			if errors.Is(err, task.ErrTaskNotFound) {
				return ServicesLoadedMsg{TaskID: taskID, Generation: generation, Load: load, Services: nil}
			}
			return LoadFailedMsg{Err: err, Op: loadServicesOp(taskID), TaskID: taskID, Generation: generation, Load: load}
		}
		return ServicesLoadedMsg{TaskID: taskID, Generation: generation, Load: load, Services: services}
	}
}

func loadCloneSourceServicesCmd(mgr task.Manager, taskID string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 30*time.Second)
		defer cancel()
		services, err := mgr.ListServices(ctx, taskID)
		return CloneSourceServicesLoadedMsg{SourceTaskID: taskID, Services: services, Err: err}
	}
}

func loadReposCmd(mgr task.Manager, force bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		repos, err := mgr.Repos(ctx, force)
		if err != nil {
			return ReposLoadedMsg{Err: err}
		}
		return ReposLoadedMsg{Repos: repos}
	}
}

// orderedStatusCmd runs work when the command executes and delivers every status line it sent
// before its result, so no line of one operation can arrive after it finished and be taken for
// output of the next one.
func orderedStatusCmd(work func(statusCh chan<- string) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		statusCh := make(chan string, 32)
		doneCh := make(chan tea.Msg, 1)
		go func() {
			done := work(statusCh)
			close(statusCh)
			doneCh <- done
		}()
		return readStatusOrDone(statusCh, doneCh)()
	}
}

func loadServicesOp(taskID string) string { return "Load services for task " + taskID }

func initTaskCmd(mgr task.Manager, params task.InitParams, generation uint64) tea.Cmd {
	return orderedStatusCmd(func(statusCh chan<- string) tea.Msg {
		params.StatusCh = statusCh
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), params.TaskID), 5*time.Minute)
		defer cancel()
		partial, err := mgr.Init(ctx, params)
		if err != nil && len(partial.SucceededServices) > 0 && len(partial.FailedServices) > 0 {
			partial.TaskID = params.TaskID
			return PartialInitDoneMsg{Generation: generation, Result: partial, Err: err, Op: "Init task " + params.TaskID}
		}
		return CommandDoneMsg{Generation: generation, Err: err, Op: "Init task " + params.TaskID, TaskID: params.TaskID}
	})
}

func addServiceCmd(mgr task.Manager, params task.AddParams, generation uint64) tea.Cmd {
	return orderedStatusCmd(func(statusCh chan<- string) tea.Msg {
		params.StatusCh = statusCh
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), params.TaskID), 5*time.Minute)
		defer cancel()
		partial, err := mgr.Add(ctx, params)
		if err != nil && len(partial.SucceededServices) > 0 && len(partial.FailedServices) > 0 {
			partial.TaskID = params.TaskID
			return PartialAddDoneMsg{Generation: generation, Result: partial, Err: err, Op: "Add services to " + params.TaskID}
		}
		return CommandDoneMsg{Generation: generation, Err: err, Op: "Add services to " + params.TaskID, TaskID: params.TaskID}
	})
}

func convertHotfixCmd(mgr task.Manager, params task.ConvertHotfixParams, generation uint64) tea.Cmd {
	return orderedStatusCmd(func(statusCh chan<- string) tea.Msg {
		params.StatusCh = statusCh
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), params.SourceTaskID), 10*time.Minute)
		defer cancel()
		err := mgr.ConvertHotfixToFeature(ctx, params)
		return ConvertHotfixDoneMsg{Generation: generation, SourceTaskID: params.SourceTaskID, TargetTaskID: params.TargetTaskID, Err: err}
	})
}

func syncTaskCmd(mgr task.Manager, taskID string, strategy task.SyncStrategy, generation uint64) tea.Cmd {
	return orderedStatusCmd(func(statusCh chan<- string) tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 5*time.Minute)
		defer cancel()
		err := mgr.SyncTask(ctx, taskID, strategy, statusCh)
		return CommandDoneMsg{Generation: generation, Err: err, Op: "Sync task " + taskID, TaskID: taskID}
	})
}

func riderTaskCmd(taskID, dir string, generation uint64) tea.Cmd {
	return execProcessCmd("rider", []string{taskID + ".sln"}, dir, taskID, "Open Rider for "+taskID, generation)
}

func editorTaskCmd(editor, taskID, dir string, generation uint64) tea.Cmd {
	target := "."
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(editor)), ".exe") {
	case "code", "code-insiders", "codium", "cursor":
		target = taskID + ".code-workspace"
	}
	return execProcessCmd(editor, []string{target}, dir, taskID, "Open "+editor+" for "+taskID, generation)
}

func openReleaseFolderCmd(executable, releaseID, dir string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		path := dir
		var err error
		if dir == "" {
			err = errors.New("release directory is empty")
		} else {
			var absolute string
			absolute, err = filepath.Abs(dir)
			if err == nil {
				path = absolute
				var info os.FileInfo
				info, err = os.Stat(path)
				if err == nil && !info.IsDir() {
					err = errors.New("release path is not a directory")
				}
			}
		}
		op := fmt.Sprintf("Open %s for release %s folder %q", executable, releaseID, path)
		if err != nil {
			return execProcessDoneMsg(op, fmt.Errorf("%s: %w", op, err), generation)
		}
		return execProcessCmd(executable, []string{path}, path, "", op, generation)()
	}
}

func lazygitServiceCmd(taskID, serviceName, worktreePath string, generation uint64) tea.Cmd {
	c := lazygitServiceExecCmd(worktreePath)
	return tea.ExecProcess(c, func(err error) tea.Msg {
		return LazygitDoneMsg{
			Generation:   generation,
			TaskID:       taskID,
			ServiceName:  serviceName,
			WorktreePath: worktreePath,
			Err:          err,
		}
	})
}

func lazygitServiceExecCmd(worktreePath string) *exec.Cmd {
	c := exec.Command("lazygit", "-p", worktreePath)
	c.Dir = worktreePath
	return c
}

func pushTaskCmd(mgr task.Manager, taskID string, generation uint64) tea.Cmd {
	return orderedStatusCmd(func(statusCh chan<- string) tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 5*time.Minute)
		defer cancel()
		err := mgr.PushTask(ctx, taskID, statusCh)
		return CommandDoneMsg{Generation: generation, Err: err, Op: "Push task " + taskID, TaskID: taskID}
	})
}

func pushServiceCmd(mgr task.Manager, taskID, serviceName string, generation uint64) tea.Cmd {
	return orderedStatusCmd(func(statusCh chan<- string) tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 5*time.Minute)
		defer cancel()
		err := mgr.PushService(ctx, taskID, serviceName, statusCh)
		return CommandDoneMsg{Generation: generation, Err: err, Op: "Push service " + serviceName, TaskID: taskID}
	})
}

func syncServiceCmd(mgr task.Manager, taskID, serviceName string, strategy task.SyncStrategy, generation uint64) tea.Cmd {
	return orderedStatusCmd(func(statusCh chan<- string) tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 5*time.Minute)
		defer cancel()
		err := mgr.SyncService(ctx, taskID, serviceName, strategy, statusCh)
		return CommandDoneMsg{Generation: generation, Err: err, Op: "Sync service " + serviceName, TaskID: taskID}
	})
}

func stashServiceCmd(mgr task.Manager, taskID, serviceName string, pop bool, includeUntracked bool, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 30*time.Second)
		defer cancel()
		op := "Stashing service " + serviceName
		if pop {
			op = "Unstashing service " + serviceName
		}
		return CommandDoneMsg{Generation: generation, Err: mgr.StashService(ctx, taskID, serviceName, pop, includeUntracked), Op: op, TaskID: taskID}
	}
}

func removeServiceCmd(mgr task.Manager, taskID, serviceName string, removeBranch bool, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 30*time.Second)
		defer cancel()
		return CommandDoneMsg{Generation: generation, Err: mgr.RemoveService(ctx, taskID, serviceName, removeBranch), Op: "Remove service " + serviceName, TaskID: taskID}
	}
}

func loadServiceBranchesCmd(mgr task.Manager, taskID, serviceName string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 30*time.Second)
		defer cancel()
		branches, err := mgr.ServiceRemoteBranches(ctx, taskID, serviceName)
		return ServiceBranchesLoadedMsg{TaskID: taskID, ServiceName: serviceName, Branches: branches, Err: err}
	}
}

func serviceFlowOverrideCmd(mgr task.Manager, submit modal.SubmitServiceFlowOverrideMsg, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), submit.TaskID), 2*time.Minute)
		defer cancel()
		done := ServiceFlowOverrideDoneMsg{Generation: generation, TaskID: submit.TaskID, ServiceName: submit.ServiceName, Override: submit.Override, Cleared: submit.Clear}
		if submit.Clear {
			done.Err = mgr.ClearServiceFlowOverride(ctx, submit.TaskID, submit.ServiceName)
		} else {
			done.Err = mgr.SetServiceFlowOverride(ctx, submit.TaskID, submit.ServiceName, submit.Override)
		}
		return done
	}
}

func validateTaskCmd(parent context.Context, mgr task.Manager, taskID string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(parent, taskID), 30*time.Second)
		defer cancel()

		validation, err := mgr.ValidateTask(ctx, taskID)
		if err == nil {
			// Cancellation during service discovery can leave an empty result.
			err = ctx.Err()
		}

		return ValidationResultMsg{Generation: generation, TaskID: taskID, Validation: validation, Err: err}
	}
}

func closeTaskCmd(mgr task.Manager, params task.CloseTaskParams, generation uint64) tea.Cmd {
	statusCh := make(chan string, 32)
	doneCh := make(chan CloseTaskFinishedMsg, 1)
	params.StatusCh = statusCh

	go func() {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), params.TaskID), 10*time.Minute)
		defer cancel()
		result, err := mgr.CloseTask(ctx, params)
		doneCh <- CloseTaskFinishedMsg{Generation: generation, Result: result, DryRun: params.DryRun, Err: err}
		close(doneCh)
	}()

	return readStatusOrDone(statusCh, doneCh)
}

// scanCleanupCandidatesCmd runs a read-only scan over every task and every
// released release, planning cleanup for each so the dialog can show readiness
// and block reasons. Planning never mutates; per-item plan failures block that
// item instead of failing the scan.
func scanCleanupCandidatesCmd(mgr task.Manager, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx := task.WithRemoteRefSnapshot(context.Background())

		tasks, err := mgr.List(ctx)
		if err != nil {
			return CleanupScanReadyMsg{Generation: generation, Err: fmt.Errorf("list tasks: %w", err)}
		}
		releases, err := mgr.ListReleases(ctx)
		if err != nil {
			return CleanupScanReadyMsg{Generation: generation, Err: fmt.Errorf("list releases: %w", err)}
		}

		candidates := make([]modal.CleanupCandidate, len(tasks)+len(releases))

		const cleanupScanConcurrency = 10
		sem := make(chan struct{}, cleanupScanConcurrency)
		var wg sync.WaitGroup
		plan := func(index int, candidate modal.CleanupCandidate, run func() (int, int, bool, string)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					candidate.Reason = ctx.Err().Error()
					candidates[index] = candidate
					return
				}
				defer func() { <-sem }()
				candidate.Services, candidate.Resources, candidate.Ready, candidate.Reason = run()
				candidates[index] = candidate
			}()
		}

		for index, taskInfo := range tasks {
			plan(index, modal.CleanupCandidate{Kind: modal.CleanupKindTask, ID: taskInfo.ID}, func() (int, int, bool, string) {
				cleanupPlan, planErr := mgr.PlanTaskCleanup(ctx, task.TaskCleanupRequest{TaskID: taskInfo.ID})
				if planErr != nil {
					return 0, 0, false, "plan failed: " + planErr.Error()
				}
				preview := cleanupPlan.Preview()
				resources := 0
				for _, service := range preview.Services {
					if service.WorktreePath != "" {
						resources++
					}
				}
				if len(preview.Blockers) > 0 {
					return len(preview.Services), resources, false, strings.Join(preview.Blockers, "; ")
				}
				if len(preview.Services) == 0 {
					resources = 1 // The planner removes the orphan task directory.
				}
				return len(preview.Services), resources, true, ""
			})
		}
		index := len(tasks)
		for _, release := range releases {
			if release.Status != domain.ReleaseStatusReleased {
				continue
			}
			plan(index, modal.CleanupCandidate{Kind: modal.CleanupKindRelease, ID: release.ID}, func() (int, int, bool, string) {
				cleanupPlan, planErr := mgr.PlanReleaseCleanup(ctx, release.ID, task.ReleaseCleanupSelection{RemoveRelease: true, DeleteLocalReleaseBranches: true})
				if planErr != nil {
					return 0, 0, false, "plan failed: " + planErr.Error()
				}
				preview := cleanupPlan.Preview()
				if len(preview.Blockers) > 0 {
					return len(preview.Services), len(preview.Tasks), false, strings.Join(preview.Blockers, "; ")
				}
				return len(preview.Services), len(preview.Tasks), true, ""
			})
			index++
		}
		wg.Wait()
		return CleanupScanReadyMsg{Generation: generation, Candidates: candidates[:index]}
	}
}

func listTagsCmd(parent context.Context, mgr task.Manager, taskID string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(parent, taskID), 30*time.Second)
		defer cancel()

		tags, err := mgr.ListTags(ctx, taskID)
		return TagListMsg{Generation: generation, TaskID: taskID, Tags: tags, Err: err}
	}
}

func loadReleasesCmd(mgr task.Manager) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		releases, err := mgr.ListReleases(ctx)
		return ReleasesLoadedMsg{Releases: releases, Err: err}
	}
}

func planReleaseCleanupCmd(mgr task.Manager, releaseID string, selection task.ReleaseCleanupSelection, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		plan, err := mgr.PlanReleaseCleanup(ctx, releaseID, selection)
		return ReleaseCleanupPlanReadyMsg{Generation: generation, Plan: plan, Err: err}
	}
}

func executeReleaseCleanupCmd(mgr task.Manager, plan task.ReleaseCleanupPlan, releaseID string, generation uint64) tea.Cmd {
	statusCh := make(chan string, 32)
	doneCh := make(chan ReleaseCleanupDoneMsg, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		result, err := mgr.ExecuteReleaseCleanup(ctx, plan, statusCh)
		if result.ReleaseID == "" {
			result.ReleaseID = releaseID
		}
		close(statusCh)
		doneCh <- ReleaseCleanupDoneMsg{Generation: generation, Result: result, Err: err}
		close(doneCh)
	}()
	return readStatusOrDone(statusCh, doneCh)
}

func planTaskCleanupCmd(mgr task.Manager, taskID string, deleteRemoteBranches bool, generation, operationGeneration uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 2*time.Minute)
		defer cancel()
		plan, err := mgr.PlanTaskCleanup(ctx, task.TaskCleanupRequest{TaskID: taskID, DeleteRemoteTaskBranches: deleteRemoteBranches})
		return TaskCleanupPlanReadyMsg{TaskID: taskID, Generation: generation, OperationGeneration: operationGeneration, Plan: plan, Err: err}
	}
}

func executeTaskCleanupCmd(mgr task.Manager, plan task.TaskCleanupPlan, taskID string, selection task.TaskCleanupExecutionSelection, generation, operationGeneration uint64) tea.Cmd {
	statusCh := make(chan string, 32)
	doneCh := make(chan TaskCleanupDoneMsg, 1)
	go func() {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 10*time.Minute)
		defer cancel()
		result, err := mgr.ExecuteTaskCleanup(ctx, plan, statusCh, selection)
		if result.TaskID == "" {
			result.TaskID = taskID
		}
		close(statusCh)
		doneCh <- TaskCleanupDoneMsg{
			TaskID:              taskID,
			Generation:          generation,
			OperationGeneration: operationGeneration,
			Result:              result,
			Err:                 err,
		}
		close(doneCh)
	}()
	return readStatusOrDone(statusCh, doneCh)
}

func forceTaskCleanupCmd(mgr task.Manager, taskID string, deleteRemoteBranches bool, generation, operationGeneration uint64) tea.Cmd {
	statusCh := make(chan string, 32)
	doneCh := make(chan TaskCleanupDoneMsg, 1)
	go func() {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 10*time.Minute)
		defer cancel()
		result, err := mgr.ForceTaskCleanup(ctx, taskID, deleteRemoteBranches, statusCh)
		close(statusCh)
		doneCh <- TaskCleanupDoneMsg{TaskID: taskID, Generation: generation, OperationGeneration: operationGeneration, Result: result, Err: err}
		close(doneCh)
	}()
	return readStatusOrDone(statusCh, doneCh)
}

func createReleaseCmd(mgr task.Manager, params task.CreateReleaseParams, generation uint64) tea.Cmd {
	statusCh := make(chan string, 32)
	doneCh := make(chan CreateReleaseDoneMsg, 1)
	params.StatusCh = statusCh

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()

		release, err := mgr.CreateRelease(ctx, params)
		close(statusCh)
		doneCh <- CreateReleaseDoneMsg{Generation: generation, Release: release, Err: err}
		close(doneCh)
	}()

	return readStatusOrDone(statusCh, doneCh)
}

func inspectTaskMergeCmd(mgr task.Manager, taskID string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 2*time.Minute)
		defer cancel()
		inspection, err := mgr.InspectTaskMerge(ctx, taskID)
		return TaskMergeInspectionMsg{TaskID: taskID, Generation: generation, Inspection: inspection, Err: err}
	}
}

func inspectReleaseMergeCmd(mgr task.Manager, releaseID string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		inspection, err := mgr.InspectReleaseMerge(ctx, releaseID)
		return ReleaseMergeInspectionMsg{ReleaseID: releaseID, Generation: generation, Inspection: inspection, Err: err}
	}
}

func mergeTaskMRsCmd(mgr task.Manager, taskID string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 10*time.Minute)
		defer cancel()
		result, err := mgr.MergeTaskMRs(ctx, taskID)
		// The command, not the result, owns the task identity: an early error returns an empty result.
		result.TaskID = taskID
		return TaskMergeDoneMsg{Generation: generation, Result: result, Err: err}
	}
}

func mergeServiceMRCmd(mgr task.Manager, taskID, serviceName string, generation uint64, selection ...task.MRSelection) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 10*time.Minute)
		defer cancel()
		result, err := mgr.MergeServiceMR(ctx, taskID, serviceName, selection...)
		result.TaskID = taskID
		return TaskMergeDoneMsg{Generation: generation, Result: result, Err: err}
	}
}

func mergeReleaseMRsCmd(mgr task.Manager, releaseID string, generation uint64) tea.Cmd {
	statusCh := make(chan string, 32)
	doneCh := make(chan ReleaseMergeDoneMsg, 1)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		release, result, err := mgr.MergeReleaseMRs(ctx, releaseID, statusCh)
		close(statusCh)
		doneCh <- ReleaseMergeDoneMsg{Generation: generation, Release: release, Result: result, Err: err}
		close(doneCh)
	}()

	return readStatusOrDone(statusCh, doneCh)
}

// advanceReleaseCmd fires a workflow event; an empty event re-checks the current wait condition.
func advanceReleaseCmd(parent context.Context, mgr task.Manager, releaseID, event string, generation uint64) tea.Cmd {
	statusCh := make(chan string, 32)
	doneCh := make(chan ReleaseActionDoneMsg, 1)
	go func() {
		ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
		defer cancel()
		release, err := mgr.AdvanceRelease(ctx, releaseID, event, statusCh)
		close(statusCh)
		action := event
		if action == "" {
			action = "check"
		}
		doneCh <- ReleaseActionDoneMsg{Generation: generation, Action: action, Release: release, Err: err}
		close(doneCh)
	}()
	return readStatusOrDone(statusCh, doneCh)
}

func retryReleaseCmd(parent context.Context, mgr task.Manager, releaseID string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
		defer cancel()
		release, err := mgr.RetryRelease(ctx, releaseID)
		return ReleaseActionDoneMsg{Generation: generation, Action: "retry", Release: release, Err: err}
	}
}

func planReleaseTaskMergesCmd(mgr task.Manager, params task.CreateReleaseParams, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		plan, err := mgr.PlanReleaseTaskMerges(ctx, params)
		return ReleaseTaskMergePlanReadyMsg{Generation: generation, Plan: plan, Err: err}
	}
}

func planReleaseTaskAddCmd(mgr task.Manager, releaseID string, taskIDs []string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		plan, err := mgr.PlanReleaseTaskAdd(ctx, releaseID, taskIDs)
		return ReleaseTaskAddPlanReadyMsg{Generation: generation, Plan: plan, Err: err}
	}
}

func addReleaseTasksCmd(mgr task.Manager, plan task.ReleaseTaskAddPlan, generation uint64) tea.Cmd {
	statusCh := make(chan string, 32)
	doneCh := make(chan ReleaseActionDoneMsg, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		release, err := mgr.AddReleaseTasks(ctx, plan, statusCh)
		close(statusCh)
		doneCh <- ReleaseActionDoneMsg{Generation: generation, Action: "add tasks to", Release: release, Err: err}
		close(doneCh)
	}()
	return readStatusOrDone(statusCh, doneCh)
}

func planReleaseTaskMergeRetryCmd(mgr task.Manager, releaseID string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		plan, err := mgr.PlanReleaseTaskMergeRetry(ctx, releaseID)
		return ReleaseTaskMergeRetryPlanReadyMsg{ReleaseID: releaseID, Generation: generation, Plan: plan, Err: err}
	}
}

func retryReleaseTaskMergesCmd(mgr task.Manager, releaseID string, plan *task.ReleaseTaskMergePlan, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		release, err := mgr.RetryReleaseTaskMerges(ctx, releaseID, plan)
		return ReleaseActionDoneMsg{Generation: generation, Action: "retry", Release: release, Err: err}
	}
}

func loadTaskWorkflowCmd(mgr task.Manager, taskID string, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(logutil.WithTaskID(context.Background(), taskID), 30*time.Second)
		defer cancel()
		workflow, err := mgr.TaskWorkflow(ctx, taskID)
		flow, flowErr := mgr.TaskFlow(ctx, taskID)
		return TaskWorkflowLoadedMsg{TaskID: taskID, Generation: generation, Workflow: workflow, Err: err, Flow: flow, FlowErr: flowErr}
	}
}

// loadReleaseVersionsCmd answers the create-release dialog for the selection it asked about, also
// when the load fails: the dialog covers the output panel, so it has to show the failure itself.
func loadReleaseVersionsCmd(mgr task.Manager, taskIDs []string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		versions, err := mgr.ProposeReleaseVersions(ctx, taskIDs)
		if err != nil {
			return panels.ReleaseVersionsLoadedMsg{TaskIDs: taskIDs, Err: err}
		}
		skipped, err := task.ReleaseOverrideSkips(ctx, mgr, taskIDs)
		if err != nil {
			return panels.ReleaseVersionsLoadedMsg{TaskIDs: taskIDs, Err: err}
		}

		return panels.ReleaseVersionsLoadedMsg{TaskIDs: taskIDs, Versions: versions, Skipped: skipped}
	}
}

type forgePipelineStatusParams struct {
	Branch   string
	Provider forge.ForgeProvider
}

type forgeCreateMRParams struct {
	Description string
	Title       string
	Force       bool
}

func forgeOpCmd(mgr task.Manager, op string, taskID string, serviceName string, params any, generation uint64) tea.Cmd {
	return func() tea.Msg {
		ctxBase := context.Background()
		if taskID != "" {
			ctxBase = logutil.WithTaskID(ctxBase, taskID)
		}
		ctx, cancel := context.WithTimeout(ctxBase, 2*time.Minute)
		defer cancel()

		switch op {
		case "create_missing_mrs":
			p, ok := params.(forgeCreateMRParams)
			if !ok {
				return ForgeResultMsg{Generation: generation, TaskID: taskID, Op: op, Err: errors.New("invalid params for create_missing_mrs")}
			}
			result, err := mgr.ForgeCreateMissingMRs(ctx, taskID, p.Title, p.Force, p.Description)
			return ForgeResultMsg{Generation: generation, TaskID: taskID, Op: op, Data: result, Err: err, Description: p.Description}

		case "pipeline_status":
			p, ok := params.(forgePipelineStatusParams)
			if !ok {
				return ForgeResultMsg{Generation: generation, TaskID: taskID, ServiceName: serviceName, Op: op, Err: errors.New("invalid params for pipeline_status")}
			}
			result, err := mgr.ForgePipelineStatus(ctx, taskID, serviceName, p.Branch)
			return ForgeResultMsg{Generation: generation, TaskID: taskID, ServiceName: serviceName, Op: op, Provider: p.Provider, Data: result, Err: err}

		case "list_issues":
			p, ok := params.(forge.ListIssuesParams)
			if !ok {
				return ForgeResultMsg{Generation: generation, TaskID: taskID, ServiceName: serviceName, Op: op, Err: errors.New("invalid params for list_issues")}
			}
			result, err := mgr.ForgeListIssues(ctx, taskID, serviceName, p)
			return ForgeResultMsg{Generation: generation, TaskID: taskID, ServiceName: serviceName, Op: op, Data: result, Err: err}

		default:
			return ForgeResultMsg{Generation: generation, TaskID: taskID, ServiceName: serviceName, Op: op, Err: errors.New("unsupported forge operation: " + op)}
		}
	}
}

func readStatusOrDone[T any](statusCh <-chan string, doneCh <-chan T) tea.Cmd {
	// select picks randomly among ready cases, so lines still buffered when done
	// arrives are delivered before it rather than dropped.
	var flush func(done T) tea.Msg
	flush = func(done T) tea.Msg {
		select {
		case line, ok := <-statusCh:
			if ok {
				return OutputLineMsg{Line: line, Next: func() tea.Msg { return flush(done) }}
			}
		default:
		}
		return any(done).(tea.Msg)
	}
	var next func() tea.Cmd
	next = func() tea.Cmd {
		return func() tea.Msg {
			ch := statusCh
			if ch != nil {
				select {
				case line, ok := <-ch:
					if ok {
						return OutputLineMsg{Line: line, Next: next()}
					}
					ch = nil
				default:
				}
			}

			select {
			case line, ok := <-ch:
				if ok {
					return OutputLineMsg{Line: line, Next: next()}
				}
			case msg := <-doneCh:
				return flush(msg)
			}

			return flush(<-doneCh)
		}
	}

	return next()
}

func shellExecCommand(command, dir string) *exec.Cmd {
	c := shell.Command(context.Background(), command)
	c.Dir = dir
	return c
}

func execShellCmd(command, dir string, generation uint64) tea.Cmd {
	return execTeaProcess(shellExecCommand(command, dir), "", "Run shell command", generation)
}

func execProcessCmd(name string, args []string, dir, taskID, op string, generation uint64) tea.Cmd {
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe") {
	case "zed":
		args = append([]string{"--new"}, args...)
	case "code", "code-insiders", "codium", "cursor":
		args = append([]string{"--new-window"}, args...)
	}
	c := exec.Command(name, args...)
	c.Dir = dir
	return execTeaProcess(c, taskID, op, generation)
}

func execTeaProcess(c *exec.Cmd, taskID, op string, generation uint64) tea.Cmd {
	return tea.ExecProcess(c, func(err error) tea.Msg {
		return CommandDoneMsg{Generation: generation, Err: err, Op: op, TaskID: taskID}
	})
}

func execProcessDoneMsg(op string, err error, generation uint64) tea.Msg {
	return CommandDoneMsg{Generation: generation, Err: err, Op: op}
}

type ExplanationMsg struct {
	Subject string
	// TaskID is the task whose recorded failure the request describes; empty for any other request.
	TaskID      string
	Request     ai.FailureRequest
	Explanation ai.Explanation
	Err         error
}

type TrackerIssuesMsg struct {
	Index  int
	Issues []tracker.Issue
	Err    error
}

type TrackerIssueMsg struct {
	Issue tracker.IssueDetail
	Err   error
}

func trackerIssuesCmd(mgr task.Manager, index int, query string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		issues, err := mgr.ListTrackerIssues(ctx, query)
		return TrackerIssuesMsg{Index: index, Issues: issues, Err: err}
	}
}

func (m *Model) loadTrackerQuery(index int) tea.Cmd {
	q := m.cfg.Tracker.Queries[index]
	m.outputPanel.AppendLine("Loading tracker issues: " + q.Name + "...")
	return trackerIssuesCmd(m.mgr, index, q.Query)
}

func trackerIssueCmd(mgr task.Manager, key string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		issue, err := mgr.GetTrackerIssue(ctx, key)
		return TrackerIssueMsg{Issue: issue, Err: err}
	}
}

func explainFailureCmd(assistant ai.Assistant, subject, taskID string, request ai.FailureRequest) tea.Cmd {
	return func() tea.Msg {
		explanation, err := assistant.Explain(context.Background(), request)
		return ExplanationMsg{Subject: subject, TaskID: taskID, Request: request, Explanation: explanation, Err: err}
	}
}

type TaskAdvanceDoneMsg struct {
	Generation uint64
	TaskID     string
	Outcome    string
	Err        error
}

func advanceTaskCmd(parent context.Context, mgr task.Manager, taskID, event string, generation uint64) tea.Cmd {
	statusCh := make(chan string, 32)
	doneCh := make(chan TaskAdvanceDoneMsg, 1)
	go func() {
		ctx, cancel := context.WithTimeout(parent, 30*time.Minute)
		defer cancel()
		err := mgr.AdvanceTask(ctx, taskID, event, statusCh)
		close(statusCh)
		done := TaskAdvanceDoneMsg{Generation: generation, TaskID: taskID, Err: err}
		if err == nil {
			readCtx, stopRead := context.WithTimeout(context.WithoutCancel(parent), 30*time.Second)
			workflow, readErr := mgr.TaskWorkflow(readCtx, taskID)
			stopRead()
			done.Outcome = workflow.Outcome
			if readErr != nil {
				done.Err = fmt.Errorf("operation returned successfully; could not confirm its saved workflow: %w", readErr)
			}
		}
		doneCh <- done
		close(doneCh)
	}()
	return readStatusOrDone(statusCh, doneCh)
}
