package modal

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/D1ssolve/wtui/internal/domain"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

func taskOverrideBlock(view string) []string {
	lines := strings.Split(view, "\n")
	start := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, "Task overrides:") })
	if start < 0 {
		return nil
	}
	var block []string
	for _, line := range lines[start+1:] {
		if strings.TrimSpace(line) == "" {
			break
		}
		block = append(block, strings.TrimSpace(line))
	}
	return block
}

func TestFlowOverlay_TaskOverrides_ListTheTaskRuleOfEachOverriddenService(t *testing.T) {
	plain, err := gitflow.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	withGlobalRule, err := gitflow.ParseWorkflowYAML("workflow: {extends: git-flow, services: {svc-b: {task_types: {hotfix: {close: [{review: {into: [production]}}]}}}}}")
	if err != nil {
		t.Fatal(err)
	}
	override := map[string]gitflow.TaskServiceOverride{"svc-b": {Into: "hotfix/x", ThenInto: "release/3.5.0"}}
	services := []domain.Service{{Name: "svc-a", Branch: "feature/T-1"}, {Name: "svc-b", Branch: "feature/T-1"}}

	tests := []struct {
		name      string
		flow      *gitflow.ResolvedGitFlow
		overrides map[string]gitflow.TaskServiceOverride
		services  []domain.Service
		want      []string
	}{
		{name: "overridden service", flow: plain, overrides: override, services: services, want: []string{"svc-b"}},
		{name: "global rule of another branch type is not repeated", flow: withGlobalRule, overrides: override, services: services, want: []string{"svc-b"}},
		{name: "two overridden services keep the panel order", flow: plain, overrides: map[string]gitflow.TaskServiceOverride{"svc-a": {Into: "hotfix/y"}, "svc-b": override["svc-b"]}, services: services, want: []string{"svc-a", "svc-b"}},
		{name: "task without overrides", flow: plain, services: services},
		{name: "overridden service no longer in the task", flow: plain, overrides: override, services: services[:1]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			types := make(map[string]gitflow.BranchType, len(tt.overrides))
			for service := range tt.overrides {
				types[service] = gitflow.BranchTypeFeature
			}
			layered, err := tt.flow.WithTaskOverrides(tt.overrides, types)
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for _, service := range tt.want {
				i := slices.Index(layered.ServicesForType(gitflow.BranchTypeFeature), service)
				want = append(want, layered.ServiceRuleDescriptions(gitflow.BranchTypeFeature)[i])
			}

			o := NewFlowOverlay(tt.flow, FlowPosition{TaskType: "feature", TaskFlow: layered, TaskServices: tt.services})
			if got := taskOverrideBlock(stripAnsi(o.View())); !slices.Equal(got, want) {
				t.Fatalf("task overrides = %q, want %q\n%s", got, want, stripAnsi(o.View()))
			}
			o.Update(tea.KeyPressMsg{Code: tea.KeyRight})
			if strings.Contains(stripAnsi(o.View()), "Task overrides:") {
				t.Fatal("a preset tab must not show the selected task's overrides")
			}
		})
	}
}

func TestFlowOverlay_TaskOverrides_WithoutTaskFlowShowNothing(t *testing.T) {
	flow, err := gitflow.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	o := NewFlowOverlay(flow, FlowPosition{TaskType: "feature", TaskServices: []domain.Service{{Name: "svc-b", Branch: "feature/T-1"}}})
	if strings.Contains(stripAnsi(o.View()), "Task overrides:") {
		t.Fatal("without the task's flow there is nothing to list")
	}
}

func TestFlowOverlay_MarksPositionAndListsTransitions(t *testing.T) {
	flow, err := gitflow.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	o := NewFlowOverlay(flow, FlowPosition{TaskType: "hotfix", ReleaseState: "awaiting_master_merge", Visited: []string{"preparing", "prepared", "promoting"}})
	view := stripAnsi(o.View())
	for _, want := range []string{
		"▶ hotfix", "[C]", "✓ preparing", "▶ awaiting_master_merge", "hotfix/*",
		"[F] create master MRs ─▶ promoting", "[M] reconcile (merge ready reviews)",
		"when review merged ─▶ master_merged", "○ finishing",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("overlay missing %q:\n%s", want, view)
		}
	}
}

func TestFlowOverlay_ScrollsWithinHeight(t *testing.T) {
	flow, _ := gitflow.Resolve(nil)
	o := NewFlowOverlay(flow, FlowPosition{})
	o.SetTerminalSize(80, 14)
	if !strings.Contains(stripAnsi(o.View()), "scroll 1-6") {
		t.Fatalf("expected a scroll hint:\n%s", stripAnsi(o.View()))
	}
	o.Update(sendKey("G"))
	if !strings.Contains(stripAnsi(o.View()), "released") {
		t.Fatalf("G must reach the last state:\n%s", stripAnsi(o.View()))
	}
	if _, cmd := o.Update(tea.KeyPressMsg{Code: tea.KeyEsc}); cmd == nil {
		t.Fatal("esc must close the overlay")
	}
}

func TestFlowOverlay_PresetTabsDrawEachPreset(t *testing.T) {
	flow, err := gitflow.ParseWorkflowYAML("workflow: {extends: git-flow, branches: {production: prod}}")
	if err != nil {
		t.Fatal(err)
	}
	o := NewFlowOverlay(flow, FlowPosition{TaskType: "feature"})
	press := func(k tea.KeyPressMsg) string { o.Update(k); return stripAnsi(o.View()) }
	right := tea.KeyPressMsg{Code: tea.KeyRight}
	if view := stripAnsi(o.View()); !strings.Contains(view, "production prod") || !strings.Contains(view, "▶ feature") {
		t.Fatalf("current tab must show the configured flow and position:\n%s", view)
	}
	want := map[string]string{"git-flow": "production master · integration develop", "github-flow": "production main · integration main", "trunk-based": "production main · integration main"}
	for _, name := range gitflow.PresetNames() {
		view := press(right)
		if !strings.Contains(view, "preset "+name) || !strings.Contains(view, want[name]) || strings.Contains(view, "▶ feature") {
			t.Fatalf("tab %s must draw the preset without the selection:\n%s", name, view)
		}
	}
	if view := press(right); !strings.Contains(view, "production prod") {
		t.Fatalf("right after the last preset must wrap to the current flow:\n%s", view)
	}
	if view := press(tea.KeyPressMsg{Code: tea.KeyLeft}); !strings.Contains(view, "preset trunk-based") {
		t.Fatalf("left from current must wrap to the last preset:\n%s", view)
	}
}

func TestFlowOverlay_FramesWideEnoughForChains(t *testing.T) {
	flow, err := gitflow.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	o := NewFlowOverlay(flow, FlowPosition{})
	o.SetTerminalSize(100, 32)
	if view := stripAnsi(o.OverlayView()); !strings.Contains(view, "feature/* from develop ─[C]─▶ review into develop (merge_commit) ─▶ done") {
		t.Fatalf("a 100-column terminal must fit the feature chain on one line:\n%s", view)
	}
}

func TestFlowOverlay_PresetStaysVisibleOnSmallScreens(t *testing.T) {
	flow, _ := gitflow.Resolve(nil)
	o := NewFlowOverlay(flow, FlowPosition{})
	o.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	for _, size := range [][2]int{{40, 12}, {60, 16}, {80, 24}} {
		o.SetTerminalSize(size[0], size[1])
		for _, key := range []rune{'g', 'j', 'G'} {
			o.Update(sendKey(string(key)))
			view := stripAnsi(o.OverlayView())
			w, h := lipgloss.Size(view)
			if w != size[0] || h != size[1] || !strings.Contains(view, "[git-flow]") {
				t.Errorf("%dx%d after %c: got %dx%d:\n%s", size[0], size[1], key, w, h, view)
			}
		}
	}
}

func TestFlowOverlay_DrawsTaskTypeMachineAtItsState(t *testing.T) {
	flow, err := gitflow.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	machine := &gitflow.Machine{Initial: "coding", States: []gitflow.State{
		{ID: "coding", Kind: gitflow.StateWait, Wait: gitflow.WaitManual, Events: []gitflow.Event{{Name: "close", Key: "C", Action: gitflow.EventActionClose, To: "qa"}}},
		{ID: "qa", Kind: gitflow.StateWait, Wait: gitflow.WaitManual, Events: []gitflow.Event{{Name: "accept", Key: "A", Label: "accept", To: "done"}}},
		{ID: "done", Kind: gitflow.StateFinal, Outcome: gitflow.OutcomeReleased},
	}}
	rule := flow.BranchTypes[gitflow.BranchTypeFeature]
	rule.Machine = machine
	flow.BranchTypes[gitflow.BranchTypeFeature] = rule
	view := stripAnsi(NewFlowOverlay(flow, FlowPosition{TaskType: "feature", TaskState: "qa"}).View())
	for _, want := range []string{"feature/* from develop, machine:", "[C] close (confirm plan) ─▶ qa", "▶ qa", "[A] accept ─▶ done"} {
		if !strings.Contains(view, want) {
			t.Fatalf("overlay missing %q:\n%s", want, view)
		}
	}
}
