# Design

## Context

See proposal.md for motivation. Rules are resolved today by `ResolvedGitFlow.RuleFor(service, type)` with global `workflow.services` entries, and `internal/task` reads them through about 25 call sites with no task context. Close supports one merge/review stage. Task metadata (`.wtui-task.json`) holds only `issue`.

## Goals / Non-Goals

**Goals:**
- One task-scoped flow object that every task operation reads, so no call site needs a task ID parameter.
- One delivery check (first leg plus follow-up) shared by workflow summary, prune, task cleanup and release cleanup.

**Non-Goals:**
- Overrides on multi-target hotfix rules or machine task types (rejected at set time).
- Any change to global config semantics, presets, `wtui flow` output or the release state machine.
- Any delete, force-push or direct push to `into` or `then_into` outside the existing `M` merge paths.

## Decisions

- **Task-scoped, not global (D2).** Overrides live in `.wtui-task.json`, and `ResolvedGitFlow.WithTaskOverrides` returns a copy with new service rules for the task branch type only. Rejected: global `workflow.services`, because branch names like `hotfix/3.4.6-*` belong to one task and would leak into every later task.
- **Scoped manager copy.** `manager.forTask` returns a shallow copy whose `flow` is the layered flow, so existing `RuleFor` call sites pick it up unchanged. Rejected: threading `taskID` through `RuleFor`/`branchRule`, which touches every call site and is easy to miss.
- **Targets only (D2, D3).** The dialog edits `into` and `then_into`; tag, cherry-pick, pipeline and MR policy are inherited. Rejected: a full close-step DSL editor, which is more UI than the use case needs and duplicates the compiler's validation.
- **Chained follow-up after merge (D1).** The second MR goes from `into` to `then_into` and opens only after the first leg is proven, so the whole hotfix branch up to the work reaches the release. Rejected: two MRs from the feature branch, which would bypass the hotfix and diverge from it. Rejected: a reminder only, because nothing would gate completion and the leg can still be forgotten.
- **Merge commit for the follow-up.** Completion is proven by ancestry of the anchor commit in `origin/<then_into>`; squash or rebase could never satisfy that, so `M` always merges the follow-up with a merge commit.
- **Fingerprint includes overrides (D7).** An `omitempty` field keeps old digests byte-identical and makes any set or clear force re-review.
- **Validation at set time (D5).** Errors appear in the dialog, not later in `C`.
- **Releases skip overridden services.** Their work travels through `then_into`, so integrating them again would double-deliver.
- **Per-task failure records for `E` (D10).** Failures are recorded per task with an output snapshot at report time, and a separate task instruction set plus a recovered flag stops stale repair advice. Release and generic explanations keep their instructions byte-identical.
- **Rex hint (D11).** A sentinel error from `session.select` with `not accepting actions` becomes an output hint followed by a clean completion.

## Risks / Trade-offs

- [Guarded flows: close, merge, sync, release and cleanup all change] → TDD table tests per todo on disposable bare-origin fixtures with fake forges, and existing release tests unmodified.
- [Forge deletes the task branch before follow-up verification] → overrides with a follow-up are rejected when the inherited MR policy removes the source branch.
- [A stale override after the `into` branch is deleted by its owning task] → no cross-task guard; the follow-up shows a blocker message instead.
- [Fake updates across many test files for new interface methods] → listed per todo so builds fail fast if one is missed.

## Migration Plan

No migration. Old `.wtui-task.json` files have no `services` and behave as before. Rollback is a revert; files with `services` are ignored by older binaries.
