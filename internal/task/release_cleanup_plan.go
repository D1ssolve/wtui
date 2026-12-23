package task

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/git"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

// ReleaseCleanupSelection selects release cleanup scope.
type ReleaseCleanupSelection struct {
	// DeleteRelease explicitly discards release resources at any lifecycle stage.
	DeleteRelease               bool
	RemoveTasks                 bool
	DeleteLocalTaskBranches     bool
	DeleteRemoteTaskBranches    bool
	RemoveRelease               bool
	DeleteLocalReleaseBranches  bool
	DeleteRemoteReleaseBranches bool
	Force                       bool
}

type ReleaseCleanupServicePreview struct {
	Name          string
	RepoPath      string
	TaskBranches  []string
	ReleaseBranch string
	Tag           string
	Worktrees     []string
}

type ReleaseCleanupPreview struct {
	Remote    config.RemoteName
	ReleaseID string
	Selection ReleaseCleanupSelection
	Tasks     []string
	Services  []ReleaseCleanupServicePreview
	// Overrides lists removed tasks' services that task overrides deliver.
	Overrides []ReleaseCleanupOverride
	Blockers  []string
}

// ReleaseCleanupOverride is a service of a removed task that the release did
// not ship because a task override delivers it into Into, then ThenInto.
type ReleaseCleanupOverride struct {
	TaskID   string
	Service  string
	Into     string
	ThenInto string
	// Pending keeps the task directory, its metadata and this worktree.
	Pending bool
	// Blocker says why delivery could not be proven; it implies Pending.
	Blocker string
}

func (o ReleaseCleanupOverride) String() string {
	switch {
	case o.Blocker != "":
		return fmt.Sprintf("%s: kept, %s: %s", o.TaskID, o.Service, o.Blocker)
	case o.Pending && o.ThenInto != "":
		return fmt.Sprintf("%s: kept, %s follow-up into %s pending", o.TaskID, o.Service, o.ThenInto)
	case o.Pending:
		return fmt.Sprintf("%s: kept, %s review into %s pending", o.TaskID, o.Service, o.Into)
	}
	return o.TaskID + ": " + ReleaseOverrideSkip{Service: o.Service, Into: o.Into, ThenInto: o.ThenInto}.String()
}

type ReleaseCleanupPlan struct {
	preview        ReleaseCleanupPreview
	manifestDigest [32]byte
	fingerprint    [32]byte
	steps          []releaseCleanupStep
	repoPaths      []string
	trainPins      map[string]trainCleanupPin
}

type releaseCleanupStepKind uint8

const (
	cleanupReleaseWorktree releaseCleanupStepKind = iota
	cleanupTaskWorktree
	cleanupOrphanWorktree
	// cleanupOverrideTaskBranch deletes an override service's local branch
	// before its task directory and metadata, so a retry can still find it.
	cleanupOverrideTaskBranch
	cleanupTaskDirectory
	cleanupLocalTaskBranch
	cleanupLocalReleaseBranch
	cleanupRemoteTaskBranch
	cleanupRemoteReleaseBranch
	cleanupReleaseDirectory
	deleteReleaseRemoteRef
	deleteReleaseLocalBranch
	deleteReleaseLocalTag
)

type releaseCleanupStep struct {
	kind        releaseCleanupStepKind
	description string
	repoPath    string
	path        string
	branch      string
	expectedSHA string
	remoteURL   string
	noop        bool
	// integratedSHA is the manifest-proven merged result (MergeRef) that
	// authorizes ancestry rechecks for squash/rebase-merged branches whose
	// source SHA never entered target history. Empty means the branch lease
	// SHA (expectedSHA) is itself the ancestry identity.
	integratedSHA string
	targets       []releaseCleanupTarget
}

type releaseCleanupTarget struct {
	// ref is the authoritative configured remote ref used as ancestry evidence.
	ref string
	// plannedSHA is the configured remote ref OID captured at planning time.
	plannedSHA string
	// storeRef is the local same-store mirror of ref (for example
	// refs/remotes/<remote>/main for refs/heads/main). It is verified against
	// plannedSHA in the same ref-store transaction as the source deletion so
	// a target identity change aborts the delete; empty means no atomic
	// guard exists for that target.
	storeRef string
	// integratedSHA is the authoritative merged result SHA reconstructed for
	// this target when the exact source head never entered its history
	// (squash/rebase); empty means the source SHA itself is the ancestry
	// identity for this target.
	integratedSHA string
}

func DefaultReleaseCleanupSelection() ReleaseCleanupSelection {
	return ReleaseCleanupSelection{RemoveTasks: true, DeleteLocalTaskBranches: true, RemoveRelease: true, DeleteLocalReleaseBranches: true}
}

func (p ReleaseCleanupPlan) Preview() ReleaseCleanupPreview { return cloneCleanupPreview(p.preview) }

func cloneCleanupPreview(src ReleaseCleanupPreview) ReleaseCleanupPreview {
	dst := src
	dst.Tasks = slices.Clone(src.Tasks)
	dst.Blockers = slices.Clone(src.Blockers)
	dst.Overrides = slices.Clone(src.Overrides)
	dst.Services = make([]ReleaseCleanupServicePreview, len(src.Services))
	for i := range src.Services {
		dst.Services[i] = src.Services[i]
		dst.Services[i].TaskBranches = slices.Clone(src.Services[i].TaskBranches)
		dst.Services[i].Worktrees = slices.Clone(src.Services[i].Worktrees)
	}
	return dst
}

// WithRemoteRefSnapshot lets a batch of cleanup plans share one remote listing per repository.
func WithRemoteRefSnapshot(ctx context.Context) context.Context {
	return git.WithRemoteRefSnapshot(ctx)
}

func (m *manager) PlanReleaseCleanup(ctx context.Context, releaseID string, selection ReleaseCleanupSelection) (ReleaseCleanupPlan, error) {
	ctx = git.WithRemoteRefSnapshot(ctx)
	plan, err := m.planReleaseCleanup(ctx, releaseID, selection)
	if err != nil || !(selection.DeleteRelease || selection.DeleteRemoteReleaseBranches || selection.DeleteRemoteTaskBranches) {
		return plan, err
	}
	// After the destination checks: same-named branches in another repository are not this release's refs.
	release, err := m.loadReleaseManifestWithContext(ctx, releaseID)
	if err != nil {
		return plan, err
	}
	for _, svc := range release.Services {
		if releaseServiceRepoGone(svc) {
			continue
		}
		reason, err := m.releaseRemoteMismatch(ctx, release, svc)
		if err != nil {
			return plan, err
		}
		if reason != "" {
			plan.block("%s", reason)
		}
	}
	return plan, nil
}

func (m *manager) planReleaseCleanup(ctx context.Context, releaseID string, selection ReleaseCleanupSelection) (ReleaseCleanupPlan, error) {
	plan := ReleaseCleanupPlan{preview: ReleaseCleanupPreview{ReleaseID: releaseID, Selection: selection, Remote: m.cfg.ServiceRemote()}}
	if err := validateReleaseID(releaseID); err != nil {
		return plan, err
	}
	manifestPath := m.releaseManifestPath(releaseID)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return plan, fmt.Errorf("cleanup read manifest: %w", err)
	}
	plan.manifestDigest = sha256.Sum256(data)
	var release domain.Release
	if err := json.Unmarshal(data, &release); err != nil {
		return plan, fmt.Errorf("%w: %v", ErrReleaseManifestInvalid, err)
	}
	releaseDir := filepath.Join(m.releasesRootDir(), releaseID)
	if release.ID != releaseID {
		plan.block("manifest release ID mismatch")
	}
	if release.ManifestVersion != releaseManifestVersion && release.ManifestVersion != 2 {
		plan.block("unsupported release manifest version")
	}
	if !selection.DeleteRelease && release.Status != domain.ReleaseStatusReleased {
		plan.block("release status must be released")
	}
	if !samePath(release.Dir, releaseDir) {
		plan.block("manifest release directory mismatch")
	}
	if selection.DeleteLocalTaskBranches || selection.DeleteRemoteTaskBranches {
		if !selection.RemoveTasks {
			plan.block("task branch deletion requires task removal selection")
		}
	}
	if selection.DeleteLocalReleaseBranches || selection.DeleteRemoteReleaseBranches {
		if !selection.RemoveRelease {
			plan.block("release branch deletion requires release removal selection")
		}
	}
	if len(plan.preview.Blockers) > 0 {
		plan.finishFingerprint()
		return plan, nil
	}
	if selection.DeleteRelease {
		return m.planReleaseDeletion(ctx, plan, release)
	}

	tasks, taskServices := validateCleanupMappings(&plan, m.cfg.TasksRoot, release)
	services := slices.Clone(release.Services)
	slices.SortFunc(services, func(a, b domain.ReleaseService) int { return strings.Compare(a.Name, b.Name) })
	plan.preview.Tasks = slices.Clone(tasks)
	worktreesByRepo := make(map[string][]git.WorktreeEntry)
	overrides := make(map[string]map[string]gitflow.TaskServiceOverride)
	if selection.RemoveTasks {
		plan.trainPins = make(map[string]trainCleanupPin)
		for _, taskID := range tasks {
			if validateTaskID(taskID) != nil {
				continue
			}
			if overrides[taskID], err = m.ServiceFlowOverrides(ctx, taskID); err != nil {
				return plan, fmt.Errorf("cleanup task %s: %w", taskID, err)
			}
			pin, _, err := readTrainCleanupPin(m.taskDir(taskID))
			if err != nil {
				return plan, fmt.Errorf("%w: task %s: %w; inspect the saved train before retrying", ErrReleaseCleanupBlocked, taskID, err)
			}
			plan.trainPins[taskID] = pin
		}
	}

	for _, svc := range services {
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		resolvedRepo, resolveErr := m.discoverer.Resolve(ctx, svc.Name)
		if resolveErr != nil {
			if releaseServiceRepoGone(svc) {
				plan.preview.Services = append(plan.preview.Services, planDeletedReleaseService(&plan, releaseDir, m.cfg.TasksRoot, svc, selection))
				continue
			}
			return plan, fmt.Errorf("cleanup resolve service %s: %w", svc.Name, resolveErr)
		}
		if !samePath(resolvedRepo, svc.RepoPath) {
			plan.block("service %s repository mismatch", svc.Name)
			continue
		}
		plan.repoPaths = append(plan.repoPaths, svc.RepoPath)
		entries, ok := worktreesByRepo[svc.RepoPath]
		if !ok {
			entries, err = m.git.ListWorktrees(ctx, svc.RepoPath)
			if err != nil {
				return plan, fmt.Errorf("cleanup list worktrees for %s: %w", svc.Name, err)
			}
			worktreesByRepo[svc.RepoPath] = entries
		}
		preview := ReleaseCleanupServicePreview{Name: svc.Name, RepoPath: svc.RepoPath, ReleaseBranch: svc.ReleaseBranch}
		if m.flow == nil || svc.IntegrationBranch != m.flow.IntegrationBranch {
			plan.block("service %s manifest integration branch %q does not match resolved integration branch %q", svc.Name, svc.IntegrationBranch, resolvedIntegrationBranch(m.flow))
		}

		firstStep := len(plan.steps)
		var url string
		if selection.DeleteRemoteTaskBranches || selection.DeleteRemoteReleaseBranches {
			url, err = m.verifiedRepoPushURL(ctx, svc.Name, svc.RepoPath)
		} else {
			url, err = m.git.RemoteURL(ctx, svc.RepoPath, m.cfg.ServiceRemote().String())
		}
		if err != nil {
			return plan, err
		}
		if err := m.validateCleanupReleaseSafety(ctx, &plan, svc); err != nil {
			return plan, err
		}

		if selection.RemoveRelease {
			paths := []struct{ path, branch, sha string }{
				{svc.ReleaseWorktreePath, svc.ReleaseBranch, releaseBranchIdentity(svc)},
				{svc.IntegrationWorktreePath, "", svc.PostIntegrationSHA},
			}
			for _, target := range paths {
				if target.path == "" {
					continue
				}
				if !validReleaseWorktreePath(releaseDir, svc.Name, target.path) {
					plan.block("service %s release worktree path outside ownership", svc.Name)
					continue
				}
				preview.Worktrees = append(preview.Worktrees, target.path)
				step := releaseCleanupStep{kind: cleanupReleaseWorktree, description: "remove release worktree " + target.path, repoPath: svc.RepoPath, path: target.path, branch: target.branch, expectedSHA: target.sha}
				step.noop = m.validateCleanupWorktree(ctx, &plan, entries, step, false)
				plan.steps = append(plan.steps, step)
			}
		}

		features := slices.Clone(svc.FeatureBranches)
		slices.SortFunc(features, func(a, b domain.ReleaseFeatureBranch) int {
			if a.TaskID != b.TaskID {
				return strings.Compare(a.TaskID, b.TaskID)
			}
			return strings.Compare(a.Branch, b.Branch)
		})
		for _, fb := range features {
			if _, ok := overrides[fb.TaskID][svc.Name]; ok {
				continue // planned with the task's other override services
			}
			if !m.cleanupBranchOwnedByTask(fb.TaskID, fb.Branch) {
				plan.block("task %s service %s branch %s is outside task branch ownership", fb.TaskID, svc.Name, fb.Branch)
				continue
			}
			preview.TaskBranches = append(preview.TaskBranches, fb.Branch)
			if selection.RemoveTasks {
				expectedPath := filepath.Join(m.cfg.TasksRoot, fb.TaskID, svc.Name)
				if !samePath(fb.WorktreePath, expectedPath) {
					plan.block("task %s service %s worktree path mismatch", fb.TaskID, svc.Name)
				} else {
					preview.Worktrees = append(preview.Worktrees, expectedPath)
					step := releaseCleanupStep{kind: cleanupTaskWorktree, description: "remove task worktree " + expectedPath, repoPath: svc.RepoPath, path: expectedPath, branch: fb.Branch, expectedSHA: featureBranchSourceIdentity(fb)}
					step.noop = m.validateCleanupWorktree(ctx, &plan, entries, step, false)
					plan.steps = append(plan.steps, step)
				}
			}
			if selection.DeleteLocalTaskBranches || selection.DeleteRemoteTaskBranches {
				if err := m.validateCleanupTaskBranch(ctx, &plan, svc, fb, selection); err != nil {
					return plan, err
				}
			}
		}
		if selection.DeleteLocalReleaseBranches || selection.DeleteRemoteReleaseBranches {
			if err := m.validateCleanupReleaseBranch(ctx, &plan, svc, selection); err != nil {
				return plan, err
			}
		}
		for i := firstStep; i < len(plan.steps); i++ {
			plan.steps[i].remoteURL = url
		}
		plan.preview.Services = append(plan.preview.Services, preview)
		_ = taskServices
	}

	taskKept := false
	if selection.RemoveTasks {
		for _, taskID := range tasks {
			kept, err := m.planReleaseOverrideServices(ctx, &plan, taskID, overrides[taskID], selection)
			if err != nil {
				return plan, fmt.Errorf("cleanup task %s: %w", taskID, err)
			}
			if kept {
				taskKept = true
				continue
			}
			path := filepath.Join(m.cfg.TasksRoot, taskID)
			_, statErr := os.Stat(path)
			plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupTaskDirectory, description: "remove task directory " + path, path: path, noop: os.IsNotExist(statErr)})
		}
	}
	// The manifest stays while a task is kept: a later release cleanup finishes it.
	if selection.RemoveRelease && !taskKept {
		plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupReleaseDirectory, description: "remove release directory " + releaseDir, path: releaseDir})
	}
	slices.SortFunc(plan.preview.Services, func(a, b ReleaseCleanupServicePreview) int { return strings.Compare(a.Name, b.Name) })
	slices.SortStableFunc(plan.steps, func(a, b releaseCleanupStep) int {
		if a.kind != b.kind {
			return int(a.kind) - int(b.kind)
		}
		return strings.Compare(a.description, b.description)
	})
	slices.Sort(plan.repoPaths)
	plan.repoPaths = slices.Compact(plan.repoPaths)
	plan.finishFingerprint()
	return plan, nil
}

// releaseServiceRepoGone reports that the service repository was deleted after the release:
// its branches and tags went with it, so only leftover worktree directories remain.
func releaseServiceRepoGone(svc domain.ReleaseService) bool {
	_, err := os.Lstat(svc.RepoPath)
	return svc.RepoPath != "" && errors.Is(err, os.ErrNotExist)
}

// planDeletedReleaseService plans removal of the worktree directories a deleted service left
// behind; a leftover path that is not a worktree of that repository blocks cleanup.
func planDeletedReleaseService(plan *ReleaseCleanupPlan, releaseDir, tasksRoot string, svc domain.ReleaseService, selection ReleaseCleanupSelection) ReleaseCleanupServicePreview {
	preview := ReleaseCleanupServicePreview{Name: svc.Name, RepoPath: svc.RepoPath}
	var paths []string
	if selection.RemoveRelease {
		for _, path := range []string{svc.ReleaseWorktreePath, svc.IntegrationWorktreePath} {
			if path == "" {
				continue
			}
			if !validReleaseWorktreePath(releaseDir, svc.Name, path) {
				plan.block("service %s release worktree path outside ownership", svc.Name)
				continue
			}
			paths = append(paths, path)
		}
	}
	if selection.RemoveTasks {
		for _, fb := range svc.FeatureBranches {
			expectedPath := filepath.Join(tasksRoot, fb.TaskID, svc.Name)
			if !samePath(fb.WorktreePath, expectedPath) {
				plan.block("task %s service %s worktree path mismatch", fb.TaskID, svc.Name)
				continue
			}
			paths = append(paths, expectedPath)
		}
	}
	for _, path := range paths {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if !orphanedWorktreeOf(path, svc.RepoPath) {
			plan.block("service %s was deleted (%s no longer exists), but %s is not its worktree; remove it manually", svc.Name, svc.RepoPath, path)
			continue
		}
		preview.Worktrees = append(preview.Worktrees, path)
		plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupOrphanWorktree, description: "remove worktree " + path + " of deleted service " + svc.Name, repoPath: svc.RepoPath, path: path})
	}
	return preview
}

// orphanedWorktreeOf reports whether path is a worktree directory of the deleted repository
// repo: its .git file points into repo, and repo no longer exists.
func orphanedWorktreeOf(path, repo string) bool {
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		return false
	}
	data, err := os.ReadFile(filepath.Join(path, ".git"))
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	_, repoErr := os.Lstat(repo)
	return err == nil && ok && pathWithin(repo, gitdir) && errors.Is(repoErr, os.ErrNotExist)
}

func validateCleanupMappings(plan cleanupPlanBlocker, tasksRoot string, release domain.Release) ([]string, map[string]map[string]bool) {
	taskIDs := slices.Clone(release.TaskIDs)
	slices.Sort(taskIDs)
	seen := make(map[string]bool, len(taskIDs))
	taskServices := make(map[string]map[string]bool, len(taskIDs))
	for _, id := range taskIDs {
		if validateTaskID(id) != nil || seen[id] {
			plan.block("invalid or duplicate manifest task ID %q", id)
		}
		seen[id] = true
	}
	for _, task := range release.Tasks {
		if !seen[task.TaskID] || taskServices[task.TaskID] != nil {
			plan.block("task mapping mismatch for %s", task.TaskID)
			continue
		}
		if !samePath(task.TaskDir, filepath.Join(tasksRoot, task.TaskID)) {
			plan.block("task %s directory mismatch", task.TaskID)
		}
		taskServices[task.TaskID] = make(map[string]bool)
		for _, name := range task.ServiceNames {
			if taskServices[task.TaskID][name] {
				plan.block("duplicate task service mapping %s/%s", task.TaskID, name)
			}
			taskServices[task.TaskID][name] = true
		}
	}
	for _, id := range taskIDs {
		if taskServices[id] == nil {
			plan.block("missing task mapping for %s", id)
		}
	}
	featureSeen := make(map[string]bool)
	serviceSeen := make(map[string]bool)
	for _, svc := range release.Services {
		if svc.Name == "" || serviceSeen[svc.Name] {
			plan.block("invalid or duplicate release service %q", svc.Name)
		}
		serviceSeen[svc.Name] = true
		for _, fb := range svc.FeatureBranches {
			key := fb.TaskID + "\x00" + svc.Name
			if featureSeen[key] || !taskServices[fb.TaskID][svc.Name] || fb.ServiceName != svc.Name {
				plan.block("feature mapping mismatch for %s/%s", fb.TaskID, svc.Name)
			}
			featureSeen[key] = true
		}
	}
	for taskID, names := range taskServices {
		for name := range names {
			if !featureSeen[taskID+"\x00"+name] {
				plan.block("missing feature mapping for %s/%s", taskID, name)
			}
		}
	}
	return taskIDs, taskServices
}

func (m *manager) validateCleanupReleaseSafety(ctx context.Context, plan cleanupPlanBlocker, svc domain.ReleaseService) error {
	if svc.ReleaseSHA == "" || svc.AcceptedMergeSHA == "" || svc.Tag == "" {
		plan.block("service %s missing release identities", svc.Name)
		return nil
	}
	// Cleanup never touches tags, so an already-deleted tag is fine; a moved one still blocks.
	tagExists, err := m.git.TagExists(ctx, svc.RepoPath, svc.Tag)
	if err != nil {
		return err
	}
	if tagExists {
		tagSHA, err := m.git.ResolveRef(ctx, svc.RepoPath, "refs/tags/"+svc.Tag+"^{}")
		if err != nil || tagSHA != svc.AcceptedMergeSHA {
			plan.block("service %s local tag moved", svc.Name)
		}
	}
	if svc.PushedTag {
		sha, remoteErr := m.git.RemoteRefSHA(ctx, svc.RepoPath, "refs/tags/"+svc.Tag+"^{}")
		if remoteErr != nil {
			return remoteErr
		}
		if sha != "" && sha != svc.AcceptedMergeSHA {
			plan.block("service %s remote tag moved", svc.Name)
		}
	}
	production, err := m.git.RemoteRefSHA(ctx, svc.RepoPath, "refs/heads/"+m.flow.ProductionBranch)
	if err != nil {
		return err
	}
	integrationBranch := resolvedIntegrationBranch(m.flow)
	integration, err := m.git.RemoteRefSHA(ctx, svc.RepoPath, "refs/heads/"+integrationBranch)
	if err != nil {
		return err
	}
	for _, check := range []struct{ ancestor, descendant, label string }{{svc.AcceptedMergeSHA, production, "production"}, {svc.ReleaseSHA, integration, "integration"}} {
		if check.descendant == "" {
			plan.block("service %s remote %s branch missing", svc.Name, check.label)
			continue
		}
		if err := m.git.EnsureCommit(ctx, svc.RepoPath, check.descendant); err != nil {
			return fmt.Errorf("service %s remote %s object unavailable: %w", svc.Name, check.label, err)
		}
		ok, ancestorErr := m.git.IsAncestor(ctx, svc.RepoPath, check.ancestor, check.descendant)
		if ancestorErr != nil {
			return ancestorErr
		}
		if !ok {
			plan.block("service %s remote %s branch lacks expected release", svc.Name, check.label)
		}
	}
	return nil
}

// cleanupBranchOwnedByTask requires an exact configured task branch. Release
// namespace names take precedence and are never task-owned.
func (m *manager) cleanupBranchOwnedByTask(taskID, branch string) bool {
	for candidate, bt := range m.taskCleanupBranchCandidates(taskID) {
		if candidate == branch && bt != gitflow.BranchTypeRelease {
			return true
		}
	}
	return false
}

func (m *manager) validateCleanupTaskBranch(ctx context.Context, plan *ReleaseCleanupPlan, svc domain.ReleaseService, fb domain.ReleaseFeatureBranch, selection ReleaseCleanupSelection) error {
	blockersBefore := len(plan.preview.Blockers)
	validateFeatureBranchMRCompleteness(plan, plan.preview.ReleaseID, fb)
	if len(plan.preview.Blockers) > blockersBefore {
		return nil
	}
	if m.IsProtectedBranch(ctx, fb.Branch) {
		plan.block("task branch %s is protected", fb.Branch)
	}
	leaseSHA := featureBranchSourceIdentity(fb)
	targets, err := m.resolveCleanupTargets(ctx, plan, svc.RepoPath, m.cleanupTaskMergeTargetRefs(svc.Name, fb.Branch), fb.MergeRef, "task branch "+fb.Branch)
	if err != nil {
		return err
	}
	local, err := m.git.BranchExists(ctx, svc.RepoPath, fb.Branch)
	if err != nil {
		return err
	}
	if local {
		sha, resolveErr := m.git.ResolveRef(ctx, svc.RepoPath, "refs/heads/"+fb.Branch)
		if resolveErr != nil {
			return resolveErr
		}
		if sha != leaseSHA {
			plan.block("local task branch %s moved", fb.Branch)
		}
	}
	remoteSHA, err := m.git.RemoteRefSHA(ctx, svc.RepoPath, "refs/heads/"+fb.Branch)
	if err != nil {
		return err
	}
	if remoteSHA != "" && remoteSHA != leaseSHA {
		plan.block("remote task branch %s moved", fb.Branch)
	}
	if selection.DeleteLocalTaskBranches {
		plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupLocalTaskBranch, description: deleteLocalBranchReason("local task", fb.Branch), repoPath: svc.RepoPath, branch: fb.Branch, expectedSHA: leaseSHA, integratedSHA: fb.MergeRef, noop: !local, targets: targets})
	}
	if selection.DeleteRemoteTaskBranches {
		plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupRemoteTaskBranch, description: "delete remote task branch " + fb.Branch, repoPath: svc.RepoPath, branch: fb.Branch, expectedSHA: leaseSHA, integratedSHA: fb.MergeRef, noop: remoteSHA == "", targets: targets})
	}
	return nil
}

func (m *manager) cleanupTaskMergeTargetRefs(service, branch string) []string {
	if m.flow != nil {
		branchType := gitflow.DetectBranchType(branch, m.flow)
		if rule := m.flow.RuleFor(service, branchType); len(rule.MergeTargets) > 0 {
			refs := make([]string, 0, len(rule.MergeTargets))
			for _, configured := range rule.MergeTargets {
				refs = append(refs, m.cleanupRemoteBranchRef(configured))
			}
			return refs
		}
	}
	return []string{"refs/heads/" + resolvedIntegrationBranch(m.flow)}
}

// releaseBranchIdentity returns the SHA the release branch tip must match: the merged
// production MR source head when commits landed on the release branch after prepare,
// otherwise the prepared release SHA.
func releaseBranchIdentity(svc domain.ReleaseService) string {
	if mr := svc.ProductionMR; mr != nil && mr.State == "merged" && mr.SourceSHA != "" {
		return mr.SourceSHA
	}
	return svc.ReleaseSHA
}

func (m *manager) validateCleanupReleaseBranch(ctx context.Context, plan *ReleaseCleanupPlan, svc domain.ReleaseService, selection ReleaseCleanupSelection) error {
	leaseSHA := releaseBranchIdentity(svc)
	wantReleaseBranch := releaseBranchName(m.flow, svc.Version)
	if svc.ReleaseBranch != wantReleaseBranch || m.cleanupReleaseBranchProtected(svc.ReleaseBranch) {
		plan.block("release branch %s does not match resolved release branch %s", svc.ReleaseBranch, wantReleaseBranch)
	}
	local, err := m.git.BranchExists(ctx, svc.RepoPath, svc.ReleaseBranch)
	if err != nil {
		return err
	}
	if local {
		sha, e := m.git.ResolveRef(ctx, svc.RepoPath, "refs/heads/"+svc.ReleaseBranch)
		if e != nil {
			return e
		}
		if sha != leaseSHA {
			plan.block("local release branch %s moved", svc.ReleaseBranch)
		}
	}
	remoteSHA, err := m.git.RemoteRefSHA(ctx, svc.RepoPath, "refs/heads/"+svc.ReleaseBranch)
	if err != nil {
		return err
	}
	if remoteSHA != "" && remoteSHA != leaseSHA {
		plan.block("remote release branch %s moved", svc.ReleaseBranch)
	}
	targets, err := m.resolveCleanupTargets(ctx, plan, svc.RepoPath, []string{"refs/heads/" + resolvedIntegrationBranch(m.flow)}, leaseSHA, "release branch "+svc.ReleaseBranch)
	if err != nil {
		return err
	}
	if selection.DeleteLocalReleaseBranches {
		plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupLocalReleaseBranch, description: deleteLocalBranchReason("local release", svc.ReleaseBranch), repoPath: svc.RepoPath, branch: svc.ReleaseBranch, expectedSHA: leaseSHA, noop: !local, targets: targets})
	}
	if selection.DeleteRemoteReleaseBranches {
		plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupRemoteReleaseBranch, description: "delete remote release branch " + svc.ReleaseBranch, repoPath: svc.RepoPath, branch: svc.ReleaseBranch, expectedSHA: leaseSHA, noop: remoteSHA == "", targets: targets})
	}
	return nil
}

func (m *manager) resolveCleanupTargets(ctx context.Context, plan cleanupPlanBlocker, repoPath string, refs []string, sourceSHA, label string) ([]releaseCleanupTarget, error) {
	if len(refs) == 0 {
		plan.block("%s has no valid merge targets", label)
		return nil, nil
	}
	targets := make([]releaseCleanupTarget, 0, len(refs))
	for _, ref := range refs {
		if ref == "" {
			plan.block("%s has invalid merge target", label)
			continue
		}
		sha, err := m.git.RemoteRefSHA(ctx, repoPath, ref)
		if err != nil {
			return nil, err
		}
		if sha == "" {
			plan.block("%s merge target %s is missing", label, ref)
			continue
		}
		if err := m.git.EnsureCommit(ctx, repoPath, sha); err != nil {
			return nil, fmt.Errorf("%s merge target %s object unavailable: %w", label, ref, err)
		}
		merged, err := m.git.IsAncestor(ctx, repoPath, sourceSHA, sha)
		if err != nil {
			return nil, err
		}
		if !merged {
			plan.block("%s is not contained in fresh merge target %s", label, ref)
		}
		targets = append(targets, releaseCleanupTarget{ref: ref, plannedSHA: sha, storeRef: m.localStoreMirrorRef(ref)})
	}
	return targets, nil
}

// localStoreMirrorRef maps an authoritative configured remote branch ref to the local
// ref-store mirror that shares the store with refs/heads branches.
func (m *manager) localStoreMirrorRef(ref string) string {
	branch, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok || branch == "" {
		return ""
	}
	return m.cfg.ServiceRemote().Tracking(branch)
}

func (m *manager) cleanupRemoteBranchRef(branch string) string {
	branch = strings.TrimSpace(branch)
	if strings.HasPrefix(branch, "refs/heads/") {
		return branch
	}
	// Configured targets are branch names: "team/main" is a branch, never a tracking ref to strip.
	if branch == "" || strings.HasPrefix(branch, "refs/") {
		return ""
	}
	return "refs/heads/" + branch
}

func resolvedIntegrationBranch(flow *gitflow.ResolvedGitFlow) string {
	if flow == nil {
		return ""
	}
	return flow.IntegrationBranch
}

func (m *manager) cleanupReleaseBranchProtected(branch string) bool {
	exact, _ := m.protectedBranchPolicy()
	return slices.Contains(exact, branch)
}

func (m *manager) validateCleanupWorktree(ctx context.Context, plan cleanupPlanBlocker, entries []git.WorktreeEntry, step releaseCleanupStep, allowDirty bool) bool {
	matches := make([]git.WorktreeEntry, 0, 1)
	for _, entry := range entries {
		if samePath(entry.Path, step.path) {
			matches = append(matches, entry)
		}
	}
	_, statErr := os.Stat(step.path)
	exists := statErr == nil
	if !exists && len(matches) == 0 {
		return true
	}
	if statErr != nil && !os.IsNotExist(statErr) {
		plan.block("worktree %s cannot be inspected", step.path)
		return false
	}
	if !exists || len(matches) != 1 {
		plan.block("worktree %s registration mismatch", step.path)
		return false
	}
	entry := matches[0]
	if entry.Locked || entry.HEAD != step.expectedSHA {
		plan.block("worktree %s identity mismatch or locked", step.path)
	}
	if step.branch == "" {
		if entry.Branch != "(detached)" {
			plan.block("worktree %s must be detached", step.path)
		}
	} else if entry.Branch != "refs/heads/"+step.branch {
		plan.block("worktree %s branch mismatch", step.path)
	}
	dirty, err := m.git.IsDirty(ctx, step.path)
	if err != nil {
		plan.block("worktree %s cleanliness check failed", step.path)
	} else if dirty && !allowDirty {
		plan.block("worktree %s is dirty", step.path)
	}
	return false
}

func validReleaseWorktreePath(releaseDir, service, path string) bool {
	return samePath(path, filepath.Join(releaseDir, "services", service)) || samePath(path, filepath.Join(releaseDir, ".work", service+"-finalize-integration"))
}

func samePath(a, b string) bool {
	aa, _ := filepath.Abs(filepath.Clean(a))
	bb, _ := filepath.Abs(filepath.Clean(b))
	return aa == bb
}
func (p *ReleaseCleanupPlan) block(format string, args ...any) {
	p.preview.Blockers = append(p.preview.Blockers, fmt.Sprintf(format, args...))
}
func (p *ReleaseCleanupPlan) finishFingerprint() {
	p.fingerprint = sha256.Sum256([]byte(fmt.Sprintf("%s|%x|%#v|%#v|%#v", p.preview.Remote, p.manifestDigest, p.preview.Selection, p.steps, p.repoPaths)))
}

// fingerprintAuthentic recomputes the digest from plan content so a caller
// that mutates an approved in-memory plan after planning is rejected.
func (p ReleaseCleanupPlan) fingerprintAuthentic() bool {
	clone := p
	clone.finishFingerprint()
	return clone.fingerprint == p.fingerprint
}
