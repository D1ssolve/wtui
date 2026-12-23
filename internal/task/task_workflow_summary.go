package task

import (
	"context"
	"fmt"
	"strings"

	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

func (m *manager) workflowAllMergedSummary(plans []serviceWorkflowPlan, states []serviceMergeState, hasReview bool) domain.WorkflowSummary {
	rows := make([]domain.ServiceWorkflow, len(plans))
	for i := range plans {
		rows[i] = mergedWorkflowRow(plans[i], states[i])
	}
	post := combinedPostAction(plans)
	if hasReview {
		if post != "" {
			return workflowSummaryWithServices(taskWorkflowSteps, domain.TaskWorkflowReleaseEligible, post, "", false, false, rows)
		}
		return workflowSummaryWithServices(taskWorkflowSteps, domain.TaskWorkflowReleaseEligible, "select in release (N)", "", true, false, rows)
	}
	steps := directMergeWorkflowSteps(combinedTagOnClose(plans))
	if post != "" {
		current := domain.TaskWorkflowMerge
		if combinedTagOnClose(plans) {
			current = domain.TaskWorkflowReleaseEligible
		}
		return workflowSummaryWithServices(steps, current, post, "", false, false, rows)
	}
	return workflowSummaryWithServices(steps, domain.TaskWorkflowMerge, "", "", true, false, rows)
}

// combinedPostAction names the close action that remains after every merge
// target is satisfied: tagging and/or pipeline trigger configured on the rule.
// Empty means close has nothing left to do.
func combinedPostAction(plans []serviceWorkflowPlan) string {
	tag, pick, pipeline := combinedTagOnClose(plans), false, false
	for i := range plans {
		pick = pick || plans[i].rule.CherryPickToOpenReleases
		pipeline = pipeline || plans[i].rule.TriggerPipelineOnClose
	}
	return closeActionText(tag, pick, pipeline)
}

func closeActionText(tag, pick, pipeline bool) string {
	var parts []string
	if tag {
		parts = append(parts, "tag")
	}
	if pick {
		parts = append(parts, "cherry-pick into open releases")
	}
	if pipeline {
		parts = append(parts, "trigger pipeline")
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		if tag {
			return "press C to create tag"
		}
		return "press C to " + parts[0]
	}
	return "press C to " + strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func combinedTagOnClose(plans []serviceWorkflowPlan) bool {
	for i := range plans {
		if plans[i].rule.TagOnClose {
			return true
		}
	}
	return false
}

func (m *manager) directOnlyWorkflowSummary(plans []serviceWorkflowPlan, states []serviceMergeState, hasDirect bool) domain.WorkflowSummary {
	rows := make([]domain.ServiceWorkflow, len(plans))
	if !hasDirect {
		for i := range plans {
			rows[i] = noneCloseRow(plans[i].svc.Name, plans[i].rule, states[i].warning)
		}
		if post := combinedPostAction(plans); post != "" {
			return domain.WorkflowSummary{NextAction: post, Services: rows}
		}
		return domain.WorkflowSummary{NextAction: "no close action configured", Services: rows}
	}
	pendingTargets := pendingTargetNames(plans, states)
	for i := range plans {
		rows[i] = directWorkflowRow(plans[i], states[i])
	}
	next := "press C to merge into " + strings.Join(pendingTargets, ", ")
	return workflowSummaryWithServices(directMergeWorkflowSteps(combinedTagOnClose(plans)), domain.TaskWorkflowMerge, next, "", false, false, rows)
}

// reviewWorkflowSummary aggregates review_request services via forge readiness
// with direct_merge/none services from git state, so forge is only touched for
// services that actually use merge requests.
func (m *manager) reviewWorkflowSummary(ctx context.Context, taskID string, plans []serviceWorkflowPlan, states []serviceMergeState) (domain.WorkflowSummary, error) {
	pins, err := m.loadTaskTrainPins(taskID)
	if err != nil {
		return domain.WorkflowSummary{}, err
	}
	rows := make([]domain.ServiceWorkflow, 0, len(plans))
	var reviewItems []ServiceMergeInspection
	missingMR, ready := false, false
	var followActions, readyActions []string
	waiting := 0
	var blockedDetails []string
	pendingTargets := pendingTargetNames(plans, states)

	for i := range plans {
		plan := &plans[i]
		switch plan.rule.CloseStrategy {
		case gitflow.CloseStrategyNone:
			rows = append(rows, noneCloseRow(plan.svc.Name, plan.rule, states[i].warning))
		case gitflow.CloseStrategyDirectMerge:
			rows = append(rows, directWorkflowRow(*plan, states[i]))
		case gitflow.CloseStrategyReviewRequest:
			var items []ServiceMergeInspection
			if _, overridden := m.taskOverrides[plan.svc.Name]; overridden && states[i].inspection != nil {
				items = []ServiceMergeInspection{*states[i].inspection}
			} else if pin, stale := m.staleTaskTrainPin(plan.svc, pins); stale {
				// As in M: a pin for a target the rule no longer reviews into is surfaced, not skipped.
				items = []ServiceMergeInspection{m.inspectPinnedTaskTrain(ctx, plan.svc, pin)}
			} else if m.isMultiTargetReview(plan.svc.Name, plan.svc.Branch) {
				// Per target, as M inspects: a recorded pin where one exists, the live MR otherwise.
				var err error
				items, err = m.inspectHotfixMRs(ctx, plan.svc, pins)
				if err != nil {
					items = []ServiceMergeInspection{failedWorkflowInspection(ServiceMergeInspection{ServiceName: plan.svc.Name}, err, "inspect hotfix MR history and repository; refresh")}
				}
			} else if pinned := states[i].inspection; pinned != nil {
				// A recorded train pin replaces live MR lookup for a single-target review.
				items = []ServiceMergeInspection{*pinned}
			} else {
				target := ""
				if len(plan.rule.ReviewTargets) > 0 {
					target = plan.rule.ReviewTargets[0]
				}
				items = []ServiceMergeInspection{m.inspectWorkflowReviewMR(ctx, plan.svc, target)}
			}
			for _, item := range items {
				reviewItems = append(reviewItems, item)
				row := reviewWorkflowRow(item)
				rows = append(rows, row)
				switch item.Status {
				case "no_mr":
					missingMR = true
					if item.followUp != nil {
						followActions = appendUnique(followActions, row.NextAction)
					}
				case "ready":
					ready = true
					readyActions = appendUnique(readyActions, row.NextAction)
				case "merged":
					// Externally merged MR proven independently of source
					// ancestry (squash/rebase rewrites history): satisfied.
				case "blocked", "failed":
					detail := row.Blocker
					if detail == "" {
						detail = item.Status
					}
					blockedDetails = append(blockedDetails, item.ServiceName+": "+detail)
				default:
					waiting++
				}
			}
		}
	}

	if len(blockedDetails) > 0 {
		return workflowSummaryWithServices(taskWorkflowSteps, domain.TaskWorkflowReviewCI,
			workflowBlockerActions(rows), strings.Join(blockedDetails, "; "), false, true, rows), nil
	}
	allMerged := len(reviewItems) > 0
	for _, item := range reviewItems {
		allMerged = allMerged && item.Status == "merged"
	}
	if allMerged && !ready && !missingMR && len(pendingTargets) == 0 {
		if post := combinedPostAction(plans); post != "" {
			return workflowSummaryWithServices(taskWorkflowSteps, domain.TaskWorkflowReleaseEligible, post, "", false, false, rows), nil
		}
		return workflowSummaryWithServices(taskWorkflowSteps, domain.TaskWorkflowReleaseEligible, "select in release (N)", "", true, false, rows), nil
	}
	if len(followActions) > 0 && !ready && len(pendingTargets) == 0 {
		return workflowSummaryWithServices(taskWorkflowSteps, domain.TaskWorkflowMR, strings.Join(followActions, "; "), "", false, false, rows), nil
	}
	if ready || len(pendingTargets) > 0 {
		var parts []string
		parts = append(parts, readyActions...)
		if len(pendingTargets) > 0 {
			parts = append(parts, "press C to merge into "+strings.Join(pendingTargets, ", "))
		}
		if len(followActions) > 0 {
			parts = append(parts, followActions...)
		} else if missingMR {
			parts = append(parts, "press C to create MRs")
		}
		return workflowSummaryWithServices(taskWorkflowSteps, domain.TaskWorkflowMerge, strings.Join(parts, "; "), "", false, false, rows), nil
	}
	if missingMR {
		return m.missingMRWorkflowSummary(ctx, plans, reviewItems, rows)
	}
	blocker := fmt.Sprintf("%d services waiting for approval/CI", waiting)
	if waiting == 1 {
		blocker = "1 service waiting for approval/CI"
	}
	actions := workflowBlockerActions(rows)
	if actions == "" {
		for _, row := range rows {
			if row.Current == domain.TaskWorkflowReviewCI && row.NextAction != "" {
				actions = row.ServiceName + ": " + row.NextAction
				break
			}
		}
	}
	return workflowSummaryWithServices(taskWorkflowSteps, domain.TaskWorkflowReviewCI, actions, blocker, false, false, rows), nil
}

func (m *manager) missingMRWorkflowSummary(ctx context.Context, plans []serviceWorkflowPlan, reviewItems []ServiceMergeInspection, rows []domain.ServiceWorkflow) (domain.WorkflowSummary, error) {
	servicesByName := make(map[string]domain.Service, len(plans))
	for i := range plans {
		servicesByName[plans[i].svc.Name] = plans[i].svc
	}
	allPushed := true
	for _, item := range reviewItems {
		if item.Status != "no_mr" {
			continue
		}
		svc := servicesByName[item.ServiceName]
		pushed, err := m.git.RemoteBranchExists(ctx, svc.RepoPath, svc.Branch)
		if err != nil {
			return domain.WorkflowSummary{}, fmt.Errorf("workflow: check pushed branch for service %s: %w", item.ServiceName, err)
		}
		allPushed = allPushed && pushed
	}
	if allPushed {
		return workflowSummaryWithServices(taskWorkflowSteps, domain.TaskWorkflowMR, "press C to create MRs", "", false, false, rows), nil
	}
	return workflowSummaryWithServices(taskWorkflowSteps, domain.TaskWorkflowCode, "press C to create MRs", "", false, false, rows), nil
}

func pendingTargetNames(plans []serviceWorkflowPlan, states []serviceMergeState) []string {
	var pendingTargets []string
	seenPending := map[string]bool{}
	for i := range plans {
		if plans[i].rule.CloseStrategy != gitflow.CloseStrategyDirectMerge {
			continue
		}
		for _, target := range unmergedTargets(states[i]) {
			_, name, _ := strings.Cut(target, "/")
			if !seenPending[name] {
				seenPending[name] = true
				pendingTargets = append(pendingTargets, name)
			}
		}
	}
	return pendingTargets
}

// ruleCloseAction names the close post-action configured on a single rule,
// using the same wording as the combined close guidance.
func ruleCloseAction(rule gitflow.BranchTypeRule) string {
	return closeActionText(rule.TagOnClose, rule.CherryPickToOpenReleases, rule.TriggerPipelineOnClose)
}

func mergedWorkflowRow(plan serviceWorkflowPlan, st serviceMergeState) domain.ServiceWorkflow {
	return workflowStateRow(plan, st, "merged", "merged into "+strings.Join(st.targets, ", "))
}

func directWorkflowRow(plan serviceWorkflowPlan, st serviceMergeState) domain.ServiceWorkflow {
	if unmerged := unmergedTargets(st); len(unmerged) > 0 {
		return workflowStateRow(plan, st, "pending", "pending: "+strings.Join(unmerged, ", "))
	}
	return workflowStateRow(plan, st, "merged", "merged into "+strings.Join(st.targets, ", "))
}

// noneCloseRow represents close_strategy none services: rows mirror the
// configured post-actions so they agree with the combined C guidance.
func noneCloseRow(name string, rule gitflow.BranchTypeRule, warning string) domain.ServiceWorkflow {
	status, detail := "none", "no close action"
	switch {
	case rule.TagOnClose && rule.TriggerPipelineOnClose:
		status, detail = "tag+pipeline", "tag and trigger pipeline"
	case rule.TagOnClose:
		status, detail = "tag", "create tag"
	case rule.TriggerPipelineOnClose:
		status, detail = "pipeline", "trigger pipeline"
	}
	if warning != "" {
		if detail != "" {
			detail += "; "
		}
		detail += warning
	}
	return domain.ServiceWorkflow{
		ServiceName: name,
		Status:      status,
		Detail:      detail,
		Current:     domain.TaskWorkflowReleaseEligible,
		NextAction:  ruleCloseAction(rule),
	}
}

func workflowStateRow(plan serviceWorkflowPlan, st serviceMergeState, status, detail string) domain.ServiceWorkflow {
	if len(st.targets) == 0 {
		return noneCloseRow(plan.svc.Name, plan.rule, st.warning)
	}
	if st.warning != "" {
		if detail != "" {
			detail += "; "
		}
		detail += st.warning
	}
	row := domain.ServiceWorkflow{ServiceName: plan.svc.Name, Status: status, Detail: detail}
	switch status {
	case "pending":
		row.Current = domain.TaskWorkflowMerge
		row.NextAction = "press C to merge into " + strings.Join(targetBaseNames(unmergedTargets(st)), ", ")
	case "merged":
		row.Current = domain.TaskWorkflowMerge
		if action := ruleCloseAction(plan.rule); action != "" {
			row.Current, row.NextAction = domain.TaskWorkflowReleaseEligible, action
		}
	}
	return row
}

// reviewWorkflowRow derives per-service guidance from an MR inspection status.
// Hotfix flows reuse it so duplicate rows per service/target share guidance.
func reviewWorkflowRow(item ServiceMergeInspection) domain.ServiceWorkflow {
	row := domain.ServiceWorkflow{
		ServiceName: item.ServiceName,
		Status:      item.Status,
		Detail:      strings.Join(item.Blockers, "; "),
		Current:     domain.TaskWorkflowReviewCI,
	}
	switch item.Status {
	case "no_mr":
		row.Current, row.NextAction = domain.TaskWorkflowMR, "press C to create MRs"
		if item.NextAction != "" {
			row.NextAction = item.NextAction
		}
	case "ready":
		row.Current, row.NextAction = domain.TaskWorkflowMerge, "merge ready MRs in forge, then press M to reconcile"
	case "blocked", "failed":
		row.Blocker = strings.Join(item.Blockers, "; ")
		if item.Explanation != "" {
			row.Blocker = item.Explanation
		}
		row.NextAction = reviewInspectionAction(item)
	case "merged":
		row.Current = domain.TaskWorkflowReleaseEligible
	default: // waiting
		row.NextAction = reviewInspectionAction(item)
	}
	if leg := item.followUp; leg != nil {
		switch item.Status {
		case "no_mr":
			row.Status = "follow-up needed"
			row.Detail = leg.Source + " -> " + leg.Target
			row.NextAction = "Press C to open the follow-up MR into " + leg.Target
		case "ready", "waiting":
			row.Status = fmt.Sprintf("waiting for follow-up MR !%d", item.MR.Number)
			if item.Status == "ready" {
				row.NextAction = "Press M to merge the follow-up MR into " + leg.Target
			}
		}
	}
	return row
}

func targetBaseNames(targets []string) []string {
	names := make([]string, len(targets))
	for i, target := range targets {
		_, names[i], _ = strings.Cut(target, "/")
	}
	return names
}

func unmergedTargets(st serviceMergeState) []string {
	var unmerged []string
	for i, target := range st.targets {
		if i < len(st.merged) && !st.merged[i] {
			unmerged = append(unmerged, target)
		}
	}
	return unmerged
}

func (m *manager) remotePrefixed(targets []string) []string {
	prefixed := make([]string, len(targets))
	for i, target := range targets {
		prefixed[i] = m.cfg.ServiceRemote().Label(target)
	}
	return prefixed
}
