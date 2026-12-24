package tui

import (
	"context"
	"maps"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Masterminds/semver/v3"

	"github.com/D1ssolve/wtui/internal/ai"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/git"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/tui/modal"
	"github.com/D1ssolve/wtui/internal/tui/panels"
)

type closeDraftGit struct {
	tags                  []domain.TagInfo
	comparedWithByService map[string]string
}

func (g *closeDraftGit) ListTags(context.Context, string) ([]domain.TagInfo, error) {
	return g.tags, nil
}

func (g *closeDraftGit) ReadChanges(_ context.Context, repo, base, _ string) (git.ChangeContext, error) {
	g.comparedWithByService[filepath.Base(repo)] = base
	return git.ChangeContext{Commits: "abc change", Diff: "+change"}, nil
}

type closeDraftProvider struct{ got ai.Request }

type mixedDraftProvider map[ai.Purpose]map[string]string

func (p mixedDraftProvider) Generate(_ context.Context, request ai.Request) (ai.Draft, error) {
	p[request.Purpose] = make(map[string]string)
	d := ai.Draft{Title: string(request.Purpose), Description: string(request.Purpose)}
	for _, s := range request.Services {
		p[request.Purpose][s.Name] = s.TargetBranch
		d.Services = append(d.Services, ai.ServiceDraft{Name: s.Name, Bump: ai.BumpPatch, TagDescription: string(request.Purpose)})
	}
	return d, nil
}

type mixedDraftReader struct {
	closeDraftGit
	bases map[string]map[string]string
}

func (g *mixedDraftReader) ReadChanges(_ context.Context, repo, base, branch string) (git.ChangeContext, error) {
	g.bases[filepath.Base(repo)][base] = branch
	return git.ChangeContext{Commits: "abc change"}, nil
}

func TestMetadata_MixedCloseDraft(t *testing.T) {
	for _, tc := range []struct {
		name      string
		inherited bool
		latest    bool
	}{
		{"sibling", false, false}, {"siblingLatest", false, true},
		{"inherited", true, false}, {"inheritedLatest", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr := &flowManager{overrides: map[string]gitflow.TaskServiceOverride{"svc-b": {Into: "hotfix/x"}}}
			m := serviceFlowModel(t, mgr)
			plan := task.ClosePlan{TaskID: "T-1", BranchType: gitflow.BranchTypeFeature}
			reader := &mixedDraftReader{bases: map[string]map[string]string{"svc-a": {}, "svc-b": {}}}
			tagBase, version := mgr.global.ProductionBranch, "0.1.0"
			if tc.latest {
				reader.tags = []domain.TagInfo{{Name: "v1.4.0", IsSemver: true, Version: semver.MustParse("1.4.0")}}
				tagBase, version = "refs/tags/v1.4.0", "1.4.1"
			}
			reviews := map[string]string{"svc-a": mgr.global.IntegrationBranch, "svc-b": "hotfix/x"}
			tags := map[string]string{}
			mgr.listServicesResult = nil
			for _, s := range flowTestServices {
				s.RepoPath = "/repos/" + s.Name
				mgr.listServicesResult = append(mgr.listServicesResult, s)
				target := reviews[s.Name]
				row := task.ServiceClosePlan{ServiceName: s.Name, SourceBranch: s.Branch, CloseStrategy: gitflow.CloseStrategyReviewRequest,
					ReviewTargets: []string{target}, ForgePlan: &task.ReviewRequestPlan{TargetBranch: target}}
				if (s.Name == "svc-b") == tc.inherited {
					row.TagPlan = &task.TagPlan{Version: "1.4.1", TagName: "v1.4.1"}
					tags[s.Name] = tagBase
				}
				plan.Services = append(plan.Services, row)
			}
			provider := mixedDraftProvider{}
			m.MetadataGenerator = task.NewMetadataGenerator(mgr, reader, provider, mgr.global)
			m = feed(m, panels.PlanCloseTaskMsg{TaskID: plan.TaskID})
			m = feed(m, ClosePlanReadyMsg{Generation: m.operationGeneration, Plan: plan})
			updated, cmd := m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
			reply := cmd().(metadataGeneratedMsg)
			if reply.err != nil {
				t.Fatal(reply.err)
			}
			m = feed(updated.(Model), reply)
			_, submit := m.modal.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			got := submit().(modal.SubmitCloseTaskMsg)
			if !maps.Equal(provider[ai.PurposeMR], reviews) || !maps.Equal(provider[ai.PurposeTag], tags) ||
				got.ReviewTitle != string(ai.PurposeMR) || got.ReviewDescription != string(ai.PurposeMR) {
				t.Errorf("provider=%v submit=%+v", provider, got)
			}
			for name, base := range reviews {
				if reader.bases[name][base] != "feature/T-1" {
					t.Errorf("review reads=%v", reader.bases)
				}
			}
			for name, base := range tags {
				if reader.bases[name][base] != "feature/T-1" || got.TagMessages[name] != string(ai.PurposeTag) || got.TagVersions[name] != version {
					t.Errorf("tag reads=%v submit=%+v", reader.bases, got)
				}
			}
		})
	}
}

func (p *closeDraftProvider) Generate(_ context.Context, request ai.Request) (ai.Draft, error) {
	p.got = request
	draft := ai.Draft{Title: "Draft title", Description: "Draft body"}
	for _, service := range request.Services {
		draft.Services = append(draft.Services, ai.ServiceDraft{Name: service.Name, Bump: ai.BumpPatch, Reason: "reason", TagDescription: "tag"})
	}
	return draft, nil
}

// F4 B1 / F1 B4: C, then Ctrl+G, through the real metadata collector. A close that only opens
// reviews drafts each review against the branch it targets, the task override included; a close
// that tags keeps drafting against the last tag.
func TestMetadata_CloseDraftComparesEachServiceWithWhatTheCloseProduces(t *testing.T) {
	flow, err := gitflow.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	latest := domain.TagInfo{Name: "v1.4.0", IsSemver: true, Version: semver.MustParse("1.4.0")}
	into := gitflow.TaskServiceOverride{Into: "hotfix/x"}
	overridden := map[string]string{"svc-a": flow.IntegrationBranch, "svc-b": "hotfix/x"}
	everywhere := func(target string) map[string]string {
		return map[string]string{"svc-a": target, "svc-b": target}
	}
	for _, tc := range []struct {
		name     string
		override gitflow.TaskServiceOverride
		tags     []domain.TagInfo
		tagging  bool
		purpose  ai.Purpose
		targets  map[string]string
	}{
		{name: "review-only close with an override and no tag", override: into, purpose: ai.PurposeMR, targets: overridden},
		{name: "review-only close with an override and a latest tag", override: into, tags: []domain.TagInfo{latest}, purpose: ai.PurposeMR, targets: overridden},
		{name: "review-only close with the follow-up shown", override: flowTestOverride(), tags: []domain.TagInfo{latest}, purpose: ai.PurposeMR, targets: overridden},
		{name: "review-only close without overrides", tags: []domain.TagInfo{latest}, purpose: ai.PurposeMR, targets: everywhere(flow.IntegrationBranch)},
		{name: "tagging close with a latest tag", tags: []domain.TagInfo{latest}, tagging: true, purpose: ai.PurposeTag, targets: everywhere("refs/tags/" + latest.Name)},
		{name: "tagging close without tags", tagging: true, purpose: ai.PurposeTag, targets: everywhere(flow.ProductionBranch)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr := &flowManager{}
			if tc.override.Into != "" {
				mgr.overrides = map[string]gitflow.TaskServiceOverride{"svc-b": tc.override}
			}
			m := serviceFlowModel(t, mgr)
			plan := task.ClosePlan{TaskID: "T-1", BranchType: gitflow.BranchTypeFeature}
			mgr.listServicesResult = nil
			for _, service := range flowTestServices {
				service.RepoPath = "/repos/" + service.Name
				mgr.listServicesResult = append(mgr.listServicesResult, service)
				row := task.ServiceClosePlan{ServiceName: service.Name, SourceBranch: service.Branch}
				if tc.tagging {
					row.CloseStrategy = gitflow.CloseStrategyDirectMerge
					row.TagPlan = &task.TagPlan{Version: "1.4.1", TagName: "v1.4.1"}
				} else {
					target := tc.targets[service.Name]
					row.CloseStrategy = gitflow.CloseStrategyReviewRequest
					row.TargetBranches, row.ReviewTargets = []string{target}, []string{target}
					row.ForgePlan = &task.ReviewRequestPlan{TargetBranch: target}
					if service.Name == "svc-b" && tc.override.ThenInto != "" {
						row.FollowUp = &task.FollowUpPlan{Source: tc.override.Into, Target: tc.override.ThenInto}
					}
				}
				plan.Services = append(plan.Services, row)
			}
			reader := &closeDraftGit{tags: tc.tags, comparedWithByService: map[string]string{}}
			provider := &closeDraftProvider{}
			m.MetadataGenerator = task.NewMetadataGenerator(mgr, reader, provider, mgr.global)

			m = feed(m, panels.PlanCloseTaskMsg{TaskID: "T-1"})
			m = feed(m, ClosePlanReadyMsg{Generation: m.operationGeneration, Plan: plan})
			if _, ok := m.modal.(*modal.CloseTaskConfirmModal); !ok {
				t.Fatalf("modal = %T, want the close confirmation", m.modal)
			}
			updated, generate := m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
			if generate == nil {
				t.Fatal("Ctrl+G did not start a draft")
			}
			reply := generate().(metadataGeneratedMsg)
			if reply.err != nil {
				t.Fatalf("draft failed: %v", reply.err)
			}
			feed(updated.(Model), reply)

			requested := make(map[string]string, len(provider.got.Services))
			for _, service := range provider.got.Services {
				requested[service.Name] = service.TargetBranch
			}
			if provider.got.Purpose != tc.purpose || !maps.Equal(requested, tc.targets) {
				t.Errorf("request purpose = %q targets = %v, want %q %v", provider.got.Purpose, requested, tc.purpose, tc.targets)
			}
			if !maps.Equal(reader.comparedWithByService, tc.targets) {
				t.Errorf("changes were read against %v, want %v", reader.comparedWithByService, tc.targets)
			}
		})
	}
}
