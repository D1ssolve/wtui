package task

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

func (m *manager) PushService(ctx context.Context, taskID, serviceName string, lineCh chan<- string) error {
	lineCh, closeLineCh := nilSafeLineCh(lineCh)
	defer closeLineCh()

	m, err := m.forTask(ctx, taskID)
	if err != nil {
		return err
	}

	worktreePath := filepath.Join(m.taskDir(taskID), serviceName)
	if _, err := os.Stat(worktreePath); os.IsNotExist(err) {
		return fmt.Errorf("%w: service %s not in task %s", ErrServiceNotFound, serviceName, taskID)
	} else if err != nil {
		return fmt.Errorf("push service: stat worktree %s: %w", worktreePath, err)
	}

	if !sendLine(ctx, lineCh, fmt.Sprintf("[%s] pushing...", serviceName)) {
		return ctx.Err()
	}
	if err := m.ensurePushBranchAllowed(ctx, worktreePath); err != nil {
		return fmt.Errorf("push %s/%s: %w", taskID, serviceName, err)
	}
	if err := m.git.Push(ctx, worktreePath, lineCh); err != nil {
		return fmt.Errorf("push %s/%s: %w", taskID, serviceName, err)
	}
	sendLine(ctx, lineCh, fmt.Sprintf("[%s] pushed.", serviceName))

	return nil
}
