# task-service-flow-override Specification

## Purpose

Lets one service in one task get its own merge request target and an optional follow-up target, without changing the shared workflow config, and tracks both legs until the work arrives.

## Requirements

### Requirement: Task-scoped effective rule
The system SHALL compute an overridden service's rule from its current rule for the task branch type, replacing only the merge/review stage with a review into `into` using the inherited merge strategy, and inheriting tag, cherry-pick, pipeline and MR policy. Other services, other branch types and the shared config SHALL stay unchanged.

#### Scenario: Feature service with follow-up
- **WHEN** a git-flow `feature` service has override `{into: hotfix/x, then_into: release/3.5.0}`
- **THEN** its review targets are `[hotfix/x]`, its follow-up target is `release/3.5.0` and its MR policy matches the type rule

#### Scenario: Other services unaffected
- **WHEN** one service of a three-service task is overridden
- **THEN** the other two services still review into `develop` and the close uses the single-target path

#### Scenario: Global service override inherited
- **WHEN** a service has both a global `workflow.services` entry and a task override
- **THEN** tag and MR settings come from the global entry and only the targets are replaced

### Requirement: Override storage
The system SHALL store overrides under `services` in the task's `.wtui-task.json`, keep `issue` and `services` intact across each other's writes, refuse to rewrite a corrupt file, and drop a service's override when that service is removed from the task.

#### Scenario: Round trip preserves issue
- **WHEN** an override is set on a task whose metadata has an `issue`
- **THEN** reading the file returns both the issue and the override

#### Scenario: Corrupt metadata
- **WHEN** `.wtui-task.json` holds invalid JSON and an override is set
- **THEN** the operation fails and the file bytes are unchanged

#### Scenario: Service removed
- **WHEN** an overridden service is removed from the task
- **THEN** its key no longer appears under `services`

### Requirement: Set-time validation
The system SHALL reject an override, with the reason, when `into` is empty, `then_into` equals `into`, a target is a task-owned branch, a target is missing on origin, the inherited rule is multi-target or a machine type, the MR policy removes the source branch while a follow-up is set, or an open or merged task MR targets another branch.

#### Scenario: Same targets
- **WHEN** an override sets `then_into` equal to `into` for `mxagreementservice`
- **THEN** it is rejected with an error starting `task override mxagreementservice:`

#### Scenario: Missing remote branch
- **WHEN** `into` does not exist on origin
- **THEN** the error names the missing branch and the service

#### Scenario: Conflicting MR
- **WHEN** an open MR from the task branch already targets `develop`
- **THEN** the override is rejected, and a closed MR to `develop` does not block it

#### Scenario: Unsupported base rule
- **WHEN** the service's rule is a multi-target hotfix review or its task type has a machine
- **THEN** the override is rejected

### Requirement: Task operations use the scoped rule
The system SHALL use the task-scoped rule in close preview and execution, merge, workflow summary, sync, cleanup, prune, task machine observation, AI MR metadata, `E` context and `W`. If overrides can't be read, these operations SHALL fail before any git or forge mutation.

#### Scenario: Merge inspection
- **WHEN** `M` inspects an overridden service
- **THEN** it matches MRs into `into` for that service

#### Scenario: Unreadable overrides
- **WHEN** task metadata is corrupt and a close is planned
- **THEN** the error mentions `flow overrides` and no git or forge mutation is recorded

### Requirement: Override changes force close re-review
The close-plan fingerprint SHALL include the task's overrides, so setting or clearing one invalidates a confirmed plan. Tasks without overrides SHALL keep their existing fingerprint value.

#### Scenario: Override set after confirmation
- **WHEN** an override, even one into `develop`, is set after the close plan was confirmed
- **THEN** closing with the old fingerprint fails with the plan-changed error

#### Scenario: No overrides
- **WHEN** a task has no overrides
- **THEN** its fingerprint equals the pre-change value

### Requirement: Sync from the override target
The system SHALL sync an overridden service from `origin/<into>` instead of the integration branch, and SHALL say so in the output.

#### Scenario: Sync overridden service
- **WHEN** a task with an overridden service is synced
- **THEN** that service merges `origin/hotfix/x`, the output shows `sync from hotfix/x (task override)`, and other services merge the integration branch

### Requirement: Follow-up review lifecycle
After the first leg is proven by a merged MR or by ancestry, the system SHALL open one MR from `into` to `then_into` on `C`, without source branch removal, reuse an existing open one, and never push to either branch directly. The follow-up is done when the anchor commit is an ancestor of `origin/<then_into>`.

#### Scenario: Before the first leg
- **WHEN** the first leg isn't satisfied
- **THEN** the workflow waits on the first leg only

#### Scenario: First leg by ancestry
- **WHEN** the task tip equals the `into` tip and no MR exists
- **THEN** the service shows `follow-up needed` and the next action names `C`

#### Scenario: Open follow-up once
- **WHEN** `C` runs twice
- **THEN** exactly one MR `hotfix/x -> release/3.5.0` exists, with source removal off, and its URL is in the result

#### Scenario: Merged but not contained
- **WHEN** the follow-up MR is merged but `then_into` doesn't contain the anchor
- **THEN** the workflow shows a blocker for that service

### Requirement: Follow-up merge and completion gating
`M` SHALL merge an open follow-up MR through the existing merge paths, always with a merge commit. The task SHALL NOT be done or prunable, the tracker `mr_merged` event SHALL NOT fire, and cleanup SHALL NOT remove the service until every follow-up is done. `into` and `then_into` are never deletion targets.

#### Scenario: Merge commit and tracker
- **WHEN** the follow-up MR is ready and `M` merges it into the release branch
- **THEN** it uses the merge-commit method and `mr_merged` fires exactly once

#### Scenario: Cleanup waits
- **WHEN** the follow-up isn't done
- **THEN** cleanup excludes that service and never lists `hotfix/x` or `release/3.5.0` for deletion

### Requirement: Releases skip overridden services
A release that takes a task SHALL skip that task's overridden services, list each as `<service>: delivered by task override (<into> -> <then_into>)`, not block on them, and keep the task directory, metadata and worktree during release cleanup until the follow-up is done.

#### Scenario: Mixed-service task
- **WHEN** a release takes an ITPR-804-shaped task
- **THEN** the overridden service gets no version input and is listed as delivered by task override, and the other services are integrated

#### Scenario: Cleanup with follow-up pending
- **WHEN** release cleanup runs while the follow-up is pending
- **THEN** the task directory, `.wtui-task.json` and the overridden worktree are kept, and other services are cleaned

#### Scenario: Corrupt metadata in release
- **WHEN** a taken task's metadata is corrupt
- **THEN** release preparation fails naming the task and writes no release state

### Requirement: TUI override editor
The Services panel SHALL bind `w` to a dialog with "MR into" and "Then merge into" fields, prefilled from the task and with filtered remote-branch suggestions. `enter` saves the trimmed values, `ctrl+r` resets to the default and `esc` cancels. A failed save keeps the values and reports the failure.

#### Scenario: Set from the dialog
- **WHEN** the user presses `w`, types `hot`, accepts a suggestion with `tab`, fills `release/3.5.0` and presses `enter`
- **THEN** the override is saved and the close preview shows `then: hotfix/x -> release/3.5.0`

#### Scenario: Save fails
- **WHEN** the manager rejects the override
- **THEN** the dialog stays open with its values and the failure appears in the output

#### Scenario: Overlay
- **WHEN** `W` is opened on a task with overrides
- **THEN** a `Task overrides:` section lists the overridden services
