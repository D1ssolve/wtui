package task

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/git"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

// cleanupPlanBlocker is implemented by cleanup plan types that accumulate
// non-destructive blocking reasons. Shared by release and task cleanup
// planners so target/worktree/safety validators stay single-source.
type cleanupPlanBlocker interface {
	block(format string, args ...any)
}

// TaskCleanupRequest selects the task cleanup scope. Planning is read-only; it
// authorizes nothing by itself. Close post-action authorization comes only from
// the durable on-disk proof the planner verifies per service.
type TaskCleanupRequest struct {
	TaskID                   string
	DeleteRemoteTaskBranches bool
}

// TaskCleanupRemoteCandidate reports a remote branch cleanup candidate.
type TaskCleanupRemoteCandidate struct {
	RepoPath    string
	Branch      string
	ExpectedSHA string
}

// TaskCleanupServicePreview reports per-service planning coverage and proof.
type TaskCleanupServicePreview struct {
	Name         string
	RepoPath     string
	Branch       string
	WorktreePath string
	Complete     bool
	ReleasedBy   string
}

// TaskCleanupPreview is the caller-facing, clone-safe view of the plan.
type TaskCleanupPreview struct {
	TaskID   string
	Services []TaskCleanupServicePreview
	Remote   []TaskCleanupRemoteCandidate
	// DeferredRemote lists remote branches whose remote tip diverges from the
	// proven source SHA. They are always retained, like Remote.
	DeferredRemote []TaskCleanupRemoteCandidate
	Blockers       []string
}

// taskCleanupProof records the verified identities authorizing one service's
// local cleanup: exact source SHA plus fresh merge-target SHAs, optionally
// backed by a released manifest.
type taskCleanupProof struct {
	Service       string
	RepoPath      string
	Branch        string
	SourceSHA     string
	IntegratedSHA string
	Targets       []releaseCleanupTarget
	ReleaseID     string
}

// TaskCleanupPlan is an immutable, non-serialized cleanup authorization.
// Local worktree removal and local branch retention steps exist only when
// every task service is proven complete and safe; otherwise the plan is
// blocked and carries reasons.
type TaskCleanupPlan struct {
	preview               TaskCleanupPreview
	proofs                []taskCleanupProof
	overrides             map[string]gitflow.TaskServiceOverride
	fingerprint           [32]byte
	steps                 []releaseCleanupStep
	closePostActionProofs []string
	trainPin              trainCleanupPin
	firstScope            func() (map[string]os.FileInfo, error)
}

func (p TaskCleanupPlan) Preview() TaskCleanupPreview { return cloneTaskCleanupPreview(p.preview) }

func (p TaskCleanupPlan) Fingerprint() [32]byte { return p.fingerprint }

func (p TaskCleanupPlan) Blocked() bool { return len(p.preview.Blockers) > 0 }

func cloneTaskCleanupPreview(src TaskCleanupPreview) TaskCleanupPreview {
	dst := src
	dst.Services = slices.Clone(src.Services)
	dst.Remote = slices.Clone(src.Remote)
	dst.DeferredRemote = slices.Clone(src.DeferredRemote)
	dst.Blockers = slices.Clone(src.Blockers)
	return dst
}

func (p *TaskCleanupPlan) block(format string, args ...any) {
	p.preview.Blockers = append(p.preview.Blockers, fmt.Sprintf(format, args...))
}

func (p *TaskCleanupPlan) finishFingerprint() {
	h := sha256.New()
	h.Write([]byte(p.preview.TaskID))
	h.Write([]byte{0})
	if p.trainPin.info == nil {
		h.Write([]byte{0})
	} else {
		h.Write([]byte{1})
		h.Write(p.trainPin.sum[:])
	}
	if len(p.overrides) != 0 {
		h.Write([]byte(digest(p.overrides)))
		h.Write([]byte{0})
	}
	for _, b := range p.preview.Blockers {
		h.Write([]byte(b))
		h.Write([]byte{0})
	}
	for _, s := range p.steps {
		h.Write([]byte{byte(s.kind)})
		h.Write([]byte(s.description))
		h.Write([]byte{0})
		h.Write([]byte(s.repoPath))
		h.Write([]byte{0})
		h.Write([]byte(s.remoteURL))
		h.Write([]byte{0})
		h.Write([]byte(s.path))
		h.Write([]byte{0})
		h.Write([]byte(s.branch))
		h.Write([]byte{0})
		h.Write([]byte(s.expectedSHA))
		h.Write([]byte{0})
		for _, tgt := range s.targets {
			h.Write([]byte(tgt.ref))
			h.Write([]byte{0})
			h.Write([]byte(tgt.plannedSHA))
			h.Write([]byte{0})
			h.Write([]byte(tgt.storeRef))
			h.Write([]byte{0})
			h.Write([]byte(tgt.integratedSHA))
			h.Write([]byte{0})
		}
	}
	for _, pr := range p.proofs {
		h.Write([]byte(pr.Service))
		h.Write([]byte{0})
		h.Write([]byte(pr.RepoPath))
		h.Write([]byte{0})
		h.Write([]byte(pr.Branch))
		h.Write([]byte{0})
		h.Write([]byte(pr.SourceSHA))
		h.Write([]byte{0})
		h.Write([]byte(pr.IntegratedSHA))
		h.Write([]byte{0})
		h.Write([]byte(pr.ReleaseID))
		h.Write([]byte{0})
		for _, tgt := range pr.Targets {
			h.Write([]byte(tgt.ref))
			h.Write([]byte{0})
			h.Write([]byte(tgt.plannedSHA))
			h.Write([]byte{0})
			h.Write([]byte(tgt.storeRef))
			h.Write([]byte{0})
			h.Write([]byte(tgt.integratedSHA))
			h.Write([]byte{0})
		}
	}
	for _, proofDigest := range p.closePostActionProofs {
		h.Write([]byte(proofDigest))
		h.Write([]byte{0})
	}
	copy(p.fingerprint[:], h.Sum(nil))
}

// fingerprintAuthentic recomputes the digest from plan content so a caller
// that mutates an approved in-memory plan after planning is rejected.
func (p TaskCleanupPlan) fingerprintAuthentic() bool {
	clone := p
	clone.finishFingerprint()
	return clone.fingerprint == p.fingerprint
}

// PlanTaskCleanup builds an evidence-based, mutation-free cleanup plan for a
// task. Every current task service must be proven complete (exact source SHA
// is an ancestor of all effective close targets) and safe (clean, unlocked,
// registered, operation-free, non-protected worktree) before local worktree
// and local branch steps are authorized. Feature tasks not proven by live
// production ancestry additionally require a valid released manifest covering
// the exact task/service/branch identity. Remote branches are deleted only when the
// request explicitly selects remote task branch deletion.
func (m *manager) PlanTaskCleanup(ctx context.Context, request TaskCleanupRequest) (TaskCleanupPlan, error) {
	m, err := m.forTask(ctx, request.TaskID)
	if err != nil {
		return TaskCleanupPlan{}, err
	}
	plan, err := m.planTaskCleanup(ctx, request, nil)
	if err == nil && !plan.Blocked() {
		root := m.taskDir(request.TaskID)
		steps := plan.steps
		// Capture at first execution: force may include existing extras, but a retry
		// of that approval must not recursively delete newly arrived files.
		plan.firstScope = sync.OnceValues(func() (map[string]os.FileInfo, error) { return cleanupDirectoryScope(root, steps) })
	}
	return plan, err
}

func (m *manager) buildTaskCleanupPlan(ctx context.Context, request TaskCleanupRequest, retry *TaskCleanupPlan) (TaskCleanupPlan, error) {
	plan := TaskCleanupPlan{preview: TaskCleanupPreview{TaskID: request.TaskID}, overrides: m.taskOverrides}
	if err := validateTaskID(request.TaskID); err != nil {
		return plan, err
	}
	pin, _, err := readTrainCleanupPin(m.taskDir(request.TaskID))
	if err != nil {
		return plan, fmt.Errorf("%w: read task train cleanup identity: %w", ErrTaskCleanupBlocked, err)
	}
	plan.trainPin = pin

	releases, err := m.loadTaskCleanupReleases(ctx, &plan)
	if err != nil {
		return plan, err
	}

	services, err := m.ListServices(ctx, request.TaskID)
	if err != nil {
		return plan, err
	}
	// A removed worktree no longer appears in ListServices. Restore its approved
	// identity for validation only; never infer that its branches were removed too.
	absent := map[string]string{}
	if retry != nil {
		for _, step := range retry.steps {
			if step.kind != cleanupTaskWorktree || slices.ContainsFunc(services, func(s domain.Service) bool { return s.WorktreePath == step.path }) {
				continue
			}
			if _, err := os.Lstat(step.path); !errors.Is(err, os.ErrNotExist) {
				return plan, fmt.Errorf("%w: cannot prove worktree %s absent", ErrTaskCleanupBlocked, step.path)
			}
			url, err := m.git.RemoteURL(ctx, step.repoPath, m.cfg.ServiceRemote().String())
			if err != nil {
				return plan, err
			}
			services = append(services, domain.Service{Name: filepath.Base(step.path), RepoPath: step.repoPath, Branch: step.branch, WorktreePath: step.path, RemoteURL: url})
			absent[step.path] = step.expectedSHA
		}
		slices.SortFunc(services, func(a, b domain.Service) int { return strings.Compare(a.Name, b.Name) })
	}
	for _, name := range slices.Sorted(maps.Keys(m.taskOverrides)) {
		if !filepath.IsLocal(name) || filepath.Base(name) != name || slices.ContainsFunc(services, func(s domain.Service) bool { return s.Name == name }) {
			continue
		}
		path := filepath.Join(m.taskDir(request.TaskID), name)
		if _, err := os.Lstat(path); err == nil {
			plan.block("service %s worktree %s is not a git worktree; restore the worktree or move its files out, then refresh", name, path)
		}
	}
	if len(services) == 0 {
		taskDir := m.taskDir(request.TaskID)
		_, statErr := os.Stat(taskDir)
		if statErr == nil {
			if _, err := os.Lstat(filepath.Join(taskDir, emptyTaskMarkerFileName)); errors.Is(err, os.ErrNotExist) {
				plan.block("task %s has no services and no proof it never enrolled one, so branches may remain; check them, then force cleanup (X)", request.TaskID)
			} else if err != nil {
				return plan, err
			} else if reason, err := m.emptyTaskLeftovers(ctx, request.TaskID, taskDir); err != nil {
				return plan, err
			} else if reason != "" {
				plan.block("%s", reason)
			}
		}
		plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupTaskDirectory, description: "remove task directory " + taskDir, path: taskDir, noop: os.IsNotExist(statErr)})
		plan.finishFingerprint()
		return plan, nil
	}

	type readyService struct {
		svc        domain.Service
		source     string
		integrated string
		targets    []releaseCleanupTarget
		release    string
	}
	ready := make([]readyService, 0, len(services))
	worktreesByRepo := make(map[string][]git.WorktreeEntry)

	for _, svc := range services {
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		blockersBefore := len(plan.preview.Blockers)
		previewSvc := TaskCleanupServicePreview{Name: svc.Name, RepoPath: svc.RepoPath, Branch: svc.Branch, WorktreePath: svc.WorktreePath}
		plan.preview.Services = append(plan.preview.Services, previewSvc)

		resolvedRepo, resolveErr := m.discoverer.Resolve(ctx, svc.Name)
		if resolveErr != nil {
			return plan, fmt.Errorf("task cleanup resolve service %s: %w", svc.Name, resolveErr)
		}
		if !samePath(resolvedRepo, svc.RepoPath) {
			plan.block("service %s repository mismatch", svc.Name)
			continue
		}
		entries, ok := worktreesByRepo[svc.RepoPath]
		if !ok {
			entries, err = m.git.ListWorktrees(ctx, svc.RepoPath)
			if err != nil {
				return plan, fmt.Errorf("task cleanup list worktrees for %s: %w", svc.Name, err)
			}
			worktreesByRepo[svc.RepoPath] = entries
		}

		if svc.Branch == "" {
			plan.block("service %s has no task branch", svc.Name)
			continue
		}
		// Authorization is exact task ownership, not the generic protected
		// policy: a valid task-owned hotfix is accepted, while unrelated or
		// release-namespace branches stay blocked (release prefixes win).
		if m.isCleanupProtectedBranch(ctx, svc.Branch, request.TaskID) {
			plan.block("service %s branch %s is protected or not an exact task-owned branch", svc.Name, svc.Branch)
			continue
		}

		removedSHA, removed := absent[svc.WorktreePath]
		local, err := m.git.BranchExists(ctx, svc.RepoPath, svc.Branch)
		if err != nil {
			return plan, err
		}
		var sourceSHA string
		if removed && !local {
			sourceSHA = removedSHA
		} else {
			sourceSHA, err = m.git.ResolveRef(ctx, svc.RepoPath, "refs/heads/"+svc.Branch)
		}
		if err != nil {
			return plan, err
		}
		if sourceSHA == "" {
			plan.block("service %s local branch %s missing", svc.Name, svc.Branch)
			continue
		}

		worktreeStep := releaseCleanupStep{kind: cleanupTaskWorktree, description: "remove task worktree " + svc.WorktreePath, repoPath: svc.RepoPath, path: svc.WorktreePath, branch: svc.Branch, expectedSHA: sourceSHA}
		if removed {
			for _, entry := range entries {
				if samePath(entry.Path, svc.WorktreePath) || entry.Branch == "refs/heads/"+svc.Branch {
					plan.block("removed worktree %s is still registered", svc.WorktreePath)
				}
			}
		} else {
			m.validateCleanupWorktree(ctx, &plan, entries, worktreeStep, retry != nil)
			m.validateTaskCleanupOperations(ctx, &plan, svc, retry != nil)
		}

		branchType := gitflow.DetectBranchType(svc.Branch, m.flow)
		closeRule := m.flow.RuleFor(svc.Name, branchType)
		if !m.checkCleanupPostActions(&plan, request.TaskID, svc, sourceSHA, closeRule) {
			continue
		}
		repoService := svc
		if removed {
			repoService.WorktreePath = svc.RepoPath
		}
		targetBranches, warning := m.effectiveMergeTargets(ctx, repoService, branchType, m.taskCleanupMergeTargetBranches(svc.Name, branchType))
		if warning != "" {
			plan.block("service %s target resolution failed: %s", svc.Name, warning)
		}
		refs := make([]string, 0, len(targetBranches))
		for _, target := range targetBranches {
			refs = append(refs, m.cleanupRemoteBranchRef(target))
		}

		if releaseID, blocked := taskCleanupBlockedByActiveRelease(releases, request.TaskID, svc.Name, svc.Branch); blocked {
			plan.block("task %s is an input to non-released release %s", request.TaskID, releaseID)
		}

		releaseID := ""
		ancestrySHA := sourceSHA
		integratedSHA := ""
		provenInProduction := false
		override, overridden := m.flow.TaskOverride(svc.Name)
		if overridden && (svc.Branch == override.Into || svc.Branch == override.ThenInto) {
			plan.block("service %s branch %s is a delivery target", svc.Name, svc.Branch)
			continue
		}
		requiresManifest := !overridden && branchType == gitflow.BranchTypeFeature && !taskCleanupReachesProduction(m.flow, refs)
		if requiresManifest && !taskCleanupHasReleaseProofCandidate(releases, request.TaskID, svc) {
			var productionErr error
			provenInProduction, productionErr = m.taskCleanupSourceReachesProduction(ctx, svc.RepoPath, sourceSHA)
			if productionErr != nil {
				return plan, productionErr
			}
		}
		if requiresManifest && !provenInProduction {
			var proofIntegrated string
			releaseID, proofIntegrated, err = m.validateTaskCleanupReleaseProof(ctx, &plan, releases, request.TaskID, svc, sourceSHA)
			if err != nil {
				return plan, err
			}
			if proofIntegrated != "" {
				integratedSHA = proofIntegrated
				ancestrySHA = proofIntegrated
			}
		}
		var targets []releaseCleanupTarget
		if closeRule.CloseStrategy == gitflow.CloseStrategyReviewRequest {
			// Review targets prove independently: live source ancestry when
			// present, otherwise authoritative merged-MR evidence per target.
			targets, err = m.resolveReviewCleanupTargets(ctx, &plan, repoService, refs, targetBranches, sourceSHA, "task branch "+svc.Branch)
			if err != nil {
				return plan, err
			}
			intoDeleted := overridden && closeRule.FollowUpInto != "" && len(targets) == 0 && len(plan.preview.Blockers) == blockersBefore
			// Multi-target proofs carry the integrated identity per target;
			// only a single-target proof also fills the service-level field.
			if len(targets) == 1 {
				integratedSHA = targets[0].integratedSHA
			}
			if overridden && (len(targets) == 1 || intoDeleted) {
				anchor := integratedSHA
				if anchor == "" {
					anchor = sourceSHA
				}
				// On retry the approved local branch may already be gone.
				// Its exact source and live review proof above still bind the
				// anchor; never substitute the current hotfix tip.
				if removed && !local {
					for _, proof := range retry.proofs {
						if proof.Service == svc.Name && proof.SourceSHA == sourceSHA && proof.IntegratedSHA != "" {
							anchor, integratedSHA = proof.IntegratedSHA, proof.IntegratedSHA
							if !intoDeleted {
								targets[0].integratedSHA = proof.IntegratedSHA
							}
						}
					}
				}
				if !removed || local {
					done, verified, blocker, err := m.serviceDelivered(ctx, repoService, closeRule)
					if err != nil {
						return plan, err
					}
					if !done || verified == "" {
						if blocker == "" {
							blocker = fmt.Sprintf("delivery of %.7s is not verified", anchor)
						}
						plan.block("service %s: %s", svc.Name, blocker)
						continue
					}
					if verified != anchor && intoDeleted {
						anchor, integratedSHA = verified, verified
					} else if verified != anchor {
						contained, err := m.git.IsAncestor(ctx, svc.RepoPath, verified, targets[0].plannedSHA)
						if err != nil {
							return plan, err
						}
						if !contained {
							plan.block("service %s primary merge changed", svc.Name)
							continue
						}
						anchor, integratedSHA, targets[0].integratedSHA = verified, verified, verified
					}
				}
				if target := closeRule.FollowUpInto; target != "" {
					// Include the final ref in the approval fingerprint and
					// execution-time guards, not in the deletion candidates.
					final, err := m.resolveCleanupTargets(ctx, &plan, svc.RepoPath, []string{m.cleanupRemoteBranchRef(target)}, anchor, "follow-up "+target)
					if err != nil {
						return plan, err
					}
					targets = append(targets, final...)
				}
			}
		} else {
			targets, err = m.resolveCleanupTargets(ctx, &plan, svc.RepoPath, refs, ancestrySHA, "task branch "+svc.Branch)
			if err != nil {
				return plan, err
			}
		}

		if len(plan.preview.Blockers) != blockersBefore {
			continue
		}
		plan.preview.Services[len(plan.preview.Services)-1].Complete = true
		plan.preview.Services[len(plan.preview.Services)-1].ReleasedBy = releaseID
		ready = append(ready, readyService{svc: svc, source: sourceSHA, integrated: integratedSHA, targets: targets, release: releaseID})
	}

	if len(plan.preview.Blockers) == 0 {
		for _, r := range ready {
			_, removed := absent[r.svc.WorktreePath]
			url, err := m.verifiedRepoPushURL(ctx, r.svc.Name, r.svc.RepoPath)
			if err != nil {
				return plan, fmt.Errorf("%w: %w", ErrTaskCleanupBlocked, err)
			}
			// This step survives remainder comparison even when the remote branch is gone.
			plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupTaskWorktree, description: "remove task worktree " + r.svc.WorktreePath, repoPath: r.svc.RepoPath, path: r.svc.WorktreePath, branch: r.svc.Branch, noop: removed, expectedSHA: r.source, remoteURL: url})
			local, err := m.git.BranchExists(ctx, r.svc.RepoPath, r.svc.Branch)
			if err != nil {
				return plan, err
			}
			plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupLocalTaskBranch, description: deleteLocalBranchReason("local task", r.svc.Branch), repoPath: r.svc.RepoPath, branch: r.svc.Branch, expectedSHA: r.source, integratedSHA: r.integrated, noop: !local, targets: r.targets, remoteURL: url})
			remoteSHA, err := m.git.RemoteRefSHAAt(ctx, r.svc.RepoPath, url, "refs/heads/"+r.svc.Branch)
			if err != nil {
				return plan, err
			}
			if remoteSHA != "" {
				candidate := TaskCleanupRemoteCandidate{RepoPath: r.svc.RepoPath, Branch: r.svc.Branch, ExpectedSHA: remoteSHA}
				if remoteSHA == r.source {
					plan.preview.Remote = append(plan.preview.Remote, candidate)
					if request.DeleteRemoteTaskBranches {
						plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupRemoteTaskBranch, description: "delete remote task branch " + r.svc.Branch, repoPath: r.svc.RepoPath, branch: r.svc.Branch, expectedSHA: r.source, integratedSHA: r.integrated, targets: r.targets, remoteURL: url})
					}
				} else {
					plan.preview.DeferredRemote = append(plan.preview.DeferredRemote, candidate)
				}
			}
			plan.proofs = append(plan.proofs, taskCleanupProof{Service: r.svc.Name, RepoPath: r.svc.RepoPath, Branch: r.svc.Branch, SourceSHA: r.source, IntegratedSHA: r.integrated, Targets: r.targets, ReleaseID: r.release})
		}
		taskDir := m.taskDir(request.TaskID)
		_, statErr := os.Stat(taskDir)
		plan.steps = append(plan.steps, releaseCleanupStep{kind: cleanupTaskDirectory, description: "remove task directory " + taskDir, path: taskDir, noop: os.IsNotExist(statErr)})
		slices.SortStableFunc(plan.steps, func(a, b releaseCleanupStep) int {
			if a.kind != b.kind {
				return int(a.kind) - int(b.kind)
			}
			return strings.Compare(a.description, b.description)
		})
	}
	plan.finishFingerprint()
	return plan, nil
}

// loadTaskCleanupReleases loads every release manifest, failing closed: any
// corrupt or unreadable manifest blocks planning because it could hide an
// active release input for the task.
func (m *manager) loadTaskCleanupReleases(ctx context.Context, plan *TaskCleanupPlan) ([]domain.Release, error) {
	root := m.releasesRootDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrReleaseManifestInvalid, err)
	}
	var releases []domain.Release
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() {
			continue
		}
		release, loadErr := m.loadReleaseManifestWithContext(ctx, entry.Name())
		switch {
		case loadErr == nil:
			releases = append(releases, release)
		case errors.Is(loadErr, ErrReleaseManifestInvalid):
			plan.block("release manifest %s is corrupt or unreadable", entry.Name())
		case errors.Is(loadErr, ErrReleaseNotFound):
		default:
			return nil, loadErr
		}
	}
	return releases, nil
}

// taskCleanupReachesProduction reports whether the resolved effective close
// targets include the production branch, in which case live ancestry proof
// against fresh production SHAs is sufficient and no released manifest is
// required.
func taskCleanupReachesProduction(flow *gitflow.ResolvedGitFlow, refs []string) bool {
	if flow == nil || flow.ProductionBranch == "" {
		return false
	}
	return slices.Contains(refs, "refs/heads/"+flow.ProductionBranch)
}

// taskCleanupSourceReachesProduction proves a legacy feature branch was
// integrated before release manifests existed.
func (m *manager) taskCleanupSourceReachesProduction(ctx context.Context, repoPath, sourceSHA string) (bool, error) {
	if m.flow == nil || m.flow.ProductionBranch == "" {
		return false, nil
	}
	productionSHA, err := m.git.RemoteRefSHA(ctx, repoPath, "refs/heads/"+m.flow.ProductionBranch)
	if err != nil || productionSHA == "" {
		return false, err
	}
	if err := m.git.EnsureCommit(ctx, repoPath, productionSHA); err != nil {
		return false, err
	}
	return m.git.IsAncestor(ctx, repoPath, sourceSHA, productionSHA)
}

func taskCleanupHasReleaseProofCandidate(releases []domain.Release, taskID string, svc domain.Service) bool {
	for _, release := range releases {
		if slices.Contains(release.TaskIDs, taskID) {
			return true
		}
		for _, releaseSvc := range release.Services {
			for _, feature := range releaseSvc.FeatureBranches {
				if feature.TaskID == taskID && feature.ServiceName == svc.Name && feature.Branch == svc.Branch {
					return true
				}
			}
		}
	}
	return false
}

func (m *manager) checkCleanupPostActions(plan *TaskCleanupPlan, taskID string, svc domain.Service, source string, rule gitflow.BranchTypeRule) bool {
	required := closePostActionsRequired(rule)
	if len(required) == 0 {
		return true
	}
	proof, proven, err := m.verifyClosePostActionProof(taskID, svc, source, required)
	switch {
	case err != nil:
		plan.block("service %s close post-actions proof unreadable: %v; restore the proof and retry cleanup", svc.Name, err)
	case !proven:
		plan.block("service %s close post-actions (%s) unproven: complete a successful close first", svc.Name, strings.Join(required, "/"))
	default:
		plan.closePostActionProofs = append(plan.closePostActionProofs, proof)
		return true
	}
	return false
}

// taskCleanupMergeTargetBranches resolves the branches task-cleanup must prove
// ancestry against, mirroring CloseTask and workflow guidance: review_request
// branch types must prove every configured ReviewTarget (a hotfix is not done
// until production and integration both contain the accepted merge), while
// merge strategies prove every MergeTargets entry. The integration branch is
// the fallback when the resolved rule carries no usable targets.
func (m *manager) taskCleanupMergeTargetBranches(service string, branchType gitflow.BranchType) []string {
	rule := m.flow.RuleFor(service, branchType)
	if rule.CloseStrategy == gitflow.CloseStrategyReviewRequest {
		if targets := appendUnique(nil, rule.ReviewTargets...); len(targets) > 0 {
			return targets
		}
	} else if len(rule.MergeTargets) > 0 {
		return rule.MergeTargets
	}
	return []string{resolvedIntegrationBranch(m.flow)}
}

func (m *manager) validateTaskCleanupOperations(ctx context.Context, plan *TaskCleanupPlan, svc domain.Service, allowDirty bool) {
	ops, err := m.git.OperationState(ctx, svc.WorktreePath)
	if err != nil {
		plan.block("worktree %s operation state unreadable", svc.WorktreePath)
	} else {
		for _, op := range ops {
			if op != domain.RepoStateClean {
				plan.block("worktree %s has active operation", svc.WorktreePath)
				break
			}
		}
	}
	status, err := m.git.RepoStatus(ctx, svc.WorktreePath)
	if err != nil {
		plan.block("worktree %s status unreadable", svc.WorktreePath)
	} else if !allowDirty && (len(status.ChangedEntries) > 0 || len(status.UntrackedPaths) > 0 || len(status.ConflictPaths) > 0) {
		plan.block("worktree %s is dirty", svc.WorktreePath)
	}
}

// validateTaskCleanupReleaseProof enforces the released-manifest gate for
// feature tasks that are release inputs and returns the proving release ID
// plus the manifest-proven integrated identity (the merged result SHA, distinct
// from the source head for squash/rebase merges). Any active non-released
// manifest blocks; released manifests must carry the exact
// task/service/branch identity, the MR source head matching the local branch
// tip, and the merge ref validated later as an ancestor of fresh close
// targets. Partial MR metadata blocks without fallback.
func (m *manager) validateTaskCleanupReleaseProof(ctx context.Context, plan *TaskCleanupPlan, releases []domain.Release, taskID string, svc domain.Service, sourceSHA string) (string, string, error) {
	proofRelease := ""
	integratedSHA := ""
	proven := false
	for _, release := range releases {
		involved := slices.Contains(release.TaskIDs, taskID)
		if !involved {
			for _, rSvc := range release.Services {
				for _, fb := range rSvc.FeatureBranches {
					if fb.TaskID == taskID && fb.ServiceName == svc.Name {
						involved = true
					}
				}
			}
		}
		if !involved {
			continue
		}
		dep := classifyCleanupDependency(release)
		if !dep.released {
			if dep.blocks {
				plan.block("task %s is an input to non-released release %s", taskID, release.ID)
			}
			continue
		}
		validateCleanupMappings(plan, m.cfg.TasksRoot, release)
		fb, found := taskCleanupFeatureIdentity(release, taskID, svc.Name, svc.Branch)
		if !found {
			plan.block("release %s lacks identity for task %s service %s", release.ID, taskID, svc.Name)
			continue
		}
		validateFeatureBranchMRCompleteness(plan, release.ID, fb)
		if featureBranchSourceIdentity(fb) != sourceSHA {
			plan.block("release %s feature identity mismatch for task %s service %s", release.ID, taskID, svc.Name)
			continue
		}
		for i := range release.Services {
			if release.Services[i].Name != svc.Name {
				continue
			}
			if err := m.validateCleanupReleaseSafety(ctx, plan, release.Services[i]); err != nil {
				return proofRelease, integratedSHA, err
			}
		}
		if proofRelease == "" {
			proofRelease = release.ID
			integratedSHA = fb.MergeRef
		}
		proven = true
	}
	if !proven {
		plan.block("task %s service %s requires released manifest proof: close targets stop before production", taskID, svc.Name)
	}
	return proofRelease, integratedSHA, nil
}

// mrBackedFeature reports whether the manifest row carries merge-request
// evidence and therefore must satisfy MR identity completeness rules.
func mrBackedFeature(fb domain.ReleaseFeatureBranch) bool {
	return fb.TaskMergeMRNumber != 0 || fb.TaskMergeStatus != ""
}

// featureBranchSourceIdentity returns the SHA the task branch tip must match:
// the MR source head for MR-backed manifests, the merge ref for legacy
// manifests whose merge ref was the branch tip at merge time.
func featureBranchSourceIdentity(fb domain.ReleaseFeatureBranch) string {
	if fb.TaskMergeHeadSHA != "" {
		return fb.TaskMergeHeadSHA
	}
	return fb.MergeRef
}

// validateFeatureBranchMRCompleteness blocks released-manifest rows whose
// proof-bearing identity is incomplete. MR-backed rows must record their
// source head SHA; every merged row must record the integrated merge ref.
func validateFeatureBranchMRCompleteness(blocker cleanupPlanBlocker, releaseID string, fb domain.ReleaseFeatureBranch) {
	if !fb.Merged || fb.MergeRef == "" {
		blocker.block("release %s feature branch %s lacks merge identity", releaseID, fb.Branch)
		return
	}
	if mrBackedFeature(fb) && fb.TaskMergeHeadSHA == "" {
		blocker.block("release %s feature branch %s lacks MR head identity", releaseID, fb.Branch)
	}
}

// resolveReviewCleanupTargets proves every configured review target of a
// review_request task branch independently. A target whose fresh remote tip
// contains the exact source head passes on live ancestry alone; otherwise
// exactly one authoritative merged MR for source->target must reconstruct
// the integrated result SHA, and that SHA must be contained in the fresh
// target. Each target records its own integrated SHA, so squash/rebase
// merges authorize cleanup without source ancestry in any target.
func (m *manager) resolveReviewCleanupTargets(ctx context.Context, plan *TaskCleanupPlan, svc domain.Service, refs, targetBranches []string, sourceSHA, label string) ([]releaseCleanupTarget, error) {
	targets := make([]releaseCleanupTarget, 0, len(refs))
	for i, ref := range refs {
		if ref == "" || i >= len(targetBranches) || targetBranches[i] == "" {
			plan.block("%s has invalid merge target", label)
			continue
		}
		targetSHA, err := m.git.RemoteRefSHA(ctx, svc.RepoPath, ref)
		if err != nil {
			return nil, err
		}
		if targetSHA == "" {
			// Both planners still require the delivered anchor in the final
			// ref. Only its deleted intermediate may be absent from guards.
			if o, ok := m.flow.TaskOverride(svc.Name); ok && len(refs) == 1 && o.ThenInto != "" && targetBranches[i] == o.Into {
				continue
			}
			plan.block("%s merge target %s is missing", label, ref)
			continue
		}
		if err := m.git.EnsureCommit(ctx, svc.RepoPath, targetSHA); err != nil {
			return nil, fmt.Errorf("%s merge target %s object unavailable: %w", label, ref, err)
		}
		contained, err := m.git.IsAncestor(ctx, svc.RepoPath, sourceSHA, targetSHA)
		if err != nil {
			return nil, err
		}
		if contained {
			targets = append(targets, releaseCleanupTarget{ref: ref, plannedSHA: targetSHA, storeRef: m.localStoreMirrorRef(ref)})
			continue
		}
		integratedSHA, err := m.reconstructMergedReviewEvidence(ctx, svc, sourceSHA, targetBranches[i])
		if err != nil {
			plan.block("%s is not contained in fresh merge target %s and no merged review evidence: %v", label, ref, err)
			continue
		}
		if err := m.git.EnsureCommit(ctx, svc.RepoPath, integratedSHA); err != nil {
			return nil, fmt.Errorf("%s merged review %s object unavailable: %w", label, integratedSHA, err)
		}
		mergedContained, err := m.git.IsAncestor(ctx, svc.RepoPath, integratedSHA, targetSHA)
		if err != nil {
			return nil, err
		}
		if !mergedContained {
			plan.block("%s merged review %s is not contained in fresh merge target %s", label, integratedSHA, ref)
			continue
		}
		targets = append(targets, releaseCleanupTarget{ref: ref, plannedSHA: targetSHA, storeRef: m.localStoreMirrorRef(ref), integratedSHA: integratedSHA})
	}
	return targets, nil
}

// reconstructMergedReviewEvidence rebuilds authoritative merged-review proof
// from forge history plus the numbered MR detail, so cleanup planning works on
// a fresh manager with no in-memory merge state. Unrelated history rows are
// ignored; ambiguous, drifted, or incomplete evidence never authorizes cleanup.
func (m *manager) reconstructMergedReviewEvidence(ctx context.Context, svc domain.Service, sourceSHA, targetBranch string) (string, error) {
	client, err := m.forgeClientForService(ctx, svc)
	if err != nil {
		return "", err
	}
	history, ok := client.(forge.HistoryClient)
	if !ok {
		return "", errors.New("forge does not support MR history")
	}
	remoteURL, err := m.git.RemoteURL(ctx, svc.RepoPath, m.cfg.ServiceRemote().String())
	if err != nil {
		return "", fmt.Errorf("resolve forge remote for %s: %w", svc.Name, err)
	}
	repo := forge.ExtractRepoPath(remoteURL)
	if repo == "" {
		return "", fmt.Errorf("resolve repository path for %s: remote URL %q is not parseable", svc.Name, remoteURL)
	}
	rows, err := history.MRHistory(ctx, svc.Branch, repo)
	if err != nil {
		return "", err
	}
	matches := make([]forge.MRInfo, 0, 1)
	for _, row := range rows {
		if row.SourceBranch != svc.Branch || row.TargetBranch != targetBranch {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(row.State), "merged") {
			params := forge.MergeMRParams{Repo: repo, Number: row.Number, ExpectedHeadSHA: sourceSHA, ExpectedTargetBranch: targetBranch, Method: m.mergeMethodForBranch(svc.Name, svc.Branch)}
			proofs, _, err := m.readDirectMergeProofs(params)
			if err != nil {
				return "", err
			}
			if len(proofs) != 0 {
				detail, err := client.MRReadinessByNumber(ctx, row.Number, repo, svc.WorktreePath)
				if err != nil {
					return "", err
				}
				reconciled, err := m.reconcileDirectMR(ctx, svc.RepoPath, params.Method, &detail)
				if err != nil {
					return "", err
				}
				if reconciled {
					matches = append(matches, row)
				}
			}
			continue
		}
		matches = append(matches, row)
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no merged review MR for %s -> %s", svc.Branch, targetBranch)
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("ambiguous merged review history for %s -> %s", svc.Branch, targetBranch)
	}
	detail, err := client.MRReadinessByNumber(ctx, matches[0].Number, repo, svc.WorktreePath)
	if err != nil {
		return "", err
	}
	if _, err := m.reconcileDirectMR(ctx, svc.RepoPath, m.mergeMethodForBranch(svc.Name, svc.Branch), &detail); err != nil {
		return "", err
	}
	if detail.Number != matches[0].Number || detail.SourceBranch != svc.Branch || detail.TargetBranch != targetBranch {
		return "", fmt.Errorf("merged review MR !%d identity changed", matches[0].Number)
	}
	if !strings.EqualFold(strings.TrimSpace(detail.State), "merged") {
		return "", fmt.Errorf("review MR !%d is %s, want merged", detail.Number, detail.State)
	}
	if detail.HeadSHA != sourceSHA {
		return "", fmt.Errorf("review MR !%d head %s does not match source %s", detail.Number, detail.HeadSHA, sourceSHA)
	}
	mergedSHA := strings.TrimSpace(detail.MergedSHA)
	if mergedSHA == "" {
		return "", fmt.Errorf("merged review MR !%d has no merge SHA", detail.Number)
	}
	return mergedSHA, nil
}

func taskCleanupFeatureIdentity(release domain.Release, taskID, serviceName, branch string) (domain.ReleaseFeatureBranch, bool) {
	for _, rSvc := range release.Services {
		if rSvc.Name != serviceName {
			continue
		}
		for _, fb := range rSvc.FeatureBranches {
			if fb.TaskID == taskID && fb.ServiceName == serviceName && fb.Branch == branch {
				return fb, true
			}
		}
	}
	return domain.ReleaseFeatureBranch{}, false
}
