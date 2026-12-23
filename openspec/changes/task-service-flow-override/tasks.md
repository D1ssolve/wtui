# Tasks

## 1. gitflow: compile per-task service overrides into a layered flow

- [ ] 1.1 Add `TaskServiceOverride` and `WithTaskOverrides` in `internal/gitflow/task_overrides.go`, returning a copy with a new service-rule map for the task branch type only; verify `f` is deep-equal before and after in a table test
- [ ] 1.2 Build the effective rule (review into `into` with the inherited merge strategy, re-run `applyCloseSteps`, resolve `production`/`integration` aliases, set `FollowUpInto`); verify the feature, merge-close, tag+cherry-pick and global-override rows pass
- [ ] 1.3 Add the error rows (empty service or `into`, `then_into == into`, unknown type, multi-target base, machine base, remove-source with follow-up), each prefixed `task override <service>:`; verify them with `go test ./internal/gitflow/ -run TaskOverride`
- [ ] 1.4 Add `TaskOverride(service)` backed by an unexported `taskOverridden` map; verify it reports a service that also has a global override
- [ ] 1.5 Add `FollowUpInto` (`omitempty`) to `BranchTypeRule`, make `SourceNeededAfterReview` return a reason when it is set, and append `; then: <target>` in `ServiceRuleDescriptions`; verify with tests and `go build ./... && go vet ./... && go test ./...`

## 2. task metadata: persist, validate, list, set and clear service overrides

- [ ] 2.1 Extend `taskMetadata` with `services` and add `updateTaskMetadata` (atomic write, corrupt file not rewritten); route `writeTaskIssue` through it; verify the round trip preserves `issue` and `services` and a corrupt file keeps its bytes
- [ ] 2.2 Add `readTaskServiceOverrides` (missing file gives nil, corrupt gives error); verify both cases in a table test
- [ ] 2.3 Add `ListRemoteBranches` to the git `Client` and `CommandClient` and update every fake; verify a bare-origin fixture returns `develop`, `hotfix/x`, `release/3.5.0` without `HEAD`
- [ ] 2.4 Add `ServiceFlowOverrides`, `ServiceRemoteBranches`, `SetServiceFlowOverride` and `ClearServiceFlowOverride` to `Manager`, with the lock, service, compiler, task-owned-branch, remote-branch and conflicting-MR checks; verify each rejection row
- [ ] 2.5 Clear the override in `RemoveService` and update every `Manager` fake; verify the key is gone and `go test ./internal/task/ ./internal/git/ -run 'ServiceFlowOverride|TaskMetadata|ListRemoteBranches'` passes

## 3. task: run every task-scoped operation on the task's layered flow

- [ ] 3.1 Add `manager.forTask` and `TaskFlow` on `Manager`; verify a task without overrides returns the same manager
- [ ] 3.2 Scope close, workflow, merge, cleanup, advance/observe, push/MR-create, sync and prune entry points after `lockTask`, wrapping errors as `read task <id> flow overrides`; verify with the grep completeness check and the ITPR-804-shaped fixture test
- [ ] 3.3 Make sync merge `origin/<into>` for overridden services and print the `(task override)` line; verify in a fixture test
- [ ] 3.4 Resolve the task flow in AI metadata through `metadataTaskSource.TaskFlow`; verify the target branch is `into` for the overridden service
- [ ] 3.5 Add `TaskOverrides` (`omitempty`) to the close-plan fingerprint and scope `closeServiceRules`; verify set/clear changes the fingerprint, a confirmed plan is rejected after a change, and a golden digest for tasks without overrides is unchanged
- [ ] 3.6 Verify corrupt metadata makes `PlanCloseTask` fail with `flow overrides` and zero mutating fake calls, then run `go build ./... && go vet ./... && go test ./...`

## 4. task: chained follow-up review (into -> then_into)

- [ ] 4.1 Add `FollowUpPlan` to `ServiceClosePlan` and fill it in `PlanCloseTask`; verify it appears in the plan and the fingerprint
- [ ] 4.2 Implement `serviceDelivered` (first-leg proof with anchor, plus follow-up ancestry after fetch); verify the merged-MR and ancestry anchors in fixture tests
- [ ] 4.3 Add follow-up rows to the workflow summary (needed, waiting, merged-not-contained, several open); verify cases (a), (b), (b2) and (e)
- [ ] 4.4 Open or reuse the follow-up MR in `C` with source removal off and add its URL to the result; verify case (c) creates exactly one MR
- [ ] 4.5 Merge open follow-up MRs in `M` through the existing paths with the merge-commit method and follow-up identity checks; verify case (d)
- [ ] 4.6 Gate the tracker `mr_merged` event on every follow-up being done; verify it fires exactly once in case (d)
- [ ] 4.7 Use `serviceDelivered` in prune and task cleanup, ignore closed off-target MRs in history classification, and never list `into`/`then_into` for deletion; verify case (f) and run `go test ./internal/task/ -run FollowUp`

## 5. release: respect task service overrides when a release takes tasks

- [ ] 5.1 Grep each release producer for rule reads, record the list in the evidence file, and resolve the task-scoped flow at each; verify the grep output
- [ ] 5.2 Skip overridden services in the release task plan, merge steps and version proposal, list them as delivered by task override, and make `checkReleaseTaskRule` skip instead of block; verify the mixed-task release plan test
- [ ] 5.3 Show skipped services as read-only rows with no version input in the release dialog and its preview; verify `go test ./internal/tui/modal/ -run 'CreateRelease.*Override'`
- [ ] 5.4 Keep the task directory, `.wtui-task.json` and the overridden worktree in release cleanup while the follow-up is pending, and schedule removal once it is done; verify both cleanup cases
- [ ] 5.5 Verify corrupt metadata fails release preparation with the task id and leaves the release directory unchanged, and that the existing release tests pass unmodified

## 6. tui: `w` service flow dialog and override display

- [ ] 6.1 Add the `w` action in the Services scope; verify the help overlay lists it
- [ ] 6.2 Add the service flow dialog with prefill, filtered suggestions, `tab`, `up/down`, `ctrl+n`, `enter`, `ctrl+r`, `esc` and the default hint; verify the dialog tests
- [ ] 6.3 Wire Set/Clear through a `Cmd`/`Msg` pair with success lines and task-scoped failure reporting that keeps the dialog open; verify the error-path test
- [ ] 6.4 Use `TaskFlow` in the task `E` request with a global fallback; verify the `FailureRequest` test carries the task flow description
- [ ] 6.5 Render the `then:` line in close confirm, `Task overrides:` in the `W` overlay and follow-up rows in the services panel at 80 columns; verify the `CloseConfirm` and `FlowOverlay` tests
- [ ] 6.6 Run the real-binary PTY QA on a disposable fixture with fake `glab`, then `GOOS=windows GOARCH=amd64 go build ./...`; verify the captured screens and recorded glab calls

## 7. tui/ai: `E` explains the latest failure with the current task state

- [x] 7.1 Add `Len` and `TextSince` to the output panel; verify across trimming
- [x] 7.2 Add the per-task failure map (bounded to 32), `lastFailureMark` and `reportTaskFailure` with a redacted snapshot at report time; verify eviction and snapshot stability
- [x] 7.3 Add `TaskID` to `CommandDoneMsg`, set it in every task command helper, and route task failures through `reportTaskFailure`; verify the interleaved A/B test
- [x] 7.4 Build the task `failureRequest` from the stored failure plus current workflow state, guidance and service rows; verify the Rex-then-workflow scenario and redaction
- [x] 7.5 Mark recovery on a later success of the same op and add `Recovered`/`Scope` to `ai.FailureRequest`; verify the recovery test
- [x] 7.6 Add `TaskExplainInstructions` and `ParseTaskExplanation`, selected by both clients when the scope is `task`, keeping `ExplainInstructions` byte-identical; verify the parser and client tests
- [x] 7.7 Render the recovered line without steps in the explanation modal and the output fallback; verify with `go test ./internal/tui/... ./internal/ai/ -run 'FailureRequest|Output|Explain|CommandDone'`

## 8. tui: Rex Remote Control off is a hint, not a failure

- [ ] 8.1 Return `errRexRemoteControlOff` from `openRexSession` when `session.select` stderr contains `not accepting actions`; verify with the Rex tests
- [ ] 8.2 In `rexTaskCmd`, print the Remote Control hint and chain a nil-error `CommandDoneMsg` with the same generation and `TaskID`; verify `TestRexTaskCmd_RemoteControlOff_ReportsHint`
- [ ] 8.3 Make the fake's `do` stderr configurable and move the existing failure test to stderr `boom`; verify `go test ./internal/tui/ -run Rex` passes

## 9. docs: per-task service overrides, follow-up review, `w`

- [ ] 9.1 Add a "Per-task service overrides" subsection to `docs/configuration.md` with the `services` JSON example; verify the example unmarshals and passes `WithTaskOverrides` in a discarded scratch test
- [ ] 9.2 Add the same content to the RU and EN workflow guides, and `w` to the README if it lists keys; verify RU/EN parity by read-through
- [ ] 9.3 Verify every documented statement maps to todos 1-8, a `then_into == into` example fails `WithTaskOverrides`, and `go test ./...` passes

## 10. Archive OpenSpec change task-service-flow-override

- [ ] 10.1 Confirm `openspec instructions apply --change task-service-flow-override --json` shows 0 remaining tasks before archiving
- [ ] 10.2 Run `openspec archive task-service-flow-override --yes` and verify the change moved under `openspec/changes/archive/`
- [ ] 10.3 Replace the placeholder Purpose in each new `openspec/specs/<capability>/spec.md` with the purpose from proposal.md and verify `openspec validate --specs --strict` exits 0
