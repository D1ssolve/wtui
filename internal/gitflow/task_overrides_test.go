package gitflow

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const overrideService = "mxagreementservice"

func overrideFlow(t *testing.T, extra string) *ResolvedGitFlow {
	t.Helper()
	f, err := resolveYAML(t, "workflow:\n  extends: git-flow\n"+extra)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestWithTaskOverrides_Valid_ReplacesOnlyReviewStage(t *testing.T) {
	const global = `  services:
    mxagreementservice:
      task_types:
        feature:
          from: production
          close: [{review: {into: staging}}, {tag: {on: staging}}]
          mr: {draft: true, labels: [urgent]}
        hotfix: {from: maintenance}
    api:
      task_types:
        feature: {from: stable}
`
	for _, tc := range []struct {
		name, extra string
		input, want TaskServiceOverride
	}{
		{"feature override with follow-up", "", TaskServiceOverride{"hotfix/x", "release/3.5.0"}, TaskServiceOverride{"hotfix/x", "release/3.5.0"}},
		{"single merge becomes review", `  task_types:
    feature: {from: integration, shared: true, requires_clean: false, close: [{merge: {into: integration, merge: rebase, via_active_release: true}}]}
`, TaskServiceOverride{" production ", " integration "}, TaskServiceOverride{"master", "develop"}},
		{"tag cherry_pick and pipeline", `  task_types:
    feature:
      from: integration
      close: [{review: {into: integration, merge: squash}}, {tag: {on: production}}, {cherry_pick: {into: open_releases}}, pipeline]
`, TaskServiceOverride{" fix ", " "}, TaskServiceOverride{"fix", ""}},
		{"global and task override", global, TaskServiceOverride{"integration", "production"}, TaskServiceOverride{"develop", "master"}},
		{"prepend review before pipeline", `  task_types:
    feature: {from: integration, close: [pipeline]}
`, TaskServiceOverride{"release", ""}, TaskServiceOverride{"release", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, before := overrideFlow(t, tc.extra), overrideFlow(t, tc.extra)
			const bt = BranchTypeFeature
			layer, err := f.WithTaskOverrides(map[string]TaskServiceOverride{overrideService: tc.input}, map[string]BranchType{overrideService: bt})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(f, before) {
				t.Fatal("compilation mutated the original flow")
			}
			if got, ok := layer.TaskOverride(overrideService); !ok || got != tc.want {
				t.Fatalf("TaskOverride = %+v, %v; want %+v", got, ok, tc.want)
			}
			if _, ok := layer.TaskOverride("api"); ok {
				t.Error("reported task override for unrelated service")
			}
			base, got := before.RuleFor(overrideService, bt), layer.RuleFor(overrideService, bt)
			t.Logf("targets=%v follow-up=%q strategy=%s mr=%+v", got.ReviewTargets, got.FollowUpInto, got.CloseStrategy, got.MR)
			targets := []string{tc.want.Into}
			review := Step{Kind: StepReview, Into: targets, Merge: base.MergeStrategy}
			if got.CloseStrategy != CloseStrategyReviewRequest || got.ViaActiveRelease || got.MergeStrategy != base.MergeStrategy ||
				!slices.Equal(got.ReviewTargets, targets) || !slices.Equal(got.MergeTargets, targets) ||
				got.FollowUpInto != tc.want.ThenInto || len(got.Close) == 0 || !reflect.DeepEqual(got.Close[0], review) {
				t.Fatalf("incorrect review: %+v", got)
			}
			post := base.Close
			if base.CloseStrategy != CloseStrategyNone {
				post = post[1:]
			}
			if !reflect.DeepEqual(got.Close[1:], post) || got.TagOnClose != base.TagOnClose || got.TagSource != base.TagSource ||
				got.CherryPickToOpenReleases != base.CherryPickToOpenReleases || got.TriggerPipelineOnClose != base.TriggerPipelineOnClose ||
				!reflect.DeepEqual(got.MR, base.MR) || got.BaseBranch != base.BaseBranch || got.Shared != base.Shared ||
				got.RequiresClean != base.RequiresClean || !slices.Equal(got.Prefixes, base.Prefixes) {
				t.Fatalf("lost inherited policy: %+v, base %+v", got, base)
			}
			i := slices.Index(layer.ServicesForType(bt), overrideService)
			lines := layer.ServiceRuleDescriptions(bt)
			if i < 0 || i >= len(lines) {
				t.Fatalf("missing description for %s in %v", overrideService, lines)
			}
			// Base, close and MR policy, plus one field only for a follow-up.
			fields := strings.Split(lines[i], "; ")
			wantFields := 3 + strings.Count(base.MR.Describe(), "; ")
			if tc.want.ThenInto != "" {
				wantFields++
				if !strings.HasSuffix(lines[i], ": "+tc.want.ThenInto) {
					t.Errorf("description %q missing final target %q", lines[i], tc.want.ThenInto)
				}
			}
			if len(fields) != wantFields {
				t.Errorf("description fields = %v, want %d", fields, wantFields)
			}
			for _, other := range []string{"api", "web", overrideService} {
				for typ := range before.BranchTypes {
					if (other != overrideService || typ != bt) && !reflect.DeepEqual(layer.RuleFor(other, typ), before.RuleFor(other, typ)) {
						t.Errorf("changed unrelated rule %s/%s", other, typ)
					}
				}
			}
			got.Close[0].Into[0] = "changed"
			got.Close[0].Kind = StepMerge
			delete(layer.serviceRules["api"], bt)
			delete(layer.serviceRules, overrideService)
			if !reflect.DeepEqual(f, before) {
				t.Fatal("mutating layered rules changed original flow")
			}
		})
	}
}

func TestWithTaskOverrides_Empty_ReturnsOriginal(t *testing.T) {
	f := overrideFlow(t, "")
	if got, err := f.WithTaskOverrides(nil, nil); err != nil || got != f {
		t.Fatalf("got %p, %v; want %p, nil", got, err, f)
	}
}

type overrideProbe struct {
	name, service, into, then string
	bt                        BranchType
}

var overrideRejections = []struct {
	wantErr error
	probes  []overrideProbe
}{
	{ErrTaskOverrideEmptyService, []overrideProbe{
		{"empty service", "", "x", "", "feature"},
		{"blank service", "  ", "x", "", "feature"},
	}},
	{ErrTaskOverrideEmptyInto, []overrideProbe{
		{"empty into", overrideService, "", "", "feature"},
		{"blank into", overrideService, " \t", "x", "feature"},
	}},
	{ErrTaskOverrideSameTarget, []overrideProbe{
		{"then_into equals into", overrideService, "x", "x", "feature"},
		{"alias collision", overrideService, " master ", " production ", "feature"},
	}},
	{ErrTaskOverrideMissingType, []overrideProbe{
		{"missing type", overrideService, "x", "", ""},
	}},
	{ErrTaskOverrideUnknownType, []overrideProbe{
		{"unknown type", overrideService, "x", "", "nope"},
		{"reserved release", overrideService, "x", "", "release"},
	}},
	{ErrTaskOverrideMultiTarget, []overrideProbe{
		{"multi-target review", overrideService, "x", "", "multi"},
	}},
	{ErrTaskOverrideMachine, []overrideProbe{
		{"machine base", overrideService, "x", "", "machine"},
	}},
	{ErrTaskOverrideInvalidClose, []overrideProbe{
		{"invalid close steps", overrideService, "x", "", "invalid"},
	}},
	{ErrTaskOverrideRemovesSource, []overrideProbe{
		{"remove_source_branch with follow-up", overrideService, "x", "y", "remove"},
	}},
}

func TestTaskOverride_RejectionRows_CoverEachSentinelOnce(t *testing.T) {
	counts := make(map[error]int)
	for _, tc := range overrideRejections {
		if len(tc.probes) == 0 {
			t.Errorf("no inputs for %v", tc.wantErr)
		}
		counts[tc.wantErr]++
	}
	for _, sentinel := range []error{
		ErrTaskOverrideEmptyService, ErrTaskOverrideEmptyInto, ErrTaskOverrideSameTarget,
		ErrTaskOverrideMissingType, ErrTaskOverrideUnknownType, ErrTaskOverrideMultiTarget,
		ErrTaskOverrideMachine, ErrTaskOverrideInvalidClose, ErrTaskOverrideRemovesSource,
	} {
		if counts[sentinel] != 1 {
			t.Errorf("%v: got %d rows, want one", sentinel, counts[sentinel])
		}
	}
}

func TestWithTaskOverrides_Invalid_ReportsServiceAndReason(t *testing.T) {
	for _, tc := range overrideRejections {
		for _, input := range tc.probes {
			t.Run(input.name, func(t *testing.T) {
				f := overrideFlow(t, `  task_types:
    multi: {prefixes: [multi/], from: production, close: [{review: {into: [production, integration]}}]}
    remove: {prefixes: [remove/], from: integration, close: [{review: {into: integration}}], mr: {remove_source_branch: true}}
`)
				f.BranchTypes["machine"] = BranchTypeRule{Machine: &Machine{}}
				f.BranchTypes["invalid"] = BranchTypeRule{Close: []Step{{Kind: StepPipeline}, {Kind: StepTag}}}
				types := map[string]BranchType{}
				if input.bt != "" {
					types[input.service] = input.bt
				}
				_, err := f.WithTaskOverrides(map[string]TaskServiceOverride{input.service: {input.into, input.then}}, types)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("got %v, want errors.Is(err, %v)", err, tc.wantErr)
				}
				for _, other := range overrideRejections {
					if other.wantErr != tc.wantErr && errors.Is(err, other.wantErr) {
						t.Errorf("error also matches %v", other.wantErr)
					}
				}
				prefix := "task override " + input.service + ": "
				if !strings.HasPrefix(err.Error(), prefix) || strings.TrimSpace(err.Error()[len(prefix):]) == "" {
					t.Fatalf("got %v, want %q followed by a non-blank reason", err, prefix)
				}
				t.Log(err)
			})
		}
	}
}

func TestTaskOverride_RuleJSON_PreservesLegacyBytes(t *testing.T) {
	// Checkpoint identities hash the ordered bytes, not just the decoded fields.
	const legacy = `{"Prefixes":null,"BaseBranch":"","MergeTargets":null,"ReviewTargets":["hotfix/x"],"CloseStrategy":"review_request","MergeStrategy":"","RequiresClean":false,"TagOnClose":false,"TagSource":"","TriggerPipelineOnClose":false,"Shared":false,"ViaActiveRelease":false,"CherryPickToOpenReleases":false,"Close":null}`
	for _, tc := range []struct {
		name, data string
		wantReason bool
	}{
		{"no follow-up", legacy, false},
		{"follow-up", strings.TrimSuffix(legacy, "}") + `,"follow_up_into":"release/3.5.0"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rule BranchTypeRule
			if err := json.Unmarshal([]byte(tc.data), &rule); err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(rule)
			if err != nil || string(got) != tc.data {
				t.Errorf("marshaled rule = %s, error = %v, want %s", got, err, tc.data)
			}
			if reason := SourceNeededAfterReview(rule); (reason != "") != tc.wantReason {
				t.Errorf("source-needed reason = %q, want non-empty: %t", reason, tc.wantReason)
			}
		})
	}
}
