# failure-explanation Specification

## Purpose

Makes the `E` explanation for a task describe only that task's latest failure, using the current task state, so it never recommends fixing something that is already fine.

## Requirements

### Requirement: Task failure scope
For a selected task with a recorded failure, `E` SHALL send that task's latest failed operation, its error, and the output captured when it failed (at most 40 lines). Failures from other tasks or from unscoped operations SHALL be excluded.

#### Scenario: Unrelated earlier failure
- **WHEN** a Rex failure is followed by a workflow-load failure for task A, and A is selected
- **THEN** the request carries only the workflow failure and its output excludes the Rex lines

#### Scenario: Interleaved tasks
- **WHEN** a sync fails for A, then a push fails for B
- **THEN** selecting A sends A's sync failure and selecting B sends B's push failure

#### Scenario: No recorded failure
- **WHEN** the selected task has no recorded failure
- **THEN** the request matches the previous behaviour

### Requirement: Current state and bounded history
The task request SHALL include the current workflow state, next action and service rows, all redacted. At most 32 task failures SHALL be kept, evicting the oldest.

#### Scenario: Redaction
- **WHEN** the error contains `https://user:pass@host/x`
- **THEN** credentials are removed from the error and the output

#### Scenario: Eviction
- **WHEN** 33 different tasks record failures
- **THEN** the oldest is dropped

### Requirement: Recovered failures
When a later success of the same operation for the same task is observed, the failure SHALL be marked recovered. A recovered explanation SHALL show that the operation has since succeeded and SHALL show no repair steps.

#### Scenario: Recovered workflow load
- **WHEN** a workflow load for A fails and then succeeds
- **THEN** `E` shows the recovered line and no steps, whatever the assistant returns

#### Scenario: Release scope unchanged
- **WHEN** `E` is used with Releases focused
- **THEN** the request and instructions are unchanged
