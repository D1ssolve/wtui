package task

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"golang.org/x/sync/semaphore"
)

type SyncStrategy int

const (
	SyncStrategyMerge SyncStrategy = iota

	SyncStrategyRebase

	SyncStrategyNoop
)

func (s SyncStrategy) String() string {
	switch s {
	case SyncStrategyMerge:
		return "merge"
	case SyncStrategyRebase:
		return "rebase"
	case SyncStrategyNoop:
		return "noop"
	default:
		return "unknown"
	}
}

func (m *manager) syncBranch(ctx context.Context, service string, lineCh chan<- string) string {
	if m.flow != nil {
		if o, ok := m.flow.TaskOverride(service); ok {
			sendLine(ctx, lineCh, fmt.Sprintf("[%s] sync from %s (task override)", service, o.Into))
			return o.Into
		}
	}
	return m.integrationBranch()
}

func (m *manager) SyncTask(ctx context.Context, taskID string, strategy SyncStrategy, lineCh chan<- string) error {
	lineCh, closeLineCh := nilSafeLineCh(lineCh)
	defer closeLineCh()

	m, err := m.forTask(ctx, taskID)
	if err != nil {
		return err
	}

	if strategy == SyncStrategyNoop {
		sendLine(ctx, lineCh, "sync skipped.")
		return nil
	}

	validationResult, err := m.ValidateTask(ctx, taskID)
	if err != nil {
		return err
	}

	m.logger.InfoContext(ctx, "sync task validation finished",
		slog.String("task_id", taskID),
		slog.Bool("blocking", validationResult.Blocking),
		slog.Bool("all_clean", validationResult.AllClean),
		slog.Int("services", len(validationResult.Services)),
	)

	if validationResult.Blocking {
		m.logger.WarnContext(ctx, "sync task blocked by validation",
			slog.String("task_id", taskID),
		)
		return fmt.Errorf("sync task %s: %w", taskID, ErrValidationFailed)
	}

	services, err := m.ListServices(ctx, taskID)
	if err != nil {
		return err
	}

	if len(services) == 0 {
		return nil
	}

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	setFirstErr := func(err error) {
		if err == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if firstErr == nil {
			firstErr = err
		}
	}
	sem := semaphore.NewWeighted(int64(m.concurrency()))

	for _, svc := range services {
		if err := sem.Acquire(ctx, 1); err != nil {
			setFirstErr(err)
			break
		}

		wg.Go(func() {
			defer sem.Release(1)
			// Skip stale services (worktree path missing)
			if svc.Stale {
				sendLine(ctx, lineCh, fmt.Sprintf("[%s] worktree missing, skipping.", svc.Name))
				return
			}

			// Skip dirty services — merge/rebase will fail on dirty working tree
			if svc.IsDirty {
				sendLine(ctx, lineCh, fmt.Sprintf("[%s] dirty working tree, stash or commit first.", svc.Name))
				return
			}

			if !sendLine(ctx, lineCh, fmt.Sprintf("[%s] fetching...", svc.Name)) {
				setFirstErr(ctx.Err())
				return
			}
			if err := m.git.Fetch(ctx, svc.WorktreePath); err != nil {
				sendLine(ctx, lineCh, fmt.Sprintf("[%s] fetch error: %v", svc.Name, err))
				setFirstErr(err)
				return
			}

			branch := m.syncBranch(ctx, svc.Name, lineCh)
			upstream := m.cfg.ServiceRemote().Tracking(branch)
			// Re-check behind count after fetch
			_, behind, abErr := m.git.RevListAheadBehind(ctx, svc.WorktreePath, upstream)
			if abErr != nil {
				// Can't determine status, proceed with merge/rebase anyway
				sendLine(ctx, lineCh, fmt.Sprintf("[%s] could not determine ahead/behind, proceeding...", svc.Name))
			} else if behind == 0 {
				sendLine(ctx, lineCh, fmt.Sprintf("[%s] already up to date.", svc.Name))
				return
			}

			switch strategy {
			case SyncStrategyMerge:
				if !sendLine(ctx, lineCh, fmt.Sprintf("[%s] merging %s...", svc.Name, m.cfg.ServiceRemote().Label(branch))) {
					setFirstErr(ctx.Err())
					return
				}
				if err := m.git.Merge(ctx, svc.WorktreePath, upstream); err != nil {
					sendLine(ctx, lineCh, fmt.Sprintf("[%s] merge error: %v", svc.Name, err))
					setFirstErr(err)
					return
				}
			case SyncStrategyRebase:
				if !sendLine(ctx, lineCh, fmt.Sprintf("[%s] rebasing onto %s...", svc.Name, m.cfg.ServiceRemote().Label(branch))) {
					setFirstErr(ctx.Err())
					return
				}
				if err := m.git.Rebase(ctx, svc.WorktreePath, upstream); err != nil {
					sendLine(ctx, lineCh, fmt.Sprintf("[%s] rebase error: %v", svc.Name, err))
					setFirstErr(err)
					return
				}
			}

			sendLine(ctx, lineCh, fmt.Sprintf("[%s] done.", svc.Name))
		})
	}

	wg.Wait()
	return firstErr
}
