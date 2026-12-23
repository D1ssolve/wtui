package gitflow

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// WithTaskOverrides wraps these errors with the service name and diagnostic context.
var (
	ErrTaskOverrideEmptyService  = errors.New("service name cannot be empty")
	ErrTaskOverrideEmptyInto     = errors.New("into is required")
	ErrTaskOverrideSameTarget    = errors.New("then_into must differ from into")
	ErrTaskOverrideMissingType   = errors.New("missing task type")
	ErrTaskOverrideUnknownType   = errors.New("unknown task type")
	ErrTaskOverrideMultiTarget   = errors.New("multi-target rules cannot be overridden")
	ErrTaskOverrideMachine       = errors.New("task types with a machine cannot be overridden")
	ErrTaskOverrideInvalidClose  = errors.New("invalid close steps")
	ErrTaskOverrideRemovesSource = errors.New("mr.remove_source_branch")
)

// TaskServiceOverride redirects one service's review for a single task.
type TaskServiceOverride struct {
	Into     string `json:"into"`
	ThenInto string `json:"then_into,omitempty"`
}

// TaskOverride reports resolved task targets, excluding global-only overrides.
func (f *ResolvedGitFlow) TaskOverride(service string) (TaskServiceOverride, bool) {
	override, ok := f.taskOverridden[service]
	return override, ok
}

// WithTaskOverrides layers task targets over the global rules for the supplied
// branch types. The rest of the compiled flow remains shared and read-only.
func (f *ResolvedGitFlow) WithTaskOverrides(overrides map[string]TaskServiceOverride, types map[string]BranchType) (*ResolvedGitFlow, error) {
	if len(overrides) == 0 {
		return f, nil
	}
	layer := *f
	layer.serviceRules = make(map[string]map[BranchType]BranchTypeRule, len(f.serviceRules)+len(overrides))
	for service, rules := range f.serviceRules {
		layer.serviceRules[service] = maps.Clone(rules)
	}
	layer.taskOverridden = make(map[string]TaskServiceOverride, len(overrides))
	for _, service := range slices.Sorted(maps.Keys(overrides)) {
		if strings.TrimSpace(service) == "" {
			return nil, fmt.Errorf("task override %s: %w", service, ErrTaskOverrideEmptyService)
		}
		bt, ok := types[service]
		if !ok {
			return nil, fmt.Errorf("task override %s: %w", service, ErrTaskOverrideMissingType)
		}
		if _, exists := f.BranchTypes[bt]; !exists || bt == BranchTypeRelease {
			return nil, fmt.Errorf("task override %s: %w %q", service, ErrTaskOverrideUnknownType, bt)
		}
		override := overrides[service]
		override.Into = f.taskTarget(override.Into)
		override.ThenInto = f.taskTarget(override.ThenInto)
		rule, err := override.apply(f.RuleFor(service, bt))
		if err != nil {
			return nil, fmt.Errorf("task override %s: %w", service, err)
		}
		if layer.serviceRules[service] == nil {
			layer.serviceRules[service] = make(map[BranchType]BranchTypeRule)
		}
		layer.serviceRules[service][bt] = rule
		layer.taskOverridden[service] = override
	}
	return &layer, nil
}

func (f *ResolvedGitFlow) taskTarget(value string) string {
	value = strings.TrimSpace(value)
	switch value {
	case "production":
		return f.ProductionBranch
	case "integration":
		return f.IntegrationBranch
	}
	return value
}

func (o TaskServiceOverride) apply(base BranchTypeRule) (BranchTypeRule, error) {
	switch {
	case o.Into == "":
		return BranchTypeRule{}, ErrTaskOverrideEmptyInto
	case o.ThenInto == o.Into:
		return BranchTypeRule{}, ErrTaskOverrideSameTarget
	case len(base.ReviewTargets) > 1:
		return BranchTypeRule{}, ErrTaskOverrideMultiTarget
	case base.Machine != nil:
		return BranchTypeRule{}, ErrTaskOverrideMachine
	}

	// Copy only the inputs: applyCloseSteps derives all close fields afresh.
	rule := BranchTypeRule{
		Prefixes:      base.Prefixes,
		BaseBranch:    base.BaseBranch,
		Shared:        base.Shared,
		RequiresClean: base.RequiresClean,
		MR:            base.MR,
		Machine:       base.Machine,
		Close:         slices.Clone(base.Close),
	}
	review := Step{Kind: StepReview, Into: []string{o.Into}, Merge: base.MergeStrategy}
	// The compiler permits a merge or review only at the start of close.
	if len(rule.Close) > 0 && (rule.Close[0].Kind == StepMerge || rule.Close[0].Kind == StepReview) {
		rule.Close[0] = review
	} else {
		rule.Close = append([]Step{review}, rule.Close...)
	}
	if err := applyCloseSteps("close", &rule); err != nil {
		return BranchTypeRule{}, fmt.Errorf("%w: %w", ErrTaskOverrideInvalidClose, err)
	}
	rule.FollowUpInto = o.ThenInto
	if reason := SourceNeededAfterReview(rule); rule.MR.RemoveSourceBranch && reason != "" {
		return BranchTypeRule{}, fmt.Errorf("%w: %s", ErrTaskOverrideRemovesSource, reason)
	}
	return rule, nil
}
