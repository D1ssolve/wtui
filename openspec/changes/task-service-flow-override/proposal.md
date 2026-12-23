# Proposal

## Why

Some multi-service tasks have one service that needs a different route. In ITPR-804, nine services follow the `feature` flow into `develop`, but `mxagreementservice` has to go into `hotfix/3.4.6-agreement-event-key` first and then on into `release/3.5.0`. Right now wtui can only express this through global `workflow.services` overrides. Those would affect every future task, so the second leg ends up as something the user has to remember by hand.

Two smaller defects came up in the same session. `E` merged a Rex failure with an unrelated, transient `remote get-url origin` failure into one explanation, and it recommended re-adding an origin that already existed. Opening a Rex session with `t` also reports a failure when Rex.app has Remote Control turned off, even though the session was found or created.

Ideal state (from the plan): IS-1 a per-task, per-service MR target and optional follow-up target, with no global config change; IS-2 other services keep the task type's flow; IS-3 close preview, `M`, workflow rows, services panel, sync, cleanup/prune, release preparation, tracker events, AI metadata, `E` context and `W` all use one effective rule; IS-4 the follow-up MR is opened and tracked, and the task isn't done, prunable, reported as merged or cleaned up until the follow-up target contains the work; IS-5 set and clear from the TUI with remote-branch suggestions and set-time rejection; IS-6 changing an override forces close-plan re-review; IS-7 `E` explains only the latest failure of the selected task against current state; IS-8 Remote Control off is a hint, not a failure.

Gaps: GAP-1 only global service overrides exist; GAP-2 task operations read rules with no task context; GAP-3 close has one merge/review stage and no follow-up; GAP-4 task metadata stores only `issue` and rewrites the whole file; GAP-5 no TUI action edits a service's flow and there's no remote-branch listing; GAP-6 task `E` sends the last 40 output lines with no error or state; GAP-7 the Rex `session.select` error is reported as a failure; GAP-8 release producers read task rules without overrides and block on mismatch.

## What Changes

- A per-task service override `{into, then_into}`, stored under `services` in the task's `.wtui-task.json` and layered onto the resolved workflow for that task only. Only the merge/review stage is replaced. Tag, cherry-pick, pipeline and MR policy are inherited.
- Set-time validation: remote branches must exist; `then_into` can't equal `into`; task-owned branch names are refused; multi-target hotfix rules and machine task types are refused; an open or merged MR from the task branch to another target is refused.
- A chained follow-up review `into -> then_into`, opened by `C` after the first leg is proven and merged by `M` always as a merge commit. It gates task completion, prune, the tracker `mr_merged` event and cleanup until `then_into` contains the work.
- Sync for an overridden service merges `origin/<into>`. Releases skip overridden services and keep the task directory until the follow-up is done.
- TUI key `w` on the Services panel opens a dialog with "MR into" and "Then merge into", with suggestions and reset. Close confirm, `W` and `E` show the task-scoped rule.
- `E` for a task explains only that task's latest recorded failure, with an output snapshot, the current workflow state and a recovery marker.
- With Rex Remote Control off, `t` reports a one-line hint and no failure.
- Docs: configuration reference plus the RU and EN workflow guides.

## Capabilities

### New Capabilities
- `task-service-flow-override`: per-task, per-service MR target and follow-up target, plus their storage, validation, effect on every task operation, the follow-up review lifecycle, release handling and the TUI editor.
- `failure-explanation`: what `E` sends and shows for a task failure (scope, state, recovery).
- `rex-session`: outcome reporting when `t` opens a Rex session.

### Modified Capabilities

None. No specs exist in this project yet.

## Impact

- Code: `internal/gitflow` (layered flow, `FollowUpInto`), `internal/task` (metadata, task-scoped flow in close/merge/sync/workflow/cleanup/prune/release, follow-up review), `internal/git` (remote-branch listing), `internal/tui` (`w` dialog, close confirm, flow overlay, failure tracking, Rex), `internal/ai` (task explanation instructions and parser).
- Data: `.wtui-task.json` gains an optional `services` map. Old files stay valid.
- No new dependencies. Global config, presets and `wtui flow` output don't change.
