package modal

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/D1ssolve/wtui/internal/gitflow"
)

func TestWorkflowApplyRequiresVisibleWarningAndExplicitYes(t *testing.T) {
	flow, _ := gitflow.Resolve(nil)
	draft, _ := gitflow.NewDraft("git-flow")
	b := newWorkflowBuilder(NewFlowOverlay(flow, FlowPosition{}), draft)
	d := NewWorkflowApplyConfirm(b, "/tmp/example/config.yaml", 2)
	d.SetTerminalSize(80, 24)
	if view := d.View(); !strings.Contains(view, "2 in-flight") || !strings.Contains(view, "config.yaml") {
		t.Fatalf("missing warning or target: %s", view)
	}
	if _, cmd := d.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("Enter must not write")
	}
	y := sendKey("y")
	if _, cmd := d.Update(y); cmd == nil || cmd().(ConfirmWorkflowApplyMsg).Dialog != d {
		t.Fatal("missing explicit confirmation")
	}
	d.SetTerminalSize(30, 5)
	if _, cmd := d.Update(y); cmd != nil {
		t.Fatal("confirmation accepted while warning was hidden")
	}
	if m, _ := d.Update(tea.KeyPressMsg{Code: tea.KeyEsc}); m != b {
		t.Fatal("cancel lost draft")
	}
}
