package task

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/fsutil"
)

const pendingCleanupFile = ".wtui-cleanup-pending"

// The record is a veto, never an authorization. Only an independently
// proven plan (or the original approved remainder) may account for the rows.
func (p TaskCleanupPlan) pendingBranches() string {
	var rows strings.Builder
	for _, s := range p.steps {
		if s.kind == cleanupTaskWorktree {
			fmt.Fprintf(&rows, "%q %q %q %s %x\n", s.path, s.repoPath, s.branch, s.expectedSHA, sha256.Sum256([]byte(s.remoteURL)))
		}
	}
	return rows.String()
}

func checkPendingBranches(path, record string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode().IsRegular() && record != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return true, err
		}
		if string(data) == record {
			return true, nil
		}
	}
	return true, fmt.Errorf("%w: branch ownership is unaccounted for; inspect %s and restore the recorded worktrees before retrying", ErrTaskCleanupBlocked, path)
}

func recordPendingBranches(path, record string) error {
	exists, err := checkPendingBranches(path, record)
	if err != nil || exists {
		return err
	}
	return fsutil.WriteFileAtomic(path, []byte(record), 0600)
}

type orphanTaskBranch struct {
	repo   domain.Repo
	branch string
	sha    string
}

func (o orphanTaskBranch) blocked(reason string) error {
	return fmt.Errorf("%w: branch %s in %s %s; restore its worktree or delete the branch before retrying", ErrTaskCleanupBlocked, o.branch, o.repo.Path, reason)
}

// Older cleanups left no record when the last worktree disappeared, so exact
// task branch names are the only trace of work no service accounts for.
func (m *manager) orphanTaskBranches(ctx context.Context, id string) ([]orphanTaskBranch, error) {
	repos, err := m.Repos(ctx, true)
	if err != nil {
		return nil, err
	}
	candidates := m.taskCleanupBranchCandidates(id)
	var orphans []orphanTaskBranch
	for _, repo := range repos {
		for branch := range candidates {
			if m.isCleanupProtectedBranch(ctx, branch, id) {
				continue
			}
			found, err := m.git.BranchExists(ctx, repo.Path, branch)
			if err != nil {
				return nil, err
			}
			if found {
				orphans = append(orphans, orphanTaskBranch{repo: repo, branch: branch})
			}
		}
	}
	return orphans, nil
}

// An exact candidate name can veto directory-only cleanup, never authorize it.
func (m *manager) checkEmptyTaskBranches(ctx context.Context, id string) error {
	orphans, err := m.orphanTaskBranches(ctx, id)
	if err != nil || len(orphans) == 0 {
		return err
	}
	return orphans[0].blocked("has no task worktree")
}

// emptyTaskLeftovers reports Git state a failed enrollment can leave behind a marked-empty task,
// for example a rolled-back Init whose worktree registration outlived the task directory.
func (m *manager) emptyTaskLeftovers(ctx context.Context, id, taskDir string) (string, error) {
	if err := m.checkEmptyTaskBranches(ctx, id); errors.Is(err, ErrTaskCleanupBlocked) {
		return strings.TrimPrefix(err.Error(), ErrTaskCleanupBlocked.Error()+": "), nil
	} else if err != nil {
		return "", err
	}
	// Git reports physical paths; the configured root may sit behind a symlink (/var on macOS).
	physical, err := filepath.EvalSymlinks(taskDir)
	if err != nil {
		return "", err
	}
	repos, err := m.Repos(ctx, true)
	if err != nil {
		return "", err
	}
	for _, repo := range repos {
		entries, err := m.git.ListWorktrees(ctx, repo.Path)
		if err != nil {
			return "", err
		}
		for _, entry := range entries {
			if pathWithin(taskDir, entry.Path) || pathWithin(physical, entry.Path) {
				return fmt.Sprintf("worktree %s is still registered in %s; restore it or run git worktree prune, then retry", entry.Path, repo.Path), nil
			}
		}
	}
	return "", nil
}

func (m *manager) planTaskCleanup(ctx context.Context, req TaskCleanupRequest, retry *TaskCleanupPlan) (TaskCleanupPlan, error) {
	ctx = WithRemoteRefSnapshot(ctx)
	p, err := m.buildTaskCleanupPlan(ctx, req, retry)
	if err != nil || p.Blocked() {
		return p, err
	}
	if _, err := checkPendingBranches(filepath.Join(m.taskDir(req.TaskID), pendingCleanupFile), p.pendingBranches()); err != nil {
		p.block("%v", err)
	} else if len(p.preview.Services) == 0 {
		if err := m.checkEmptyTaskBranches(ctx, req.TaskID); err != nil {
			p.block("%v", err)
		}
	}
	for _, step := range p.steps {
		if step.kind != cleanupLocalTaskBranch || step.noop {
			continue
		}
		guards, err := localCleanupBranchGuards(step)
		if err == nil {
			err = m.git.VerifyLocalRefGuards(ctx, step.repoPath, guards)
		}
		if err != nil {
			p.block("%s: %v", step.description, err)
		}
	}
	if p.Blocked() {
		p.steps = nil
		p.finishFingerprint()
	}
	return p, nil
}
