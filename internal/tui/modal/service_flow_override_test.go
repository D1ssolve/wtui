package modal

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/D1ssolve/wtui/internal/gitflow"
)

var (
	flowKeyEnter = tea.KeyPressMsg{Code: tea.KeyEnter}
	flowKeyEsc   = tea.KeyPressMsg{Code: tea.KeyEsc}
	flowKeyTab   = tea.KeyPressMsg{Code: tea.KeyTab}
	flowKeyUp    = tea.KeyPressMsg{Code: tea.KeyUp}
	flowKeyDown  = tea.KeyPressMsg{Code: tea.KeyDown}
	flowKeyNext  = tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl}
	flowKeyReset = tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}
)

var flowTestBranches = []string{"develop", "hotfix/x", "hotfix/y", "release/3.5.0", "Hotfix/Z"}

func newFlowDialog(saved gitflow.TaskServiceOverride) *ServiceFlowOverrideDialog {
	d := NewServiceFlowOverrideDialog("T-1", "svc-b", saved, []string{"develop"})
	d.SetBranches(flowTestBranches)
	return d
}

func pressFlow(d *ServiceFlowOverrideDialog, keys ...tea.KeyPressMsg) {
	for _, key := range keys {
		d.Update(key)
	}
}

func typeFlow(d *ServiceFlowOverrideDialog, text string) {
	for _, r := range text {
		d.Update(sendKey(string(r)))
	}
}

func submittedFlow(t *testing.T, d *ServiceFlowOverrideDialog) SubmitServiceFlowOverrideMsg {
	t.Helper()
	_, cmd := d.Update(flowKeyEnter)
	msg, ok := execCmd(cmd).(SubmitServiceFlowOverrideMsg)
	if !ok {
		t.Fatalf("enter gave %T, want SubmitServiceFlowOverrideMsg", execCmd(cmd))
	}
	return msg
}

func TestServiceFlowOverrideDialog_Enter_SubmitsTrimmedTargets(t *testing.T) {
	tests := []struct {
		name     string
		saved    gitflow.TaskServiceOverride
		into     string
		thenInto string
		want     gitflow.TaskServiceOverride
	}{
		{name: "typed targets are trimmed", into: " hotfix/x ", thenInto: " release/3.5.0 ", want: gitflow.TaskServiceOverride{Into: "hotfix/x", ThenInto: "release/3.5.0"}},
		{name: "prefilled override is submitted unchanged", saved: gitflow.TaskServiceOverride{Into: "hotfix/x", ThenInto: "release/3.5.0"}, want: gitflow.TaskServiceOverride{Into: "hotfix/x", ThenInto: "release/3.5.0"}},
		{name: "whitespace follow-up means none", into: "hotfix/x", thenInto: "   ", want: gitflow.TaskServiceOverride{Into: "hotfix/x"}},
		{name: "prefilled target is extended by typing", saved: gitflow.TaskServiceOverride{Into: "hotfix/"}, into: "y", want: gitflow.TaskServiceOverride{Into: "hotfix/y"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newFlowDialog(tt.saved)
			typeFlow(d, tt.into)
			pressFlow(d, flowKeyNext)
			typeFlow(d, tt.thenInto)

			got := submittedFlow(t, d)
			if got.Override != tt.want || got.TaskID != "T-1" || got.ServiceName != "svc-b" || got.Clear {
				t.Fatalf("submit = %+v, want override %+v for T-1/svc-b without clear", got, tt.want)
			}
		})
	}
}

func TestServiceFlowOverrideDialog_EmptyInto_DoesNotSubmitAndRefocusesIt(t *testing.T) {
	tests := []struct {
		name     string
		into     string
		thenInto string
	}{
		{name: "blank"},
		{name: "whitespace only", into: "   "},
		{name: "follow-up without a target", thenInto: "release/3.5.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newFlowDialog(gitflow.TaskServiceOverride{})
			typeFlow(d, tt.into)
			pressFlow(d, flowKeyNext)
			typeFlow(d, tt.thenInto)

			if _, cmd := d.Update(flowKeyEnter); cmd != nil {
				t.Fatalf("an empty MR target must not submit, got %T", cmd())
			}
			typeFlow(d, "develop")
			if got := submittedFlow(t, d).Override.Into; got != "develop" {
				t.Fatalf("typing after the refusal went to Into = %q, want the MR target field", got)
			}
		})
	}
}

func TestServiceFlowOverrideDialog_CtrlR_SubmitsClear(t *testing.T) {
	d := newFlowDialog(gitflow.TaskServiceOverride{Into: "hotfix/x", ThenInto: "release/3.5.0"})

	_, cmd := d.Update(flowKeyReset)
	got, ok := execCmd(cmd).(SubmitServiceFlowOverrideMsg)
	if !ok || !got.Clear || got.TaskID != "T-1" || got.ServiceName != "svc-b" {
		t.Fatalf("ctrl+r gave %#v, want a clear for T-1/svc-b", execCmd(cmd))
	}
}

func TestServiceFlowOverrideDialog_Esc_ClosesAlsoWhileSaving(t *testing.T) {
	for _, saving := range []bool{false, true} {
		d := newFlowDialog(gitflow.TaskServiceOverride{Into: "hotfix/x"})
		if saving {
			d.SetSaving()
		}
		_, cmd := d.Update(flowKeyEsc)
		if _, ok := execCmd(cmd).(CloseModalMsg); !ok {
			t.Fatalf("saving=%t: esc gave %T, want CloseModalMsg", saving, execCmd(cmd))
		}
	}
}

func TestServiceFlowOverrideDialog_Suggestions_FilterAndAccept(t *testing.T) {
	tests := []struct {
		name  string
		typed string
		keys  []tea.KeyPressMsg
		want  string
	}{
		{name: "tab accepts the first match", typed: "hot", keys: []tea.KeyPressMsg{flowKeyTab}, want: "hotfix/x"},
		{name: "matching ignores case", typed: "HOT", keys: []tea.KeyPressMsg{flowKeyDown, flowKeyTab}, want: "hotfix/y"},
		{name: "match in the middle of the name", typed: "3.5", keys: []tea.KeyPressMsg{flowKeyTab}, want: "release/3.5.0"},
		{name: "down stops at the last match", typed: "hot", keys: []tea.KeyPressMsg{flowKeyDown, flowKeyDown, flowKeyDown, flowKeyDown, flowKeyTab}, want: "Hotfix/Z"},
		{name: "up stops at the first match", typed: "hot", keys: []tea.KeyPressMsg{flowKeyDown, flowKeyUp, flowKeyUp, flowKeyTab}, want: "hotfix/x"},
		{name: "no match keeps the typed text", typed: "zzz", keys: []tea.KeyPressMsg{flowKeyDown, flowKeyTab}, want: "zzz"},
		{name: "empty field offers every branch", keys: []tea.KeyPressMsg{flowKeyDown, flowKeyDown, flowKeyDown, flowKeyTab}, want: "release/3.5.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newFlowDialog(gitflow.TaskServiceOverride{})
			typeFlow(d, tt.typed)
			pressFlow(d, tt.keys...)

			if got := submittedFlow(t, d).Override.Into; got != tt.want {
				t.Fatalf("Into = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestServiceFlowOverrideDialog_Tab_FillsOnlyTheFocusedField(t *testing.T) {
	d := newFlowDialog(gitflow.TaskServiceOverride{Into: "hotfix/x"})
	pressFlow(d, flowKeyNext)
	typeFlow(d, "rel")
	pressFlow(d, flowKeyTab)

	want := gitflow.TaskServiceOverride{Into: "hotfix/x", ThenInto: "release/3.5.0"}
	if got := submittedFlow(t, d).Override; got != want {
		t.Fatalf("override = %+v, want %+v", got, want)
	}
}

func TestServiceFlowOverrideDialog_Suggestions_ListOnlyMatchesOfTheFocusedField(t *testing.T) {
	d := newFlowDialog(gitflow.TaskServiceOverride{})
	typeFlow(d, "rel")

	view := stripAnsi(d.View())
	if !strings.Contains(view, "release/3.5.0") || strings.Contains(view, "hotfix/y") {
		t.Fatalf("the list must hold the matches of the typed text only:\n%s", view)
	}
	pressFlow(d, flowKeyNext)
	view = stripAnsi(d.View())
	for _, branch := range flowTestBranches {
		if !strings.Contains(view, branch) {
			t.Fatalf("the empty second field must offer %q:\n%s", branch, view)
		}
	}
}

func TestServiceFlowOverrideDialog_Suggestions_ShowEightRowsAndFollowTheCursor(t *testing.T) {
	branches := make([]string, 12)
	for i := range branches {
		branches[i] = fmt.Sprintf("branch-%02d", i+1)
	}
	d := NewServiceFlowOverrideDialog("T-1", "svc-b", gitflow.TaskServiceOverride{}, nil)
	d.SetBranches(branches)

	view := stripAnsi(d.View())
	if !strings.Contains(view, "branch-08") || strings.Contains(view, "branch-09") {
		t.Fatalf("the list must show the first eight matches:\n%s", view)
	}
	for range serviceFlowSuggestionRows {
		pressFlow(d, flowKeyDown)
	}
	view = stripAnsi(d.View())
	if !strings.Contains(view, "branch-09") || strings.Contains(view, "branch-01") {
		t.Fatalf("the list must scroll to the highlighted ninth match:\n%s", view)
	}
	if got := submittedFlowAfterTab(t, d); got != "branch-09" {
		t.Fatalf("tab accepted %q, want the highlighted branch-09", got)
	}
}

func submittedFlowAfterTab(t *testing.T, d *ServiceFlowOverrideDialog) string {
	t.Helper()
	pressFlow(d, flowKeyTab)
	return submittedFlow(t, d).Override.Into
}

func TestServiceFlowOverrideDialog_WithoutBranches_TabKeepsTheTypedText(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*ServiceFlowOverrideDialog)
		shown string
	}{
		{name: "branches still loading", setup: func(*ServiceFlowOverrideDialog) {}},
		{name: "branches unavailable", setup: func(d *ServiceFlowOverrideDialog) { d.SetBranchesUnavailable("CAUSE-TOKEN") }, shown: "CAUSE-TOKEN"},
		{name: "remote has no branches", setup: func(d *ServiceFlowOverrideDialog) { d.SetBranches(nil) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := NewServiceFlowOverrideDialog("T-1", "svc-b", gitflow.TaskServiceOverride{}, nil)
			tt.setup(d)
			typeFlow(d, "hot")
			pressFlow(d, flowKeyDown, flowKeyTab)

			if view := stripAnsi(d.View()); !strings.Contains(view, tt.shown) {
				t.Fatalf("view must show %q:\n%s", tt.shown, view)
			}
			if got := submittedFlow(t, d).Override.Into; got != "hot" {
				t.Fatalf("Into = %q, want the typed text", got)
			}
		})
	}
}

func TestServiceFlowOverrideDialog_Saving_FreezesFieldsUntilTheFailureIsShown(t *testing.T) {
	d := newFlowDialog(gitflow.TaskServiceOverride{Into: "hotfix/x", ThenInto: "release/3.5.0"})
	d.SetSaving()

	typeFlow(d, "-edited")
	for _, key := range []tea.KeyPressMsg{flowKeyEnter, flowKeyReset, flowKeyTab, flowKeyNext} {
		if _, cmd := d.Update(key); cmd != nil {
			t.Fatalf("%s while saving gave %T, want nothing", key.String(), cmd())
		}
	}

	d.ShowFailure("CAUSE-TOKEN", "FIX-TOKEN")
	view := stripAnsi(d.View())
	if !strings.Contains(view, "CAUSE-TOKEN") || !strings.Contains(view, "FIX-TOKEN") {
		t.Fatalf("the rejected save must show its cause and next step:\n%s", view)
	}
	want := gitflow.TaskServiceOverride{Into: "hotfix/x", ThenInto: "release/3.5.0"}
	if got := submittedFlow(t, d).Override; got != want {
		t.Fatalf("override after the failure = %+v, want the submitted %+v", got, want)
	}
}

func TestServiceFlowOverrideDialog_Edit_ClearsTheShownFailure(t *testing.T) {
	d := newFlowDialog(gitflow.TaskServiceOverride{Into: "nope"})
	d.ShowFailure("CAUSE-TOKEN", "FIX-TOKEN")

	typeFlow(d, "x")
	if view := stripAnsi(d.View()); strings.Contains(view, "CAUSE-TOKEN") || strings.Contains(view, "FIX-TOKEN") {
		t.Fatalf("an edit must clear the previous failure:\n%s", view)
	}
}

func TestServiceFlowOverrideDialog_View_NamesTargetAndDefaults(t *testing.T) {
	d := NewServiceFlowOverrideDialog("T-1", "svc-b", gitflow.TaskServiceOverride{Into: "hotfix/x", ThenInto: "release/3.5.0"}, []string{"develop", "main"})

	view := stripAnsi(d.View())
	for _, want := range []string{"svc-b", "T-1", "hotfix/x", "release/3.5.0", "develop, main"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q:\n%s", want, view)
		}
	}
	if taskID, service := d.Target(); taskID != "T-1" || service != "svc-b" {
		t.Fatalf("Target() = %q, %q", taskID, service)
	}
}

func TestServiceFlowOverrideDialog_View_FitsTheTerminal(t *testing.T) {
	branches := make([]string, 12)
	for i := range branches {
		branches[i] = fmt.Sprintf("hotfix/3.4.%d-agreement-event-key", i)
	}
	for _, size := range [][2]int{{80, 24}, {100, 30}, {120, 40}, {80, 18}} {
		d := NewServiceFlowOverrideDialog("ITPR-804", "mxagreementservice", gitflow.TaskServiceOverride{}, []string{"develop"})
		d.SetTerminalSize(size[0], size[1])
		d.SetBranches(branches)
		d.ShowFailure("remote branch not found: hotfix/3.4.6-agreement-event-key on origin for mxagreementservice", "Choose a branch that exists on the remote.")

		framed := OverlayView(d.View(), size[0], size[1])
		if w, h := lipgloss.Size(framed); w > size[0] || h > size[1] {
			t.Errorf("%dx%d: dialog renders %dx%d:\n%s", size[0], size[1], w, h, stripAnsi(framed))
		}
	}
}

func TestServiceFlowOverrideDialog_View_NoLineWrapsInTheNarrowestDialog(t *testing.T) {
	d := NewServiceFlowOverrideDialog("ITPR-804", "mxagreementservice", gitflow.TaskServiceOverride{Into: "hotfix/3.4.6-agreement-event-key", ThenInto: "release/3.5.0"}, []string{"develop"})
	d.SetTerminalSize(80, 24)
	d.SetBranches([]string{"hotfix/3.4.6-agreement-event-key", "release/3.5.0"})

	contentWidth, _ := overlayContentSize(80, 24)
	for _, focusSecondField := range []bool{false, true} {
		if focusSecondField {
			pressFlow(d, flowKeyNext)
		}
		for i, line := range strings.Split(d.View(), "\n") {
			if got := lipgloss.Width(line); got > contentWidth {
				t.Errorf("second field focused = %t: line %d is %d cells, the dialog holds %d: %q", focusSecondField, i, got, contentWidth, stripAnsi(line))
			}
		}
	}
}
