package modal

import (
	"strings"
	"testing"

	"github.com/D1ssolve/wtui/internal/ai"
	"github.com/charmbracelet/x/ansi"
)

func TestExplanationModal_RecoveredHidesSteps(t *testing.T) {
	explanation := ai.Explanation{Cause: "origin lookup failed", Steps: []string{"git remote add origin https://x"}}
	view := func(request ai.FailureRequest) string {
		m := NewExplanationModal("task A: Load task workflow", request, explanation)
		m.SetTerminalSize(160, 40)
		return ansi.Strip(m.View())
	}

	recovered := view(ai.FailureRequest{Operation: "Load task workflow", Recovered: true})
	if !strings.Contains(recovered, RecoveredLine("Load task workflow")) || strings.Contains(recovered, "remote add") {
		t.Fatalf("recovered view = %q, want the recovered line and no steps", recovered)
	}

	failed := view(ai.FailureRequest{Operation: "Load task workflow"})
	if strings.Contains(failed, RecoveredLine("Load task workflow")) || !strings.Contains(failed, "remote add") {
		t.Fatalf("failed view = %q, want the steps and no recovered line", failed)
	}
}
