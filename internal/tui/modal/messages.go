package modal

import (
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/task"
)

type SubmitInitMsg struct {
	TaskID       string
	Issue        *domain.Issue
	Services     []string
	BranchType   string
	BranchPrefix string
	BaseBranch   string
	// FromRemoteBranch imports the existing remote branch BranchPrefix+TaskID.
	FromRemoteBranch bool
}

type SubmitAddMsg struct {
	TaskID     string
	Services   []string
	BranchType string
}

type SubmitConvertHotfixMsg struct {
	SourceTaskID string
	TargetTaskID string
}

type CloseModalMsg struct{}

type SubmitRemoveServiceMsg struct {
	TaskID       string
	ServiceName  string
	RemoveBranch bool
}

// SubmitServiceFlowOverrideMsg saves a service's review targets for one task; Clear returns the
// service to its task type's flow instead.
type SubmitServiceFlowOverrideMsg struct {
	TaskID      string
	ServiceName string
	Override    gitflow.TaskServiceOverride
	Clear       bool
}

type SubmitSyncStrategyMsg struct {
	TaskID   string
	Strategy task.SyncStrategy
}

type SubmitSyncServiceStrategyMsg struct {
	TaskID      string
	ServiceName string
	Strategy    task.SyncStrategy
}

type SubmitCloseTaskMsg struct {
	TagMessages       map[string]string
	ReviewTitle       string
	ReviewDescription string
	Fingerprint       string
	TagVersions       map[string]string
	TaskID            string
	TagVersion        string
}

type SubmitRemoteBranchStrategyMsg struct {
	TaskID       string
	ServiceName  string
	Strategy     task.RemoteBranchStrategy
	BranchSuffix string
}

type RemoteBranchConflictMsg struct {
	TaskID      string
	ServiceName string
	BranchName  string
	RepoPath    string
}

type SubmitStashMsg struct {
	TaskID           string
	ServiceName      string
	Pop              bool
	IncludeUntracked bool
}

type SubmitPushMsg struct {
	TaskID      string
	ServiceName string // empty = task-wide
}
