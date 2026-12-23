package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/fsutil"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

const taskMetadataFileName = ".wtui-task.json"

var ErrTaskMetadataCorrupt = errors.New("task metadata is corrupt")

type taskMetadata struct {
	Issue    *domain.Issue                          `json:"issue"`
	Services map[string]gitflow.TaskServiceOverride `json:"services,omitempty"`
	// TrackerDelivery identifies the merged MRs already reported as mr_merged.
	TrackerDelivery string `json:"tracker_delivery,omitempty"`
}

// readTaskMetadata returns the zero value for a missing file.
func readTaskMetadata(dir string) (taskMetadata, error) {
	path := filepath.Join(dir, taskMetadataFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return taskMetadata{}, nil
	}
	if err != nil {
		return taskMetadata{}, fmt.Errorf("read task metadata: %w", err)
	}
	var metadata taskMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return taskMetadata{}, fmt.Errorf("%w: %s: %w", ErrTaskMetadataCorrupt, path, err)
	}
	return metadata, nil
}

// updateTaskMetadata rewrites the file atomically; a corrupt file is left untouched.
func updateTaskMetadata(dir string, mutate func(*taskMetadata)) error {
	metadata, err := readTaskMetadata(dir)
	if err != nil {
		return err
	}
	mutate(&metadata)
	data, err := json.Marshal(metadata)
	if err == nil {
		err = fsutil.WriteFileAtomic(filepath.Join(dir, taskMetadataFileName), data, 0o644)
	}
	if err != nil {
		return fmt.Errorf("write task metadata: %w", err)
	}
	return nil
}

func writeTaskIssue(dir string, issue *domain.Issue) error {
	return updateTaskMetadata(dir, func(metadata *taskMetadata) { metadata.Issue = issue })
}

func (m *manager) readTaskServiceOverrides(taskID string) (map[string]gitflow.TaskServiceOverride, error) {
	metadata, err := readTaskMetadata(m.taskDir(taskID))
	return metadata.Services, err
}

func (m *manager) taskIssue(ctx context.Context, dir string) *domain.Issue {
	metadata, err := readTaskMetadata(dir)
	if err != nil {
		m.logger.WarnContext(ctx, "could not read task issue metadata", slog.String("task_dir", dir), slog.String("error", err.Error()))
		return nil
	}
	return metadata.Issue
}

func (m *manager) withIssueReference(params forge.CreateMRParams, issue *domain.Issue, remote string) forge.CreateMRParams {
	if ref := forge.IssueReference(issue, remote, m.cfg.Forge); ref != "" {
		body := strings.TrimRight(params.Description, " \t\r\n")
		if body != "" {
			body += "\n\n"
		}
		params.Description = body + ref
	}
	return params
}
