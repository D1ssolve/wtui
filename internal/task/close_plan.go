package task

import "github.com/D1ssolve/wtui/internal/gitflow"

type ClosePlan struct {
	HotfixReview  bool
	Fingerprint   string
	SharedVersion bool
	TaskID        string
	BranchType    gitflow.BranchType
	Services      []ServiceClosePlan
	RequiresTag   bool
	RequiresForge bool
	Warnings      []string
}

type ServiceClosePlan struct {
	FollowUp       *FollowUpPlan `json:",omitempty"`
	RepoPath       string
	RemoteURL      string
	SourceSHA      string
	Reviews        []HotfixReview
	ServiceName    string
	SourceBranch   string
	TargetBranches []string
	ReviewTargets  []string
	CloseStrategy  gitflow.CloseStrategy
	MergeStrategy  gitflow.MergeStrategy
	TagPlan        *TagPlan
	ForgePlan      *ReviewRequestPlan
	PipelinePlan   *PipelinePlan
	CherryPick     bool
	// MR is the task type's policy for the review MRs this close opens.
	MR gitflow.MRPolicy
}

type FollowUpPlan struct {
	Source, Target string
}

type TagPlan struct {
	Locked    bool
	TagName   string
	Version   string
	SourceRef string
	Annotated bool
	Message   string
	Push      bool
}

type ReviewRequestPlan struct {
	TargetBranch string
	Title        string
	Description  string
}

type PipelinePlan struct {
	Branch       string
	WorkflowFile string
	Variables    map[string]string
}

type CloseTaskParams struct {
	TagMessages       map[string]string
	ReviewTitle       string
	ReviewDescription string
	Fingerprint       string
	TagVersions       map[string]string
	TaskID            string
	ServiceName       string
	StatusCh          chan<- string
	DryRun            bool
	TagVersion        string
}

type CloseTaskResult struct {
	reusedURLs map[string]bool
	Waiting    bool
	TaskID     string
	BranchType gitflow.BranchType
	Steps      []CloseTaskStep
	TagCreated string
	MRURLs     []string
	Success    bool
}

type CloseTaskStep struct {
	Name    string
	Status  StepStatus
	Message string
}

type StepStatus string

const (
	StepStatusOK      StepStatus = "ok"
	StepStatusSkipped StepStatus = "skipped"
	StepStatusFailed  StepStatus = "failed"
)
