package modal

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/D1ssolve/wtui/internal/ai"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/task"
)

func TestCloseTaskConfirmModal_ImplementsModal(t *testing.T) {
	var _ Modal = NewCloseTaskConfirmModal(domain.Task{}, task.ClosePlan{}, 80, 24)
}

func TestCloseTaskConfirmModal_ViewShowsPlanDetails(t *testing.T) {
	plan := task.ClosePlan{
		TaskID:     "IN-777",
		BranchType: gitflow.BranchTypeFeature,
		Warnings:   []string{"warn-1"},
		Services: []task.ServiceClosePlan{{
			ServiceName:    "api",
			SourceBranch:   "feature/IN-777",
			TargetBranches: []string{"develop", "main"},
			CloseStrategy:  gitflow.CloseStrategyDirectMerge,
			TagPlan:        &task.TagPlan{TagName: "v1.2.3", Version: "1.2.3"},
			ForgePlan:      &task.ReviewRequestPlan{TargetBranch: "develop"},
			PipelinePlan:   &task.PipelinePlan{Branch: "main"},
		}},
	}

	m := NewCloseTaskConfirmModal(domain.Task{ID: "IN-777", Phase: "feature"}, plan, 120, 40)
	view := stripAnsi(m.View())
	for _, want := range []string{
		"Close Feature Task: IN-777",
		"Branch type: feature",
		"Service | Source Branch | Targets | Close Strategy | Tag | Pipeline | Forge/MR",
		"api | feature/IN-777 | develop, main | direct_merge | v1.2.3 (1.2.3) | main | develop",
		"Warnings:",
		"warn-1",
		"Tag version:",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q: %s", want, view)
		}
	}
}

func TestCloseConfirm_FollowUp_ShowsThenLineUnderItsServiceOnly(t *testing.T) {
	review := func(name, target string, followUp *task.FollowUpPlan) task.ServiceClosePlan {
		return task.ServiceClosePlan{ServiceName: name, SourceBranch: "feature/T-1", TargetBranches: []string{target}, CloseStrategy: gitflow.CloseStrategyReviewRequest, FollowUp: followUp}
	}
	plan := task.ClosePlan{TaskID: "T-1", BranchType: gitflow.BranchTypeFeature, Services: []task.ServiceClosePlan{
		review("svc-a", "develop", nil),
		review("svc-b", "hotfix/x", &task.FollowUpPlan{Source: "hotfix/x", Target: "release/3.5.0"}),
		review("svc-c", "develop", nil),
	}}
	m := NewCloseTaskConfirmModal(domain.Task{ID: "T-1", Phase: "feature"}, plan, 120, 40)

	lines := strings.Split(stripAnsi(m.View()), "\n")
	row := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "svc-b | ") })
	if row < 0 || !strings.Contains(lines[row+1], "then: hotfix/x -> release/3.5.0") {
		t.Fatalf("the follow-up must sit under the svc-b row:\n%s", strings.Join(lines, "\n"))
	}
	if count := strings.Count(strings.Join(lines, "\n"), "then: "); count != 1 {
		t.Fatalf("then lines = %d, want one for the only service with a follow-up", count)
	}
	for _, size := range [][2]int{{80, 24}, {120, 40}} {
		if framed := stripAnsi(OverlayView(m.View(), size[0], size[1])); !strings.Contains(framed, "then: hotfix/x -> release/3.5.0") {
			t.Fatalf("%dx%d: the framed preview must keep the follow-up on one line:\n%s", size[0], size[1], framed)
		}
	}
}

// F4 B1: the draft is for what the close produces. Only a close that tags asks for tag metadata;
// a review-only close asks for the review, whose target the generator reads from the task flow.
func TestCloseTaskConfirmModal_MetadataRequest_PurposeFollowsWhatTheCloseProduces(t *testing.T) {
	review := task.ServiceClosePlan{ServiceName: "svc-a", SourceBranch: "feature/T-1", TargetBranches: []string{"develop"}, CloseStrategy: gitflow.CloseStrategyReviewRequest, ForgePlan: &task.ReviewRequestPlan{TargetBranch: "develop"}}
	overridden := review
	overridden.ServiceName, overridden.TargetBranches, overridden.ForgePlan = "svc-b", []string{"hotfix/x"}, &task.ReviewRequestPlan{TargetBranch: "hotfix/x"}
	followedUp := overridden
	followedUp.FollowUp = &task.FollowUpPlan{Source: "hotfix/x", Target: "release/3.5.0"}
	tagged := task.ServiceClosePlan{ServiceName: "svc-a", CloseStrategy: gitflow.CloseStrategyDirectMerge, TagPlan: &task.TagPlan{Version: "1.0.1", TagName: "v1.0.1"}}
	locked := tagged
	locked.TagPlan = &task.TagPlan{Version: "1.0.1", TagName: "v1.0.1", Locked: true}
	for _, tc := range []struct {
		name     string
		services []task.ServiceClosePlan
		want     ai.Purpose
	}{
		{"review-only", []task.ServiceClosePlan{review}, ai.PurposeMR},
		{"review-only with a task override", []task.ServiceClosePlan{review, overridden}, ai.PurposeMR},
		{"review-only with the follow-up shown", []task.ServiceClosePlan{review, followedUp}, ai.PurposeMR},
		{"tagging", []task.ServiceClosePlan{tagged}, ai.PurposeTag},
		{"tagging with a saved tag", []task.ServiceClosePlan{locked}, ai.PurposeTag},
		{"review and tag in one close", []task.ServiceClosePlan{review, tagged}, ai.PurposeTag},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewCloseTaskConfirmModal(domain.Task{ID: "T-1", Phase: "feature"}, task.ClosePlan{TaskID: "T-1", Services: tc.services}, 120, 40)
			request, ready := m.MetadataRequest()
			if !ready || request.Purpose != tc.want || !slices.Equal(request.TaskIDs, []string{"T-1"}) {
				t.Fatalf("request = %+v ready = %t, want purpose %q for task T-1", request, ready, tc.want)
			}
		})
	}
}

func TestCloseTaskConfirmModal_EnterSubmitsTaskIDAndTagVersion(t *testing.T) {
	m := NewCloseTaskConfirmModal(domain.Task{}, task.ClosePlan{
		TaskID: "IN-778",
		Services: []task.ServiceClosePlan{{
			ServiceName: "api",
			TagPlan:     &task.TagPlan{Version: "1.0.0"},
		}},
	}, 100, 40)

	modal, _ := m.Update(sendKey("2"))
	m = modal.(*CloseTaskConfirmModal)

	_, cmd := m.Update(sendSpecialKey(tea.KeyEnter))
	if cmd == nil {
		t.Fatal("enter must return submit cmd")
	}
	msg := execCmd(cmd)
	sub, ok := msg.(SubmitCloseTaskMsg)
	if !ok {
		t.Fatalf("expected SubmitCloseTaskMsg, got %T", msg)
	}
	if sub.TaskID != "IN-778" {
		t.Fatalf("task id mismatch: %q", sub.TaskID)
	}
	if sub.TagVersion != "1.0.02" {
		t.Fatalf("tag version mismatch: %q", sub.TagVersion)
	}
}

func TestCloseTaskConfirmModal_EscCloses(t *testing.T) {
	m := NewCloseTaskConfirmModal(domain.Task{}, task.ClosePlan{TaskID: "IN-779"}, 80, 24)
	_, cmd := m.Update(sendSpecialKey(tea.KeyEsc))
	if cmd == nil {
		t.Fatal("esc must return close cmd")
	}
	if _, ok := execCmd(cmd).(CloseModalMsg); !ok {
		t.Fatalf("expected CloseModalMsg, got %T", execCmd(cmd))
	}
}

func TestCloseTaskConfirmModal_DynamicColumnsHideOptionalWhenNoPlans(t *testing.T) {
	m := NewCloseTaskConfirmModal(domain.Task{ID: "IN-780"}, task.ClosePlan{
		TaskID: "IN-780",
		Services: []task.ServiceClosePlan{{
			ServiceName:    "api",
			SourceBranch:   "feature/IN-780",
			TargetBranches: []string{"develop"},
			CloseStrategy:  gitflow.CloseStrategyDirectMerge,
		}},
	}, 100, 40)

	view := stripAnsi(m.View())
	if !strings.Contains(view, "Service | Source Branch | Targets | Close Strategy") {
		t.Fatalf("expected base columns, got: %s", view)
	}
	for _, unexpected := range []string{" | Tag", " | Pipeline", " | Forge/MR"} {
		if strings.Contains(view, unexpected) {
			t.Fatalf("unexpected optional column %q in view: %s", unexpected, view)
		}
	}
}

func TestCloseTaskConfirmModal_TitleByPhaseAndVersion(t *testing.T) {
	tests := []struct {
		name string
		task domain.Task
		want string
	}{
		{name: "feature", task: domain.Task{ID: "ZA-553", Phase: "feature"}, want: "Close Feature Task: ZA-553"},
		{name: "release", task: domain.Task{ID: "ZA-553-release", Phase: "release", Version: "1.2.0"}, want: "Close Release Task: ZA-553-release (v1.2.0)"},
		{name: "hotfix", task: domain.Task{ID: "ZA-553-hotfix", Phase: "hotfix", Version: "1.2.1"}, want: "Close Hotfix Task: ZA-553-hotfix (v1.2.1)"},
		{name: "unknown", task: domain.Task{ID: "ZA-553"}, want: "Close Task: ZA-553"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := NewCloseTaskConfirmModal(tc.task, task.ClosePlan{TaskID: tc.task.ID}, 80, 24)
			if got := m.Title(); got != tc.want {
				t.Fatalf("Title() = %q, want %q", got, tc.want)
			}
		})
	}
}
