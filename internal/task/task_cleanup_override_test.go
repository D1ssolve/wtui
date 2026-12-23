package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/D1ssolve/wtui/internal/git"
)

// Stop between real worktree removal and guarded branch deletion.
type stopBeforeBranchDelete struct {
	git.Client
	err error
}

func (c stopBeforeBranchDelete) DeleteBranchIfUnchanged(context.Context, string, string, string, ...git.RefGuard) error {
	return c.err
}

func TestTaskOverride_InterruptedCleanup(t *testing.T) {
	for _, tc := range []struct {
		name             string
		stopBeforeDelete bool
	}{
		{"directoryNotEmpty", false},
		{"worktreeRemoved", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GIT_MASTER", "1")
			t.Setenv("GIT_ALLOW_PROTOCOL", "file")
			ctx := t.Context()
			mgr, _ := realGitTask(t, "X", "master", "hotfix/x")
			m := mgr.(*manager)
			root, err := filepath.EvalSymlinks(m.cfg.TasksRoot)
			if err != nil {
				t.Fatal(err)
			}
			m.cfg.TasksRoot = root
			m.cfg.RootDir = filepath.Join(filepath.Dir(root), "repos")
			dir := m.taskDir("X")
			if err := m.SetServiceFlowOverride(ctx, "X", "api", override{Into: "hotfix/x"}); err != nil {
				t.Fatal(err)
			}
			req := TaskCleanupRequest{TaskID: "X"}
			plan, err := m.PlanTaskCleanup(ctx, req)
			if err != nil || plan.Blocked() || len(plan.proofs) != 1 || len(plan.proofs[0].Targets) != 1 || plan.proofs[0].Targets[0].ref != "refs/heads/hotfix/x" {
				t.Fatalf("plan=%+v proofs=%+v err=%v", plan.Preview(), plan.proofs, err)
			}
			client := m.git
			stop := errors.New("interrupted branch deletion")
			if tc.stopBeforeDelete {
				m.git = stopBeforeBranchDelete{client, stop}
			} else if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			result, err := m.ExecuteTaskCleanup(ctx, plan, nil)
			m.git = client
			if err == nil || (tc.stopBeforeDelete && !errors.Is(err, stop)) || (!tc.stopBeforeDelete && len(result.Completed) != 2) {
				t.Fatalf("unexpected interruption: %+v, %v", result, err)
			}
			if _, err := os.Lstat(filepath.Join(dir, "api")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("worktree not removed: %v", err)
			}
			_, metadataErr := os.Stat(filepath.Join(dir, taskMetadataFileName))
			t.Logf("completed=%d metadata present=%t interruption=%v", len(result.Completed), metadataErr == nil, err)
			if tc.stopBeforeDelete {
				if metadataErr != nil {
					t.Fatal(metadataErr)
				}
				if p, err := m.PlanTaskCleanup(ctx, req); err != nil || !p.Blocked() {
					t.Errorf("fresh preview must not authorize orphan cleanup: %+v, %v", p.Preview(), err)
				}
				if summary, err := m.TaskWorkflow(ctx, "X"); err != nil || len(summary.Services) != 0 {
					t.Errorf("workflow=%+v, %v", summary, err)
				}
			}
			if _, err := m.ExecuteTaskCleanup(ctx, plan, nil, TaskCleanupExecutionSelection{Force: true}); err != nil {
				t.Fatalf("retry: %v", err)
			}
			if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("directory remains: %v", err)
			}
			if exists, err := client.BranchExists(ctx, plan.proofs[0].RepoPath, "feature/X"); err != nil || exists {
				t.Fatalf("branch remains=%t: %v", exists, err)
			}
		})
	}
}
