package ai

import (
	"errors"
	"testing"
)

func TestParseExplanation(t *testing.T) {
	e, err := ParseExplanation([]byte(`{"cause":" Tag push rejected. ","steps":["Fetch tags","","Press ctrl+r"]}`))
	if err != nil || e.Cause != "Tag push rejected." || len(e.Steps) != 2 {
		t.Fatalf("explanation = %+v, err = %v", e, err)
	}
	for _, bad := range []string{`{"cause":"x","steps":[]}`, `{"cause":"","steps":["a"]}`, `{"cause":"x\u001b[2J","steps":["a"]}`, `{"cause":"x","steps":["a"],"extra":1}`, `{"cause":"x","steps":["a"]}{}`} {
		if _, err := ParseExplanation([]byte(bad)); !errors.Is(err, ErrInvalidResponse) {
			t.Errorf("ParseExplanation(%s) error = %v, want ErrInvalidResponse", bad, err)
		}
	}
}

func TestParseTaskExplanation_EmptyStepsOnlyWhenRecovered(t *testing.T) {
	empty := []byte(`{"cause":"It has succeeded since.","steps":[]}`)
	if e, err := ParseTaskExplanation(empty, true); err != nil || e.Cause != "It has succeeded since." || len(e.Steps) != 0 {
		t.Fatalf("recovered explanation = %+v, err = %v", e, err)
	}
	if _, err := ParseTaskExplanation(empty, false); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("unrecovered empty steps error = %v, want ErrInvalidResponse", err)
	}
	if _, err := ParseExplanation(empty); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("ParseExplanation empty steps error = %v, want ErrInvalidResponse", err)
	}
	for _, bad := range []string{`{"cause":"x"}`, `{"cause":"x","steps":null}`, `{"cause":"x","steps":[""]}`, `{"cause":"","steps":[]}`, `{"cause":"x\u001b[2J","steps":[]}`, `{"cause":"x","steps":[],"extra":1}`} {
		if _, err := ParseTaskExplanation([]byte(bad), true); !errors.Is(err, ErrInvalidResponse) {
			t.Errorf("ParseTaskExplanation(%s) error = %v, want ErrInvalidResponse", bad, err)
		}
	}
}

func TestExplainInstructionsFor_SelectsByScope(t *testing.T) {
	if ExplainInstructionsFor(FailureRequest{}) != ExplainInstructions {
		t.Fatal("an unscoped request must use ExplainInstructions")
	}
	if ExplainInstructionsFor(FailureRequest{Scope: FailureScopeTask}) != TaskExplainInstructions || TaskExplainInstructions == ExplainInstructions {
		t.Fatal("a task request must use TaskExplainInstructions")
	}
}

func TestParseWorkflowDraft(t *testing.T) {
	got, err := ParseWorkflowDraft([]byte(`{"yaml":"workflow:\n  extends: github-flow"}`))
	if err != nil || got != "workflow:\n  extends: github-flow\n" {
		t.Fatalf("draft = %q, err = %v", got, err)
	}
	if _, err := ParseWorkflowDraft([]byte(`{"yaml":"root_dir: /\nworkflow: {}"}`)); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("a draft touching other keys must be rejected, got %v", err)
	}
}
