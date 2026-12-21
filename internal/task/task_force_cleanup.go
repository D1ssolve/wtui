package task

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ForceTaskCleanup removes task-owned resources without lifecycle or clean-worktree proof.
// It still refuses protected branches and paths outside the task directory.
func (m *manager) ForceTaskCleanup(ctx context.Context, taskID string, deleteRemoteBranches bool, statusCh chan<- string) (TaskCleanupResult, error) {
	if err := validateTaskID(taskID); err != nil {
		return TaskCleanupResult{}, err
	}
	result := TaskCleanupResult{TaskID: taskID}
	unlock, err := m.lockTask(ctx, taskID)
	if err != nil {
		return result, err
	}
	defer unlock()
	taskDir := m.taskDir(taskID)
	if _, err := checkPendingBranches(filepath.Join(taskDir, pendingCleanupFile), ""); err != nil {
		return result, err
	}
	services, err := m.ListServices(ctx, taskID)
	if err != nil {
		return result, err
	}
	var orphans []orphanTaskBranch
	if len(services) == 0 {
		if orphans, err = m.mergedOrphanTaskBranches(ctx, taskID); err != nil {
			return result, err
		}
	}
	for _, svc := range services {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if !pathWithin(taskDir, svc.WorktreePath) {
			return result, fmt.Errorf("service %s worktree outside task directory", svc.Name)
		}
		var url string
		if deleteRemoteBranches && !m.isCleanupProtectedBranch(ctx, svc.Branch, taskID) {
			url, err = m.verifiedPushURL(ctx, svc)
			if err != nil {
				return result, err
			}
		}
		if svc.WorktreePath != "" {
			if _, err := os.Stat(svc.WorktreePath); err == nil {
				commonDir, err := m.git.CommonDir(ctx, svc.RepoPath)
				if err != nil {
					return result, err
				}
				if err := m.git.RemoveWorktree(ctx, commonDir, svc.WorktreePath, true); err != nil {
					return result, err
				}
				line := "force remove task worktree " + svc.WorktreePath
				result.Completed = append(result.Completed, line)
				if err := sendReleaseCleanupStatus(ctx, statusCh, line); err != nil {
					return result, err
				}
			}
		}
		if svc.Branch == "" || m.isCleanupProtectedBranch(ctx, svc.Branch, taskID) {
			continue
		}
		exists, err := m.git.BranchExists(ctx, svc.RepoPath, svc.Branch)
		if err != nil || !exists {
			continue
		}
		sha, err := m.git.ResolveRef(ctx, svc.RepoPath, "refs/heads/"+svc.Branch)
		if err != nil {
			return result, err
		}
		if sha == "" {
			continue
		}
		if deleteRemoteBranches {
			remoteSHA, err := m.git.RemoteRefSHAAt(ctx, svc.RepoPath, url, "refs/heads/"+svc.Branch)
			if err != nil {
				return result, err
			}
			if remoteSHA != "" {
				if err := m.git.DeleteRemoteRefIfUnchanged(ctx, svc.RepoPath, url, "refs/heads/"+svc.Branch, remoteSHA); err != nil {
					return result, err
				}
			}
		}
		if err := m.git.DeleteBranchIfUnchanged(ctx, svc.RepoPath, svc.Branch, sha); err != nil {
			return result, err
		}
		line := "force delete local task branch " + svc.Branch
		result.Completed = append(result.Completed, line)
		if err := sendReleaseCleanupStatus(ctx, statusCh, line); err != nil {
			return result, err
		}
	}
	for _, o := range orphans {
		if err := m.git.DeleteBranchIfUnchanged(ctx, o.repo.Path, o.branch, o.sha); err != nil {
			return result, err
		}
		line := fmt.Sprintf("force delete merged task branch %s in %s", o.branch, o.repo.Path)
		result.Completed = append(result.Completed, line)
		if err := sendReleaseCleanupStatus(ctx, statusCh, line); err != nil {
			return result, err
		}
	}
	// A task root that is itself a linked worktree must be unregistered, not only deleted.
	if info, err := os.Lstat(filepath.Join(taskDir, ".git")); err == nil && info.Mode().IsRegular() {
		commonDir, err := m.git.CommonDir(ctx, taskDir)
		if err != nil {
			return result, err
		}
		if err := m.git.RemoveWorktree(ctx, commonDir, taskDir, true); err != nil {
			return result, err
		}
	}
	if err := os.RemoveAll(taskDir); err != nil {
		return result, err
	}
	line := "force remove task directory " + taskDir
	result.Completed = append(result.Completed, line)
	if err := sendReleaseCleanupStatus(ctx, statusCh, line); err != nil {
		return result, err
	}
	return result, nil
}

// A task branch left without a worktree may be deleted only when a
// remote-tracking merge target already contains its tip, so no commit is lost.
// Every branch is checked before force cleanup changes anything.
func (m *manager) mergedOrphanTaskBranches(ctx context.Context, taskID string) ([]orphanTaskBranch, error) {
	orphans, err := m.orphanTaskBranches(ctx, taskID)
	if err != nil {
		return nil, err
	}
	for i, o := range orphans {
		sha, err := m.git.ResolveRef(ctx, o.repo.Path, "refs/heads/"+o.branch)
		if err != nil {
			return nil, err
		}
		merged := false
		var targetErr error
		for _, target := range m.cleanupTaskMergeTargetRefs(o.repo.Name, o.branch) {
			// A missing tracking ref fails rev-parse; another target may still prove the merge.
			tracking := m.cfg.ServiceRemote().Tracking(strings.TrimPrefix(target, "refs/heads/"))
			if merged, err = m.git.IsAncestor(ctx, o.repo.Path, sha, tracking); err != nil {
				targetErr = errors.Join(targetErr, err)
			} else if merged {
				break
			}
		}
		if !merged && targetErr != nil {
			return nil, fmt.Errorf("check branch %s in %s: %w", o.branch, o.repo.Path, targetErr)
		}
		if !merged {
			return nil, o.blocked("has no task worktree and is not merged into its target branch")
		}
		orphans[i].sha = sha
	}
	return orphans, nil
}
