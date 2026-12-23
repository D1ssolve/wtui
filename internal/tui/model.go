package tui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/D1ssolve/wtui/internal/ai"
	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/logutil"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
)

type Model struct {
	MetadataGenerator  task.MetadataGenerator
	assistant          ai.Assistant
	explaining         bool
	metadataRequest    *metadataRequest
	metadataGeneration uint64
	cfg                *config.Config
	logger             *slog.Logger
	mgr                task.Manager
	flow               *gitflow.ResolvedGitFlow

	lazygitAvailable bool
	glabAvailable    bool
	ghAvailable      bool

	focus     FocusPanel
	rightPane FocusPanel

	width   int
	height  int
	version string

	ready bool

	tasksPanel    panels.TasksPanel
	servicesPanel panels.ServicesPanel
	releasesPanel panels.ReleasesPanel
	outputPanel   panels.OutputPanel

	tasks []domain.Task
	repos []domain.Repo

	modal         modal.Modal
	workflowApply workflowApplyState

	logOverlay      *LogOverlay
	logPath         string
	logLevel        *slog.LevelVar
	defaultLogLevel slog.Level
	pipelineView    *PipelineView

	spinner                spinner.Model
	opRunning              bool
	operationGeneration    uint64
	operationCancellation  operationCancellation
	conversionRunning      bool
	opProgress             *panels.OperationProgress
	refreshing             bool
	taskWorkflowGeneration uint64
	taskWorkflowPending    bool
	taskWorkflow           *domain.WorkflowSummary
	taskWorkflowTaskID     string
	// taskFlow is the layered flow read with taskWorkflow; use selectedTaskFlow.
	taskFlow        *gitflow.ResolvedGitFlow
	releaseWorkflow *domain.WorkflowSummary
	// taskFailures holds each task's latest failure for E. The operation registry (see update and
	// attribute) names the operation of the message being handled and of the running foreground
	// operation; outputMark is the end of the last failure or finished operation.
	taskFailures              map[string]taskFailure
	failureSeq                uint64
	outputMark                int
	opTags                    uint64
	servicesLoadSeen          uint64
	foreground                taskOp
	attributed                taskOp
	startingOp                *taskOp
	waitRefresh               waitRefresh
	mergeInspectionGeneration uint64
	mergeInspection           *mergeInspectionRequest

	keymap KeyMap

	styles Styles

	shellInput *shellInputState

	initDialogPending bool
	addDialogPending  *panels.OpenAddServiceMsg

	pendingInitParams *task.InitParams

	// IDs of just-created items to select once their list reloads.
	selectTaskOnLoad    string
	selectReleaseOnLoad string

	pendingAddParams     *task.AddParams
	pendingPushSubmit    *modal.SubmitPushMsg
	pendingReleaseSubmit *modal.SubmitCreateReleaseMsg
	pendingMerge         *modal.ConfirmMergeMsg
	pendingSyncTask      *modal.SubmitSyncStrategyMsg
	pendingCloseTask     *domain.Task

	releaseCleanupGeneration     uint64
	releaseCleanupRequest        *releaseCleanupRequest
	pendingReleaseCleanupPlan    *task.ReleaseCleanupPlan
	pendingReleaseCleanupPreview task.ReleaseCleanupPreview
	releaseCleanupExecuting      uint64
	releaseCleanupExecutingID    string
	releaseCleanupSelection      task.ReleaseCleanupSelection
	releaseCleanupStatus         domain.ReleaseStatus
	failedReleaseCleanupID       string

	taskCleanupGeneration     uint64
	taskCleanupRequest        *taskCleanupRequest
	taskCleanupExecuting      uint64
	taskCleanupExecutingID    string
	pendingTaskCleanupPlan    *task.TaskCleanupPlan
	pendingTaskCleanupPreview task.TaskCleanupPreview
	failedTaskCleanupPlan     *task.TaskCleanupPlan
	taskCleanupForced         bool
	taskCleanupRemoteSelected bool

	cleanupScanning       bool
	cleanupScanGeneration uint64
	cleanupScanModalGen   uint64
	cleanupScanCandidates []modal.CleanupCandidate
	cleanupQueue          []cleanupQueueItem
	cleanupQueueCurrent   *cleanupQueueItem

	releaseTaskMergeGeneration uint64
	releaseTaskAddGeneration   uint64
	releaseTaskMerge           *releaseTaskMergeRequest
}

type releaseTaskMergeRequest struct {
	generation uint64
	releaseID  string
	planning   bool
	preview    task.ReleasePreview
	plan       *task.ReleaseTaskMergePlan
}

type mergeInspectionRequest struct {
	generation  uint64
	focus       FocusPanel
	taskID      string
	releaseID   string
	serviceName string
}

type releaseCleanupRequest struct {
	generation uint64
	releaseID  string
	selection  task.ReleaseCleanupSelection
	confirm    bool
}

type taskCleanupRequest struct {
	generation           uint64
	operationGeneration  uint64
	taskID               string
	deleteRemoteBranches bool
	remoteConfirmation   bool
	force                bool
}

type shellInputState struct {
	taskDir string
	input   string
	cursor  int
}

type Options struct {
	WaitRefreshContext context.Context
	MetadataGenerator  task.MetadataGenerator
	Assistant          ai.Assistant
	LogLevel           *slog.LevelVar
	LogPath            string // Successfully opened application log; empty for stderr.
	LazygitAvailable   bool
	GlabAvailable      bool
	GhAvailable        bool
	ResolvedFlow       *gitflow.ResolvedGitFlow
	Version            string
	WorkflowApply      WorkflowApplyTarget
	StartupNotice      string
}

func New(cfg *config.Config, mgr task.Manager, logger *slog.Logger) (Model, error) {
	return NewWithOptions(cfg, mgr, logger, Options{})
}

func NewWithOptions(cfg *config.Config, mgr task.Manager, logger *slog.Logger, opts Options) (Model, error) {
	if cfg == nil {
		return Model{}, errorf("tui.New: cfg must not be nil")
	}
	if mgr == nil {
		return Model{}, errorf("tui.New: mgr must not be nil")
	}
	if logger == nil {
		return Model{}, errorf("tui.New: logger must not be nil")
	}

	sp := spinner.New(
		spinner.WithSpinner(spinner.Dot),
		spinner.WithStyle(lipgloss.NewStyle().Foreground(ColorPrimary)),
	)

	m := Model{
		MetadataGenerator: opts.MetadataGenerator,
		assistant:         opts.Assistant,
		cfg:               cfg,
		logger:            logger,
		mgr:               mgr,
		flow:              opts.ResolvedFlow,
		keymap:            DefaultKeyMap(),
		styles:            NewStyles(),
		focus:             FocusTasks,
		rightPane:         FocusServices,
		lazygitAvailable:  opts.LazygitAvailable,
		glabAvailable:     opts.GlabAvailable,
		ghAvailable:       opts.GhAvailable,
		spinner:           sp,
		logPath:           opts.LogPath,
		logLevel:          opts.LogLevel,
		version:           strings.TrimSpace(opts.Version),
		tasksPanel:        panels.NewTasksPanel(25, 10),
		servicesPanel:     panels.NewServicesPanel(55, 10),
		releasesPanel:     panels.NewReleasesPanel(25, 10),
		outputPanel:       panels.NewOutputPanel(80, cfg.OutputPanelLines+2),
	}
	m.waitRefresh.parent = opts.WaitRefreshContext
	m.workflowApply.target = opts.WorkflowApply
	if opts.StartupNotice != "" {
		m.outputPanel.AppendLine(opts.StartupNotice)
	}
	if m.waitRefresh.parent == nil {
		m.waitRefresh.parent = context.Background()
	}

	if opts.LogLevel != nil {
		m.defaultLogLevel = opts.LogLevel.Level()
	}
	m.setFocus(FocusTasks)
	m.tasksPanel.SetFlow(opts.ResolvedFlow)
	m.tasksPanel.SetInitKey(initTaskKey)
	m.tasksPanel.SetDiscovery(cfg.RootDir, 0)
	m.servicesPanel.SetLazygitAvailable(opts.LazygitAvailable)
	m.servicesPanel.SetForgeConfig(cfg.Forge)

	return m, nil
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		loadTasksCmd(m.mgr, m.operationGeneration),
		loadReposCmd(m.mgr, false),
		loadReleasesCmd(m.mgr),
		m.spinner.Tick,
	)
}

// update runs every message through the operation registry: the message is attributed to its
// operation (attribute), the lines it prints carry that operation's tag, failures and successes
// it reports are recorded for that operation's task, and a foreground operation it starts gets
// its own registry entry.
func (m Model) update(msg tea.Msg) (Model, tea.Cmd) {
	start, running, generation := m.outputPanel.Len(), m.opRunning, m.operationGeneration
	outer := m.attributed
	m.attributed = m.attribute(msg)
	m.outputPanel.SetTag(m.attributed.tag)
	m, cmd := m.handle(msg)
	switch {
	case m.opRunning && (!running || m.operationGeneration != generation):
		m.startForeground(start)
	case running && !m.opRunning:
		m.outputMark = m.outputPanel.Len()
	}
	m.startingOp = nil
	m.attributed = outer
	m.outputPanel.SetTag(outer.tag)
	return m, cmd
}

func (m Model) handle(msg tea.Msg) (Model, tea.Cmd) {
	if done, ok := msg.(workflowApplyDoneMsg); ok {
		return m.finishWorkflowApply(done)
	}
	if m.workflowApply.writing != nil || m.workflowApply.restart {
		if _, resize := msg.(tea.WindowSizeMsg); !resize {
			return m, nil
		}
	}
	if builder := m.workflowApply.recovery; builder != nil {
		// Disk and runtime no longer agree. Keep the draft accessible, but
		// do not let the old session run any workflow operations.
		switch keyMsg := msg.(type) {
		case tea.WindowSizeMsg:
		case tea.PasteMsg:
			_, cmd := m.modal.Update(keyMsg)
			return m, cmd
		case tea.KeyPressMsg:
			if key.Matches(keyMsg, m.keymap.ForceQuit) {
				return m, tea.Quit
			}
			if m.modal == builder && keyMsg.String() == "ctrl+s" {
				return m.workflowApplyError(builder, "Restart wtui (Ctrl+C) before applying another workflow.")
			}
			next, cmd := m.modal.Update(keyMsg)
			if _, back := next.(*modal.FlowOverlay); !back {
				m.modal = next
			}
			return m, cmd
		default:
			return m, nil
		}
	}
	if handled, cmd := m.handleMetadata(msg); handled {
		return m, cmd
	}
	if m.releaseCleanupWorktreeLocked() && releaseCleanupMutatingMessage(msg) {
		return m, nil
	}
	if m.conversionRunning && releaseCleanupMutatingMessage(msg) {
		return m, nil
	}
	if m.hasPendingConversion() && releaseCleanupMutatingMessage(msg) && !m.conversionRetryMessage(msg) {
		return m, nil
	}
	// Centralized busy guard: while a mutating operation holds the model,
	// every mutating start/confirm/submit message is ignored. Completion
	// messages are not in the mutating set and keep flowing.
	if m.opRunning && releaseCleanupMutatingMessage(msg) {
		return m, nil
	}
	switch msg := msg.(type) {
	case modal.ReviewWorkflowApplyMsg:
		return m.reviewWorkflowApply(msg.Builder)
	case workflowApplyReviewedMsg:
		return m.finishWorkflowApplyReview(msg)
	case modal.ConfirmWorkflowApplyMsg:
		return m.confirmWorkflowApply(msg.Dialog)

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.recalculateDimensions()
		if m.logOverlay != nil {
			m.logOverlay.SetSize(msg.Width, msg.Height)
		}
		if m.pipelineView != nil {
			m.pipelineView.SetSize(msg.Width, msg.Height)
		}

		if m.modal != nil {
			m.modal.SetTerminalSize(msg.Width, msg.Height)
		}
		m.ready = true
		m.logger.Debug("terminal resized",
			slog.Int("width", m.width),
			slog.Int("height", m.height),
		)
		return m, nil

	case LogTickMsg:
		if m.logOverlay == nil {
			return m, nil
		}
		m.logOverlay.Refresh()
		return m, logTickCmd()

	case tea.KeyPressMsg:
		if m.shellInput != nil {
			return m.updateShellInput(msg)
		}

		if m.modal != nil {
			newModal, cmd := m.modal.Update(msg)
			m.modal = newModal
			m.invalidateWorkflowApplyReview()
			return m, cmd
		}

		if m.pipelineView != nil {
			if key.Matches(msg, m.keymap.Escape) {
				m.pipelineView = nil
				return m, nil
			}
			newView, cmd := m.pipelineView.Update(msg)
			m.pipelineView = newView
			return m, cmd
		}

		if m.logOverlay != nil {
			if key.Matches(msg, m.keymap.ToggleLogs) || key.Matches(msg, m.keymap.Escape) {
				m.logOverlay = nil
				return m, nil
			}
			newOverlay, cmd := m.logOverlay.Update(msg)
			m.logOverlay = newOverlay
			return m, cmd
		}

		if key.Matches(msg, m.keymap.ForceQuit) {
			m.logger.Info("quit requested")
			m.waitRefresh.closing = true
			return m, tea.Quit
		}
		if m.handleOperationCancelKey(msg) {
			return m, nil
		}
		switch m.focus {
		case FocusTasks:
			if m.tasksPanel.FilterActive() {
				newPanel, cmd := m.tasksPanel.Update(msg)
				m.tasksPanel = newPanel
				m.recalculateDimensions()
				return m, cmd
			}
		case FocusServices:
			if m.servicesPanel.FilterActive() {
				newPanel, cmd := m.servicesPanel.Update(msg)
				m.servicesPanel = newPanel
				m.recalculateDimensions()
				return m, cmd
			}
		}

		switch {
		case key.Matches(msg, m.keymap.Quit) && m.modal == nil:
			m.logger.Info("quit requested")
			m.waitRefresh.closing = true
			return m, tea.Quit

		case key.Matches(msg, m.keymap.Tab):
			m = m.cycleFocusForward()
			m.logger.Debug("focus changed", slog.String("panel", m.focus.String()))
			return m, nil

		case key.Matches(msg, m.keymap.PanelTasks):
			m.setFocus(FocusTasks)
			m.logger.Debug("focus changed", slog.String("panel", m.focus.String()))
			return m, nil

		case key.Matches(msg, m.keymap.PanelServices):
			m.setFocus(FocusServices)
			m.logger.Debug("focus changed", slog.String("panel", m.focus.String()))
			return m, nil

		case key.Matches(msg, m.keymap.PanelOutput):
			m.setFocus(FocusOutput)
			m.logger.Debug("focus changed", slog.String("panel", m.focus.String()))
			return m, nil

		case key.Matches(msg, m.keymap.PanelReleases):
			m.setFocus(FocusReleases)
			m.logger.Debug("focus changed", slog.String("panel", m.focus.String()))
			return m, nil

		case key.Matches(msg, m.keymap.Help):
			help := modal.NewHelpOverlay(helpSections(m))
			help.SetWorkflow(m.helpWorkflowContext())
			m.modal = help
			m.modal.SetTerminalSize(m.width, m.height)
			return m, nil

		case msg.String() == ".":
			m.modal = m.newSystemInfoModal()
			return m, nil

		case msg.String() == "E" && m.assistant != nil:
			if m.explaining {
				return m, nil
			}
			subject, request := m.failureRequest()
			taskID := ""
			if t := m.tasksPanel.SelectedTask(); t != nil && request.Scope == ai.FailureScopeTask {
				taskID = t.ID
			}
			m.explaining = true
			m.outputPanel.AppendLine("Asking AI why " + subject + " failed...")
			return m, tea.Batch(explainFailureCmd(m.assistant, subject, taskID, request), m.spinner.Tick)

		case msg.String() == "J" && m.cfg != nil && m.cfg.Tracker != nil:
			return m, m.loadTrackerQuery(0)

		case msg.String() == "W" && m.flow != nil:
			m.modal = modal.NewFlowOverlay(m.flow, m.flowPosition())
			m.modal.SetTerminalSize(m.width, m.height)
			return m, nil

		case msg.String() == ":" || msg.String() == "ctrl+p":
			m.modal = modal.NewCommandPalette(paletteItems(m))
			m.modal.SetTerminalSize(m.width, m.height)
			return m, nil

		case key.Matches(msg, m.keymap.ToggleLogs):
			filterTask := ""
			if t := m.tasksPanel.SelectedTask(); t != nil {
				filterTask = t.ID
			}
			m.logOverlay = NewLogOverlay(m.logPath, m.width, m.height, filterTask)
			m.logOverlay.logLevel = m.logLevel
			m.logOverlay.defaultLogLevel = m.defaultLogLevel
			m.logOverlay.SetSize(m.width, m.height)
			return m, logTickCmd()

		case key.Matches(msg, m.keymap.Refresh):
			m.outputPanel.AppendLine("Refreshing tasks and repository cache...")
			m.refreshing = true
			cmds := []tea.Cmd{loadTasksCmd(m.mgr, m.operationGeneration), loadReposCmd(m.mgr, true), loadReleasesCmd(m.mgr)}
			return m, tea.Batch(cmds...)

		case key.Matches(msg, m.keymap.MergeMRs):
			return m.startMergeInspection()

		case m.focus == FocusReleases && key.Matches(msg, m.keymap.ReleaseAction):
			return m.startReleaseAction()

		case m.focus == FocusReleases && msg.String() == "ctrl+r":
			return m.startReleaseRetry()

		case m.focus == FocusReleases && msg.String() == "A":
			return m.startAddReleaseTasks()

		case m.taskEventKey(msg.String()):
			if m.opRunning {
				return m, nil
			}
			return m.fireTaskEvent(msg.String())

		case m.focus == FocusReleases && m.releaseEventKey(msg.String()):
			if m.releaseMutationBlocked() {
				return m, nil
			}
			return m.fireReleaseEvent(*m.releasesPanel.SelectedRelease(), msg.String())
		}

		switch m.focus {
		case FocusTasks:
			newPanel, cmd := m.tasksPanel.Update(msg)
			m.tasksPanel = newPanel
			m.recalculateDimensions()
			return m, cmd

		case FocusServices:
			newPanel, cmd := m.servicesPanel.Update(msg)
			m.servicesPanel = newPanel
			m.recalculateDimensions()
			return m, cmd

		case FocusOutput:
			newPanel, cmd := m.outputPanel.Update(msg)
			m.outputPanel = newPanel
			return m, cmd

		case FocusReleases:
			if (msg.String() == "O" || msg.String() == "R") && m.releaseMutationBlocked() {
				return m, nil
			}
			before := selectedReleaseID(m.releasesPanel.SelectedRelease())
			newPanel, cmd := m.releasesPanel.Update(msg)
			m.releasesPanel = newPanel
			if selectedReleaseID(m.releasesPanel.SelectedRelease()) != before {
				m.invalidateReleaseCleanupRequest()
				m.invalidateReleaseCleanupApproval()
				m.invalidateMergeInspection()
				m.invalidateReleaseTaskMergePlanning()
				m.setSelectedReleaseWorkflow()
			}
			m.recalculateDimensions()
			return m, cmd
		}

	case TaskAdvanceDoneMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		requested, cancelled := m.finishOperationCancellation(msg.Err)
		var saved *task.TaskWorkflowCancelled
		switch {
		case cancelled && errors.As(msg.Err, &saved):
			m.outputPanel.AppendLine("Task " + msg.TaskID + " workflow cancelled in state " + saved.State + "; press F to retry.")
		case cancelled:
			m.outputPanel.AppendLine("Task " + msg.TaskID + " workflow cancelled: " + msg.Err.Error() + ". Check its current state.")
		case requested && msg.Err != nil:
			m.outputPanel.AppendLine("Task " + msg.TaskID + " workflow after cancellation request: " + msg.Err.Error())
			m.reportNext(msg.Err)
		case msg.Err != nil:
			m.reportFailure("Task "+msg.TaskID+" workflow", msg.Err)
		case msg.Outcome == gitflow.OutcomeRejected:
			m.outputPanel.AppendLine("Task " + msg.TaskID + " workflow rejected.")
		default:
			m.noteSuccess(nil)
			m.outputPanel.AppendLine("Task " + msg.TaskID + " workflow updated.")
		}
		if selected := m.tasksPanel.SelectedTask(); selected != nil && selected.ID == msg.TaskID {
			return m, m.loadTaskSelectionCmd(msg.TaskID)
		}
		return m, nil

	case TrackerIssuesMsg:
		if msg.Err != nil {
			m.reportFailure("Load tracker issues", msg.Err)
			return m, nil
		}
		if _, inbox := m.modal.(*modal.TrackerInbox); m.modal == nil || inbox {
			names := make([]string, len(m.cfg.Tracker.Queries))
			for i, q := range m.cfg.Tracker.Queries {
				names[i] = q.Name
			}
			m.modal = modal.NewTrackerInbox(msg.Issues, names, msg.Index, m.cfg.Tracker.BranchTypes, m.width, m.height)
		}
		return m, nil

	case modal.LoadTrackerQueryMsg:
		return m, m.loadTrackerQuery(msg.Index)

	case modal.ShowTrackerIssueMsg:
		return m, trackerIssueCmd(m.mgr, msg.Key)

	case TrackerIssueMsg:
		if msg.Err != nil {
			m.reportFailure("Load tracker issue", msg.Err)
			return m, nil
		}
		if inbox, ok := m.modal.(*modal.TrackerInbox); ok {
			m.modal = modal.NewTrackerIssueView(inbox, msg.Issue, m.width, m.height)
		}
		return m, nil

	case ExplanationMsg:
		m.explaining = false
		if msg.Err != nil {
			m.reportFailure("AI explanation", msg.Err)
			return m, nil
		}
		// The request is a copy taken when E was pressed; a success may have recovered the failure since.
		msg.Request.Recovered = msg.Request.Recovered || m.failureRecovered(msg.TaskID, msg.Request.Operation)
		if m.modal != nil {
			// Never replace an open dialog, such as a close or merge confirmation.
			if msg.Request.Recovered {
				m.outputPanel.AppendLine(modal.RecoveredLine(msg.Request.Operation))
				return m, nil
			}
			m.outputPanel.AppendLine("AI: " + msg.Explanation.Cause)
			for i, step := range msg.Explanation.Steps {
				m.outputPanel.AppendLine(fmt.Sprintf("AI step %d: %s", i+1, step))
			}
			return m, nil
		}
		m.modal = modal.NewExplanationModal(msg.Subject, msg.Request, msg.Explanation)
		m.modal.SetTerminalSize(m.width, m.height)
		return m, nil

	case panels.TaskSelectionChangedMsg:
		selected := m.tasksPanel.SelectedTask()
		if selected == nil || selected.ID != msg.TaskID {
			return m, nil
		}
		m.invalidateMergeInspection()
		selectionCmd := m.loadTaskSelectionCmd(msg.TaskID)
		m.recalculateDimensions()
		return m, selectionCmd

	case panels.FocusServicesMsg:
		m.setFocus(FocusServices)
		return m, loadServicesCmd(m.mgr, msg.TaskID, m.taskWorkflowGeneration, m.operationGeneration)

	case panels.FocusTasksMsg:
		m.setFocus(FocusTasks)
		return m, nil

	case panels.OpenCreateReleaseDialogMsg:
		if m.focus == FocusReleases && m.releaseMutationBlocked() {
			return m, nil
		}
		m.modal = modal.NewCreateReleaseDialog(m.tasks, m.width, m.height)
		return m, nil

	case panels.OpenCleanupDialogMsg:
		return m.startCleanupScan()

	case panels.CleanupTaskMsg:
		if m.focus != FocusTasks {
			return m, nil
		}
		if selected := m.tasksPanel.SelectedTask(); selected == nil || selected.ID != msg.TaskID {
			return m, nil
		}
		return m.startSelectedCleanup(cleanupQueueItem{kind: modal.CleanupKindTask, id: msg.TaskID})

	case panels.ForceCleanupTaskMsg:
		if m.focus != FocusTasks {
			return m, nil
		}
		if selected := m.tasksPanel.SelectedTask(); selected == nil || selected.ID != msg.TaskID {
			return m, nil
		}
		m.modal = modal.NewForceTaskCleanupModal(msg.TaskID)
		m.modal.SetTerminalSize(m.width, m.height)
		return m, nil

	case panels.CleanupReleaseMsg:
		if m.focus != FocusReleases {
			return m, nil
		}
		selected := m.releasesPanel.SelectedRelease()
		if selected == nil || selected.ID != msg.ReleaseID {
			return m, nil
		}
		if selected.Status != domain.ReleaseStatusReleased {
			m.outputPanel.AppendLine("Cleanup requires a released release: " + msg.ReleaseID)
			return m, nil
		}
		return m.startSelectedCleanup(cleanupQueueItem{kind: modal.CleanupKindRelease, id: msg.ReleaseID})

	case panels.DeleteReleaseMsg:
		if m.focus != FocusReleases || m.cleanupBusy() {
			return m, nil
		}
		if selected := m.releasesPanel.SelectedRelease(); selected == nil || selected.ID != msg.ReleaseID {
			return m, nil
		}
		return m.startReleaseCleanupPlan(msg.ReleaseID, task.ReleaseDeletionSelection(), true)

	case panels.OpenInitDialogMsg:
		flow := m.flow
		if len(m.repos) > 0 {
			dialog := modal.NewInitDialogWithFlow(m.defaultBranchPrefix(), flow, m.repos, m.width, m.height)
			dialog.SetIssueConfig(m.cfg)
			m.modal = dialog
			return m, nil
		}
		m.outputPanel.AppendLine("Loading repository cache for init dialog...")
		m.initDialogPending = true
		return m, loadReposCmd(m.mgr, false)

	case panels.OpenImportRemoteBranchDialogMsg:
		m.modal = modal.NewImportRemoteBranchDialog(m.flow, m.defaultBranchPrefix())
		return m, nil

	case panels.OpenCloneDialogMsg:
		m.outputPanel.AppendLine("Loading source task " + msg.TaskID + " services for clone...")
		return m, loadCloneSourceServicesCmd(m.mgr, msg.TaskID)

	case panels.OpenAddServiceMsg:
		flow := m.flow
		if len(m.repos) == 0 {
			pending := msg
			m.addDialogPending = &pending
			m.outputPanel.AppendLine("Loading repository cache for add service dialog...")
			return m, loadReposCmd(m.mgr, false)
		}
		m.modal = modal.NewAddDialogWithFlow(msg.TaskID, flow, m.repos, msg.ExistingServices, m.width, m.height)
		return m, nil

	case panels.OpenConvertHotfixDialogMsg:
		m.modal = modal.NewConvertHotfixDialog(msg.TaskID, msg.TargetTaskID)
		return m, nil

	case panels.OpenSyncStrategyDialogMsg:
		m.modal = modal.NewSyncStrategyDialog(msg.TaskID)
		return m, nil

	case panels.OpenSyncServiceStrategyDialogMsg:
		m.modal = modal.NewSyncServiceStrategyDialog(msg.TaskID, msg.ServiceName)
		return m, nil

	case panels.OpenLazygitServiceMsg:
		return m.handleOpenLazygitServiceMsg(msg)

	case panels.OpenConfigModalMsg:
		m.modal = modal.NewConfigModal(m.cfg)
		return m, nil

	case panels.ReleaseVersionsLoadedMsg:
		if msg.Err != nil {
			m.reportFailure("Load release versions", msg.Err)
		}
		if m.modal == nil {
			return m, nil
		}
		updatedModal, cmd := m.modal.Update(msg)
		m.modal = updatedModal
		return m, cmd

	case panels.PlanCloseTaskMsg:
		return m.startClosePreview(msg.TaskID)

	case panels.ValidateTaskMsg:
		ctx := m.startOperation("validation for task "+msg.TaskID, true)
		m.outputPanel.AppendLine("Validating task " + msg.TaskID + "...")
		return m, tea.Batch(validateTaskCmd(ctx, m.mgr, msg.TaskID, m.operationGeneration), m.spinner.Tick)

	case panels.OpenTagBrowserMsg:
		ctx := m.startOperation("tag inspection for task "+msg.TaskID, true)
		m.outputPanel.AppendLine("Loading tags for task " + msg.TaskID + "...")
		return m, tea.Batch(listTagsCmd(ctx, m.mgr, msg.TaskID, m.operationGeneration), m.spinner.Tick)

	case panels.OpenForgeMenuMsg:
		provider := msg.Provider
		fm := modal.NewForgeMenuModal(msg.ServiceName, provider, m.width, m.height)
		fm.SetTaskID(msg.TaskID)
		m.modal = fm
		return m, nil

	case panels.PushTaskMsg:
		pendingPush := modal.SubmitPushMsg{TaskID: msg.TaskID, ServiceName: ""}
		m.pendingPushSubmit = &pendingPush
		m.modal = modal.NewPushConfirmDialog(msg.TaskID, "", m.pushTargets(msg.TaskID, ""))
		m.modal.SetTerminalSize(m.width, m.height)
		return m, nil

	case panels.PushServiceMsg:
		pendingPush := modal.SubmitPushMsg{TaskID: msg.TaskID, ServiceName: msg.ServiceName}
		m.pendingPushSubmit = &pendingPush
		m.modal = modal.NewPushConfirmDialog(msg.TaskID, msg.ServiceName, m.pushTargets(msg.TaskID, msg.ServiceName))
		m.modal.SetTerminalSize(m.width, m.height)
		return m, nil

	case panels.StashServiceMsg:
		op := "Stashing"
		if msg.Pop {
			op = "Unstashing"
		}
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine(op + " service " + msg.ServiceName + " for task " + msg.TaskID + "...")
		return m, tea.Batch(stashServiceCmd(m.mgr, msg.TaskID, msg.ServiceName, msg.Pop, false, m.operationGeneration), m.spinner.Tick)

	case panels.OpenStashDialogMsg:
		m.modal = modal.NewStashDialog(msg.TaskID, msg.ServiceName, msg.Pop)
		return m, nil

	case modal.SubmitStashMsg:
		m.modal = nil
		op := "Stashing"
		if msg.Pop {
			op = "Unstashing"
		}
		untracked := ""
		if msg.IncludeUntracked {
			untracked = " (including untracked)"
		}
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine(op + " service " + msg.ServiceName + " for task " + msg.TaskID + untracked + "...")
		return m, tea.Batch(stashServiceCmd(m.mgr, msg.TaskID, msg.ServiceName, msg.Pop, msg.IncludeUntracked, m.operationGeneration), m.spinner.Tick)

	case modal.SubmitPushMsg:
		if _, ok := m.modal.(*modal.PushConfirmDialog); !ok {
			m.logger.Warn("SubmitPushMsg ignored: active modal is not push confirm",
				slog.String("task_id", msg.TaskID),
				slog.String("service", msg.ServiceName),
			)
			return m, nil
		}

		pending := m.pendingPushSubmit
		if pending == nil || strings.TrimSpace(pending.TaskID) != strings.TrimSpace(msg.TaskID) || strings.TrimSpace(pending.ServiceName) != strings.TrimSpace(msg.ServiceName) {
			m.logger.Warn("SubmitPushMsg ignored: no matching pending push",
				slog.String("task_id", msg.TaskID),
				slog.String("service", msg.ServiceName),
			)
			return m, nil
		}

		m.pendingPushSubmit = nil
		m.modal = nil
		m.opRunning = true
		m.operationGeneration++
		m.beginOpProgress(msg.TaskID, "PUSH")
		if strings.TrimSpace(msg.ServiceName) == "" {
			m.outputPanel.AppendLine("Pushing task " + msg.TaskID + "...")
			return m, tea.Batch(pushTaskCmd(m.mgr, msg.TaskID, m.operationGeneration), m.spinner.Tick)
		}
		m.outputPanel.AppendLine("Pushing service " + msg.ServiceName + " for task " + msg.TaskID + "...")
		return m, tea.Batch(pushServiceCmd(m.mgr, msg.TaskID, msg.ServiceName, m.operationGeneration), m.spinner.Tick)

	case panels.OpenRemoveServiceDialogMsg:
		m.modal = modal.NewRemoveServiceDialog(msg.TaskID, msg.ServiceName, msg.BranchName)
		return m, nil

	case modal.SubmitRemoveServiceMsg:
		m.modal = nil
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Removing service " + msg.ServiceName + "...")
		return m, tea.Batch(
			removeServiceCmd(m.mgr, msg.TaskID, msg.ServiceName, msg.RemoveBranch, m.operationGeneration),
			m.spinner.Tick,
		)

	case panels.OpenServiceFlowDialogMsg:
		return m.openServiceFlowDialog(msg)

	case ServiceBranchesLoadedMsg:
		m.showServiceFlowBranches(msg)
		return m, nil

	case modal.SubmitServiceFlowOverrideMsg:
		return m.startServiceFlowOverride(msg)

	case ServiceFlowOverrideDoneMsg:
		return m.finishServiceFlowOverride(msg)

	case modal.SubmitSyncStrategyMsg:
		m.modal = nil
		if msg.Strategy == task.SyncStrategyNoop {
			m.outputPanel.AppendLine("Sync cancelled for task " + msg.TaskID + ".")
			m.pendingSyncTask = nil
			return m, nil
		}
		pending := msg
		m.pendingSyncTask = &pending
		ctx := m.startOperation("sync", false)
		m.outputPanel.AppendLine("Validating task " + msg.TaskID + " before sync...")
		return m, tea.Batch(validateTaskCmd(ctx, m.mgr, msg.TaskID, m.operationGeneration), m.spinner.Tick)

	case modal.SubmitSyncServiceStrategyMsg:
		m.modal = nil
		if msg.Strategy == task.SyncStrategyNoop {
			m.outputPanel.AppendLine("Sync cancelled for service " + msg.ServiceName + ".")
			return m, nil
		}
		m.opRunning = true
		m.operationGeneration++
		m.beginOpProgress(msg.TaskID, "SYNC")
		m.outputPanel.AppendLine("Syncing service " + msg.ServiceName + " with " + msg.Strategy.String() + " strategy...")
		return m, tea.Batch(syncServiceCmd(m.mgr, msg.TaskID, msg.ServiceName, msg.Strategy, m.operationGeneration), m.spinner.Tick)

	case panels.ShellExecMsg:
		m.shellInput = &shellInputState{taskDir: msg.TaskDir}
		return m, nil

	case panels.OpenReleaseEditorMsg:
		return m.openReleaseFolder(m.cfg.Editor, msg.ReleaseID, msg.ReleaseDir)

	case panels.OpenReleaseRiderMsg:
		return m.openReleaseFolder("rider", msg.ReleaseID, msg.ReleaseDir)

	case panels.RiderTaskMsg:
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Opening " + msg.TaskID + ".sln in Rider from " + msg.TaskDir + "...")
		return m, tea.Batch(riderTaskCmd(msg.TaskID, msg.TaskDir, m.operationGeneration), m.spinner.Tick)

	case panels.CodeWorkspaceTaskMsg:
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Opening task " + msg.TaskID + " in " + m.cfg.Editor + " from " + msg.TaskDir + "...")
		return m, tea.Batch(editorTaskCmd(m.cfg.Editor, msg.TaskID, msg.TaskDir, m.operationGeneration), m.spinner.Tick)

	case panels.RexTaskMsg:
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Opening Rex session " + msg.TaskID + " in " + msg.TaskDir + "...")
		return m, tea.Batch(rexTaskCmd(msg.TaskID, msg.TaskDir, m.operationGeneration), m.spinner.Tick)

	case panels.OpenTaskIssueMsg:
		url := taskIssueURL(m.cfg, msg.TaskID, msg.Issue)
		if url == "" {
			m.outputPanel.AppendLine("Task " + msg.TaskID + " has no linked issue, and its ID is not a Jira key with issues.jira_url configured")
			return m, nil
		}
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Opening " + url + "...")
		return m, tea.Batch(openURLCmd(url, msg.TaskID, "Open issue of "+msg.TaskID, m.operationGeneration), m.spinner.Tick)

	case modal.RunPaletteItemMsg:
		return m.runPaletteAction(msg.ID)

	case modal.CloseModalMsg:
		switch m.modal.(type) {
		case *modal.ReleaseCleanupChecklistModal, *modal.ReleaseCleanupConfirmModal, *modal.ReleaseCleanupRemoteConfirmModal:
			m.releaseCleanupGeneration++
			m.releaseCleanupRequest = nil
			m.pendingReleaseCleanupPlan = nil
			m.pendingReleaseCleanupPreview = task.ReleaseCleanupPreview{}
			m.outputPanel.AppendLine("Release cleanup cancelled.")
			if m.cleanupQueueActive() {
				m.modal = nil
				return m.stopCleanupQueue("")
			}
		}
		if _, ok := m.modal.(*modal.CleanupCandidatesModal); ok {
			m.cleanupScanModalGen++
			m.cleanupScanCandidates = nil
			m.outputPanel.AppendLine("Cleanup review cancelled.")
		}
		if _, ok := m.modal.(*modal.TaskCleanupConfirmModal); ok {
			m.pendingTaskCleanupPlan = nil
			m.pendingTaskCleanupPreview = task.TaskCleanupPreview{}
			m.outputPanel.AppendLine("Task cleanup cancelled.")
			m.modal = nil
			return m.stopCleanupQueue("")
		}
		if _, ok := m.modal.(*modal.TaskCleanupRemoteConfirmModal); ok {
			m.pendingTaskCleanupPlan = nil
			m.pendingTaskCleanupPreview = task.TaskCleanupPreview{}
			m.outputPanel.AppendLine("Task cleanup cancelled.")
			m.modal = nil
			return m.stopCleanupQueue("")
		}
		if _, ok := m.modal.(*modal.CleanupForceConfirmModal); ok {
			m.failedTaskCleanupPlan = nil
			m.taskCleanupForced = false
		}
		if _, ok := m.modal.(*modal.PushConfirmDialog); ok {
			m.outputPanel.AppendLine("Push cancelled.")
			m.pendingPushSubmit = nil
		}
		if _, ok := m.modal.(*modal.ReleaseExecuteConfirmDialog); ok {
			m.pendingReleaseSubmit = nil
			m.releaseTaskMerge = nil
			m.outputPanel.AppendLine("Release execution cancelled.")
		}
		if _, ok := m.modal.(*modal.ReleaseTaskMergeRetryConfirmDialog); ok {
			m.releaseTaskMerge = nil
			m.outputPanel.AppendLine("Task MR merge retry cancelled.")
		}
		if _, ok := m.modal.(*modal.MergeConfirmDialog); ok {
			m.pendingMerge = nil
			m.outputPanel.AppendLine("Merge cancelled.")
		}
		m.modal = nil

		m.pendingInitParams = nil
		m.pendingAddParams = nil
		return m, nil

	case modal.RemoteBranchConflictMsg:

		m.modal = modal.NewRemoteBranchConflictDialog(
			msg.TaskID,
			msg.ServiceName,
			msg.BranchName,
			msg.RepoPath,
		)
		return m, nil

	case modal.SubmitRemoteBranchStrategyMsg:
		m.modal = nil

		if msg.Strategy == task.StrategyCancel {
			m.outputPanel.AppendLine("Skipped service " + msg.ServiceName + " (cancelled by user)")
			m.pendingInitParams = nil
			m.pendingAddParams = nil
			return m, nil
		}

		if m.pendingInitParams != nil {

			if m.pendingInitParams.RemoteBranchStrategies == nil {
				m.pendingInitParams.RemoteBranchStrategies = make(map[string]task.RemoteBranchStrategy)
			}
			if m.pendingInitParams.BranchSuffixes == nil {
				m.pendingInitParams.BranchSuffixes = make(map[string]string)
			}
			m.pendingInitParams.RemoteBranchStrategies[msg.ServiceName] = msg.Strategy
			if msg.Strategy == task.StrategyNewBranch {
				m.pendingInitParams.BranchSuffixes[msg.ServiceName] = msg.BranchSuffix
			}

			m.outputPanel.AppendLine("Retrying with " + msg.Strategy.String() + " strategy for " + msg.ServiceName + "...")
			m.opRunning = true
			m.operationGeneration++
			return m, tea.Batch(
				initTaskCmd(m.mgr, *m.pendingInitParams, m.operationGeneration),
				m.spinner.Tick,
			)
		}

		if m.pendingAddParams != nil {

			if m.pendingAddParams.RemoteBranchStrategies == nil {
				m.pendingAddParams.RemoteBranchStrategies = make(map[string]task.RemoteBranchStrategy)
			}
			if m.pendingAddParams.BranchSuffixes == nil {
				m.pendingAddParams.BranchSuffixes = make(map[string]string)
			}
			m.pendingAddParams.RemoteBranchStrategies[msg.ServiceName] = msg.Strategy
			if msg.Strategy == task.StrategyNewBranch {
				m.pendingAddParams.BranchSuffixes[msg.ServiceName] = msg.BranchSuffix
			}

			m.outputPanel.AppendLine("Retrying with " + msg.Strategy.String() + " strategy for " + msg.ServiceName + "...")
			m.opRunning = true
			m.operationGeneration++
			return m, tea.Batch(
				addServiceCmd(m.mgr, *m.pendingAddParams, m.operationGeneration),
				m.spinner.Tick,
			)
		}

		m.logger.Error("SubmitRemoteBranchStrategyMsg received but no pending params")
		return m, nil

	case modal.SubmitInitMsg:
		m.modal = nil
		m.opRunning = true
		m.operationGeneration++
		if msg.FromRemoteBranch {
			m.outputPanel.AppendLine("Importing remote branch " + msg.BranchPrefix + msg.TaskID + " as task " + msg.TaskID + "...")
		} else {
			m.outputPanel.AppendLine("Initializing task " + msg.TaskID + "...")
		}
		m.pendingInitParams = &task.InitParams{
			TaskID:           msg.TaskID,
			Issue:            msg.Issue,
			Services:         msg.Services,
			BranchType:       msg.BranchType,
			BranchPrefix:     msg.BranchPrefix,
			BaseBranch:       msg.BaseBranch,
			FromRemoteBranch: msg.FromRemoteBranch,
		}
		m.pendingAddParams = nil
		return m, tea.Batch(
			initTaskCmd(m.mgr, *m.pendingInitParams, m.operationGeneration),
			m.spinner.Tick,
		)

	case modal.SubmitAddMsg:
		m.modal = nil
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Adding services to " + msg.TaskID + "...")
		m.beginTaskOp(msg.TaskID, "Add services to "+msg.TaskID, msg.Services...)
		m.pendingAddParams = &task.AddParams{
			TaskID:     msg.TaskID,
			Services:   msg.Services,
			BranchType: msg.BranchType,
		}
		m.pendingInitParams = nil
		return m, tea.Batch(
			addServiceCmd(m.mgr, *m.pendingAddParams, m.operationGeneration),
			m.spinner.Tick,
		)

	case modal.SubmitConvertHotfixMsg:
		m.modal = nil
		m.opRunning = true
		m.operationGeneration++
		m.conversionRunning = true
		m.outputPanel.AppendLine("Converting hotfix " + msg.SourceTaskID + " to feature task " + msg.TargetTaskID + "...")
		return m, tea.Batch(
			convertHotfixCmd(m.mgr, task.ConvertHotfixParams{
				SourceTaskID: msg.SourceTaskID,
				TargetTaskID: msg.TargetTaskID,
			}, m.operationGeneration),
			m.spinner.Tick,
		)

	case modal.SubmitCloseTaskMsg:
		m.modal = nil
		m.opRunning = true
		m.operationGeneration++
		m.beginOpProgress(msg.TaskID, "CLOSE")
		m.outputPanel.AppendLine("Closing task " + msg.TaskID + "...")
		return m, tea.Batch(
			closeTaskCmd(m.mgr, task.CloseTaskParams{TaskID: msg.TaskID, TagVersion: msg.TagVersion, Fingerprint: msg.Fingerprint, TagVersions: msg.TagVersions, TagMessages: msg.TagMessages, ReviewTitle: msg.ReviewTitle, ReviewDescription: msg.ReviewDescription}, m.operationGeneration),
			m.spinner.Tick,
		)

	case modal.SubmitCreateReleaseMsg:
		pending := modal.SubmitCreateReleaseMsg{
			Description:     msg.Description,
			Title:           strings.TrimSpace(msg.Title),
			TaskIDs:         append([]string(nil), msg.TaskIDs...),
			Versions:        copyVersionMap(msg.Versions),
			TagDescriptions: copyVersionMap(msg.TagDescriptions),
			Skipped:         slices.Clone(msg.Skipped),
		}
		m.pendingReleaseSubmit = &pending
		preview, err := m.mgr.BuildReleasePreview(context.Background(), pending.Versions)
		if err != nil {
			preview.Err = err
		}
		for i := range preview.Rows {
			preview.Rows[i].TagDescription = pending.TagDescriptions[preview.Rows[i].ServiceName]
		}
		if preview.Err == nil && preview.TaskMergeDuringPrepare {
			m.releaseTaskMergeGeneration++
			m.releaseTaskMerge = &releaseTaskMergeRequest{generation: m.releaseTaskMergeGeneration, planning: true, preview: preview}
			m.modal = nil
			m.opRunning = true
			m.outputPanel.AppendLine("Planning task MR merges...")
			return m, tea.Batch(planReleaseTaskMergesCmd(m.mgr, task.CreateReleaseParams{
				Description:            pending.Description,
				Title:                  pending.Title,
				TaskIDs:                append([]string(nil), pending.TaskIDs...),
				ServiceVersions:        copyVersionMap(pending.Versions),
				ServiceTagDescriptions: copyVersionMap(pending.TagDescriptions),
			}, m.releaseTaskMergeGeneration), m.spinner.Tick)
		}
		m.releaseTaskMerge = nil
		confirm := modal.NewReleaseExecuteConfirmDialog(pending.Title, pending.TaskIDs, pending.Versions, preview, pending.Description)
		confirm.SetSkipped(pending.Skipped)
		m.modal = confirm
		m.modal.SetTerminalSize(m.width, m.height)
		return m, nil

	case ReleaseTaskMergePlanReadyMsg:
		req := m.releaseTaskMerge
		if req == nil || !req.planning || req.releaseID != "" || msg.Generation != req.generation || m.pendingReleaseSubmit == nil {
			return m, nil
		}
		req.planning = false
		m.opRunning = false
		if msg.Err != nil {
			m.releaseTaskMerge = nil
			m.pendingReleaseSubmit = nil
			m.reportFailure("Plan task MR merges", msg.Err)
			return m, nil
		}
		plan := msg.Plan
		req.plan = &plan
		submit := m.pendingReleaseSubmit
		confirm := modal.NewReleaseExecuteConfirmDialogWithTaskMerge(submit.Title, submit.TaskIDs, submit.Versions, req.preview, plan.Rows, req.generation, submit.Description)
		confirm.SetSkipped(plan.Skipped)
		m.modal = confirm
		m.modal.SetTerminalSize(m.width, m.height)
		return m, nil

	case modal.SubmitAddReleaseTasksMsg:
		dlg, ok := m.modal.(*modal.AddReleaseTasksDialog)
		if !ok || msg.Generation != m.releaseTaskAddGeneration || dlg.Generation() != msg.Generation || m.releaseMutationBlocked() {
			return m, nil
		}
		m.opRunning = true
		return m, tea.Batch(planReleaseTaskAddCmd(m.mgr, msg.ReleaseID, msg.TaskIDs, msg.Generation), m.spinner.Tick)

	case ReleaseTaskAddPlanReadyMsg:
		if msg.Generation != m.releaseTaskAddGeneration {
			return m, nil
		}
		m.opRunning = false
		dlg, ok := m.modal.(*modal.AddReleaseTasksDialog)
		if !ok || dlg.Generation() != msg.Generation {
			return m, nil
		}
		if msg.Err != nil {
			m.modal = nil
			m.reportReleaseTaskAddFailure(msg.Plan, msg.Err)
			return m, nil
		}
		dlg.SetPlan(msg.Plan)
		return m, nil

	case modal.ConfirmAddReleaseTasksMsg:
		dlg, ok := m.modal.(*modal.AddReleaseTasksDialog)
		if !ok || msg.Generation != m.releaseTaskAddGeneration || dlg.Generation() != msg.Generation || dlg.Plan() == nil || !dlg.Plan().Ready() || m.releaseMutationBlocked() {
			return m, nil
		}
		plan := *dlg.Plan()
		m.modal = nil
		m.releaseTaskAddGeneration++
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Adding " + strings.Join(plan.TaskIDs, ", ") + " to release " + plan.ReleaseID + "...")
		return m, tea.Batch(addReleaseTasksCmd(m.mgr, plan, m.operationGeneration), m.spinner.Tick)

	case ReleaseTaskMergeRetryPlanReadyMsg:
		req := m.releaseTaskMerge
		if req == nil || !req.planning || req.releaseID == "" || msg.ReleaseID != req.releaseID || msg.Generation != req.generation {
			return m, nil
		}
		selected := m.releasesPanel.SelectedRelease()
		if selected == nil || selected.ID != req.releaseID || !releaseTaskMergeRetryable(selected.Status) {
			m.releaseTaskMerge = nil
			m.opRunning = false
			return m, nil
		}
		req.planning = false
		m.opRunning = false
		if msg.Err != nil {
			m.releaseTaskMerge = nil
			m.reportFailure("Plan task MR retry", msg.Err)
			return m, nil
		}
		retryPlan := msg.Plan
		req.plan = &retryPlan
		m.modal = modal.NewReleaseTaskMergeRetryConfirmDialog(req.releaseID, retryPlan.Rows, req.generation)
		m.modal.SetTerminalSize(m.width, m.height)
		return m, nil

	case modal.ConfirmReleaseTaskMergeRetryMsg:
		dlg, ok := m.modal.(*modal.ReleaseTaskMergeRetryConfirmDialog)
		req := m.releaseTaskMerge
		if !ok || req == nil || req.planning || req.plan == nil || req.releaseID == "" ||
			msg.ReleaseID != req.releaseID || msg.Generation != req.generation ||
			msg.ReleaseID != dlg.ReleaseID() || msg.Generation != dlg.Generation() {
			return m, nil
		}
		selected := m.releasesPanel.SelectedRelease()
		if selected == nil || selected.ID != req.releaseID {
			return m, nil
		}
		for _, row := range req.plan.Rows {
			if !row.Ready {
				m.logger.Warn("ConfirmReleaseTaskMergeRetryMsg ignored: plan has blocked rows")
				return m, nil
			}
		}
		plan := req.plan
		releaseID := req.releaseID
		m.modal = nil
		m.releaseTaskMerge = nil
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Retrying task MR merges for release " + releaseID + "...")
		return m, tea.Batch(retryReleaseTaskMergesCmd(m.mgr, releaseID, plan, m.operationGeneration), m.spinner.Tick)

	case modal.SubmitReleaseCleanupMsg:
		checklist, ok := m.modal.(*modal.ReleaseCleanupChecklistModal)
		if !ok || m.focus != FocusReleases || m.opRunning || m.releaseCleanupRequest != nil || m.pendingReleaseCleanupPlan != nil || m.releaseCleanupExecuting != 0 || !m.releaseCleanupSelectionCurrent(msg.ReleaseID, msg.Selection) || checklist.ReleaseID() != msg.ReleaseID || checklist.Selection() != msg.Selection {
			m.invalidateReleaseCleanupChecklist()
			return m, nil
		}
		return m.startReleaseCleanupPlan(msg.ReleaseID, msg.Selection, true)

	case modal.ConfirmReleaseCleanupMsg:
		if !m.releaseCleanupConfirmationQueueMatches(msg.ReleaseID) {
			return m, nil
		}
		confirm, ok := m.modal.(*modal.ReleaseCleanupConfirmModal)
		if !ok || !m.releaseCleanupConfirmationMatches(msg.ReleaseID, msg.Generation, confirm.ReleaseID(), confirm.Generation()) {
			return m, nil
		}
		if releaseCleanupHasRemoteSelection(m.pendingReleaseCleanupPreview.Selection) {
			m.modal = modal.NewReleaseCleanupRemoteConfirmModal(m.pendingReleaseCleanupPreview, msg.Generation)
			m.modal.SetTerminalSize(m.width, m.height)
			return m, nil
		}
		return m.startReleaseCleanupExecution(msg.Generation)

	case modal.ConfirmRemoteReleaseCleanupMsg:
		if !m.releaseCleanupConfirmationQueueMatches(msg.ReleaseID) {
			return m, nil
		}
		confirm, ok := m.modal.(*modal.ReleaseCleanupRemoteConfirmModal)
		if !ok || !m.releaseCleanupConfirmationMatches(msg.ReleaseID, msg.Generation, confirm.ReleaseID(), confirm.Generation()) {
			return m, nil
		}
		if !releaseCleanupHasRemoteSelection(m.pendingReleaseCleanupPreview.Selection) {
			return m, nil
		}
		return m.startReleaseCleanupExecution(msg.Generation)

	case modal.ConfirmReleaseExecuteMsg:
		submit := m.pendingReleaseSubmit
		if submit == nil {
			m.logger.Warn("ConfirmReleaseExecuteMsg ignored: pending release submit is nil")
			return m, nil
		}
		if _, ok := m.modal.(*modal.ReleaseExecuteConfirmDialog); !ok {
			m.logger.Warn("ConfirmReleaseExecuteMsg ignored: active modal is not release execute confirm")
			return m, nil
		}
		if strings.TrimSpace(msg.Title) != submit.Title {
			m.logger.Warn("ConfirmReleaseExecuteMsg ignored: title does not match pending submit")
			return m, nil
		}
		if msg.Description != submit.Description {
			m.logger.Warn("ConfirmReleaseExecuteMsg ignored: description does not match pending submit")
			return m, nil
		}
		if !slices.Equal(msg.TaskIDs, submit.TaskIDs) {
			m.logger.Warn("ConfirmReleaseExecuteMsg ignored: task IDs do not match pending submit")
			return m, nil
		}
		if !maps.Equal(msg.Versions, submit.Versions) {
			m.logger.Warn("ConfirmReleaseExecuteMsg ignored: versions do not match pending submit")
			return m, nil
		}
		if !maps.Equal(msg.TagDescriptions, submit.TagDescriptions) {
			m.logger.Warn("ConfirmReleaseExecuteMsg ignored: tag descriptions do not match pending submit")
			return m, nil
		}

		var confirmedPlan *task.ReleaseTaskMergePlan
		if req := m.releaseTaskMerge; req != nil {
			dlg, ok := m.modal.(*modal.ReleaseExecuteConfirmDialog)
			if !ok || req.planning || req.plan == nil || req.releaseID != "" ||
				msg.Generation != req.generation || dlg.TaskMergeGeneration() != req.generation {
				m.logger.Warn("ConfirmReleaseExecuteMsg ignored: task merge confirmation mismatch")
				return m, nil
			}
			for _, row := range req.plan.Rows {
				if !row.Ready {
					m.logger.Warn("ConfirmReleaseExecuteMsg ignored: task merge plan has blocked rows")
					return m, nil
				}
			}
			confirmedPlan = req.plan
		}

		m.modal = nil
		m.pendingReleaseSubmit = nil
		m.releaseTaskMerge = nil
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Creating release from selected tasks...")
		return m, tea.Batch(createReleaseCmd(m.mgr, task.CreateReleaseParams{
			Description:            submit.Description,
			Title:                  submit.Title,
			TaskIDs:                append([]string(nil), submit.TaskIDs...),
			ServiceVersions:        copyVersionMap(submit.Versions),
			ServiceTagDescriptions: copyVersionMap(submit.TagDescriptions),
			ConfirmedTaskMergePlan: confirmedPlan,
			StartImmediately:       true,
		}, m.operationGeneration), m.spinner.Tick)

	case modal.ConfirmMergeMsg:
		if m.pendingMerge == nil || m.pendingMerge.TaskID != msg.TaskID || m.pendingMerge.ReleaseID != msg.ReleaseID || m.pendingMerge.ServiceName != msg.ServiceName {
			return m, nil
		}
		if dialog, ok := m.modal.(*modal.MergeConfirmDialog); !ok || dialog.Confirmation() != msg {
			return m, nil
		}
		m.modal = nil
		m.pendingMerge = nil
		m.opRunning = true
		m.operationGeneration++
		if msg.TaskID != "" {
			var covers []string
			if msg.ServiceName != "" {
				covers = []string{msg.ServiceName}
			}
			m.beginTaskOp(msg.TaskID, "Merge task MRs", covers...)
		}
		if msg.ServiceName != "" {
			m.outputPanel.AppendLine("Merging ready MR for service " + msg.ServiceName + "...")
			if msg.Number > 0 {
				return m, tea.Batch(mergeServiceMRCmd(m.mgr, msg.TaskID, msg.ServiceName, m.operationGeneration, task.MRSelection{Number: msg.Number, TargetBranch: msg.TargetBranch, HeadSHA: msg.HeadSHA}), m.spinner.Tick)
			}
			return m, tea.Batch(mergeServiceMRCmd(m.mgr, msg.TaskID, msg.ServiceName, m.operationGeneration), m.spinner.Tick)
		}
		if msg.TaskID != "" {
			m.outputPanel.AppendLine("Merging ready MRs for task " + msg.TaskID + "...")
			return m, tea.Batch(mergeTaskMRsCmd(m.mgr, msg.TaskID, m.operationGeneration), m.spinner.Tick)
		}
		m.outputPanel.AppendLine("Merging ready MRs for release " + msg.ReleaseID + "...")
		return m, tea.Batch(mergeReleaseMRsCmd(m.mgr, msg.ReleaseID, m.operationGeneration), m.spinner.Tick)

	case modal.RequestReleaseVersionsMsg:
		if len(msg.TaskIDs) == 0 {
			return m, nil
		}
		return m, loadReleaseVersionsCmd(m.mgr, msg.TaskIDs)

	case modal.SubmitCleanupMsg:
		selector, selectorActive := m.modal.(*modal.CleanupCandidatesModal)
		if !selectorActive || selector.Generation() != msg.Generation || msg.Generation != m.cleanupScanModalGen || m.cleanupQueueActive() {
			m.outputPanel.AppendLine("Cleanup selection ignored: stale scan.")
			return m, nil
		}
		tasks := m.verifyCleanupSelection(modal.CleanupKindTask, msg.Tasks)
		releases := m.verifyCleanupSelection(modal.CleanupKindRelease, msg.Releases)
		if len(tasks)+len(releases) != len(msg.Tasks)+len(msg.Releases) || len(tasks)+len(releases) == 0 {
			m.outputPanel.AppendLine("Cleanup selection ignored: selection no longer matches the scan.")
			return m, nil
		}
		m.modal = nil
		m.cleanupQueue = make([]cleanupQueueItem, 0, len(tasks)+len(releases))
		for _, id := range tasks {
			m.cleanupQueue = append(m.cleanupQueue, cleanupQueueItem{kind: modal.CleanupKindTask, id: id})
		}
		for _, id := range releases {
			m.cleanupQueue = append(m.cleanupQueue, cleanupQueueItem{kind: modal.CleanupKindRelease, id: id})
		}
		return m.advanceCleanupQueue()

	case modal.ConfirmTaskCleanupMsg:
		if m.cleanupQueueCurrent == nil || m.cleanupQueueCurrent.kind != modal.CleanupKindTask || m.cleanupQueueCurrent.id != msg.TaskID {
			return m, nil
		}
		if m.pendingTaskCleanupPlan == nil || m.pendingTaskCleanupPlan.Fingerprint() != msg.Fingerprint || msg.Generation != m.taskCleanupGeneration {
			return m, nil
		}
		dialog, ok := m.modal.(*modal.TaskCleanupConfirmModal)
		if !ok || dialog.TaskID() != msg.TaskID || dialog.Generation() != msg.Generation || dialog.Fingerprint() != msg.Fingerprint || dialog.Force() != msg.Force {
			return m, nil
		}
		if msg.DeleteRemoteTaskBranches {
			return m.startTaskCleanupInspectionWithSelection(msg.TaskID, true, true, msg.Force)
		}
		m.modal = nil
		plan := m.pendingTaskCleanupPlan
		m.pendingTaskCleanupPlan = nil
		m.pendingTaskCleanupPreview = task.TaskCleanupPreview{}
		m.opRunning = true
		m.operationGeneration++
		m.taskCleanupExecuting = m.taskCleanupGeneration
		m.taskCleanupExecutingID = msg.TaskID
		m.failedTaskCleanupPlan = plan
		m.taskCleanupForced = msg.Force
		m.taskCleanupRemoteSelected = false
		m.modal = modal.NewCleanupProgressModal("Cleaning task "+msg.TaskID+"...", m.spinner.View())
		m.modal.SetTerminalSize(m.width, m.height)
		m.outputPanel.AppendLine("Executing cleanup plan for " + plan.Preview().TaskID + "...")
		return m, tea.Batch(executeTaskCleanupCmd(m.mgr, *plan, msg.TaskID, task.TaskCleanupExecutionSelection{Force: msg.Force}, m.taskCleanupGeneration, m.operationGeneration), m.spinner.Tick)

	case modal.StartForceTaskCleanupMsg:
		dialog, ok := m.modal.(*modal.ForceTaskCleanupModal)
		if !ok || m.opRunning || dialog.TaskID() != msg.TaskID || dialog.DeleteRemoteBranches() != msg.DeleteRemoteTaskBranches {
			return m, nil
		}
		m.taskCleanupGeneration++
		m.operationGeneration++
		m.taskCleanupExecuting = m.taskCleanupGeneration
		m.taskCleanupExecutingID = msg.TaskID
		m.taskCleanupForced = true
		m.taskCleanupRemoteSelected = msg.DeleteRemoteTaskBranches
		m.modal = modal.NewCleanupProgressModal("Force cleaning task "+msg.TaskID+"...", m.spinner.View())
		m.modal.SetTerminalSize(m.width, m.height)
		m.opRunning = true
		m.outputPanel.AppendLine("Force cleaning task " + msg.TaskID + "...")
		return m, tea.Batch(forceTaskCleanupCmd(m.mgr, msg.TaskID, msg.DeleteRemoteTaskBranches, m.taskCleanupGeneration, m.operationGeneration), m.spinner.Tick)

	case modal.ConfirmRemoteTaskCleanupMsg:
		if m.cleanupQueueCurrent == nil || m.cleanupQueueCurrent.kind != modal.CleanupKindTask || m.cleanupQueueCurrent.id != msg.TaskID || m.pendingTaskCleanupPlan == nil || m.pendingTaskCleanupPlan.Fingerprint() != msg.Fingerprint || msg.Generation != m.taskCleanupGeneration {
			return m, nil
		}
		dialog, ok := m.modal.(*modal.TaskCleanupRemoteConfirmModal)
		if !ok || dialog.TaskID() != msg.TaskID || dialog.Generation() != msg.Generation || dialog.Fingerprint() != msg.Fingerprint || dialog.Force() != msg.Force {
			return m, nil
		}
		m.modal = nil
		plan := m.pendingTaskCleanupPlan
		m.pendingTaskCleanupPlan = nil
		m.pendingTaskCleanupPreview = task.TaskCleanupPreview{}
		m.opRunning = true
		m.operationGeneration++
		m.taskCleanupExecuting = m.taskCleanupGeneration
		m.taskCleanupExecutingID = msg.TaskID
		m.failedTaskCleanupPlan = plan
		m.taskCleanupForced = msg.Force
		m.taskCleanupRemoteSelected = true
		m.modal = modal.NewCleanupProgressModal("Cleaning task "+msg.TaskID+"...", m.spinner.View())
		m.modal.SetTerminalSize(m.width, m.height)
		m.outputPanel.AppendLine("Executing cleanup plan for " + plan.Preview().TaskID + "...")
		return m, tea.Batch(executeTaskCleanupCmd(m.mgr, *plan, msg.TaskID, task.TaskCleanupExecutionSelection{Force: msg.Force}, m.taskCleanupGeneration, m.operationGeneration), m.spinner.Tick)

	case modal.ConfirmForceTaskCleanupMsg:
		plan := m.failedTaskCleanupPlan
		if plan == nil || m.taskCleanupExecuting != 0 || msg.Generation != m.taskCleanupGeneration || plan.Preview().TaskID != msg.TaskID {
			return m, nil
		}
		if dialog, ok := m.modal.(*modal.CleanupForceConfirmModal); !ok || dialog.ID() != msg.TaskID || dialog.Generation() != msg.Generation {
			return m, nil
		}
		m.modal = nil
		m.opRunning = true
		m.operationGeneration++
		m.taskCleanupExecuting = m.taskCleanupGeneration
		m.taskCleanupExecutingID = msg.TaskID
		m.taskCleanupForced = true
		m.modal = modal.NewCleanupProgressModal("Cleaning task "+msg.TaskID+"...", m.spinner.View())
		m.modal.SetTerminalSize(m.width, m.height)
		m.outputPanel.AppendLine("Force cleaning task " + msg.TaskID + "...")
		return m, tea.Batch(executeTaskCleanupCmd(m.mgr, *plan, msg.TaskID, task.TaskCleanupExecutionSelection{Force: true}, m.taskCleanupGeneration, m.operationGeneration), m.spinner.Tick)

	case modal.ConfirmForceReleaseCleanupMsg:
		if m.releaseCleanupExecuting != 0 || msg.Generation != m.releaseCleanupGeneration || m.failedReleaseCleanupID != msg.ReleaseID {
			return m, nil
		}
		if dialog, ok := m.modal.(*modal.CleanupForceConfirmModal); !ok || dialog.ID() != msg.ReleaseID || dialog.Generation() != msg.Generation {
			return m, nil
		}
		selection := m.releaseCleanupSelection
		selection.Force = true
		return m.startReleaseCleanupPlan(msg.ReleaseID, selection, true)

	case modal.ForgeCreateMRMsg:
		m.modal = nil
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Creating missing review requests for " + msg.TaskID + "...")
		return m, tea.Batch(
			forgeOpCmd(m.mgr, "create_missing_mrs", msg.TaskID, "", forgeCreateMRParams{Title: msg.Title, Description: msg.Description}, m.operationGeneration),
			m.spinner.Tick,
		)

	case modal.ForgeConfirmCreateMRMsg:
		m.modal = nil
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Creating confirmed review requests for " + msg.TaskID + "...")
		return m, tea.Batch(
			forgeOpCmd(m.mgr, "create_missing_mrs", msg.TaskID, "", forgeCreateMRParams{Title: msg.Title, Description: msg.Description, Force: true}, m.operationGeneration),
			m.spinner.Tick,
		)

	case modal.ForgeMergeMRMsg:
		m.modal = nil
		svc := m.servicesPanel.SelectedService()
		if svc == nil || svc.Name != msg.ServiceName || m.servicesPanel.TaskID() != msg.TaskID {
			m.reportFailure("Merge MR", fmt.Errorf("selected %w", task.ErrServiceNotFound))
			return m, nil
		}
		m.opRunning = true
		m.beginMergeInspection(FocusServices, msg.TaskID, "", msg.ServiceName)
		m.outputPanel.AppendLine("Inspecting MR for service " + msg.ServiceName + "...")
		return m, tea.Batch(inspectTaskMergeCmd(m.mgr, msg.TaskID, m.mergeInspectionGeneration), m.spinner.Tick)

	case modal.ForgePipelineStatusMsg:
		m.modal = nil
		svc := m.servicesPanel.SelectedService()
		if svc == nil || svc.Name != msg.ServiceName {
			m.reportFailure("Pipeline status", fmt.Errorf("selected %w", task.ErrServiceNotFound))
			return m, nil
		}
		m.opRunning = true
		m.outputPanel.AppendLine("Loading pipeline status for " + msg.ServiceName + "...")
		return m, tea.Batch(
			forgeOpCmd(m.mgr, "pipeline_status", msg.TaskID, msg.ServiceName, forgePipelineStatusParams{Branch: svc.Branch, Provider: msg.Provider}, m.operationGeneration),
			m.spinner.Tick,
		)

	case modal.CreateTaskFromIssueMsg:
		switch m.modal.(type) {
		case *modal.IssueList, *modal.TrackerInbox, *modal.TrackerIssueView:
		default:
			return m, nil
		}
		dialog := modal.NewInitDialogWithFlow(m.defaultBranchPrefix(), m.flow, m.repos, m.width, m.height)
		dialog.SetIssueConfig(m.cfg)
		dialog.SelectBranchType(msg.BranchType)
		dialog.PrefillIssue(msg.Issue, msg.Service)
		m.modal = dialog
		return m, nil

	case modal.ForgeListIssuesMsg:
		m.modal = nil
		svc := m.servicesPanel.SelectedService()
		if svc == nil || svc.Name != msg.ServiceName {
			m.reportFailure("List issues", fmt.Errorf("selected %w", task.ErrServiceNotFound))
			return m, nil
		}
		m.opRunning = true
		m.operationGeneration++
		m.outputPanel.AppendLine("Loading issues for " + msg.ServiceName + "...")
		return m, tea.Batch(
			forgeOpCmd(m.mgr, "list_issues", msg.TaskID, msg.ServiceName, forge.ListIssuesParams{WorktreePath: svc.WorktreePath, State: "open"}, m.operationGeneration),
			m.spinner.Tick,
		)

	case TasksLoadedMsg:
		m.tasks = append([]domain.Task(nil), msg.Tasks...)
		m.tasksPanel.SetTasks(msg.Tasks)
		if m.selectTaskOnLoad != "" {
			m.tasksPanel.SelectTask(m.selectTaskOnLoad)
			m.selectTaskOnLoad = ""
		}
		if m.refreshing {
			m.outputPanel.AppendLine("Tasks refreshed.")
		}
		selected := m.tasksPanel.SelectedTask()
		if selected == nil {
			m.setServicesWorkflow("", nil)
			m.servicesPanel.SetServices("", nil)
			m.recalculateDimensions()
			return m, nil
		}
		selectionCmd := m.loadTaskSelectionCmd(selected.ID)
		m.recalculateDimensions()
		return m, selectionCmd

	case ServicesLoadedMsg:
		selected := m.tasksPanel.SelectedTask()
		if m.attributed.stale || selected == nil || selected.ID != msg.TaskID {
			return m, nil
		}
		m.noteSuccess(nil)
		m.servicesPanel.SetServices(msg.TaskID, msg.Services)
		m.recalculateDimensions()
		return m, nil

	case ReleasesLoadedMsg:
		if msg.Err != nil {
			m.reportFailure("Load releases", msg.Err)
			return m, nil
		}
		m.releasesPanel.SetReleases(msg.Releases)
		if m.selectReleaseOnLoad != "" {
			m.releasesPanel.SelectRelease(m.selectReleaseOnLoad)
			m.selectReleaseOnLoad = ""
		}
		m.invalidateReleaseCleanupDrift()
		m.invalidateReleaseTaskMergeDrift()
		var cancelCmd tea.Cmd
		m, cancelCmd = m.cancelCleanupQueueIfReleaseGone(msg.Releases)
		m.setSelectedReleaseWorkflow()
		m.recalculateDimensions()
		if m.refreshing {
			m.outputPanel.AppendLine("Releases refreshed.")
		}
		return m, cancelCmd

	case ReleaseCleanupPlanReadyMsg:
		request := m.releaseCleanupRequest
		if request == nil || request.generation != msg.Generation {
			return m, nil
		}
		m.opRunning = false
		m.releaseCleanupRequest = nil
		if msg.Err != nil {
			m.reportFailure("Plan release cleanup", msg.Err)
			if m.cleanupQueueActive() {
				return m.stopCleanupQueue("")
			}
			return m, nil
		}
		preview := msg.Plan.Preview()
		if preview.ReleaseID == "" || preview.ReleaseID != request.releaseID || preview.Selection != request.selection || !m.releaseCleanupRequestCurrent(*request) {
			if m.cleanupQueueActive() {
				return m.stopCleanupQueue("Cleanup queue stopped: release cleanup plan mismatch.")
			}
			return m, nil
		}
		if !request.confirm {
			m.modal = modal.NewReleaseCleanupChecklistModal(preview)
			m.modal.SetTerminalSize(m.width, m.height)
			return m, nil
		}
		if len(preview.Blockers) > 0 {
			m.pendingReleaseCleanupPlan = nil
			m.pendingReleaseCleanupPreview = task.ReleaseCleanupPreview{}
			m.modal = modal.NewReleaseCleanupChecklistModal(preview)
			m.modal.SetTerminalSize(m.width, m.height)
			m.outputPanel.AppendLine("Release cleanup blocked for " + preview.ReleaseID + ".")
			return m, nil
		}
		plan := msg.Plan
		m.pendingReleaseCleanupPlan = &plan
		m.pendingReleaseCleanupPreview = preview
		m.modal = modal.NewReleaseCleanupConfirmModal(preview, msg.Generation)
		m.modal.SetTerminalSize(m.width, m.height)
		return m, nil

	case TaskWorkflowLoadedMsg:
		selected := m.tasksPanel.SelectedTask()
		if msg.Generation != m.taskWorkflowGeneration || selected == nil || selected.ID != msg.TaskID {
			return m, nil
		}
		m.taskWorkflowPending = false
		m.taskFlow = msg.Flow
		if msg.FlowErr != nil {
			m.logger.Warn("task flow unavailable; E and W use the configured workflow",
				slog.String("task_id", msg.TaskID), slog.String("err", msg.FlowErr.Error()))
		}
		if msg.Err != nil {
			m.setServicesWorkflow(msg.TaskID, &domain.WorkflowSummary{
				Blocker:    "Could not load task workflow; see OUTPUT for details",
				NextAction: "check task configuration and repository access, then press r to retry",
			})
			m.reportFailure(loadTaskWorkflowOp, msg.Err, slog.String("task_id", msg.TaskID))
			m.recalculateDimensions()
			return m, nil
		}
		m.noteSuccess(nil)
		m.setServicesWorkflow(msg.TaskID, &msg.Workflow)
		m.recalculateDimensions()
		return m, nil

	case TaskMergeInspectionMsg:
		request := m.mergeInspection
		if request == nil || request.generation != msg.Generation || request.taskID != msg.TaskID || !m.mergeInspectionCurrent(*request) {
			return m, nil
		}
		m.mergeInspection = nil
		m.opRunning = false
		if msg.Err != nil {
			m.reportFailure("Inspect task MRs", msg.Err)
			return m, nil
		}
		m.noteSuccess(nil)
		inspected := msg.Inspection.Services
		if request.serviceName != "" {
			inspected = nil
			for _, service := range msg.Inspection.Services {
				if service.ServiceName == request.serviceName {
					inspected = append(inspected, service)
				}
			}
			if len(inspected) == 0 {
				m.reportFailure("Inspect service MR", task.ErrServiceNotFound)
				return m, nil
			}
		}
		services := make([]modal.MergeServiceStatus, len(inspected))
		for i, service := range inspected {
			services[i] = modal.MergeServiceStatus{
				Number:       service.MR.Number,
				TargetBranch: service.MR.TargetBranch,
				HeadSHA:      service.MR.HeadSHA,
				ServiceName:  service.ServiceName,
				Status:       service.Status,
				Blockers:     service.Blockers,
			}
		}
		pending := modal.ConfirmMergeMsg{TaskID: msg.TaskID, ServiceName: request.serviceName}
		m.pendingMerge = &pending
		m.modal = modal.NewMergeConfirmDialog(pending.TaskID, "", pending.ServiceName, services)
		m.modal.SetTerminalSize(m.width, m.height)
		return m, nil

	case ReleaseMergeInspectionMsg:
		request := m.mergeInspection
		if request == nil || request.generation != msg.Generation || request.releaseID != msg.ReleaseID || !m.mergeInspectionCurrent(*request) {
			return m, nil
		}
		m.mergeInspection = nil
		m.opRunning = false
		if msg.Err != nil {
			m.reportFailure("Inspect release MRs", msg.Err)
			return m, nil
		}
		services := make([]modal.MergeServiceStatus, len(msg.Inspection.Services))
		for i, service := range msg.Inspection.Services {
			services[i] = modal.MergeServiceStatus{
				ServiceName: service.ServiceName,
				Status:      service.Status,
				Blockers:    service.Blockers,
			}
		}
		pending := modal.ConfirmMergeMsg{ReleaseID: msg.ReleaseID}
		m.pendingMerge = &pending
		m.modal = modal.NewMergeConfirmDialog("", pending.ReleaseID, "", services)
		m.modal.SetTerminalSize(m.width, m.height)
		return m, nil

	case TaskMergeDoneMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		m.reportTaskMerge(msg)
		return m, loadTasksCmd(m.mgr, m.operationGeneration)

	case ReleaseMergeDoneMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		m.reportReleaseMerge(msg)
		return m, loadReleasesCmd(m.mgr)

	case ReleaseActionDoneMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		requested, cancelled := m.finishOperationCancellation(msg.Err)
		switch {
		case cancelled:
			line := "Release operation cancelled"
			if release := msg.Release; release.ID != "" {
				line += ": " + release.ID + ", status " + string(release.Status)
				if release.State != "" && release.State != string(release.Status) {
					line += ", state " + release.State
				}
				if release.Status == domain.ReleaseStatusFailed && release.Error != nil && release.Error.Recoverable {
					line += "; press ctrl+r to retry"
				}
			} else {
				line += ": " + msg.Err.Error() + "; refresh to check the saved state"
			}
			m.outputPanel.AppendLine(line + ".")
		case requested && msg.Err != nil:
			m.outputPanel.AppendLine("Release operation after cancellation request: " + msg.Err.Error())
			m.reportNext(msg.Err)
		case msg.Err != nil:
			m.reportFailure(strings.ToUpper(msg.Action[:1])+msg.Action[1:]+" release", msg.Err)
		case msg.Release.Status == domain.ReleaseStatusRejected:
			m.outputPanel.AppendLine("Release " + msg.Release.ID + " rejected (state " + msg.Release.State + ").")
		default:
			m.outputPanel.AppendLine(strings.ToUpper(msg.Action[:1]) + msg.Action[1:] + " release done: " + msg.Release.ID)
		}
		return m, loadReleasesCmd(m.mgr)

	case ReleaseCleanupDoneMsg:
		if msg.Generation == 0 || msg.Generation != m.releaseCleanupExecuting {
			return m, nil
		}
		if msg.Result.ReleaseID != m.releaseCleanupExecutingID {
			return m, nil
		}
		if current := m.cleanupQueueCurrent; current != nil && (current.kind != modal.CleanupKindRelease || current.id != m.releaseCleanupExecutingID) {
			return m, nil
		}
		m.releaseCleanupExecuting = 0
		m.releaseCleanupExecutingID = ""
		m.opRunning = false
		if _, ok := m.modal.(*modal.CleanupProgressModal); ok {
			m.modal = nil
		}
		if msg.Err != nil {
			if !m.releaseCleanupSelection.Force && !releaseCleanupHasRemoteSelection(m.releaseCleanupSelection) {
				m.reportFailureNext("Release cleanup", msg.Err, forceCleanupNext)
				m.failedReleaseCleanupID = msg.Result.ReleaseID
				m.modal = modal.NewCleanupForceConfirmModal(msg.Result.ReleaseID, true, msg.Generation)
				m.modal.SetTerminalSize(m.width, m.height)
				return m, nil
			}
			m.reportFailure("Release cleanup", msg.Err)
		} else {
			m.failedReleaseCleanupID = ""
			releaseID := msg.Result.ReleaseID
			if releaseID == "" {
				releaseID = "(unknown)"
			}
			m.outputPanel.AppendLine("Release cleanup done: " + releaseID)
		}
		m.refreshing = true
		if m.cleanupQueueActive() {
			if msg.Err != nil {
				return m.stopCleanupQueue("Cleanup queue stopped: release cleanup failed.")
			}
			return m.advanceCleanupQueue()
		}
		return m, tea.Batch(loadTasksCmd(m.mgr, m.operationGeneration), loadReleasesCmd(m.mgr), loadReposCmd(m.mgr, true))

	case TaskCleanupPlanReadyMsg:
		request := m.taskCleanupRequest
		if request == nil || request.generation != msg.Generation || msg.OperationGeneration == 0 || request.operationGeneration != msg.OperationGeneration || msg.OperationGeneration != m.operationGeneration || request.taskID != msg.TaskID {
			return m, nil
		}
		m.taskCleanupRequest = nil
		m.opRunning = false
		if msg.Err != nil {
			m.reportFailure("Plan task cleanup for "+msg.TaskID, msg.Err)
			if m.cleanupQueueActive() {
				return m.stopCleanupQueue("")
			}
			return m, nil
		}
		m.noteSuccess(nil)
		preview := msg.Plan.Preview()
		if preview.TaskID == "" || preview.TaskID != msg.TaskID {
			if m.cleanupQueueActive() {
				return m.stopCleanupQueue("Cleanup queue stopped: task cleanup plan mismatch.")
			}
			return m, nil
		}
		if len(preview.Blockers) > 0 {
			m.outputPanel.AppendLine("Task cleanup skipped for " + msg.TaskID + ": " + strings.Join(preview.Blockers, "; "))
			if m.cleanupQueueActive() {
				return m.stopCleanupQueue("")
			}
			return m, nil
		}
		current := m.cleanupQueueCurrent
		if current == nil || current.kind != modal.CleanupKindTask || current.id != msg.TaskID {
			m.outputPanel.AppendLine("Ignoring cleanup plan for " + msg.TaskID + ": no matching cleanup request.")
			return m, nil
		}
		m.pendingTaskCleanupPlan = &msg.Plan
		m.pendingTaskCleanupPreview = preview
		if request.remoteConfirmation {
			confirmModal := modal.NewTaskCleanupRemoteConfirmModal(preview, msg.Generation, msg.Plan.Fingerprint(), request.force)
			confirmModal.SetTerminalSize(m.width, m.height)
			m.modal = confirmModal
			return m, nil
		}
		confirmModal := modal.NewTaskCleanupConfirmModal(preview, msg.Generation, msg.Plan.Fingerprint())
		confirmModal.SetTerminalSize(m.width, m.height)
		m.modal = confirmModal
		return m, nil

	case TaskCleanupDoneMsg:
		if msg.Generation == 0 || msg.Generation != m.taskCleanupExecuting || msg.OperationGeneration != m.operationGeneration || msg.TaskID != m.taskCleanupExecutingID || msg.Result.TaskID != m.taskCleanupExecutingID {
			return m, nil
		}
		if current := m.cleanupQueueCurrent; current != nil && (current.kind != modal.CleanupKindTask || current.id != msg.TaskID) {
			return m, nil
		}
		m.taskCleanupExecuting = 0
		m.taskCleanupExecutingID = ""
		m.opRunning = false
		if _, ok := m.modal.(*modal.CleanupProgressModal); ok {
			m.modal = nil
		}
		if msg.Err != nil {
			if !m.taskCleanupForced && !m.taskCleanupRemoteSelected && m.failedTaskCleanupPlan != nil {
				m.reportFailureNext("Task cleanup for "+msg.TaskID, msg.Err, forceCleanupNext)
				m.modal = modal.NewCleanupForceConfirmModal(msg.TaskID, false, msg.Generation)
				m.modal.SetTerminalSize(m.width, m.height)
				return m, nil
			}
			m.reportFailure("Task cleanup for "+msg.TaskID, msg.Err)
		} else {
			m.noteSuccess(nil)
			m.failedTaskCleanupPlan = nil
			m.taskCleanupForced = false
			m.taskCleanupRemoteSelected = false
			m.outputPanel.AppendLine("Task cleanup done: " + msg.TaskID)
			for _, line := range msg.Result.Deferred {
				m.outputPanel.AppendLine(line)
			}
		}
		if len(msg.Result.Remote) > 0 {
			m.outputPanel.AppendLine("Remote branches for " + msg.TaskID + " retained; review manually.")
		}
		m.refreshing = true
		if m.cleanupQueueActive() {
			if msg.Err != nil {
				return m.stopCleanupQueue("")
			}
			return m.advanceCleanupQueue()
		}
		return m, tea.Batch(loadTasksCmd(m.mgr, m.operationGeneration), loadReleasesCmd(m.mgr), loadReposCmd(m.mgr, true))

	case CloneSourceServicesLoadedMsg:
		if msg.Err != nil {
			m.reportFailure("Load source task "+msg.SourceTaskID, msg.Err)
			return m, nil
		}
		if len(msg.Services) == 0 {
			m.outputPanel.AppendLine("Error: source task " + msg.SourceTaskID + " has no services to clone.")
			return m, nil
		}
		m.noteSuccess(nil)
		m.modal = modal.NewCloneInitDialogWithFlow(msg.SourceTaskID, m.defaultBranchPrefix(), m.flow, msg.Services, m.width, m.height)
		return m, nil

	case ReposLoadedMsg:
		if msg.Err != nil {
			m.reportFailure("Discover repositories", msg.Err)
			m.refreshing = false
			m.initDialogPending = false
			m.addDialogPending = nil
			return m, nil
		}
		m.repos = msg.Repos
		m.tasksPanel.SetDiscovery(m.cfg.RootDir, len(m.repos))
		if m.refreshing {
			m.outputPanel.AppendLine("Repository cache refreshed.")
			m.refreshing = false
		}
		if m.initDialogPending {
			m.initDialogPending = false
			dialog := modal.NewInitDialogWithFlow(m.defaultBranchPrefix(), m.flow, msg.Repos, m.width, m.height)
			dialog.SetIssueConfig(m.cfg)
			m.modal = dialog
		}
		if m.addDialogPending != nil {
			pending := *m.addDialogPending
			m.addDialogPending = nil
			m.modal = modal.NewAddDialogWithFlow(pending.TaskID, m.flow, msg.Repos, pending.ExistingServices, m.width, m.height)
		}
		return m, nil

	case OutputLineMsg:
		m.outputPanel.AppendLine(msg.Line)
		if progress, ok := m.modal.(*modal.CleanupProgressModal); ok {
			progress.SetStatus(msg.Line)
		}
		if m.opProgress != nil {
			m.opProgress.ApplyLine(msg.Line)
			m.servicesPanel.SetOperationProgress(m.opProgress)
		}
		return m, msg.Next

	case ValidationResultMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		_, cancelled := m.finishOperationCancellation(msg.Err)
		if msg.Err != nil {
			m.pendingSyncTask = nil
			if cancelled {
				m.outputPanel.AppendLine("Validation cancelled for task " + msg.TaskID + ".")
				return m, nil
			}
			return m.update(CommandDoneMsg{Generation: msg.Generation, Err: msg.Err, Op: "Validate task " + msg.TaskID, TaskID: msg.TaskID})
		}
		if msg.Validation.Blocking {
			m.pendingSyncTask = nil
			m.modal = modal.NewValidationErrorModal(msg.Validation, m.width, m.height)
			return m, nil
		}
		m.noteSuccess(nil)
		if m.pendingSyncTask != nil {
			pending := *m.pendingSyncTask
			m.pendingSyncTask = nil
			m.opRunning = true
			m.operationGeneration++
			m.beginOpProgress(pending.TaskID, "SYNC")
			m.outputPanel.AppendLine("Syncing task " + pending.TaskID + " with " + pending.Strategy.String() + " strategy...")
			return m, tea.Batch(syncTaskCmd(m.mgr, pending.TaskID, pending.Strategy, m.operationGeneration), m.spinner.Tick)
		}
		m.outputPanel.AppendLine("All services clean.")
		return m, nil

	case ClosePlanReadyMsg:
		return m.finishClosePreview(msg), nil

	case CloseTaskFinishedMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		if m.opProgress != nil {
			for _, step := range msg.Result.Steps {
				svc, _, ok := strings.Cut(step.Name, ":")
				if !ok {
					continue
				}
				switch step.Status {
				case task.StepStatusOK:
					m.opProgress.SetService(svc, panels.ProgressDone)
				case task.StepStatusFailed:
					m.opProgress.SetService(svc, panels.ProgressFailed)
				case task.StepStatusSkipped:
					m.opProgress.SetService(svc, panels.ProgressSkipped)
				}
			}
		}
		m.finishOpProgress(msg.Err)
		closeTask := m.resolveCloseTask(msg.Result.TaskID)
		m.modal = modal.NewCloseTaskSummaryModal(closeTask, msg.Result, m.width, m.height)
		// A close that continued past errors returns no error, only failed steps; waiting is neither outcome.
		switch stepErr := closeStepFailure(msg.Result); {
		case msg.Err != nil:
			m.reportFailure("Close task", msg.Err)
		case stepErr != nil:
			m.reportFailure("Close task", stepErr)
		case msg.Result.Success && !msg.DryRun:
			m.noteSuccess(nil)
		}
		m.pendingCloseTask = nil
		return m, tea.Batch(loadTasksCmd(m.mgr, m.operationGeneration), m.maybeLoadServicesCmd())

	case CleanupScanReadyMsg:
		if msg.Generation != m.cleanupScanGeneration || !m.cleanupScanning {
			return m, nil
		}
		m.cleanupScanning = false
		m.opRunning = false
		if msg.Err != nil {
			m.reportFailure("Cleanup scan", msg.Err)
			return m, nil
		}
		m.cleanupScanCandidates = append([]modal.CleanupCandidate(nil), msg.Candidates...)
		m.cleanupScanModalGen++
		m.modal = modal.NewCleanupCandidatesModal(msg.Candidates, m.cleanupScanModalGen)
		m.modal.SetTerminalSize(m.width, m.height)
		m.outputPanel.AppendLine(fmt.Sprintf("Cleanup scan ready: %d candidates.", len(msg.Candidates)))
		return m, nil

	case TagListMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		if _, cancelled := m.finishOperationCancellation(msg.Err); cancelled {
			m.outputPanel.AppendLine("Tag inspection cancelled for task " + msg.TaskID + ".")
			return m, nil
		}
		if msg.Err != nil {
			m.reportFailure("List tags", msg.Err)
			return m, nil
		}
		m.noteSuccess(nil)
		m.modal = modal.NewTagBrowserModal(msg.Tags, m.width, m.height)
		return m, nil

	case ForgeResultMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		if msg.Op == "create_missing_mrs" {
			op := "Create missing MR/PRs for " + msg.TaskID
			if msg.Err != nil {
				m.reportFailure(op, msg.Err)
				return m, nil
			}
			result, ok := msg.Data.(task.TaskMRCreateResult)
			if !ok {
				m.reportFailure(op, errors.New("invalid result"))
				return m, nil
			}
			var created, existing, failed int
			var serviceErrs []serviceFailure
			var confirmItems []modal.MRCreateConfirmItem
			for _, service := range result.Services {
				line := service.ServiceName + ": " + service.Status
				switch service.Status {
				case "created":
					created++
				case "existing":
					existing++
				case "failed":
					failed++
				case "confirm":
					confirmItems = append(confirmItems, modal.MRCreateConfirmItem{ServiceName: service.ServiceName, Reason: service.Reason})
				}
				if service.Err != nil {
					serviceErrs = append(serviceErrs, serviceFailure{name: service.ServiceName, err: service.Err})
					line += ": " + failureCause(service.Err)
				} else if service.Reason != "" {
					line += ": " + service.Reason
				} else if service.MR.URL != "" {
					line += " " + service.MR.URL
				}
				m.outputPanel.AppendLine(line)
			}
			m.outputPanel.AppendLine(fmt.Sprintf("Create missing MR/PRs done: created=%d, existing=%d, failed=%d", created, existing, failed))
			if len(confirmItems) > 0 {
				m.modal = modal.NewMRCreateConfirmDialog(result.TaskID, result.Title, confirmItems, msg.Description)
				m.modal.SetTerminalSize(m.width, m.height)
			}
			m.reportServiceNext(serviceErrs, "")
			if len(serviceErrs) == 0 && len(confirmItems) == 0 {
				m.noteSuccess(nil)
			}
			return m, nil
		}
		forgeOp := "Forge " + msg.Op + " for " + msg.ServiceName
		if msg.Err != nil {
			m.reportFailure(forgeOp, msg.Err)
			return m, nil
		}
		m.noteSuccess(nil)
		if msg.Op == "list_issues" {
			if issues, ok := msg.Data.([]forge.IssueInfo); ok {
				m.modal = modal.NewIssueList(msg.ServiceName, issues, m.width, m.height)
			} else {
				m.outputPanel.AppendLine("List issues failed: invalid result")
			}
			return m, nil
		}
		if msg.Op == "pipeline_status" && msg.Provider == forge.ForgeProviderGitLab {
			statuses, ok := msg.Data.([]forge.PipelineStatus)
			if !ok {
				m.reportFailure(forgeOp, errors.New("invalid result"))
				return m, nil
			}
			var pipeline forge.PipelineStatus
			if len(statuses) > 0 {
				pipeline = statuses[0]
			}
			m.pipelineView = NewPipelineView(msg.ServiceName, pipeline, m.width, m.height)
			return m, nil
		}
		m.outputPanel.AppendLine(fmt.Sprintf("Forge %s done for %s: %+v", msg.Op, msg.ServiceName, msg.Data))
		return m, nil

	case CreateReleaseDoneMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		if msg.Err != nil {
			m.reportFailure("Create release", msg.Err)
		} else {
			releaseID := strings.TrimSpace(msg.Release.ID)
			if releaseID == "" {
				releaseID = "(unknown)"
			}
			m.selectReleaseOnLoad = msg.Release.ID
			m.outputPanel.AppendLine("Release prepared: " + releaseID + " — run Finish Release after regression testing.")
		}
		return m, loadReleasesCmd(m.mgr)

	case LazygitDoneMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		if op := "Open lazygit for " + msg.ServiceName; msg.Err != nil {
			m.reportFailure(op, msg.Err)
		} else {
			m.noteSuccess(nil)
			m.outputPanel.AppendLine(op + " done.")
		}

		return m, tea.Batch(loadTasksCmd(m.mgr, m.operationGeneration), loadServicesCmd(m.mgr, msg.TaskID, m.taskWorkflowGeneration, m.operationGeneration))

	case CommandDoneMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		m.finishOpProgress(msg.Err)
		if msg.Err != nil {

			var conflictErr *task.ErrRemoteBranchConflict
			if errors.As(msg.Err, &conflictErr) {

				m.outputPanel.AppendLine(msg.Op + ": remote branch conflict for " + conflictErr.ServiceName)
				return m, func() tea.Msg {
					return modal.RemoteBranchConflictMsg{
						TaskID:      conflictErr.TaskID,
						ServiceName: conflictErr.ServiceName,
						BranchName:  conflictErr.BranchName,
						RepoPath:    conflictErr.RepoPath,
					}
				}
			}

			m.reportFailure(msg.Op, msg.Err)

			m.pendingInitParams = nil
			m.pendingAddParams = nil
		} else {
			m.noteSuccess(nil)
			m.outputPanel.AppendLine(msg.Op + " done.")
			if m.pendingInitParams != nil {
				m.selectTaskOnLoad = m.pendingInitParams.TaskID
			}

			m.pendingInitParams = nil
			m.pendingAddParams = nil
		}

		return m, tea.Batch(loadTasksCmd(m.mgr, m.operationGeneration), m.maybeLoadServicesCmd())

	case LoadFailedMsg:
		m.reportFailure(msg.Op, msg.Err)
		return m, nil

	case ConvertHotfixDoneMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		m.conversionRunning = false
		op := "Convert hotfix " + msg.SourceTaskID + " to feature task " + msg.TargetTaskID
		if msg.Err != nil {
			m.reportFailure(op, msg.Err)
		} else {
			m.noteSuccess(nil)
			m.selectTaskOnLoad = msg.TargetTaskID
			m.outputPanel.AppendLine(op + " done.")
		}
		return m, tea.Batch(loadTasksCmd(m.mgr, m.operationGeneration), m.maybeLoadServicesCmd())

	case PartialInitDoneMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		m.outputPanel.AppendLine(msg.Op + " partially done.")
		for _, line := range partialFailureLines(msg.Result) {
			m.outputPanel.AppendLine(line)
		}
		var conflictErr *task.ErrRemoteBranchConflict
		if errors.As(msg.Err, &conflictErr) {
			m.outputPanel.AppendLine(msg.Op + ": remote branch conflict for " + conflictErr.ServiceName)
			return m, func() tea.Msg {
				return modal.RemoteBranchConflictMsg{
					TaskID:      conflictErr.TaskID,
					ServiceName: conflictErr.ServiceName,
					BranchName:  conflictErr.BranchName,
					RepoPath:    conflictErr.RepoPath,
				}
			}
		}
		m.reportServiceNext(partialServiceFailures(msg.Result, msg.Err), "")
		if m.pendingInitParams != nil {
			m.selectTaskOnLoad = m.pendingInitParams.TaskID
		}
		m.pendingInitParams = nil
		m.pendingAddParams = nil
		return m, tea.Batch(loadTasksCmd(m.mgr, m.operationGeneration), m.maybeLoadServicesCmd())

	case PartialAddDoneMsg:
		if msg.Generation != m.operationGeneration {
			return m, nil
		}
		m.opRunning = false
		m.outputPanel.AppendLine(msg.Op + " partially done.")
		for _, line := range partialFailureLines(msg.Result) {
			m.outputPanel.AppendLine(line)
		}
		var conflictErr *task.ErrRemoteBranchConflict
		if errors.As(msg.Err, &conflictErr) {
			m.outputPanel.AppendLine(msg.Op + ": remote branch conflict for " + conflictErr.ServiceName)
			return m, func() tea.Msg {
				return modal.RemoteBranchConflictMsg{
					TaskID:      conflictErr.TaskID,
					ServiceName: conflictErr.ServiceName,
					BranchName:  conflictErr.BranchName,
					RepoPath:    conflictErr.RepoPath,
				}
			}
		}
		m.reportServiceNext(partialServiceFailures(msg.Result, msg.Err), "")
		m.pendingInitParams = nil
		m.pendingAddParams = nil
		return m, tea.Batch(loadTasksCmd(m.mgr, m.operationGeneration), m.maybeLoadServicesCmd())

	case spinner.TickMsg:
		if m.opRunning {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			if progress, ok := m.modal.(*modal.CleanupProgressModal); ok {
				progress.SetSpinner(m.spinner.View())
			}
			return m, cmd
		}
		return m, nil

	case tea.PasteMsg, list.FilterMatchesMsg:
		if paste, ok := msg.(tea.PasteMsg); ok {
			if m.metadataRequest != nil {
				return m, nil
			}
			if m.shellInput != nil {
				m.shellInput.insert(paste.Content)
				return m, nil
			}
			if m.modal == nil && (m.pipelineView != nil || m.logOverlay != nil) {
				return m, nil
			}
		}
		if m.modal != nil {
			newModal, cmd := m.modal.Update(msg)
			m.modal = newModal
			if _, ok := msg.(tea.PasteMsg); ok {
				m.invalidateWorkflowApplyReview()
			}
			return m, cmd
		}
		switch m.focus {
		case FocusTasks:
			newPanel, cmd := m.tasksPanel.Update(msg)
			m.tasksPanel = newPanel
			m.recalculateDimensions()
			return m, cmd
		case FocusServices:
			newPanel, cmd := m.servicesPanel.Update(msg)
			m.servicesPanel = newPanel
			m.recalculateDimensions()
			return m, cmd
		case FocusReleases:
			newPanel, cmd := m.releasesPanel.Update(msg)
			m.releasesPanel = newPanel
			m.recalculateDimensions()
			return m, cmd
		}
		return m, nil

	case tea.MouseWheelMsg:
		// Allow mouse wheel scrolling on the output panel regardless of focus.
		switch msg.Button {
		case tea.MouseWheelUp:
			m.outputPanel.ScrollUp(3)
			return m, nil
		case tea.MouseWheelDown:
			m.outputPanel.ScrollDown(3)
			return m, nil
		}
	}

	return m, nil
}

func (m Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m Model) render() string {
	if !m.ready {
		return "Loading..."
	}
	if m.pipelineView != nil {
		return m.pipelineView.View()
	}

	header := renderHeader(m)
	footer := renderFooter(m)
	workflowView := panels.RenderWorkflowPanel(m.workflowPanelInput())
	workflowHeight := 0
	if workflowView != "" {
		workflowHeight = lipgloss.Height(workflowView)
	}

	tasksView := m.tasksPanel.View()
	var rightView string
	if m.rightPane == FocusReleases {
		rightView = m.releasesPanel.View()
	} else {
		rightView = m.servicesPanel.View()
	}
	layout := calculateLayout(m.width, m.height, m.preferredOutputHeight(), workflowHeight)
	var mainRow string
	if layout.tier == layoutNarrow {
		var blocks []string
		if tasksView != "" {
			blocks = append(blocks, tasksView)
		}
		if rightView != "" {
			if len(blocks) > 0 {
				blocks = append(blocks, "")
			}
			blocks = append(blocks, rightView)
		}
		mainRow = lipgloss.JoinVertical(lipgloss.Left, blocks...)
		if layout.mainHeight > 0 {
			mainRow = lipgloss.NewStyle().Height(layout.mainHeight).Render(mainRow)
		}
	} else {
		gutter := lipgloss.NewStyle().
			Width(layout.gutter).
			Height(layout.mainHeight).
			Render("")
		mainRow = lipgloss.JoinHorizontal(lipgloss.Top, tasksView, gutter, rightView)
	}
	outputView := m.outputPanel.View()
	sections := []string{header}
	if workflowView != "" {
		sections = append(sections, workflowView)
	}
	// Zero-allocation blocks render nothing and are skipped; the fixed gutter
	// lines keep the composition at the exact budgeted height.
	if layout.tier != layoutNarrow {
		sections = append(sections, "")
	}
	if mainRow != "" {
		sections = append(sections, mainRow)
	}
	sections = append(sections, "")
	if outputView != "" {
		sections = append(sections, outputView)
	}
	if layout.tier != layoutNarrow {
		sections = append(sections, "")
	}
	sections = append(sections, footer)
	fullView := lipgloss.JoinVertical(lipgloss.Left, sections...)
	if m.height > 0 {
		// Below the panels' feasible minimum height the composition exceeds the
		// terminal; crop trailing lines instead of overflowing the redraw region.
		fullView = lipgloss.NewStyle().MaxHeight(m.height).Render(fullView)
	}

	if m.logOverlay != nil {
		return m.logOverlay.View()
	}

	if m.modal != nil {
		// Modals that size their own frame (wide diagrams, multi-column dialogs).
		if framed, ok := m.modal.(interface{ OverlayView() string }); ok {
			return framed.OverlayView()
		}
		return modal.OverlayView(m.modal.View(), m.width, m.height)
	}

	return fullView
}

func (m *Model) recalculateDimensions() {
	layout := calculateLayout(m.width, m.height, m.preferredOutputHeight(), m.workflowStripHeight())
	if layout.tier == layoutNarrow {
		available := max(0, layout.mainHeight-1)
		tasksHeight := min(7, available)
		rightHeight := min(9, max(0, available-tasksHeight))
		extra := max(0, available-tasksHeight-rightHeight)
		if m.focus == FocusServices || m.focus == FocusReleases {
			rightHeight += extra
		} else {
			tasksHeight += extra
		}
		m.tasksPanel.SetSize(layout.tasksWidth, tasksHeight)
		m.servicesPanel.SetSize(layout.rightWidth, rightHeight)
		m.releasesPanel.SetSize(layout.rightWidth, rightHeight)
	} else {
		m.tasksPanel.SetSize(layout.tasksWidth, layout.mainHeight)
		m.servicesPanel.SetSize(layout.rightWidth, layout.mainHeight)
		m.releasesPanel.SetSize(layout.rightWidth, layout.mainHeight)
	}
	m.outputPanel.SetSize(m.width, layout.outputHeight)
}

func (m Model) preferredOutputHeight() int {
	configured := max(3, m.cfg.OutputPanelLines+2)
	proportional := max(3, m.height*22/100)
	return min(configured, proportional)
}

// workflowPanelInput snapshots everything the stateless workflow strip needs
// for the current selection. The strip itself stores no model state.
func (m Model) workflowPanelInput() panels.WorkflowPanelInput {
	in := panels.WorkflowPanelInput{Width: m.width, ShortTerminal: m.height < 12}
	if m.rightPane == FocusReleases {
		release := m.releasesPanel.SelectedRelease()
		if release == nil {
			return in
		}
		in.Kind = panels.WorkflowPanelRelease
		in.Identity = release.ID
		in.Version = release.Version
		in.Workflow = m.releaseWorkflow
	} else {
		selected := m.tasksPanel.SelectedTask()
		if selected == nil {
			return in
		}
		in.Kind = panels.WorkflowPanelTask
		in.Identity = selected.ID
		in.Workflow = m.taskWorkflow
		in.Loading = m.taskWorkflowPending
		if service := m.servicesPanel.SelectedService(); service != nil {
			in.Service = service.Name
		}
	}
	return in
}

func (m Model) workflowStripHeight() int {
	strip := panels.RenderWorkflowPanel(m.workflowPanelInput())
	if strip == "" {
		return 0
	}
	return lipgloss.Height(strip)
}

func (m Model) cycleFocusForward() Model {
	switch m.focus {
	case FocusTasks:
		m.setFocus(m.rightPane)
	case FocusServices, FocusReleases:
		m.setFocus(FocusOutput)
	default:
		m.setFocus(FocusTasks)
	}
	return m
}

func (m *Model) setFocus(focus FocusPanel) {
	if focus != m.focus {
		m.invalidateReleaseCleanupRequest()
		if focus != FocusReleases {
			m.invalidateReleaseCleanupApproval()
		}
		m.invalidateMergeInspection()
		m.invalidateReleaseTaskMergePlanning()
	}
	if focus == FocusServices || focus == FocusReleases {
		m.rightPane = focus
	}
	m.focus = focus
	m.tasksPanel.SetFocused(focus == FocusTasks)
	m.servicesPanel.SetFocused(focus == FocusServices)
	m.outputPanel.SetFocused(focus == FocusOutput)
	m.releasesPanel.SetFocused(focus == FocusReleases)
	if m.ready {
		m.recalculateDimensions()
	}
}

func (m *Model) invalidateReleaseCleanupRequest() {
	if m.releaseCleanupRequest == nil {
		return
	}
	m.releaseCleanupRequest = nil
	m.releaseCleanupGeneration++
	m.opRunning = false
}

func (m Model) maybeLoadServicesCmd() tea.Cmd {
	t := m.tasksPanel.SelectedTask()
	if t == nil {
		return nil
	}
	return loadServicesCmd(m.mgr, t.ID, m.taskWorkflowGeneration, m.operationGeneration)
}

func (m Model) startMergeInspection() (Model, tea.Cmd) {
	if m.opRunning || m.releaseCleanupWorktreeLocked() {
		return m, nil
	}
	switch m.focus {
	case FocusTasks:
		taskItem := m.tasksPanel.SelectedTask()
		if taskItem == nil {
			m.outputPanel.AppendLine("Merge MRs unavailable: no task selected.")
			return m, nil
		}
		if blocked := m.taskWorkflowBlocks(taskItem.ID, gitflow.EventActionMergeReviews); blocked != "" {
			m.outputPanel.AppendLine(blocked)
			return m, nil
		}
		m.opRunning = true
		m.beginMergeInspection(FocusTasks, taskItem.ID, "", "")
		m.outputPanel.AppendLine("Inspecting MRs for task " + taskItem.ID + "...")
		return m, tea.Batch(inspectTaskMergeCmd(m.mgr, taskItem.ID, m.mergeInspectionGeneration), m.spinner.Tick)
	case FocusReleases:
		if m.releaseMutationBlocked() {
			return m, nil
		}
		release := m.releasesPanel.SelectedRelease()
		if release == nil || !releaseCanMerge(m) {
			m.outputPanel.AppendLine("Merge MRs unavailable: the release is not waiting for reviews to merge.")
			return m, nil
		}
		m.opRunning = true
		m.beginMergeInspection(FocusReleases, "", release.ID, "")
		m.outputPanel.AppendLine("Inspecting MRs for release " + release.ID + "...")
		return m, tea.Batch(inspectReleaseMergeCmd(m.mgr, release.ID, m.mergeInspectionGeneration), m.spinner.Tick)
	default:
		return m, nil
	}
}

func (m Model) startReleaseAction() (Model, tea.Cmd) {
	if m.focus != FocusReleases {
		return m, nil
	}
	if m.releaseMutationBlocked() {
		return m, nil
	}
	release := m.releasesPanel.SelectedRelease()
	if release == nil {
		m.outputPanel.AppendLine("Release action unavailable: no release selected.")
		return m, nil
	}
	return m.fireReleaseEvent(*release, "F")
}

// fireReleaseEvent runs the event bound to key in the release's current state.
func (m Model) fireReleaseEvent(release domain.Release, key string) (Model, tea.Cmd) {
	event, found := "", false
	for _, ev := range m.mgr.ReleaseEvents(release) {
		if ev.Key == key && ev.Action == "" {
			event, found = ev.Name, true
			break
		}
	}
	if !found {
		m.outputPanel.AppendLine("Release action unavailable for status " + string(release.Status) + ".")
		return m, nil
	}
	ctx := m.startOperation("release "+release.ID+" workflow", m.releaseCancellationSafe(release, &event))
	if event != "" {
		m.outputPanel.AppendLine("Release " + release.ID + ": " + event + "...")
	} else {
		m.outputPanel.AppendLine("Re-checking release " + release.ID + "...")
	}
	return m, tea.Batch(advanceReleaseCmd(ctx, m.mgr, release.ID, event, m.operationGeneration), m.spinner.Tick)
}

// taskWorkflowBlocks explains why a gated task cannot close or merge in its current state.
func (m Model) taskWorkflowBlocks(taskID, action string) string {
	w := m.taskWorkflow
	if w == nil || !w.Gated || m.tasksPanel.SelectedTask() == nil || m.tasksPanel.SelectedTask().ID != taskID {
		return ""
	}
	for _, ev := range w.Events {
		if ev.Action == action {
			return ""
		}
	}
	return "Task " + taskID + " is in workflow state " + string(w.Current) + "; " + w.NextAction + "."
}

// taskEventKey reports whether key fires a workflow event of the selected task.
func (m Model) taskEventKey(key string) bool {
	if m.focus != FocusTasks || key == "C" || key == "M" {
		return false
	}
	return slices.ContainsFunc(taskEventActions(m), func(ev domain.WorkflowEvent) bool { return ev.Key == key })
}

func (m Model) fireTaskEvent(key string) (Model, tea.Cmd) {
	selected := m.tasksPanel.SelectedTask()
	for _, ev := range taskEventActions(m) {
		if ev.Key != key || selected == nil {
			continue
		}
		ctx := m.startOperation("task "+selected.ID+" workflow", ev.Cancellable)
		label := ev.Name
		if label == "" {
			label = ev.Label
		}
		m.outputPanel.AppendLine("Task " + selected.ID + ": " + label + "...")
		return m, tea.Batch(advanceTaskCmd(ctx, m.mgr, selected.ID, ev.Name, m.operationGeneration), m.spinner.Tick)
	}
	return m, nil
}

// releaseEventKey reports whether key fires a workflow event of the selected release.
func (m Model) releaseEventKey(key string) bool {
	release := m.releasesPanel.SelectedRelease()
	if release == nil || key == "F" || key == "M" {
		return false
	}
	for _, ev := range m.mgr.ReleaseEvents(*release) {
		if ev.Key == key && ev.Action == "" {
			return true
		}
	}
	return false
}

func (m Model) startAddReleaseTasks() (Model, tea.Cmd) {
	rel := m.releasesPanel.SelectedRelease()
	if rel == nil || m.releaseMutationBlocked() {
		return m, nil
	}
	if err := task.CanAddReleaseTasks(*rel); err != nil {
		m.outputPanel.AppendLine("Adding tasks unavailable: " + err.Error())
		return m, nil
	}
	candidates := m.addableReleaseTasks(*rel)
	if len(candidates) == 0 {
		m.outputPanel.AppendLine("No tasks to add: every root task is already in release " + rel.ID)
		return m, nil
	}
	m.releaseTaskAddGeneration++
	m.modal = modal.NewAddReleaseTasksDialog(rel.ID, candidates, m.releaseTaskAddGeneration)
	m.modal.SetTerminalSize(m.width, m.height)
	return m, nil
}

// addableReleaseTasks are the loaded root tasks of the default type that the release does not ship yet.
func (m Model) addableReleaseTasks(rel domain.Release) []domain.Task {
	rootType := string(gitflow.BranchTypeFeature)
	if m.flow != nil && m.flow.DefaultBranchType != "" {
		rootType = string(m.flow.DefaultBranchType)
	}
	var candidates []domain.Task
	for _, t := range m.tasks {
		if t.ParentID == "" && t.Phase == rootType && !slices.Contains(rel.TaskIDs, t.ID) {
			candidates = append(candidates, t)
		}
	}
	return candidates
}

func (m Model) startReleaseRetry() (Model, tea.Cmd) {
	if m.focus != FocusReleases {
		return m, nil
	}
	if m.releaseMutationBlocked() {
		return m, nil
	}
	release := m.releasesPanel.SelectedRelease()
	if release == nil {
		m.outputPanel.AppendLine("Release retry unavailable: release must be failed and recoverable.")
		return m, nil
	}
	if releaseTaskMergeRetryable(release.Status) {
		m.releaseTaskMergeGeneration++
		m.releaseTaskMerge = &releaseTaskMergeRequest{generation: m.releaseTaskMergeGeneration, releaseID: release.ID, planning: true}
		m.opRunning = true
		m.outputPanel.AppendLine("Planning task MR retry for release " + release.ID + "...")
		return m, tea.Batch(planReleaseTaskMergeRetryCmd(m.mgr, release.ID, m.releaseTaskMergeGeneration), m.spinner.Tick)
	}
	if release.Status != domain.ReleaseStatusFailed || release.Error == nil || !release.Error.Recoverable {
		m.outputPanel.AppendLine("Release retry unavailable: release must be failed and recoverable.")
		return m, nil
	}
	ctx := m.startOperation("release "+release.ID+" retry", m.releaseCancellationSafe(*release, nil))
	m.outputPanel.AppendLine("Retrying release " + release.ID + "...")
	return m, tea.Batch(retryReleaseCmd(ctx, m.mgr, release.ID, m.operationGeneration), m.spinner.Tick)
}

func releaseTaskMergeRetryable(status domain.ReleaseStatus) bool {
	switch status {
	case domain.ReleaseStatusTaskMergeBlocked, domain.ReleaseStatusTaskMergePartial, domain.ReleaseStatusIntegratingTasks, domain.ReleaseStatusAwaitingTaskMerge:
		return true
	default:
		return false
	}
}

func (m *Model) invalidateReleaseTaskMergePlanning() {
	if req := m.releaseTaskMerge; req != nil && req.planning {
		m.releaseTaskMerge = nil
		m.releaseTaskMergeGeneration++
		m.opRunning = false
	}
}

func (m *Model) invalidateReleaseTaskMergeDrift() {
	req := m.releaseTaskMerge
	if req == nil || req.releaseID == "" {
		return
	}
	selected := m.releasesPanel.SelectedRelease()
	if selected != nil && selected.ID == req.releaseID && releaseTaskMergeRetryable(selected.Status) {
		return
	}
	if req.planning {
		m.opRunning = false
	}
	m.releaseTaskMerge = nil
	m.releaseTaskMergeGeneration++
	if _, ok := m.modal.(*modal.ReleaseTaskMergeRetryConfirmDialog); ok {
		m.modal = nil
	}
}

func (m Model) startReleaseCleanupPlan(releaseID string, selection task.ReleaseCleanupSelection, confirm bool) (Model, tea.Cmd) {
	if selected := m.releasesPanel.SelectedRelease(); selected != nil {
		m.releaseCleanupStatus = selected.Status
	}
	m.releaseCleanupGeneration++
	m.releaseCleanupRequest = &releaseCleanupRequest{
		generation: m.releaseCleanupGeneration,
		releaseID:  releaseID,
		selection:  selection,
		confirm:    confirm,
	}
	m.pendingReleaseCleanupPlan = nil
	m.pendingReleaseCleanupPreview = task.ReleaseCleanupPreview{}
	m.modal = nil
	m.opRunning = true
	m.outputPanel.AppendLine("Planning cleanup for release " + releaseID + "...")
	return m, tea.Batch(
		planReleaseCleanupCmd(m.mgr, releaseID, selection, m.releaseCleanupGeneration),
		m.spinner.Tick,
	)
}

func (m Model) releaseCleanupRequestCurrent(request releaseCleanupRequest) bool {
	return m.releaseCleanupSelectionCurrent(request.releaseID, request.selection)
}

func (m Model) releaseCleanupSelectionCurrent(releaseID string, selection task.ReleaseCleanupSelection) bool {
	selected := m.releasesPanel.SelectedRelease()
	if selected == nil || selected.ID != releaseID {
		return false
	}
	if selection.DeleteRelease {
		return selected.Status == m.releaseCleanupStatus
	}
	return selected.Status == domain.ReleaseStatusReleased
}

func (m Model) releaseCleanupConfirmationQueueMatches(releaseID string) bool {
	if m.pendingReleaseCleanupPreview.Selection.DeleteRelease {
		return m.cleanupQueueCurrent == nil
	}
	return m.cleanupQueueCurrent != nil && m.cleanupQueueCurrent.kind == modal.CleanupKindRelease && m.cleanupQueueCurrent.id == releaseID
}

func (m Model) releaseCleanupConfirmationMatches(messageID string, messageGeneration uint64, modalID string, modalGeneration uint64) bool {
	return m.pendingReleaseCleanupPlan != nil &&
		m.focus == FocusReleases &&
		!m.opRunning &&
		m.releaseCleanupExecuting == 0 &&
		m.releaseCleanupSelectionCurrent(messageID, m.pendingReleaseCleanupPreview.Selection) &&
		messageGeneration == m.releaseCleanupGeneration &&
		messageGeneration == modalGeneration &&
		messageID == modalID &&
		messageID == m.pendingReleaseCleanupPreview.ReleaseID
}

func (m Model) startReleaseCleanupExecution(generation uint64) (Model, tea.Cmd) {
	if m.pendingReleaseCleanupPlan == nil || m.releaseCleanupExecuting != 0 || m.opRunning {
		return m, nil
	}
	plan := *m.pendingReleaseCleanupPlan
	releaseID := m.pendingReleaseCleanupPreview.ReleaseID
	m.releaseCleanupSelection = m.pendingReleaseCleanupPreview.Selection
	m.pendingReleaseCleanupPlan = nil
	m.pendingReleaseCleanupPreview = task.ReleaseCleanupPreview{}
	m.modal = nil
	m.releaseCleanupExecuting = generation
	m.releaseCleanupExecutingID = releaseID
	m.opRunning = true
	action := "Cleaning release "
	if m.releaseCleanupSelection.DeleteRelease {
		action = "Deleting release "
	}
	m.modal = modal.NewCleanupProgressModal(action+releaseID+"...", m.spinner.View())
	m.modal.SetTerminalSize(m.width, m.height)
	m.outputPanel.AppendLine(action + releaseID + "...")
	return m, tea.Batch(executeReleaseCleanupCmd(m.mgr, plan, releaseID, generation), m.spinner.Tick)
}

func releaseCleanupHasRemoteSelection(selection task.ReleaseCleanupSelection) bool {
	return selection.DeleteRemoteTaskBranches || selection.DeleteRemoteReleaseBranches
}

// startTaskCleanupInspection runs an asynchronous, read-only cleanup
// inspection for taskID. The planner authorizes from its durable on-disk
// proof; the caller decides what happens with an unblocked plan.
func (m Model) startTaskCleanupInspection(taskID string) (Model, tea.Cmd) {
	return m.startTaskCleanupInspectionWithSelection(taskID, false, false, false)
}

func (m Model) startTaskCleanupInspectionWithSelection(taskID string, deleteRemoteBranches, remoteConfirmation, force bool) (Model, tea.Cmd) {
	m.taskCleanupGeneration++
	m.operationGeneration++
	m.taskCleanupRequest = &taskCleanupRequest{generation: m.taskCleanupGeneration, operationGeneration: m.operationGeneration, taskID: taskID, deleteRemoteBranches: deleteRemoteBranches, remoteConfirmation: remoteConfirmation, force: force}
	m.opRunning = true
	m.outputPanel.AppendLine("Inspecting cleanup for task " + taskID + "...")
	return m, tea.Batch(planTaskCleanupCmd(m.mgr, taskID, deleteRemoteBranches, m.taskCleanupGeneration, m.operationGeneration), m.spinner.Tick)
}

func (m Model) openReleaseFolder(executable, releaseID, dir string) (Model, tea.Cmd) {
	selected := m.releasesPanel.SelectedRelease()
	if m.focus != FocusReleases || m.releaseMutationBlocked() || m.modal != nil || m.shellInput != nil || m.logOverlay != nil || m.pipelineView != nil ||
		selected == nil || selected.ID != releaseID || selected.Dir != dir {
		return m, nil
	}
	m.opRunning = true
	m.operationGeneration++
	m.outputPanel.AppendLine(fmt.Sprintf("Opening release %s folder %q in %s...", releaseID, dir, executable))
	return m, tea.Batch(openReleaseFolderCmd(executable, releaseID, dir, m.operationGeneration), m.spinner.Tick)
}

func (m Model) releaseMutationBlocked() bool {
	if m.opRunning || m.releaseCleanupRequest != nil || m.pendingReleaseCleanupPlan != nil || m.releaseCleanupExecuting != 0 {
		return true
	}
	switch m.modal.(type) {
	case *modal.ReleaseCleanupChecklistModal, *modal.ReleaseCleanupConfirmModal, *modal.ReleaseCleanupRemoteConfirmModal:
		return true
	default:
		return false
	}
}

func (m *Model) invalidateReleaseCleanupApproval() {
	if m.pendingReleaseCleanupPlan == nil {
		return
	}
	m.pendingReleaseCleanupPlan = nil
	m.pendingReleaseCleanupPreview = task.ReleaseCleanupPreview{}
	m.releaseCleanupGeneration++
	switch m.modal.(type) {
	case *modal.ReleaseCleanupConfirmModal, *modal.ReleaseCleanupRemoteConfirmModal:
		m.modal = nil
	}
}

func (m *Model) invalidateReleaseCleanupDrift() {
	if m.releaseCleanupRequest != nil && !m.releaseCleanupRequestCurrent(*m.releaseCleanupRequest) {
		m.invalidateReleaseCleanupRequest()
	}
	if m.pendingReleaseCleanupPlan == nil {
		if checklist, ok := m.modal.(*modal.ReleaseCleanupChecklistModal); ok {
			if !m.releaseCleanupSelectionCurrent(checklist.ReleaseID(), checklist.Selection()) {
				m.invalidateReleaseCleanupChecklist()
			}
		}
		return
	}
	if !m.releaseCleanupSelectionCurrent(m.pendingReleaseCleanupPreview.ReleaseID, m.pendingReleaseCleanupPreview.Selection) {
		m.invalidateReleaseCleanupApproval()
	}
}

func (m Model) releaseCleanupWorktreeLocked() bool {
	return m.releaseCleanupExecuting != 0 || m.pendingReleaseCleanupPlan != nil || m.taskCleanupExecuting != 0
}

func releaseCleanupMutatingMessage(msg tea.Msg) bool {
	switch msg.(type) {
	case panels.OpenInitDialogMsg,
		panels.OpenImportRemoteBranchDialogMsg,
		panels.OpenCloneDialogMsg,
		panels.OpenAddServiceMsg,
		panels.OpenConvertHotfixDialogMsg,
		panels.OpenSyncStrategyDialogMsg,
		panels.OpenSyncServiceStrategyDialogMsg,
		panels.OpenLazygitServiceMsg,
		panels.PlanCloseTaskMsg,
		panels.OpenCleanupDialogMsg,
		panels.CleanupTaskMsg,
		panels.CleanupReleaseMsg,
		panels.DeleteReleaseMsg,
		panels.ValidateTaskMsg,
		panels.OpenTagBrowserMsg,
		panels.PushTaskMsg,
		panels.PushServiceMsg,
		panels.StashServiceMsg,
		panels.OpenStashDialogMsg,
		panels.OpenRemoveServiceDialogMsg,
		panels.OpenServiceFlowDialogMsg,
		panels.ShellExecMsg,
		panels.OpenCreateReleaseDialogMsg,
		modal.SubmitInitMsg,
		modal.SubmitAddMsg,
		modal.SubmitConvertHotfixMsg,
		modal.SubmitRemoveServiceMsg,
		modal.SubmitServiceFlowOverrideMsg,
		modal.SubmitSyncStrategyMsg,
		modal.SubmitSyncServiceStrategyMsg,
		modal.SubmitRemoteBranchStrategyMsg,
		modal.SubmitStashMsg,
		modal.SubmitPushMsg,
		modal.SubmitCloseTaskMsg,
		modal.SubmitCreateReleaseMsg,
		modal.ConfirmReleaseExecuteMsg,
		modal.ConfirmReleaseTaskMergeRetryMsg,
		modal.SubmitAddReleaseTasksMsg,
		modal.ConfirmAddReleaseTasksMsg,
		modal.ConfirmMergeMsg,
		modal.SubmitCleanupMsg,
		modal.ConfirmTaskCleanupMsg,
		modal.ForgeCreateMRMsg,
		modal.ForgeConfirmCreateMRMsg,
		modal.ForgeMergeMRMsg,
		modal.ForgePipelineStatusMsg,
		modal.CreateTaskFromIssueMsg,
		modal.ForgeListIssuesMsg:
		return true
	default:
		return false
	}
}

func (m Model) hasPendingConversion() bool {
	for _, taskInfo := range m.tasks {
		if taskInfo.PendingConversionTargetID != "" || taskInfo.ConversionError != "" {
			return true
		}
	}
	return false
}

func (m Model) conversionRetryMessage(msg tea.Msg) bool {
	var sourceTaskID, targetTaskID string
	switch value := msg.(type) {
	case panels.OpenConvertHotfixDialogMsg:
		sourceTaskID, targetTaskID = value.TaskID, value.TargetTaskID
	case modal.SubmitConvertHotfixMsg:
		sourceTaskID, targetTaskID = value.SourceTaskID, value.TargetTaskID
	default:
		return false
	}
	for _, taskInfo := range m.tasks {
		if taskInfo.ID == sourceTaskID && taskInfo.PendingConversionTargetID == targetTaskID && taskInfo.ConversionError == "" {
			return true
		}
	}
	return false
}

func (m *Model) invalidateReleaseCleanupChecklist() {
	changed := false
	if m.releaseCleanupRequest != nil {
		m.releaseCleanupRequest = nil
		m.opRunning = false
		changed = true
	}
	if _, ok := m.modal.(*modal.ReleaseCleanupChecklistModal); ok {
		m.modal = nil
		changed = true
	}
	if changed {
		m.releaseCleanupGeneration++
	}
}

func (m *Model) setServicesWorkflow(taskID string, workflow *domain.WorkflowSummary) {
	m.taskWorkflow, m.taskWorkflowTaskID = workflow, taskID
	m.servicesPanel.SetWorkflow(workflow)
	m.syncHelpWorkflow()
}

func (m *Model) helpWorkflowContext() (string, *domain.WorkflowSummary) {
	switch m.focus {
	case FocusTasks, FocusServices:
		if selected := m.tasksPanel.SelectedTask(); selected != nil {
			return "Task " + selected.ID, m.taskWorkflow
		}
	case FocusReleases:
		if release := m.releasesPanel.SelectedRelease(); release != nil {
			return "Release " + release.ID, m.releaseWorkflow
		}
	}
	return "", nil
}

func (m *Model) syncHelpWorkflow() {
	help, ok := m.modal.(*modal.HelpOverlay)
	if !ok {
		return
	}
	help.SetWorkflow(m.helpWorkflowContext())
}

func (m *Model) beginOpProgress(taskID, op string) {
	m.opProgress = panels.NewOperationProgress(taskID, op)
	m.servicesPanel.SetOperationProgress(m.opProgress)
}

func (m *Model) finishOpProgress(err error) {
	if m.opProgress == nil {
		return
	}
	m.opProgress.Finish(err)
	m.servicesPanel.SetOperationProgress(m.opProgress)
}

// defaultBranchPrefix is the first prefix of the workflow's default task type.
func (m Model) defaultBranchPrefix() string {
	if m.flow == nil {
		return ""
	}
	if prefixes := m.flow.BranchTypes[m.flow.DefaultBranchType].Prefixes; len(prefixes) > 0 {
		return prefixes[0]
	}
	return ""
}

func (m *Model) setSelectedReleaseWorkflow() {
	release := m.releasesPanel.SelectedRelease()
	var workflow *domain.WorkflowSummary
	if release != nil {
		value := task.ReleaseWorkflow(*release, m.flow)
		workflow = &value
	}
	m.releaseWorkflow = workflow
	m.releasesPanel.SetWorkflow(workflow)
	m.syncHelpWorkflow()
}

func (m *Model) loadTaskSelectionCmd(taskID string) tea.Cmd {
	m.setServicesWorkflow("", nil)
	m.servicesPanel.SetServices("", nil)
	return m.reloadTaskSelectionCmd(taskID)
}

// reloadTaskSelectionCmd reads the selected task again and supersedes its earlier reads. The
// rows stay on screen until the new ones arrive, so the services cursor keeps its place.
func (m *Model) reloadTaskSelectionCmd(taskID string) tea.Cmd {
	m.taskWorkflowGeneration++
	m.taskWorkflowPending = true
	return tea.Batch(
		loadServicesCmd(m.mgr, taskID, m.taskWorkflowGeneration, m.operationGeneration),
		loadTaskWorkflowCmd(m.mgr, taskID, m.taskWorkflowGeneration),
	)
}

func (m *Model) beginMergeInspection(focus FocusPanel, taskID, releaseID, serviceName string) {
	m.mergeInspectionGeneration++
	m.mergeInspection = &mergeInspectionRequest{
		generation:  m.mergeInspectionGeneration,
		focus:       focus,
		taskID:      taskID,
		releaseID:   releaseID,
		serviceName: serviceName,
	}
}

func (m *Model) invalidateMergeInspection() {
	if m.mergeInspection != nil {
		m.mergeInspection = nil
		m.opRunning = false
	}
}

func (m Model) mergeInspectionCurrent(request mergeInspectionRequest) bool {
	if m.focus != request.focus {
		return false
	}
	if request.releaseID != "" {
		return selectedReleaseID(m.releasesPanel.SelectedRelease()) == request.releaseID
	}
	if request.focus == FocusServices {
		return m.servicesPanel.TaskID() == request.taskID
	}
	selected := m.tasksPanel.SelectedTask()
	return selected != nil && selected.ID == request.taskID
}

func selectedReleaseID(release *domain.Release) string {
	if release == nil {
		return ""
	}
	return release.ID
}

func (m Model) handleOpenLazygitServiceMsg(msg panels.OpenLazygitServiceMsg) (Model, tea.Cmd) {
	if msg.ServiceName == "" {
		m.outputPanel.AppendLine("No service selected.")
		return m, nil
	}

	if msg.Stale {
		m.outputPanel.AppendLine("Cannot open lazygit for service " + msg.ServiceName + ": worktree path is missing or stale: " + msg.WorktreePath)
		return m, nil
	}

	if msg.WorktreePath == "" {
		m.outputPanel.AppendLine("Cannot open lazygit for service " + msg.ServiceName + ": selected service has no worktree path.")
		return m, nil
	}

	info, err := os.Stat(msg.WorktreePath)
	if err != nil {
		m.outputPanel.AppendLine("Cannot open lazygit for service " + msg.ServiceName + ": worktree path is missing or inaccessible: " + msg.WorktreePath + " (" + err.Error() + ")")
		m.reportNext(err)
		return m, nil
	}
	if !info.IsDir() {
		m.outputPanel.AppendLine("Cannot open lazygit for service " + msg.ServiceName + ": worktree path is not a directory: " + msg.WorktreePath)
		return m, nil
	}

	m.opRunning = true
	m.operationGeneration++
	m.outputPanel.AppendLine("Opening lazygit for service " + msg.ServiceName + " from " + msg.WorktreePath + "...")
	return m, tea.Batch(lazygitServiceCmd(msg.TaskID, msg.ServiceName, msg.WorktreePath, m.operationGeneration), m.spinner.Tick)
}

func (m Model) resolveCloseTask(taskID string) domain.Task {
	if m.pendingCloseTask != nil && m.pendingCloseTask.ID == taskID {
		return *m.pendingCloseTask
	}
	if selected := m.tasksPanel.SelectedTask(); selected != nil && selected.ID == taskID {
		return *selected
	}
	return domain.Task{ID: taskID}
}

// failureRequest describes the failure in view: the selected release's error on Releases,
// otherwise the recent output, where wtui reports every failed operation.
func (m Model) failureRequest() (string, ai.FailureRequest) {
	request := ai.FailureRequest{Output: m.outputPanel.RecentText(40)}
	flow := m.flow
	subject := "the last operation"
	if r := m.releasesPanel.SelectedRelease(); r != nil && m.focus == FocusReleases {
		summary := task.ReleaseWorkflow(*r, m.flow)
		subject = "release " + r.ID
		request.Operation = logutil.RedactURLUserinfo("release " + r.ID + " (status " + string(r.Status) + ")")
		request.State, request.Guidance = logutil.RedactURLUserinfo(string(summary.Current)), logutil.RedactURLUserinfo(summary.NextAction)
		if r.Error != nil {
			request.Error = logutil.RedactURLUserinfo(strings.TrimSpace(r.Error.Message + "\n" + r.Error.Cause))
		}
	} else if t := m.tasksPanel.SelectedTask(); t != nil {
		if taskFlow := m.selectedTaskFlow(); taskFlow != nil {
			flow = taskFlow
		}
		subject = "task " + t.ID
		request.Operation = logutil.RedactURLUserinfo(subject)
		if f, ok := m.taskFailures[t.ID]; ok {
			op := logutil.RedactURLUserinfo(f.op)
			subject += ": " + op
			request.Scope, request.Recovered = ai.FailureScopeTask, f.recovered
			request.Operation, request.Error, request.Output = op, f.err, f.output
			if w := m.taskWorkflow; w != nil && m.taskWorkflowTaskID == t.ID {
				request.State = logutil.RedactURLUserinfo(string(w.Current))
				request.Guidance = logutil.RedactURLUserinfo(workflowGuidance(w))
			}
		}
	}
	if flow != nil {
		request.Workflow = logutil.RedactURLUserinfo(flow.Describe())
	}
	return subject, request
}

// selectedTaskFlow is the selected task's layered flow. It is nil while the task's workflow loads
// and when the flow could not be read; callers then use the configured flow.
func (m Model) selectedTaskFlow() *gitflow.ResolvedGitFlow {
	if t := m.tasksPanel.SelectedTask(); t != nil && t.ID == m.taskWorkflowTaskID {
		return m.taskFlow
	}
	return nil
}

// flowPosition locates the selected task's type and, on Releases, the selected release's state.
func (m Model) flowPosition() modal.FlowPosition {
	var pos modal.FlowPosition
	if t := m.tasksPanel.SelectedTask(); t != nil && m.focus != FocusReleases {
		pos.TaskType = t.Phase
		if m.taskWorkflow != nil && m.taskWorkflow.Gated {
			pos.TaskState = string(m.taskWorkflow.Current)
		}
		if m.servicesPanel.TaskID() == t.ID {
			pos.TaskFlow, pos.TaskServices = m.selectedTaskFlow(), m.servicesPanel.Services()
		}
	}
	if r := m.releasesPanel.SelectedRelease(); r != nil && m.focus == FocusReleases {
		pos.ReleaseState = string(task.ReleaseWorkflow(*r, m.flow).Current)
		for _, h := range r.History {
			pos.Visited = append(pos.Visited, h.From)
		}
	}
	return pos
}

func serviceFlowOp(service string, clear bool) string {
	if clear {
		return "Clear flow override for " + service
	}
	return "Set flow override for " + service
}

func openServiceFlowOp(service string) string { return "Open flow override for " + service }

// openServiceFlowDialog shows the dialog at once: the saved override is a local read, and the
// remote branches it suggests arrive from a command.
func (m Model) openServiceFlowDialog(msg panels.OpenServiceFlowDialogMsg) (Model, tea.Cmd) {
	overrides, err := m.mgr.ServiceFlowOverrides(context.Background(), msg.TaskID)
	if err != nil {
		m.reportFailure(openServiceFlowOp(msg.ServiceName), err)
		return m, nil
	}
	var defaultTargets []string
	if m.flow != nil {
		defaultTargets = m.flow.RuleFor(msg.ServiceName, gitflow.DetectBranchType(msg.BranchName, m.flow)).ReviewTargets
	}
	m.modal = modal.NewServiceFlowOverrideDialog(msg.TaskID, msg.ServiceName, overrides[msg.ServiceName], defaultTargets)
	m.modal.SetTerminalSize(m.width, m.height)
	return m, loadServiceBranchesCmd(m.mgr, msg.TaskID, msg.ServiceName)
}

func (m Model) serviceFlowDialog(taskID, service string) *modal.ServiceFlowOverrideDialog {
	dialog, ok := m.modal.(*modal.ServiceFlowOverrideDialog)
	if !ok {
		return nil
	}
	if dialogTask, dialogService := dialog.Target(); dialogTask != taskID || dialogService != service {
		return nil
	}
	return dialog
}

func (m *Model) showServiceFlowBranches(msg ServiceBranchesLoadedMsg) {
	dialog := m.serviceFlowDialog(msg.TaskID, msg.ServiceName)
	if dialog == nil {
		return
	}
	if msg.Err != nil {
		m.logger.Warn("remote branches unavailable for flow suggestions",
			slog.String("task_id", msg.TaskID), slog.String("service", msg.ServiceName), slog.String("err", msg.Err.Error()))
		dialog.SetBranchesUnavailable(logutil.RedactURLUserinfo(failureCause(msg.Err)))
		return
	}
	dialog.SetBranches(msg.Branches)
}

func (m Model) startServiceFlowOverride(msg modal.SubmitServiceFlowOverrideMsg) (Model, tea.Cmd) {
	dialog := m.serviceFlowDialog(msg.TaskID, msg.ServiceName)
	if dialog == nil {
		return m, nil
	}
	dialog.SetSaving()
	m.opRunning = true
	m.operationGeneration++
	m.beginTaskOp(msg.TaskID, serviceFlowOp(msg.ServiceName, msg.Clear), msg.ServiceName)
	progress := "Saving flow override for "
	if msg.Clear {
		progress = "Clearing flow override for "
	}
	m.outputPanel.AppendLine(progress + msg.ServiceName + "...")
	return m, tea.Batch(serviceFlowOverrideCmd(m.mgr, msg, m.operationGeneration), m.spinner.Tick)
}

// finishServiceFlowOverride reports the saved override only after the manager accepted it; a
// rejected one leaves the dialog open with its values and the reason.
func (m Model) finishServiceFlowOverride(msg ServiceFlowOverrideDoneMsg) (Model, tea.Cmd) {
	if msg.Generation != m.operationGeneration {
		return m, nil
	}
	m.opRunning = false
	dialog := m.serviceFlowDialog(msg.TaskID, msg.ServiceName)
	if msg.Err != nil {
		cause, fix := m.reportServiceFlowFailure(serviceFlowOp(msg.ServiceName, msg.Cleared), msg.Err)
		if dialog != nil {
			dialog.ShowFailure(logutil.RedactURLUserinfo(cause), fix)
		}
		return m, nil
	}
	if dialog != nil {
		m.modal = nil
	}
	m.noteSuccess(nil)
	line := "Flow override cleared for " + msg.ServiceName
	if !msg.Cleared {
		line = "Flow override for " + msg.ServiceName + ": MR into " + msg.Override.Into
		if msg.Override.ThenInto != "" {
			line += ", then " + msg.Override.ThenInto
		}
	}
	m.outputPanel.AppendLine(line)
	if selected := m.tasksPanel.SelectedTask(); selected != nil && selected.ID == msg.TaskID {
		return m, m.reloadTaskSelectionCmd(msg.TaskID)
	}
	return m, nil
}

// reportServiceFlowFailure reports a rejected override and returns its cause and next step for
// the dialog. Rules the dialog can satisfy name the field to change instead of the generic step.
func (m *Model) reportServiceFlowFailure(op string, err error) (cause, fix string) {
	switch {
	case errors.Is(err, task.ErrRemoteBranchNotFound):
		fix = "Choose a branch that exists on the remote."
	case errors.Is(err, task.ErrServiceFlowOverrideTaskBranch):
		fix = "Choose a branch that does not belong to this task."
	case errors.Is(err, gitflow.ErrTaskOverrideSameTarget):
		fix = "Change Then merge into so it differs from MR into."
	case errors.Is(err, gitflow.ErrTaskOverrideRemovesSource):
		fix = "Leave Then merge into empty to save without a follow-up."
	case errors.Is(err, gitflow.ErrTaskOverrideMultiTarget), errors.Is(err, gitflow.ErrTaskOverrideMachine):
		fix = "Keep the task type's flow for this service."
	default:
		cause, fix = m.failureNext(err)
		m.reportFailure(op, err)
		return cause, fix
	}
	m.reportFailureNext(op, err, fix)
	return failureCause(err), fix
}

func (m Model) newSystemInfoModal() modal.Modal {
	preset := ""
	if m.flow != nil {
		preset = m.flow.Preset
	}
	gitlabHost := "gitlab.com"
	githubHost := "github.com"
	if m.cfg != nil && m.cfg.Forge != nil {
		if strings.TrimSpace(m.cfg.Forge.GitLabHost) != "" {
			gitlabHost = m.cfg.Forge.GitLabHost
		}
		if strings.TrimSpace(m.cfg.Forge.GitHubHost) != "" {
			githubHost = m.cfg.Forge.GitHubHost
		}
	}
	forgeProvider := "auto"
	if m.cfg != nil && m.cfg.Forge != nil {
		forgeProvider = m.cfg.Forge.DefaultProvider
	}
	return modal.NewSystemInfoModal(m.lazygitAvailable, m.glabAvailable, m.ghAvailable, forgeProvider, gitlabHost, githubHost, preset)
}

func (m Model) pushTargets(taskID, serviceName string) []modal.PushTargetInfo {
	services := m.servicesPanel.Services()
	if m.servicesPanel.TaskID() != taskID {
		if strings.TrimSpace(serviceName) == "" {
			return nil
		}
		return []modal.PushTargetInfo{{ServiceName: serviceName}}
	}

	ctx := context.Background()
	targets := make([]modal.PushTargetInfo, 0, len(services))
	for _, svc := range services {
		if strings.TrimSpace(serviceName) != "" && svc.Name != serviceName {
			continue
		}
		targets = append(targets, modal.PushTargetInfo{
			ServiceName: svc.Name,
			Branch:      svc.Branch,
			RemoteURL:   svc.RemoteURL,
			Protected:   m.mgr.IsProtectedBranch(ctx, svc.Branch),
		})
	}
	if len(targets) == 0 && strings.TrimSpace(serviceName) != "" {
		return []modal.PushTargetInfo{{ServiceName: serviceName}}
	}
	return targets
}

func copyVersionMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	out := make(map[string]string, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}

func partialFailureLines(result task.PartialFailureResult) []string {
	lines := make([]string, 0, 2+len(result.FailedServices))
	if len(result.SucceededServices) > 0 {
		lines = append(lines, "Succeeded: "+strings.Join(result.SucceededServices, ", "))
	}
	if len(result.FailedServices) == 0 {
		return lines
	}
	failed := make([]string, 0, len(result.FailedServices))
	for _, service := range result.FailedServices {
		if service.Cause == nil {
			failed = append(failed, service.Name)
			continue
		}
		failed = append(failed, fmt.Sprintf("%s (%s)", service.Name, failureCause(service.Cause)))
	}
	lines = append(lines, "Failed: "+strings.Join(failed, ", "))
	return lines
}

func (m Model) updateShellInput(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "ctrl+c":
		m.shellInput = nil
		return m, nil
	case "enter":
		if m.shellInput.input == "" {
			m.shellInput = nil
			return m, nil
		}
		command, dir := m.shellInput.input, m.shellInput.taskDir
		m.shellInput = nil
		m.outputPanel.AppendLine("Running shell command in " + dir + ": " + command)
		return m, execShellCmd(command, dir, m.operationGeneration)
	case "backspace", "ctrl+h":
		if m.shellInput.cursor > 0 {
			runes := []rune(m.shellInput.input)
			m.shellInput.input = string(runes[:m.shellInput.cursor-1]) + string(runes[m.shellInput.cursor:])
			m.shellInput.cursor--
		}
		return m, nil
	default:
		m.shellInput.insert(msg.Text)
		return m, nil
	}
}

func (s *shellInputState) insert(text string) {
	runes := []rune(s.input)
	s.input = string(runes[:s.cursor]) + text + string(runes[s.cursor:])
	s.cursor += len([]rune(text))
}

func errorf(msg string) error {
	return &modelError{msg: msg}
}

type modelError struct{ msg string }

func (e *modelError) Error() string { return e.msg }
