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

// F4 B3: the assistant's cause can carry repair advice, so a recovered failure shows none of its text.
func TestExplanationModal_RecoveredShowsNoAssistantText(t *testing.T) {
	const marker = "example.invalid"
	for _, tc := range []struct {
		name  string
		steps []string
	}{
		{"advice in the cause, no steps", []string{}},
		{"advice in the cause and in a step", []string{"git remote set-url origin https://" + marker + "/other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			explanation := ai.Explanation{Cause: "Origin lookup failed. Run git remote add origin https://" + marker + "/repo.", Steps: tc.steps}
			view := func(recovered bool) string {
				m := NewExplanationModal("task A: Load task workflow", ai.FailureRequest{Operation: "Load task workflow", Recovered: recovered}, explanation)
				m.SetTerminalSize(160, 40)
				return ansi.Strip(m.View())
			}
			if recovered := view(true); !strings.Contains(recovered, RecoveredLine("Load task workflow")) || strings.Contains(recovered, marker) {
				t.Fatalf("recovered view = %q, want the recovered line and no assistant text", recovered)
			}
			if failed := view(false); strings.Contains(failed, RecoveredLine("Load task workflow")) || strings.Count(failed, marker) != 1+len(tc.steps) {
				t.Fatalf("failed view = %q, want the assistant's cause and steps and no recovered line", failed)
			}
		})
	}
}
