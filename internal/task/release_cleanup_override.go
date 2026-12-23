package task

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

// planReleaseOverrideServices plans the services of a removed task that a task
// override delivers outside the release. It reports whether the task directory
// must stay because a delivery is still pending or unproven. Remote branches
// are never scheduled.
func (m *manager) planReleaseOverrideServices(ctx context.Context, plan *ReleaseCleanupPlan, taskID string, overrides map[string]gitflow.TaskServiceOverride, selection ReleaseCleanupSelection) (bool, error) {
	if len(overrides) == 0 {
		return false, nil
	}
	live, err := m.ListServices(ctx, taskID)
	if err != nil {
		return false, fmt.Errorf("list services: %w", err)
	}
	kept := false
	for _, name := range slices.Sorted(maps.Keys(overrides)) {
		row, err := m.planReleaseOverrideService(ctx, plan, taskID, name, overrides[name], live, selection)
		if err != nil {
			return false, fmt.Errorf("service %s: %w", name, err)
		}
		if row != nil {
			plan.preview.Overrides = append(plan.preview.Overrides, *row)
			kept = kept || row.Pending
		}
	}
	return kept, nil
}

// planReleaseOverrideService returns nil when nothing of the service is left.
func (m *manager) planReleaseOverrideService(ctx context.Context, plan *ReleaseCleanupPlan, taskID, name string, override gitflow.TaskServiceOverride, live []domain.Service, selection ReleaseCleanupSelection) (*ReleaseCleanupOverride, error) {
	path := filepath.Join(m.cfg.TasksRoot, taskID, name)
	var svc domain.Service
	if i := slices.IndexFunc(live, func(s domain.Service) bool { return s.Name == name }); i >= 0 {
		svc = live[i]
		if !samePath(svc.WorktreePath, path) {
			plan.block("task %s service %s worktree path mismatch", taskID, name)
			return nil, nil
		}
	} else {
		// An interrupted cleanup removed the worktree but not yet its branch.
		found, err := m.leftoverOverrideService(ctx, plan, taskID, name)
		if err != nil || found == nil {
			return nil, err
		}
		svc = *found
	}
	if !m.cleanupBranchOwnedByTask(taskID, svc.Branch) {
		plan.block("task %s service %s branch %s is outside task branch ownership", taskID, name, svc.Branch)
		return nil, nil
	}
	bt := gitflow.DetectBranchType(svc.Branch, m.flow)
	flow, err := m.flow.WithTaskOverrides(map[string]gitflow.TaskServiceOverride{name: override}, map[string]gitflow.BranchType{name: bt})
	if err != nil {
		return nil, err
	}
	resolved, _ := flow.TaskOverride(name)
	row := &ReleaseCleanupOverride{TaskID: taskID, Service: name, Into: resolved.Into, ThenInto: resolved.ThenInto}
	if svc.Branch == resolved.Into || svc.Branch == resolved.ThenInto {
		row.Pending, row.Blocker = true, fmt.Sprintf("branch %s is a delivery target", svc.Branch)
		return row, nil
	}
	scoped := *m
	scoped.flow = flow
	// Pin the deletion candidate before proving delivery, not after it.
	source, err := m.git.ResolveRef(ctx, svc.RepoPath, "refs/heads/"+svc.Branch)
	if err != nil {
		return nil, err
	}
	rule := flow.RuleFor(name, bt)
	delivered, verified, blocker, err := scoped.serviceDelivered(ctx, svc, rule)
	if err != nil {
		return nil, err
	}
	if !delivered || blocker != "" {
		row.Pending, row.Blocker = true, blocker
		return row, nil
	}

	// The proof task cleanup uses: review target [into] plus the delivered anchor.
	var proof TaskCleanupPlan
	if !scoped.checkCleanupPostActions(&proof, taskID, svc, source, rule) {
		row.Pending, row.Blocker = true, strings.Join(proof.preview.Blockers, "; ")
		return row, nil
	}
	label := "task branch " + svc.Branch
	targets, err := scoped.resolveReviewCleanupTargets(ctx, &proof, svc, []string{m.cleanupRemoteBranchRef(resolved.Into)}, []string{resolved.Into}, source, label)
	if err != nil {
		return nil, err
	}
	integrated, anchor := "", source
	if len(targets) == 0 && resolved.ThenInto != "" && verified != source {
		anchor, integrated = verified, verified
	}
	if len(proof.preview.Blockers) == 0 && len(targets) == 1 {
		integrated = targets[0].integratedSHA
		if integrated != "" {
			anchor = integrated
		}
		if verified != "" && verified != anchor {
			contained, err := m.git.IsAncestor(ctx, svc.RepoPath, verified, targets[0].plannedSHA)
			if err != nil {
				return nil, err
			}
			if !contained {
				proof.block("service %s primary merge changed", name)
			}
			anchor, integrated, targets[0].integratedSHA = verified, verified, verified
		}
	}
	if resolved.ThenInto != "" && len(proof.preview.Blockers) == 0 {
		final, err := m.resolveCleanupTargets(ctx, &proof, svc.RepoPath, []string{m.cleanupRemoteBranchRef(resolved.ThenInto)}, anchor, "follow-up "+resolved.ThenInto)
		if err != nil {
			return nil, err
		}
		targets = append(targets, final...)
	}
	if len(proof.preview.Blockers) > 0 {
		row.Pending, row.Blocker = true, strings.Join(proof.preview.Blockers, "; ")
		return row, nil
	}

	entries, err := m.git.ListWorktrees(ctx, svc.RepoPath)
	if err != nil {
		return nil, err
	}
	step := releaseCleanupStep{kind: cleanupTaskWorktree, description: "remove task worktree " + path, repoPath: svc.RepoPath, path: path, branch: svc.Branch, expectedSHA: source}
	step.noop = m.validateCleanupWorktree(ctx, plan, entries, step, false)
	plan.steps = append(plan.steps, step)
	if selection.DeleteLocalTaskBranches {
		if m.IsProtectedBranch(ctx, svc.Branch) {
			plan.block("task branch %s is protected", svc.Branch)
		}
		local, err := m.git.BranchExists(ctx, svc.RepoPath, svc.Branch)
		if err != nil {
			return nil, err
		}
		plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupOverrideTaskBranch, description: deleteLocalBranchReason("local task", svc.Branch) + " of " + name, repoPath: svc.RepoPath, branch: svc.Branch, expectedSHA: source, integratedSHA: integrated, noop: !local, targets: targets})
	}
	return row, nil
}

// leftoverOverrideService finds the local task branch of a service whose
// worktree is gone; nil means no branch is left either.
func (m *manager) leftoverOverrideService(ctx context.Context, plan *ReleaseCleanupPlan, taskID, name string) (*domain.Service, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		plan.block("task %s has an invalid override service name %q", taskID, name)
		return nil, nil
	}
	repo, err := m.discoverer.Resolve(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("resolve repository: %w", err)
	}
	var branches []string
	for candidate, bt := range m.taskCleanupBranchCandidates(taskID) {
		if bt == gitflow.BranchTypeRelease {
			continue
		}
		exists, err := m.git.BranchExists(ctx, repo, candidate)
		if err != nil {
			return nil, err
		}
		if exists {
			branches = append(branches, candidate)
		}
	}
	switch len(branches) {
	case 0:
		return nil, nil
	case 1:
		url, err := m.git.RemoteURL(ctx, repo, m.cfg.ServiceRemote().String())
		if err != nil {
			return nil, err
		}
		return &domain.Service{Name: name, RepoPath: repo, WorktreePath: repo, Branch: branches[0], RemoteURL: url}, nil
	}
	slices.Sort(branches)
	plan.block("task %s service %s has several task branches %s", taskID, name, strings.Join(branches, ", "))
	return nil, nil
}
