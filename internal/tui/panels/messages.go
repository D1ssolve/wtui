package panels

import (
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/task"
)

type FocusServicesMsg struct{ TaskID string }

type FocusTasksMsg struct{}

type OpenInitDialogMsg struct{}

type OpenImportRemoteBranchDialogMsg struct{}

type OpenCloneDialogMsg struct{ TaskID string }

type OpenConvertHotfixDialogMsg struct {
	TaskID       string
	TargetTaskID string
}

type OpenConfigModalMsg struct{}

type TaskSelectionChangedMsg struct{ TaskID string }

type ShellExecMsg struct{ TaskDir string }

type OpenAddServiceMsg struct {
	TaskID           string
	ExistingServices []string
}

type RiderTaskMsg struct {
	TaskID  string
	TaskDir string
}

type CodeWorkspaceTaskMsg struct {
	TaskID  string
	TaskDir string
}

type RexTaskMsg struct {
	TaskID  string
	TaskDir string
}

type OpenTaskIssueMsg struct {
	TaskID string
	Issue  *domain.Issue
}

type OpenSyncStrategyDialogMsg struct{ TaskID string }

type OpenSyncServiceStrategyDialogMsg struct {
	TaskID      string
	ServiceName string
}

type PushTaskMsg struct{ TaskID string }

type PushServiceMsg struct {
	TaskID      string
	ServiceName string
}

type StashServiceMsg struct {
	TaskID      string
	ServiceName string
	Pop         bool
}

type OpenStashDialogMsg struct {
	TaskID      string
	ServiceName string
	Pop         bool
}

type OpenRemoveServiceDialogMsg struct {
	TaskID      string
	ServiceName string
	BranchName  string
}

type OpenServiceFlowDialogMsg struct {
	TaskID      string
	ServiceName string
	BranchName  string
}

type OpenLazygitServiceMsg struct {
	TaskID       string
	ServiceName  string
	WorktreePath string
	Stale        bool
}

type PlanCloseTaskMsg struct{ TaskID string }

type OpenCleanupDialogMsg struct{}

type CleanupTaskMsg struct{ TaskID string }
type ForceCleanupTaskMsg struct{ TaskID string }

type CleanupReleaseMsg struct{ ReleaseID string }
type DeleteReleaseMsg struct{ ReleaseID string }

type ValidateTaskMsg struct{ TaskID string }

type OpenTagBrowserMsg struct{ TaskID string }

type OpenForgeMenuMsg struct {
	TaskID      string
	ServiceName string
	Provider    forge.ForgeProvider
}

type OpenCreateReleaseDialogMsg struct{}

type OpenReleaseEditorMsg struct {
	ReleaseID  string
	ReleaseDir string
}

type OpenReleaseRiderMsg struct {
	ReleaseID  string
	ReleaseDir string
}

type ReleaseVersionsLoadedMsg struct {
	// TaskIDs is the selection the load was requested for; a dialog that has left it drops the load.
	TaskIDs  []string
	Versions map[string]string // serviceName → proposed version
	Skipped  []task.ReleaseOverrideSkip
	// Err is why the load failed; the selection then stays unloaded until it is loaded again.
	Err error
}
