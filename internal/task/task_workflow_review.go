package task

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

// serviceDelivered returns an anchor only once the primary review is proven.
// A pending follow-up keeps that anchor, never the moving tip of its source.
func (m *manager) serviceDelivered(ctx context.Context, svc domain.Service, rule gitflow.BranchTypeRule) (delivered bool, anchor string, blocker string, err error) {
	if len(rule.ReviewTargets) != 1 {
		return false, "", "", ErrNoMergeTargets
	}
	source, target := rule.ReviewTargets[0], rule.FollowUpInto
	if err := m.git.Fetch(ctx, svc.RepoPath); err != nil {
		return false, "", "", err
	}
	head, err := m.git.ResolveRef(ctx, svc.RepoPath, "refs/heads/"+svc.Branch)
	if err != nil {
		return false, "", "", err
	}
	if head == "" {
		return false, "", "", errors.New("missing task branch head")
	}
	sourceExists, err := m.git.RemoteBranchExists(ctx, svc.RepoPath, source)
	if err != nil {
		return false, "", "", err
	}
	if !sourceExists && target == "" {
		return false, "", "", fmt.Errorf("%w: %s; restore the review target and refresh", ErrRemoteBranchNotFound, source)
	}
	var contained bool
	if sourceExists {
		contained, err = m.git.IsAncestor(ctx, svc.RepoPath, head, m.cfg.ServiceRemote().Tracking(source))
		if err != nil {
			return false, "", "", err
		}
	}
	// A numbered primary merge is stronger evidence than ancestry: the
	// release might contain the task head but not the merge resolution.
	if (sourceExists && !contained) || (target != "" && len(m.forgeClients) > 0) {
		client, repo, err := m.serviceForgeTarget(ctx, svc)
		if err != nil {
			return false, "", "", err
		}
		history, ok := client.(forge.HistoryClient)
		if !ok {
			return false, "", "", errors.New("forge does not support MR history")
		}
		rows, err := history.MRHistory(ctx, svc.Branch, repo)
		if err != nil {
			return false, "", "", err
		}
		state, sha, err := m.reviewEvidence(ctx, svc, source, repo, client, rows, !sourceExists)
		if err != nil {
			return false, "", "", err
		}
		if state == reviewCloseVerified || state == reviewCloseAnchor {
			anchor = sha
		}
	}
	if anchor == "" {
		if sourceExists && !contained {
			return false, "", "", nil
		}
		anchor = head
	}
	if target == "" {
		return true, anchor, "", nil
	}
	done, err := m.anchorContained(ctx, svc, anchor, target)
	if err == nil && !done && !sourceExists {
		return false, "", fmt.Sprintf("follow-up source %s no longer exists on %s; merge the work into %s manually, then refresh", source, m.cfg.ServiceRemote(), target), nil
	}
	return done, anchor, "", err
}

// A deleted ref can survive fetch in the tracking namespace.
func (m *manager) anchorContained(ctx context.Context, svc domain.Service, anchor, target string) (bool, error) {
	exists, err := m.git.RemoteBranchExists(ctx, svc.RepoPath, target)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, fmt.Errorf("%w: %s", ErrRemoteBranchNotFound, target)
	}
	return m.git.IsAncestor(ctx, svc.RepoPath, anchor, m.cfg.ServiceRemote().Tracking(target))
}

func (m *manager) inspectOverride(ctx context.Context, svc domain.Service, rule gitflow.BranchTypeRule, pins map[taskTrainKey]taskTrainPin) ServiceMergeInspection {
	item := ServiceMergeInspection{ServiceName: svc.Name}
	source := rule.ReviewTargets[0]
	var followPin *taskTrainPin
	for _, pin := range pins {
		if pin.Service != svc.Name {
			continue
		}
		if pin.Target == rule.FollowUpInto && pin.Source == source {
			followPin = &pin
			continue
		}
		primary := m.inspectPinnedTaskTrain(ctx, svc, pin)
		if primary.Status != "merged" || rule.FollowUpInto == "" {
			return primary
		}
	}
	done, anchor, blocker, err := m.serviceDelivered(ctx, svc, rule)
	if followPin != nil && err == nil && blocker == "" {
		// The source is a remote hotfix, not a local task worktree.
		// Verify the recorded number and head even if a replacement MR
		// has since delivered the anchor.
		pin := *followPin
		client, repo, e := m.serviceForgeTarget(ctx, svc)
		if e == nil && (repo != pin.Repo || client.Provider() != forge.ForgeProviderGitLab) {
			e = errors.New("recorded follow-up repository changed")
		}
		if e == nil {
			item.MR, e = client.MRReadinessByNumber(ctx, pin.Number, repo, svc.WorktreePath)
		}
		if e == nil && item.MR.Number == pin.Number && item.MR.HeadSHA == pin.Head && item.MR.SourceBranch == pin.Source && item.MR.TargetBranch == pin.Target && openMRState(item.MR.State) {
			item.followUp = &FollowUpPlan{Source: pin.Source, Target: pin.Target}
			item.Status, item.NextAction = "waiting", "check the recorded merge train; refresh"
			return item
		}
		if e == nil {
			e = validateMergedTaskMRIdentity(item.MR, pin.Source, forge.MRReadiness{Number: pin.Number, HeadSHA: pin.Head, TargetBranch: pin.Target})
		}
		if e == nil {
			e = m.verifyMergedTaskMRContained(ctx, svc, item.MR.MergedSHA, pin.Target)
		}
		if e != nil {
			return failedWorkflowInspection(item, e, "inspect the recorded train in forge")
		}
		if !done {
			err = followUpNotContained(pin.Number, pin.Target, anchor)
		}
	}
	switch {
	case err != nil:
		return failedWorkflowInspection(item, err, "inspect task delivery in forge; refresh")
	case blocker != "":
		item.Status, item.Blockers = "blocked", []string{blocker}
		item.NextAction = "merge the work into " + rule.FollowUpInto + " manually, then refresh"
	case done:
		item.Status = "merged"
	case anchor == "":
		item = m.inspectWorkflowReviewMR(ctx, svc, source)
		if item.Status == "merged" && rule.FollowUpInto != "" {
			return failedWorkflowInspection(item, errors.New("primary review changed during inspection"), "refresh to verify the follow-up")
		}
	default:
		leg := FollowUpPlan{Source: source, Target: rule.FollowUpInto}
		item, err = m.inspectFollowUp(ctx, svc, leg, anchor)
		if err != nil {
			item.Status, item.Blockers = "failed", []string{err.Error()}
			item.NextAction = "check the follow-up MR in forge; refresh"
		}
	}
	return item
}

func (m *manager) inspectFollowUp(ctx context.Context, svc domain.Service, leg FollowUpPlan, anchor string) (ServiceMergeInspection, error) {
	item := ServiceMergeInspection{ServiceName: svc.Name, followUp: &leg, anchor: anchor, Status: "no_mr"}
	client, repo, err := m.serviceForgeTarget(ctx, svc)
	if err != nil {
		return item, err
	}
	history, ok := client.(forge.HistoryClient)
	if !ok {
		return item, errors.New("forge does not support MR history")
	}
	rows, err := history.MRHistory(ctx, leg.Source, repo)
	if err != nil {
		return item, err
	}
	active, _ := matchTargetMRs(rows, leg.Source, leg.Target)
	var merged int
	for _, row := range active {
		if !openMRState(row.State) && !mergedMRState(row.State) {
			continue
		}
		mr, err := client.MRReadinessByNumber(ctx, row.Number, repo, svc.WorktreePath)
		if err != nil {
			return item, err
		}
		if row.Number <= 0 || mr.Number != row.Number || mr.SourceBranch == "" || mr.TargetBranch == "" || mr.HeadSHA == "" || reviewMRDriftBlocker(mr, leg.Source, leg.Target) != "" {
			return item, fmt.Errorf("follow-up MR !%d identity changed; expected %s -> %s", row.Number, leg.Source, leg.Target)
		}
		if mergedMRState(mr.State) {
			contains, err := m.git.IsAncestor(ctx, svc.RepoPath, anchor, mr.HeadSHA)
			if err != nil {
				return item, err
			}
			if contains {
				merged = mr.Number
			}
			continue
		}
		if !openMRState(mr.State) || !openMRState(row.State) {
			return item, fmt.Errorf("follow-up MR !%d state changed; refresh", row.Number)
		}
		if item.MR.Number != 0 {
			return item, fmt.Errorf("several open MRs from %s into %s; close the extras", leg.Source, leg.Target)
		}
		if mr.URL == "" {
			mr.URL = row.URL
		}
		item.MR = mr
	}
	if merged != 0 {
		return item, followUpNotContained(merged, leg.Target, anchor)
	}
	if item.MR.Number == 0 {
		return item, nil
	}
	if err := m.checkFollowUpHead(ctx, svc, leg, item.MR); err != nil {
		return item, err
	}
	item.Blockers, item.NextAction = item.MR.Blockers, item.MR.NextAction
	switch {
	case item.MR.Ready && len(item.Blockers) == 0:
		item.Status = "ready"
	case len(item.Blockers) == 0 || waitingBlockers(item.Blockers):
		item.Status = "waiting"
	default:
		item.Status = "blocked"
	}
	return item, nil
}

func followUpNotContained(number int, target, anchor string) error {
	return fmt.Errorf("follow-up MR !%d merged but %s does not contain %.7s; refresh after fetch", number, target, anchor)
}

func (m *manager) checkFollowUpHead(ctx context.Context, svc domain.Service, leg FollowUpPlan, mr forge.MRReadiness) error {
	tip, err := m.git.ResolveRef(ctx, svc.RepoPath, m.cfg.ServiceRemote().Tracking(leg.Source))
	if err != nil {
		return err
	}
	live, err := m.git.RemoteRefSHA(ctx, svc.RepoPath, "refs/heads/"+leg.Source)
	if err != nil {
		return err
	}
	if tip == "" || live != tip || tip != mr.HeadSHA || mr.SourceBranch != leg.Source || mr.TargetBranch != leg.Target {
		return fmt.Errorf("follow-up MR !%d does not match %s at %.7s -> %s", mr.Number, leg.Source, tip, leg.Target)
	}
	return nil
}

// inspectWorkflowReviewMR mirrors the readiness classification in mr_merge.go,
// limited to review_request services so workflow guidance never touches the
// forge for direct_merge or none strategies. MRReadiness selects by source
// branch only, so a reported MR whose source or target drifts from the
// configured review target is blocked instead of merge-ready. When no open MR
// exists, exact MR history is consulted so an externally merged MR
// (squash/rebase included) is recognized as merged instead of missing.
func (m *manager) inspectWorkflowReviewMR(ctx context.Context, svc domain.Service, reviewTarget string) ServiceMergeInspection {
	item := ServiceMergeInspection{ServiceName: svc.Name}
	if m.hasServiceRule(svc) && m.branchRule(svc.Name, svc.Branch).CloseStrategy != gitflow.CloseStrategyReviewRequest {
		item.Status = "blocked"
		item.Blockers = []string{"service workflow does not close by MR"}
		return item
	}
	client, clientErr := m.forgeClientForService(ctx, svc)
	if clientErr != nil {
		return failedWorkflowInspection(item, clientErr, "inspect configured remote URL and forge provider configuration")
	}
	repo := forge.ExtractRepoPath(svc.RemoteURL)
	if repo == "" {
		return failedWorkflowInspection(item, fmt.Errorf("resolve repository path for %s: remote URL %q is not parseable", svc.Name, svc.RemoteURL), "correct the service remote URL; refresh workflow")
	}
	var readErr error
	item.MR, readErr = client.MRReadiness(ctx, svc.Branch, repo, svc.WorktreePath)
	item.Blockers = append([]string(nil), item.MR.Blockers...)
	switch {
	case readErr != nil:
		return failedWorkflowInspection(item, readErr, "inspect MR readiness in forge and CLI diagnostics; refresh")
	case item.MR.Number == 0:
		item = m.reconcileMergedReviewMR(ctx, svc, client, repo, reviewTarget, item)
	default:
		if drift := reviewMRDriftBlocker(item.MR, svc.Branch, reviewTarget); drift != "" {
			item.Status = "blocked"
			item.Blockers = append(item.Blockers, drift)
			item.NextAction = "inspect MR source/target in forge; select the correct MR"
			if item.MR.SourceBranch == "" || item.MR.SourceBranch == svc.Branch {
				item.NextAction = "correct MR target to " + reviewTarget + " in forge; refresh"
			}
			break
		}
		if _, err := m.reconcileDirectMR(ctx, svc.RepoPath, m.mergeMethodForBranch(svc.Name, svc.Branch), &item.MR); err != nil {
			return failedWorkflowInspection(item, err, "inspect saved merge proof and configured remote push destination")
		}
		item.Blockers = append([]string(nil), item.MR.Blockers...)
		item.NextAction = item.MR.NextAction
		switch {
		case mergedMRState(item.MR.State) && m.usesGitLabTrain(client):
			item = m.reconcileMergedReviewMR(ctx, svc, client, repo, reviewTarget, item)
		case mergedMRState(item.MR.State):
			item.Status = "merged"
			item.NextAction = ""
		case item.MR.Ready:
			item.Status = "ready"
		case waitingBlockers(item.Blockers):
			item.Status = "waiting"
		default:
			item.Status = "blocked"
		}
	}
	return m.checkOverrideDeliveryTarget(ctx, svc, item)
}

// Both a numbered train and an ordinary forge lookup can report a historical
// merge after the target disappeared. A two-leg route instead proves delivery
// at its final branch in serviceDelivered, even if the intermediate is gone.
func (m *manager) checkOverrideDeliveryTarget(ctx context.Context, svc domain.Service, item ServiceMergeInspection) ServiceMergeInspection {
	o, ok := m.taskOverrides[svc.Name]
	if !ok || o.ThenInto != "" || item.Status != "merged" {
		return item
	}
	exists, err := m.git.RemoteBranchExists(ctx, svc.RepoPath, o.Into)
	if err != nil {
		return failedWorkflowInspection(item, err, "check remote access and refresh")
	}
	if !exists {
		return failedWorkflowInspection(item, fmt.Errorf("%w: %s", ErrRemoteBranchNotFound, o.Into), "restore the review target and refresh")
	}
	return item
}

// reconcileMergedReviewMR recovers an inspection whose open-MR lookup found
// nothing by consulting exact MR history: at most one active MR for
// branch→reviewTarget may exist, and its authoritative numbered detail must
// prove an external merge. Fails closed: ambiguity, unmerged state, identity
// drift, a stale head, or an unproven merged SHA fails the service; a forge
// without history support or no matching MR keeps the honest no_mr.
func (m *manager) reconcileMergedReviewMR(ctx context.Context, svc domain.Service, client forge.ForgeClient, repo, reviewTarget string, item ServiceMergeInspection) ServiceMergeInspection {
	fail := func(err error) ServiceMergeInspection {
		return failedWorkflowInspection(item, err, "inspect numbered MR in forge and repository; refresh")
	}
	history, ok := client.(forge.HistoryClient)
	if !ok {
		item.Status = "no_mr"
		item.NextAction = "inspect forge history; press C only if an MR is needed"
		return item
	}
	rows, err := history.MRHistory(ctx, svc.Branch, repo)
	if err != nil {
		return fail(withRecovery(fmt.Errorf("read MR history for %s: %w", svc.Branch, err), "inspect MR history in forge; restore CLI access"))
	}
	active, _ := matchTargetMRs(rows, svc.Branch, reviewTarget)
	switch {
	case len(active) == 0:
		item.Status = "no_mr"
		return item
	case len(active) > 1:
		return fail(withRecovery(fmt.Errorf("ambiguous MR history for %s -> %s: %d active MRs", svc.Branch, reviewTarget, len(active)), "resolve duplicate active MRs in forge; refresh"))
	}
	if item.MR.Number != 0 && active[0].Number != item.MR.Number {
		return fail(fmt.Errorf("MR history returned !%d, want !%d", active[0].Number, item.MR.Number))
	}
	item.MR = forge.MRReadiness{Number: active[0].Number, URL: active[0].URL, SourceBranch: active[0].SourceBranch, TargetBranch: active[0].TargetBranch}
	mr, err := client.MRReadinessByNumber(ctx, active[0].Number, repo, svc.WorktreePath)
	if err != nil {
		return fail(withRecovery(err, "inspect numbered MR in forge; restore detail access"))
	}
	if m.usesGitLabTrain(client) && mr.Number != active[0].Number {
		return fail(fmt.Errorf("numbered MR returned !%d, want !%d", mr.Number, active[0].Number))
	}
	item.MR = mr
	if item.MR.Number == 0 {
		item.MR.Number = active[0].Number
	}
	if item.MR.URL == "" {
		item.MR.URL = active[0].URL
	}
	if _, err := m.reconcileDirectMR(ctx, svc.RepoPath, m.mergeMethodForBranch(svc.Name, svc.Branch), &mr); err != nil {
		return fail(withRecovery(err, "inspect saved merge proof and configured remote push destination"))
	}
	currentSHA, err := m.resolveFreshSourceSHA(ctx, svc)
	if err != nil {
		return fail(err)
	}
	if err := validateMergedReviewMRIdentity(mr, svc, reviewTarget, currentSHA); err != nil {
		return fail(err)
	}
	if err := m.verifyMergedTaskMRContained(ctx, svc, mr.MergedSHA, mr.TargetBranch); err != nil {
		return fail(err)
	}
	item.MR = mr
	if item.MR.URL == "" {
		item.MR.URL = active[0].URL
	}
	item.Blockers = nil
	item.Status = "merged"
	return item
}

func (m *manager) usesGitLabTrain(client forge.ForgeClient) bool {
	return client.Provider() == forge.ForgeProviderGitLab && m.cfg.Forge != nil && m.cfg.Forge.MergeQueue
}

// validateMergedReviewMRIdentity fails closed unless the authoritative merged
// MR matches the service branch, the review target, and the fresh
// current-source tip exactly. An external squash/rebase merge rewrites
// history, so source ancestry proves nothing here: only the exact head that
// was merged, still the current source, guarantees no successor commit is
// left unmerged.
func validateMergedReviewMRIdentity(mr forge.MRReadiness, svc domain.Service, reviewTarget, currentSHA string) error {
	if !strings.EqualFold(strings.TrimSpace(mr.State), "merged") {
		return withRecovery(fmt.Errorf("MR !%d state is %q, not merged", mr.Number, mr.State), "inspect MR state in forge; merge intended work if still open")
	}
	if mr.SourceBranch != svc.Branch {
		return withRecovery(fmt.Errorf("merged MR !%d source is %s, want %s", mr.Number, mr.SourceBranch, svc.Branch), "inspect MR source in forge; select the correct MR")
	}
	if reviewTarget == "" || mr.TargetBranch != reviewTarget {
		if reviewTarget == "" {
			return withRecovery(fmt.Errorf("merged MR !%d targets %s, want %s", mr.Number, mr.TargetBranch, reviewTarget), "configure the review target; inspect MR delivery in forge")
		}
		return withRecovery(fmt.Errorf("merged MR !%d targets %s, want %s", mr.Number, mr.TargetBranch, reviewTarget), "check configured target "+reviewTarget+" and MR delivery in forge")
	}
	if mr.HeadSHA == "" {
		return withRecovery(fmt.Errorf("merged MR !%d has no head SHA", mr.Number), "inspect MR head metadata in forge; refresh numbered detail")
	}
	if mr.HeadSHA != currentSHA {
		return &recoveryError{
			err:         fmt.Errorf("merged MR !%d head %s does not match current source %s", mr.Number, mr.HeadSHA, currentSHA),
			explanation: fmt.Sprintf("MR !%d covers a different source commit (merged %.8s, current %.8s)", mr.Number, mr.HeadSHA, currentSHA),
			action:      "compare " + svc.Branch + " with " + reviewTarget + "; create and merge a follow-up MR for intended remaining changes, then press r",
		}
	}
	if strings.TrimSpace(mr.MergedSHA) == "" {
		return withRecovery(fmt.Errorf("merged MR !%d has no merged SHA", mr.Number), "inspect merge SHA in forge; restore missing evidence")
	}
	return nil
}
