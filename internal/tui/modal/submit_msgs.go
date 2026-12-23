package modal

import (
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/task"
)

type SubmitCleanupMsg struct {
	Generation uint64
	Tasks      []string
	Releases   []string
}

type ConfirmTaskCleanupMsg struct {
	TaskID                   string
	Generation               uint64
	Fingerprint              [32]byte
	DeleteRemoteTaskBranches bool
	Force                    bool
}

type ConfirmRemoteTaskCleanupMsg struct {
	TaskID      string
	Generation  uint64
	Fingerprint [32]byte
	Force       bool
}

type ConfirmForceTaskCleanupMsg struct {
	TaskID     string
	Generation uint64
}

type StartForceTaskCleanupMsg struct {
	TaskID                   string
	DeleteRemoteTaskBranches bool
}

type ConfirmForceReleaseCleanupMsg struct {
	ReleaseID  string
	Generation uint64
}

type ForgeCreateMRMsg struct {
	Description string
	TaskID      string
	Title       string
}

type ForgeConfirmCreateMRMsg struct {
	Description string
	TaskID      string
	Title       string
}

type ForgePipelineStatusMsg struct {
	TaskID      string
	ServiceName string
	Provider    forge.ForgeProvider
}

type ForgeMergeMRMsg struct {
	TaskID      string
	ServiceName string
}

type ForgeListIssuesMsg struct {
	TaskID      string
	ServiceName string
}

type SubmitCreateReleaseMsg struct {
	Description     string
	Title           string
	TaskIDs         []string
	Versions        map[string]string
	TagDescriptions map[string]string
	// Skipped services ship through task overrides; the confirmation lists them read-only.
	Skipped []task.ReleaseOverrideSkip
}

type RequestReleaseVersionsMsg struct {
	TaskIDs []string
}

type ConfirmReleaseExecuteMsg struct {
	Description     string
	Title           string
	TaskIDs         []string
	Versions        map[string]string
	TagDescriptions map[string]string
	Generation      uint64
}

type SubmitAddReleaseTasksMsg struct {
	ReleaseID  string
	TaskIDs    []string
	Generation uint64
}

type ConfirmAddReleaseTasksMsg struct {
	ReleaseID  string
	Generation uint64
}

type ConfirmReleaseTaskMergeRetryMsg struct {
	ReleaseID  string
	Generation uint64
}

type ConfirmMergeMsg struct {
	Number       int
	TargetBranch string
	HeadSHA      string
	TaskID       string
	ReleaseID    string
	ServiceName  string
}

type SubmitReleaseCleanupMsg struct {
	ReleaseID string
	Selection task.ReleaseCleanupSelection
}

type ConfirmReleaseCleanupMsg struct {
	ReleaseID  string
	Generation uint64
}

type ConfirmRemoteReleaseCleanupMsg struct {
	ReleaseID  string
	Generation uint64
}
