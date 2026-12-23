package task

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

type TaskMergeInspection struct {
	TaskID   string
	Services []ServiceMergeInspection
}

type MRSelection struct {
	Number       int
	TargetBranch string
	HeadSHA      string
}

type ServiceMergeInspection struct {
	followUp    *FollowUpPlan
	anchor      string
	ServiceName string
	Status      string
	MR          forge.MRReadiness
	Blockers    []string
	NextAction  string
	Explanation string
}

type TaskMergeResult struct {
	TaskID  string
	Merged  []string
	Queued  []string
	Skipped []string
	Steps   []string
	Errs    map[string]error
	// TrackerWarning is set when the tracker update failed; the next M retries it.
	TrackerWarning string

	delivery []string // service@task-head per merged service, for tracker idempotence
}

func (m *manager) InspectTaskMerge(ctx context.Context, taskID string) (TaskMergeInspection, error) {
	m, err := m.forTask(ctx, taskID)
	if err != nil {
		return TaskMergeInspection{}, err
	}
	inspection, _, err := m.inspectTaskMerge(ctx, taskID)
	return inspection, err
}

func (m *manager) inspectTaskMerge(ctx context.Context, taskID string) (TaskMergeInspection, map[string]domain.Service, error) {
	services, err := m.ListServices(ctx, taskID)
	if err != nil {
		return TaskMergeInspection{}, nil, err
	}
	pins, err := m.loadTaskTrainPins(taskID)
	if err != nil {
		return TaskMergeInspection{}, nil, err
	}

	inspection := TaskMergeInspection{TaskID: taskID, Services: make([]ServiceMergeInspection, len(services))}
	hotfixRows := make([][]ServiceMergeInspection, len(services))
	servicesByName := make(map[string]domain.Service, len(services))
	for _, svc := range services {
		servicesByName[svc.Name] = svc
	}
	for _, pin := range pins {
		if _, found := servicesByName[pin.Service]; !found {
			return TaskMergeInspection{}, nil, fmt.Errorf("service %s for recorded train MR !%d is missing", pin.Service, pin.Number)
		}
	}
	sem := make(chan struct{}, m.concurrency())
	var wg sync.WaitGroup
	for i, svc := range services {
		i, svc := i, svc
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if m.branchRule(svc.Name, svc.Branch).FollowUpInto != "" {
				inspection.Services[i] = m.inspectOverride(ctx, svc, m.branchRule(svc.Name, svc.Branch), pins)
				return
			}
			if pin, stale := m.staleTaskTrainPin(svc, pins); stale {
				inspection.Services[i] = m.inspectPinnedTaskTrain(ctx, svc, pin)
				return
			}
			if m.isMultiTargetReview(svc.Name, svc.Branch) {
				rows, err := m.inspectHotfixMRs(ctx, svc, pins)
				if err != nil {
					item := ServiceMergeInspection{ServiceName: svc.Name}
					if len(rows) > 0 {
						item = rows[0]
					} else {
						item.MR.TargetBranch = strings.Join(m.branchRule(svc.Name, svc.Branch).ReviewTargets, ", ")
					}
					rows = []ServiceMergeInspection{failedWorkflowInspection(item, err, "inspect hotfix MR history and repository; refresh")}
				}
				hotfixRows[i] = rows
				return
			}

			target := m.reviewTarget(svc.Name, svc.Branch)
			if pin, found := pins[taskTrainKey{svc.Name, target}]; found {
				inspection.Services[i] = m.inspectPinnedTaskTrain(ctx, svc, pin)
			} else {
				inspection.Services[i] = m.inspectWorkflowReviewMR(ctx, svc, target)
			}
		}()
	}
	wg.Wait()
	var flattened []ServiceMergeInspection
	for i, item := range inspection.Services {
		if hotfixRows[i] != nil {
			flattened = append(flattened, hotfixRows[i]...)
		} else {
			flattened = append(flattened, item)
		}
	}
	inspection.Services = flattened

	return inspection, servicesByName, nil
}

func (m *manager) MergeTaskMRs(ctx context.Context, taskID string) (TaskMergeResult, error) {
	return m.mergeTaskMRs(ctx, taskID, "")
}

func (m *manager) MergeServiceMR(ctx context.Context, taskID, serviceName string, selection ...MRSelection) (TaskMergeResult, error) {
	return m.mergeTaskMRs(ctx, taskID, serviceName, selection...)
}

func (m *manager) mergeTaskMRs(ctx context.Context, taskID, serviceName string, selection ...MRSelection) (TaskMergeResult, error) {
	unlock, err := m.lockTask(ctx, taskID)
	if err != nil {
		return TaskMergeResult{TaskID: taskID}, err
	}
	defer unlock()
	m, err = m.forTask(ctx, taskID)
	if err != nil {
		return TaskMergeResult{TaskID: taskID}, err
	}
	tf, err := m.gateTaskAction(ctx, taskID, gitflow.EventActionMergeReviews)
	if err != nil {
		return TaskMergeResult{TaskID: taskID}, err
	}
	result, err := m.mergeTaskReviews(ctx, taskID, serviceName, selection...)
	if err == nil {
		err = m.afterTaskAction(ctx, tf, gitflow.EventActionMergeReviews, nil)
	}
	if err == nil && serviceName == "" && len(result.Merged) > 0 && len(result.Skipped)+len(result.Queued)+len(result.Errs) == 0 && m.tracker != nil {
		issue := m.taskIssue(ctx, m.taskDir(taskID))
		ready, warning := m.trackerDeliveryReady(ctx, taskID, issue)
		if ready {
			warning = m.syncTrackerDelivery(ctx, taskID, issue, result.delivery)
		}
		if warning != "" {
			result.TrackerWarning = warning
			result.Steps = append(result.Steps, warning)
		}
	}
	return result, err
}

func (m *manager) mergeTaskReviews(ctx context.Context, taskID, serviceName string, selection ...MRSelection) (TaskMergeResult, error) {
	if len(selection) > 1 {
		return TaskMergeResult{}, errors.New("select exactly one MR")
	}
	inspection, services, err := m.inspectTaskMerge(ctx, taskID)
	if err != nil {
		return TaskMergeResult{}, err
	}

	result := TaskMergeResult{TaskID: taskID, Errs: make(map[string]error)}
	matched := len(selection) == 0
	for _, item := range inspection.Services {
		if serviceName != "" && item.ServiceName != serviceName {
			continue
		}
		if len(selection) > 0 {
			selected := selection[0]
			if item.MR.Number != selected.Number {
				continue
			}
			matched = true
			if selected.HeadSHA == "" || item.MR.HeadSHA != selected.HeadSHA || item.MR.TargetBranch != selected.TargetBranch {
				recordMergeFailure(&result, item.ServiceName, errors.New("selected MR changed since preview"))
				continue
			}
		}
		if item.Status == "merged" {
			result.Merged = append(result.Merged, item.ServiceName)
			result.Steps = append(result.Steps, item.ServiceName+": already merged")
			continue
		}
		if item.Status != "ready" {
			result.Skipped = append(result.Skipped, item.ServiceName)
			result.Steps = append(result.Steps, item.ServiceName+": "+item.Status)
			if item.Status == "failed" {
				result.Errs[item.ServiceName] = errors.New(strings.Join(item.Blockers, "; "))
			}
			continue
		}

		svc := services[item.ServiceName]
		client, clientErr := m.forgeClientForService(ctx, svc)
		if clientErr != nil {
			recordMergeFailure(&result, item.ServiceName, clientErr)
			continue
		}
		if err := validateTaskMRForMerge(item.MR); err != nil {
			recordMergeFailure(&result, item.ServiceName, err)
			continue
		}
		if err := m.git.Fetch(ctx, svc.RepoPath); err != nil {
			recordMergeFailure(&result, item.ServiceName, fmt.Errorf("fetch for merge target: %w", err))
			continue
		}
		targetSHA, err := m.git.ResolveRef(ctx, svc.RepoPath, m.cfg.ServiceRemote().Tracking(item.MR.TargetBranch))
		if err != nil {
			recordMergeFailure(&result, item.ServiceName, fmt.Errorf("resolve merge target "+m.cfg.ServiceRemote().String()+"/%s: %w", item.MR.TargetBranch, err))
			continue
		}
		params := forge.MergeMRParams{
			WorktreePath:         svc.WorktreePath,
			Repo:                 forge.ExtractRepoPath(svc.RemoteURL),
			Number:               item.MR.Number,
			ExpectedHeadSHA:      item.MR.HeadSHA,
			ExpectedTargetBranch: item.MR.TargetBranch,
			ExpectedTargetSHA:    targetSHA,
			Method:               m.mergeMethodForBranch(svc.Name, svc.Branch),
		}
		source := svc.Branch
		if leg := item.followUp; leg != nil {
			if err := m.checkFollowUpHead(ctx, svc, *leg, item.MR); err != nil {
				recordMergeFailure(&result, item.ServiceName, err)
				continue
			}
			source = leg.Source
			params.ExpectedSourceBranch = source
			params.ExpectedTargetBranch = leg.Target
			params.Method = forgeMergeMethod(gitflow.MergeStrategyMerge)
		}
		if queue, ok := m.mergeQueue(client); ok {
			if m.usesGitLabTrain(client) {
				if item.MR.SourceBranch != source || params.Number <= 0 {
					recordMergeFailure(&result, item.ServiceName, errors.New("cannot record train identity without exact MR number and source"))
					continue
				}
				pin := taskTrainPin{
					taskTrainKey: taskTrainKey{svc.Name, params.ExpectedTargetBranch},
					Repo:         params.Repo, Number: params.Number, Source: source, Head: params.ExpectedHeadSHA,
				}
				if err := m.recordTaskTrainPin(taskID, pin); err != nil {
					recordMergeFailure(&result, item.ServiceName, err)
					continue
				}
				params.ExpectedSourceBranch = pin.Source
			}
			if err := queue.EnqueueMR(ctx, params); err != nil {
				recordMergeFailure(&result, item.ServiceName, fmt.Errorf("add !%d to the merge queue: %w", item.MR.Number, err))
				continue
			}
			result.Queued = append(result.Queued, item.ServiceName)
			result.Steps = append(result.Steps, item.ServiceName+": added to the merge queue; press M again once it merged")
			continue
		}
		finish := func(step string) {
			if leg := item.followUp; leg != nil {
				if err := m.git.Fetch(ctx, svc.RepoPath); err != nil {
					recordMergeFailure(&result, item.ServiceName, err)
					return
				}
				done, err := m.anchorContained(ctx, svc, item.anchor, leg.Target)
				if err != nil || !done {
					if err == nil {
						err = followUpNotContained(item.MR.Number, leg.Target, item.anchor)
					}
					recordMergeFailure(&result, item.ServiceName, err)
					return
				}
			}
			result.Merged = append(result.Merged, item.ServiceName)
			result.Steps = append(result.Steps, item.ServiceName+step)
		}
		if !item.MR.SupportsTargetBinding {
			_, err := m.mergeMRWithLease(ctx, svc.RepoPath, params, client)
			if err != nil {
				recordMergeFailure(&result, item.ServiceName, err)
				continue
			}
			finish(": merged with target lease")
			continue
		}

		merged, mergeErr := client.MergeMR(ctx, params)
		if mergeErr != nil {
			recordMergeFailure(&result, item.ServiceName, mergeErr)
			continue
		}
		if !merged.Merged {
			recordMergeFailure(&result, item.ServiceName, errors.New("forge did not report merge success"))
			continue
		}
		authoritative, verifyErr := client.MRReadinessByNumber(ctx, item.MR.Number, params.Repo, svc.WorktreePath)
		if verifyErr != nil {
			recordMergeFailure(&result, item.ServiceName, fmt.Errorf("verify merged MR !%d: %w", item.MR.Number, verifyErr))
			continue
		}
		if identityErr := validateMergedTaskMRIdentity(authoritative, source, item.MR); identityErr != nil {
			recordMergeFailure(&result, item.ServiceName, identityErr)
			continue
		}
		if returned := strings.TrimSpace(merged.MergeCommitSHA); returned != "" && returned != authoritative.MergedSHA {
			recordMergeFailure(&result, item.ServiceName, fmt.Errorf("merged MR !%d returned SHA %s, authoritative %s", item.MR.Number, returned, authoritative.MergedSHA))
			continue
		}

		finish(": merged")
	}

	if serviceName == "" && m.tracker != nil {
		for _, name := range result.Merged {
			svc := services[name]
			head, err := m.git.ResolveRef(ctx, svc.RepoPath, "refs/heads/"+svc.Branch)
			if err != nil || head == "" {
				// Without an identity every run reports, as before.
				result.delivery = nil
				break
			}
			result.delivery = append(result.delivery, name+"@"+head)
		}
	}
	if !matched {
		return result, errors.New("selected MR no longer exists; inspect again")
	}
	return result, nil
}

// Server merges require a head pin; direct merges use exact source objects.
func validateTaskMRForMerge(mr forge.MRReadiness) error {
	if mr.SupportsTargetBinding && !mr.SupportsSHAPin {
		return fmt.Errorf("MR !%d requires a SHA-pinned merge, forge cannot enforce it", mr.Number)
	}
	if strings.TrimSpace(mr.TargetBranch) == "" {
		return fmt.Errorf("MR !%d target branch missing", mr.Number)
	}
	if strings.TrimSpace(mr.HeadSHA) == "" {
		return fmt.Errorf("MR !%d head SHA missing", mr.Number)
	}
	return nil
}

// validateMergedTaskMRIdentity re-validates the exact MR identity after a
// merge from authoritative numbered detail: number, source branch, target,
// pinned head, merged state, and a nonempty merged SHA. Drift here means the
// merge raced a retarget/repush and must surface as a per-service failure.
func validateMergedTaskMRIdentity(fresh forge.MRReadiness, branch string, want forge.MRReadiness) error {
	if fresh.Number != want.Number {
		return fmt.Errorf("merged MR number changed: got !%d, want !%d", fresh.Number, want.Number)
	}
	if fresh.SourceBranch != branch {
		return fmt.Errorf("merged MR !%d source is %s, want %s", fresh.Number, fresh.SourceBranch, branch)
	}
	if want.TargetBranch != "" && fresh.TargetBranch != want.TargetBranch {
		return fmt.Errorf("merged MR !%d targets %s, want %s", fresh.Number, fresh.TargetBranch, want.TargetBranch)
	}
	if !strings.EqualFold(strings.TrimSpace(fresh.State), "merged") {
		return fmt.Errorf("merged MR !%d state is %q, want merged", fresh.Number, fresh.State)
	}
	if fresh.HeadSHA != want.HeadSHA {
		return fmt.Errorf("merged MR !%d head changed: got %s, want %s", fresh.Number, fresh.HeadSHA, want.HeadSHA)
	}
	if strings.TrimSpace(fresh.MergedSHA) == "" {
		return fmt.Errorf("merged MR !%d has no merge SHA", fresh.Number)
	}
	return nil
}

// reviewMRDriftBlocker reports why a reported MR no longer matches the service
// branch or expected review target; empty means no drift. Only populated fields
// are checked, so forge responses that omit source or target stay compatible.
// Shared by merge inspection and workflow review so a drifted MR is blocked
// identically on both paths and can never reach MergeMR as ready.
func reviewMRDriftBlocker(mr forge.MRReadiness, branch, reviewTarget string) string {
	if source := mr.SourceBranch; source != "" && source != branch {
		return fmt.Sprintf("MR !%d source is %s, want %s", mr.Number, source, branch)
	}
	if target := mr.TargetBranch; target != "" && reviewTarget != "" && target != reviewTarget {
		return fmt.Sprintf("MR !%d targets %s, want %s", mr.Number, target, reviewTarget)
	}
	return ""
}

// matchTargetMRs splits MR history for branch→target into active and closed rows.
// ponytail: closed MRs are dead ends and never make history ambiguous; only
// multiple active (open/merged) MRs do.
func matchTargetMRs(rows []forge.MRInfo, branch, target string) (active, closed []forge.MRInfo) {
	for _, r := range rows {
		if r.SourceBranch != branch || r.TargetBranch != target {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(r.State), "closed") {
			closed = append(closed, r)
			continue
		}
		active = append(active, r)
	}
	return active, closed
}

// validateHotfixMRIdentity enforces MR number/source/target identity plus an
// exact head SHA match against the current hotfix source, for open and merged
// MRs alike. A merged MR whose head is only an ancestor of the current source
// carries unmerged successor commits; tagging or deploying it would ship stale
// code, so only exact equality passes.
func validateHotfixMRIdentity(svc domain.Service, currentSHA string, want forge.MRInfo, r forge.MRReadiness) error {
	if currentSHA == "" {
		return withRecovery(errors.New("empty current hotfix source SHA"), "inspect the local hotfix branch; restore its commit")
	}
	if r.HeadSHA == "" {
		return withRecovery(errors.New("empty MR head SHA"), "inspect MR head metadata in forge; refresh")
	}
	if r.Number != want.Number || r.SourceBranch != svc.Branch || r.TargetBranch != want.TargetBranch {
		return withRecovery(errors.New("hotfix MR identity changed"), "inspect source/target in forge; select the correct hotfix MR")
	}
	if r.HeadSHA != currentSHA {
		action := "inspect the existing MR in forge; compare its head with published " + svc.Branch + " and refresh before retrying"
		if mergedMRState(r.State) {
			action = "compare " + svc.Branch + " with " + want.TargetBranch + "; create and merge a follow-up MR for intended remaining changes, then press r"
		}
		return &recoveryError{
			err:         fmt.Errorf("hotfix MR head %s does not match current source %s", r.HeadSHA, currentSHA),
			explanation: fmt.Sprintf("MR !%d covers a different source commit (MR head %.8s, current %.8s)", r.Number, r.HeadSHA, currentSHA),
			action:      action,
		}
	}
	return nil
}

// resolveFreshSourceSHA returns the authoritative source SHA at the
// planning/inspection boundary: it fetches, resolves the local branch tip,
// and requires the fresh remote source ref to equal it exactly. An absent
// remote source or any local/remote divergence blocks the caller.
func (m *manager) resolveFreshSourceSHA(ctx context.Context, svc domain.Service) (string, error) {
	return m.freshSourceSHA(ctx, svc, false)
}

// freshSourceSHA is resolveFreshSourceSHA; removedOnMerge additionally accepts a remote
// source the server reports as absent (never a fetch or ls-remote failure) and returns the
// local head, which callers must still prove equal to the merged MR's head.
func (m *manager) freshSourceSHA(ctx context.Context, svc domain.Service, removedOnMerge bool) (string, error) {
	if err := m.git.Fetch(ctx, svc.RepoPath); err != nil {
		return "", withRecovery(err, "check Git fetch access; refresh source verification")
	}
	sha, err := m.git.ResolveRef(ctx, svc.RepoPath, svc.Branch)
	if err != nil {
		return "", withRecovery(err, "inspect the local source branch; restore its ref")
	}
	if sha == "" {
		return "", withRecovery(errors.New("empty source SHA"), "inspect the local source branch; restore its commit")
	}
	remote, err := m.git.RemoteRefSHA(ctx, svc.RepoPath, "refs/heads/"+svc.Branch)
	if err != nil {
		return "", withRecovery(err, "check remote source ref access; refresh verification")
	}
	if remote == "" {
		if removedOnMerge {
			return sha, nil
		}
		return "", withRecovery(fmt.Errorf("source %s has no remote ref to verify against", svc.Branch), "check if forge deleted source; restore intended branch only")
	}
	if remote != sha {
		return "", withRecovery(fmt.Errorf("source %s diverged from remote (local %s, remote %s)", svc.Branch, sha, remote), "compare local and remote source; reconcile intended changes")
	}
	return sha, nil
}

// verifyHotfixMergeSHA verifies the merge result of a merged hotfix MR against
// its target: an explicit MergedSHA must be contained in the fresh
// <remote>/<target> tip; when missing, fast-forward is inferred only from an
// exact configured remote tip/historical head match, never from ancestry. The inference
// fetches before resolving the target tip so the comparison never uses a
// stale ref, and containment always re-fetches and re-resolves the target tip
// before the ancestry check. Returns the verified merge SHA.
func (m *manager) verifyHotfixMergeSHA(ctx context.Context, svc domain.Service, target string, r forge.MRReadiness) (string, error) {
	mergeSHA := r.MergedSHA
	if mergeSHA == "" {
		if err := m.git.Fetch(ctx, svc.RepoPath); err != nil {
			return "", withRecovery(fmt.Errorf("fetch for merge verification: %w", err), "check target fetch access; refresh merge verification")
		}
		targetSHA, err := m.git.ResolveRef(ctx, svc.RepoPath, m.cfg.ServiceRemote().Tracking(target))
		if err != nil {
			return "", withRecovery(err, "inspect target branch/ref; refresh merge verification")
		}
		if targetSHA != r.HeadSHA {
			return "", withRecovery(fmt.Errorf("merge commit SHA unavailable for MR #%d", r.Number), "inspect merge SHA in forge; restore missing evidence")
		}
		mergeSHA = r.HeadSHA
	}
	if err := m.verifyMergedTaskMRContained(ctx, svc, mergeSHA, target); err != nil {
		return "", err
	}
	return mergeSHA, nil
}

// verifyMergedTaskMRContained proves a merged MR SHA is fetchable and
// contained in the fresh <remote>/<target> tip: the object is ensured locally,
// refs are fetched, the target tip is resolved anew, and ancestry — not
// equality — is checked, because the target may have advanced past the merge
// commit.
func (m *manager) verifyMergedTaskMRContained(ctx context.Context, svc domain.Service, mergeSHA, target string) error {
	if err := m.git.EnsureCommit(ctx, svc.RepoPath, mergeSHA); err != nil {
		return withRecovery(fmt.Errorf("merged object %s unavailable: %w", mergeSHA, err), "check merge object SHA and repository access in forge")
	}
	if err := m.git.Fetch(ctx, svc.RepoPath); err != nil {
		return withRecovery(fmt.Errorf("fetch for merge verification: %w", err), "check target fetch access; refresh merge verification")
	}
	tip, err := m.git.ResolveRef(ctx, svc.RepoPath, m.cfg.ServiceRemote().Tracking(target))
	if err != nil {
		return withRecovery(err, "inspect target branch/ref; refresh merge verification")
	}
	contained, err := m.git.IsAncestor(ctx, svc.RepoPath, mergeSHA, tip)
	if err != nil {
		return withRecovery(err, "inspect target history and Git objects; repair verification")
	}
	if !contained {
		return withRecovery(fmt.Errorf("merged SHA %s is not contained in "+m.cfg.ServiceRemote().String()+"/%s", mergeSHA, target), "inspect target history and MR in forge; verify intended delivery")
	}
	return nil
}

func (m *manager) inspectHotfixMRs(ctx context.Context, svc domain.Service, pins map[taskTrainKey]taskTrainPin) ([]ServiceMergeInspection, error) {
	client, err := m.forgeClientForService(ctx, svc)
	if err != nil {
		return nil, err
	}
	history, ok := client.(forge.HistoryClient)
	if !ok {
		return nil, withRecovery(errors.New("forge does not support MR history"), "use a forge client with MR history; inspect hotfix targets")
	}
	repo := forge.ExtractRepoPath(svc.RemoteURL)
	if repo == "" {
		return nil, withRecovery(errors.New("invalid forge repository"), "correct the service remote URL; refresh workflow")
	}
	var rows []forge.MRInfo
	var sha string
	var result []ServiceMergeInspection
	for _, target := range appendUnique(nil, m.taskTrainTargets(svc)...) {
		if pin, found := pins[taskTrainKey{svc.Name, target}]; found {
			result = append(result, m.inspectPinnedTaskTrain(ctx, svc, pin))
			continue
		}
		if sha == "" {
			rows, err = history.MRHistory(ctx, svc.Branch, repo)
			if err != nil {
				return nil, withRecovery(err, "inspect hotfix MR history in forge; restore access")
			}
			sha, err = m.resolveFreshSourceSHA(ctx, svc)
			if err != nil {
				return nil, err
			}
		}
		item := ServiceMergeInspection{ServiceName: svc.Name, Status: "no_mr", MR: forge.MRReadiness{TargetBranch: target}}
		matches, _ := matchTargetMRs(rows, svc.Branch, target)
		if len(matches) > 1 {
			return []ServiceMergeInspection{item}, withRecovery(fmt.Errorf("%s: ambiguous MR history for %s", svc.Name, target), "resolve duplicate hotfix MRs in forge; refresh")
		}
		if len(matches) == 1 {
			item.MR.Number, item.MR.URL = matches[0].Number, matches[0].URL
			mr, err := client.MRReadinessByNumber(ctx, matches[0].Number, repo, svc.WorktreePath)
			if err != nil {
				return []ServiceMergeInspection{item}, withRecovery(err, "inspect numbered hotfix MR in forge; restore detail access")
			}
			item.MR = mr
			if item.MR.URL == "" {
				item.MR.URL = matches[0].URL
			}
			if err := validateHotfixMRIdentity(svc, sha, matches[0], item.MR); err != nil {
				return []ServiceMergeInspection{item}, err
			}
			if _, err := m.reconcileDirectMR(ctx, svc.RepoPath, m.mergeMethodForBranch(svc.Name, svc.Branch), &item.MR); err != nil {
				return []ServiceMergeInspection{item}, withRecovery(err, "inspect saved merge proof and configured remote push destination")
			}
			item.Blockers = append([]string(nil), item.MR.Blockers...)
			item.NextAction = item.MR.NextAction
			switch {
			case item.MR.State == "merged":
				mergeSHA, err := m.verifyHotfixMergeSHA(ctx, svc, target, item.MR)
				if err != nil {
					return []ServiceMergeInspection{item}, err
				}
				item.MR.MergedSHA = mergeSHA
				item.Status = "merged"
				item.NextAction = ""
			case item.MR.Ready && (item.MR.State == "open" || item.MR.State == "opened"):
				item.Status = "ready"
			case waitingBlockers(item.Blockers):
				item.Status = "waiting"
			default:
				item.Status = "blocked"
			}
		}
		result = append(result, item)
	}
	if len(result) == 0 {
		return nil, withRecovery(ErrNoMergeTargets, "configure hotfix review targets; refresh workflow")
	}
	return result, nil
}

func (m *manager) mergeMethodForBranch(service, branch string) string {
	return forgeMergeMethod(m.branchRule(service, branch).MergeStrategy)
}

func forgeMergeMethod(strategy gitflow.MergeStrategy) string {
	if strategy == gitflow.MergeStrategyMerge {
		return "merge"
	}
	return string(strategy)
}

func waitingBlockers(blockers []string) bool {
	if len(blockers) == 0 {
		return false
	}
	for _, blocker := range blockers {
		switch strings.ToLower(strings.TrimSpace(blocker)) {
		case "not approved", "checks pending", "pipeline pending":
		default:
			return false
		}
	}
	return true
}

func recordMergeFailure(result *TaskMergeResult, service string, err error) {
	result.Skipped = append(result.Skipped, service)
	result.Errs[service] = err
	result.Steps = append(result.Steps, service+": failed: "+err.Error())
}
