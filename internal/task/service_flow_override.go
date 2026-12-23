package task

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

var (
	ErrServiceFlowOverrideTaskBranch    = errors.New("override target is a branch of this task")
	ErrServiceFlowOverrideMRConflict    = errors.New("conflicting MR")
	ErrServiceFlowOverrideActiveRelease = errors.New("service is in an active release")
)

// forTask runs after the task lock (when held). Never publish the copy back
// to the shared manager: the next operation must read its own snapshot.
func (m *manager) forTask(ctx context.Context, taskID string) (*manager, error) {
	return m.forTaskWithRetry(ctx, taskID, nil)
}

func (m *manager) forTaskWithRetry(ctx context.Context, taskID string, retry *TaskCleanupPlan) (*manager, error) {
	wrap := func(err error) error {
		return fmt.Errorf("read task %s flow overrides: %w", taskID, err)
	}
	overrides, err := m.ServiceFlowOverrides(ctx, taskID)
	if err != nil {
		return nil, wrap(err)
	}
	if len(overrides) == 0 {
		if retry == nil || len(retry.overrides) == 0 {
			return m, nil
		}
		// Directory cleanup unlinks metadata after finishing all Git steps.
		// A live file (including an explicit clear) always wins over approval.
		dir := m.taskDir(taskID)
		for _, file := range []string{taskMetadataFileName, pendingCleanupFile} {
			if _, err := os.Lstat(filepath.Join(dir, file)); !errors.Is(err, os.ErrNotExist) {
				return nil, changedCleanupEntry(filepath.Join(dir, file))
			}
		}
	}
	if m.flow == nil {
		return nil, wrap(errors.New("git flow is not configured"))
	}
	services, err := m.ListServices(ctx, taskID)
	if err != nil {
		return nil, wrap(err)
	}
	if len(overrides) == 0 {
		if len(services) != 0 {
			return nil, changedCleanupEntry(services[0].WorktreePath)
		}
		overrides = retry.overrides
	}
	types := make(map[string]gitflow.BranchType, len(services))
	// Mirror buildTaskCleanupPlan's reconstruction. Live branches take
	// precedence; cleanup independently proves missing paths and refs.
	if retry != nil {
		for _, proof := range retry.proofs {
			types[proof.Service] = gitflow.DetectBranchType(proof.Branch, m.flow)
		}
	}
	for _, svc := range services {
		types[svc.Name] = gitflow.DetectBranchType(svc.Branch, m.flow)
	}
	layer := overrides
	if retry == nil {
		// A partial cleanup can leave metadata for removed worktrees. An
		// existing entry that is not a worktree keeps its override, so the
		// cleanup plan reports it as an orphan instead of ignoring it.
		layer = maps.Clone(overrides)
		for name := range overrides {
			if _, found := types[name]; !found && filepath.IsLocal(name) && filepath.Base(name) == name {
				_, err := os.Lstat(filepath.Join(m.taskDir(taskID), name))
				switch {
				case errors.Is(err, os.ErrNotExist):
					delete(overrides, name)
					delete(layer, name)
				case err == nil:
					delete(layer, name)
				}
			}
		}
	}
	flow, err := m.flow.WithTaskOverrides(layer, types)
	if err != nil {
		return nil, wrap(err)
	}
	c := *m
	c.flow = flow
	c.taskOverrides = overrides
	return &c, nil
}

func (m *manager) TaskFlow(ctx context.Context, taskID string) (*gitflow.ResolvedGitFlow, error) {
	m, err := m.forTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return m.flow, nil
}

func (m *manager) ServiceFlowOverrides(_ context.Context, taskID string) (map[string]gitflow.TaskServiceOverride, error) {
	if err := validateTaskID(taskID); err != nil {
		return nil, err
	}
	return m.readTaskServiceOverrides(taskID)
}

func (m *manager) ServiceRemoteBranches(ctx context.Context, taskID, service string) ([]string, error) {
	svc, err := m.findService(ctx, taskID, service)
	if err != nil {
		return nil, err
	}
	return m.git.ListRemoteBranches(ctx, svc.RepoPath)
}

func (m *manager) SetServiceFlowOverride(ctx context.Context, taskID, service string, o gitflow.TaskServiceOverride) error {
	unlock, err := m.lockTask(ctx, taskID)
	if err != nil {
		return err
	}
	defer unlock()
	svc, err := m.findService(ctx, taskID, service)
	if err != nil {
		return err
	}
	if err := m.checkNoActiveReleaseTakes(ctx, taskID, service); err != nil {
		return err
	}
	o = gitflow.TaskServiceOverride{Into: strings.TrimSpace(o.Into), ThenInto: strings.TrimSpace(o.ThenInto)}
	layer, err := m.flow.WithTaskOverrides(
		map[string]gitflow.TaskServiceOverride{service: o},
		map[string]gitflow.BranchType{service: gitflow.DetectBranchType(svc.Branch, m.flow)},
	)
	if err != nil {
		return err
	}
	resolved, _ := layer.TaskOverride(service)
	owned := m.taskCleanupBranchCandidates(taskID)
	remote := m.cfg.ServiceRemote().String()
	for _, target := range []string{resolved.Into, resolved.ThenInto} {
		if target == "" {
			continue
		}
		if _, ok := owned[target]; ok || target == svc.Branch {
			return fmt.Errorf("%w: %s for %s", ErrServiceFlowOverrideTaskBranch, target, service)
		}
		exists, err := m.git.RemoteBranchExists(ctx, svc.RepoPath, target)
		if err != nil {
			return fmt.Errorf("check remote branch %s for %s: %w", target, service, err)
		}
		if !exists {
			return fmt.Errorf("%w: %s on %s for %s", ErrRemoteBranchNotFound, target, remote, service)
		}
	}
	if err := m.checkOverrideReviews(ctx, svc, resolved.Into); err != nil {
		return err
	}
	return updateTaskMetadata(m.taskDir(taskID), func(metadata *taskMetadata) {
		if metadata.Services == nil {
			metadata.Services = make(map[string]gitflow.TaskServiceOverride, 1)
		}
		metadata.Services[service] = o
	})
}

// checkNoActiveReleaseTakes rejects an override for a service an unfinished
// release already integrates: the release would expect a task MR into its
// integration branch that the override no longer opens.
func (m *manager) checkNoActiveReleaseTakes(ctx context.Context, taskID, service string) error {
	releases, err := m.listReleaseManifestsWithContext(ctx)
	if err != nil {
		return fmt.Errorf("check releases of task %s: %w", taskID, err)
	}
	for _, rel := range releases {
		if !isReleaseActiveStatus(rel.Status) {
			continue
		}
		for _, rs := range rel.Services {
			if rs.Name == service && slices.ContainsFunc(rs.FeatureBranches, func(fb domain.ReleaseFeatureBranch) bool { return fb.TaskID == taskID }) {
				return fmt.Errorf("%w: release %s (%s) integrates %s of task %s; finish or reject release %s, then set the override", ErrServiceFlowOverrideActiveRelease, rel.ID, rel.Status, service, taskID, rel.ID)
			}
		}
	}
	return nil
}

// checkOverrideReviews rejects a redirect while an open or merged MR from the
// task branch already targets another branch; closed MRs are dead ends.
func (m *manager) checkOverrideReviews(ctx context.Context, svc domain.Service, into string) error {
	client, err := m.forgeClientForService(ctx, svc)
	if errors.Is(err, forge.ErrForgeUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	history, ok := client.(forge.HistoryClient)
	if !ok {
		return errors.New("forge does not support MR history")
	}
	repo := forge.ExtractRepoPath(svc.RemoteURL)
	if repo == "" {
		return fmt.Errorf("invalid remote for %s", svc.Name)
	}
	// The listing is source-scoped, so every row is a review of svc.Branch.
	rows, err := history.MRHistory(ctx, svc.Branch, repo)
	if err != nil {
		return fmt.Errorf("list MRs for %s: %w", svc.Name, err)
	}
	for _, row := range rows {
		if row.TargetBranch != into && !strings.EqualFold(strings.TrimSpace(row.State), "closed") {
			return fmt.Errorf("%w: an MR from %s into %s already exists; close it or keep the default flow", ErrServiceFlowOverrideMRConflict, svc.Branch, row.TargetBranch)
		}
	}
	return nil
}

func (m *manager) ClearServiceFlowOverride(ctx context.Context, taskID, service string) error {
	unlock, err := m.lockTask(ctx, taskID)
	if err != nil {
		return err
	}
	defer unlock()
	return m.clearServiceFlowOverride(taskID, service)
}

// clearServiceFlowOverride expects the task lock to be held.
func (m *manager) clearServiceFlowOverride(taskID, service string) error {
	overrides, err := m.readTaskServiceOverrides(taskID)
	if err != nil {
		return err
	}
	if _, ok := overrides[service]; !ok {
		return nil
	}
	return updateTaskMetadata(m.taskDir(taskID), func(metadata *taskMetadata) { delete(metadata.Services, service) })
}
