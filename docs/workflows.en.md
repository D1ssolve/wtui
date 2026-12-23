# From Task to Release

[Русский](workflows.md)

Short guide for the `git-flow` preset (`workflow: {extends: git-flow}`): `develop` is integration and `master` is production. The [trunk-based](#trunk-based) section covers `extends: trunk-based`. Run `wtui flow` to see what your configuration does at every step.

## Before You Start

1. Clone your services into one existing directory; wtui finds the clones there and never clones itself. This guide's `git-flow` needs `master` and `develop` in every repository; for `main` only, choose `github-flow` or `trunk-based`. Create a config with `wtui init` (see the [README](../README.md)), then check it with `wtui flow`. init never overwrites an existing config without `--force`. wtui refuses unknown or [removed keys](configuration.md#removed-keys) with the line number and a hint, so fix those first.
2. Authenticate `glab` for GitLab or `gh` for GitHub.
3. In wtui, press `,` to view the effective configuration and `.` to check available tools. `W` shows the workflow diagram (`←`/`→` for the built-in presets); `wtui flow --html > flow.html` saves it as a page that opens offline.

To build a variant, open a preset tab in `W` and press `e`.
Select a field with the arrow keys. `Enter` edits text, cycles a choice, or runs the selected action. Separate list entries with commas.
Each accepted edit updates the diagram below the form or shows the compiler error with its field path. `Tab` opens a scrollable diagram.
The draft starts from the **preset**, not your current config. Edit custom state machines and service-specific rules in YAML rather than in this form.

`Ctrl+S` shows the target file and warns about in-flight releases. `Esc` returns to the form without writing. Pressing `y` replaces the **entire `workflow` block**, including any hand-written settings inside it. wtui backs up the existing file next to the config and shows the new workflow on the `Current` tab without a manual restart. If another process has already changed the config since wtui loaded it, the write is refused.

A **task** groups same-named branches and worktrees across services. wtui creates **MRs/PRs**; review and CI run in the forge. A **release** prepares versions, production MRs/PRs, and tags.

## Feature

```mermaid
flowchart LR
    A["i: create task"] --> B["code and commits"]
    B --> C["V: check Git state"]
    C --> D["C: create MR/PR"]
    D --> E["review and CI in forge"]
    E --> F["M: check, confirm, merge MR/PR"]
    F --> G["D/P: manual cleanup"]
```

1. In Tasks (`1`), press `i`, enter an ID and select services. wtui creates `feature/<TASK>` and a worktree at `<tasks_root>/<TASK>/<service>` for every service. With a [tracker](configuration.md#tracker) configured, start from `J` instead: it lists Jira issues from your filters, `Tab` switches the filter, `v` shows one, and `Enter` opens the same dialog with the issue key as the ID. wtui then moves the issue along `tracker.transitions`.
![Feature task creation dialog in wtui](images/workflows/feature-01-init.png)
2. Press `O` for your editor, `R` for Rider, or `t` for the [Rex](https://www.superlogical.com/rex) session named after the task: wtui creates it with a Shell tab in the task directory, or switches to it if it is already open (it is also reachable from your phone). Switching needs Remote Control enabled in Rex settings. `B` opens the task's issue in the browser: the linked issue, or the Jira issue whose key is the task ID (needs `issues.jira_url`). Write code, run application tests, and commit normally. In Services (`Enter` or `2`), press `a` to add a service or `Enter` on a service to open lazygit.
![Feature task state before working in external tools](images/workflows/feature-02-overview.png)
3. Press `V`. This checks Git state, not application tests. `S` synchronizes branches with the remote.
![Feature task Git-state validation error in wtui](images/workflows/feature-03-validation-error.png)
4. Press `C`, review the plan, and confirm. With a `review` close step (the preset's `feature`), wtui pushes branches and creates MRs/PRs into `develop`. With a `merge` step, it updates the target branches directly without an MR/PR. An optional [`mr:` policy](configuration.md#mr-policy) adds draft, labels, reviewers or assignees; without it the MR/PR is plain.
![Feature Close confirmation in wtui](images/workflows/feature-04-close-confirm.png)
5. Complete review and wait for CI in the forge. wtui does not delete the task.
![Ready MRs before merging through wtui](images/workflows/feature-05-mr-ready.png)
6. When MRs/PRs are ready, press `M`: wtui rechecks readiness, asks for confirmation, merges ready requests, then verifies and records the result. For one service: Services, select service, then `m`.
![MR reconciliation in wtui](images/workflows/feature-06-mr-reconciliation.png)
7. When the task is no longer needed, start manual cleanup with `D` or `P`.
![Manual task cleanup candidates in wtui](images/workflows/cleanup-candidates-80x24.png)

## Release

```mermaid
flowchart LR
    A["3, N: create release"] --> B["prepare"]
    B --> C["regression"]
    C --> D["F: production MR/PR"]
    D --> E["review and CI in forge, M: merge"]
    E --> F["F: tags"]
    F --> G["D/P: manual cleanup"]
```

1. In Releases (`3`), press `N`, choose root tasks of the default type (`feature`) and service versions. The suggested version is the next patch after the local semver tag; without tags it is `0.1.0`.
![Feature task selection for a new release in wtui](images/workflows/release-01-create.png)
2. Review the preview and confirm prepare. By default every task branch must already be in `origin/develop`. With an `integrate_tasks` release step, each service instead needs one ready MR/PR into `develop`.
![Release prepare confirmation in wtui](images/workflows/release-02-prepare-confirm.png)
3. In `prepared`, run regression manually. If fixes are needed, test, commit, and push them in the release worktree before promotion.
![Prepared release state before external regression](images/workflows/release-03-prepared.png)
4. Press `F`. wtui creates a `release/<version> → master` MR/PR for every service.
![Prepared release state before creating production MRs](images/workflows/release-03-prepared.png)
5. Complete review and wait for CI in the forge, then press `M`. wtui checks, confirms, merges ready MRs/PRs, and stores the accepted merge SHA.
![Release awaiting merge through wtui](images/workflows/release-workflow-120x40.png)
6. Press `F` again. wtui checks `master`, merges the release branch back into `develop`, and creates and pushes annotated tags. `released` does not mean deployed.
![Released state after tagging in wtui](images/workflows/release-06-released.png)
7. If needed, clean up a released release with `D` or `P`.
![Manual cleanup plan for a released release in wtui](images/workflows/release-cleanup-80x24.png)

Temporary integration worktrees are an internal prepare resource. wtui removes them by default; `release.keep_integration_worktrees: true` preserves them for debugging. This never removes a task or release directory.

## Hotfix

```mermaid
flowchart LR
    A["i: hotfix"] --> B["code, V"]
    B --> C["C: MR/PR into master and develop"]
    C --> D["review and CI in forge, M: merge"]
    D --> E["C: tags"]
    E --> F["D/P: manual cleanup"]
```

These steps are for a hotfix that closes through MRs/PRs:

```yaml
workflow:
  extends: git-flow
  task_types:
    hotfix:
      prefixes: ["hotfix/"]
      from: production
      shared: true
      close:
        - review: {into: [production, integration]}
        - tag: {on: production}
```

The preset's own hotfix instead merges directly into `master` and `develop` and tags in a single `C`.

1. Create a task with `i` and choose the `hotfix` type. `hotfix/<TASK>` starts from `master`.
![Hotfix creation dialog from master in wtui](images/workflows/hotfix-01-init.png)
2. Develop and check Git state as for a feature task.
![Hotfix state after checking Git state](images/workflows/hotfix-02-overview.png)
3. Press `C`: wtui creates MRs/PRs into both `master` and `develop`.
![Hotfix post-action confirmation with MRs in wtui](images/workflows/hotfix-03-close-mr.png)
4. Complete review and wait for CI for both MRs/PRs in the forge, then press `M`: wtui checks, confirms, and merges ready requests, then verifies and records the result.
![Existing hotfix MRs in master and develop before merging through wtui](images/workflows/hotfix-04-mr-status.png)
5. Press `C` again for versions and tags. If it partially fails, press `C` again: the checkpoint preserves confirmed versions.
![Hotfix version and tag confirmation in wtui](images/workflows/hotfix-05-tag-confirm.png)
6. Clean up only after both merges and post-actions finish.
![Manual hotfix cleanup candidates in wtui](images/workflows/cleanup-candidates-80x24.png)

`H` on a hotfix converts it to a feature task: wtui creates `feature/<TARGET>` from the confirmed SHA, pushes branches with a lease, and deletes only unchanged local hotfix branches. The remote source branch remains.

## Trunk-based

With `workflow: {extends: trunk-based}` there is one long-lived branch, `main`.

```mermaid
flowchart LR
    A["i: change"] --> B["C: squash MR/PR into main"]
    B --> C["M: merge"]
    C --> D["3, N: cut release/<version> from main"]
    D --> E["qualification"]
    E --> F["F: tag the release branch"]
```

1. Any task without a known prefix is a `change`: its branch is the task ID, it starts from `main`, and `C` opens a squash MR/PR into `main`.
2. Releases are cut from `main` (`N`). There is no production MR and no back-merge.
3. A bug found during qualification is fixed on `main` with a `fix/<TASK>` task. After its MR/PR is merged, `C` cherry-picks the accepted merge into the release branch of every open release (`git cherry-pick -x`, pushed with a lease). Releases that already contain the fix are skipped; releases whose tag commit is already accepted are reported as not picked.
4. `F` tags the current tip of the release branch. A retry keeps that commit and refuses if the branch was rewritten.

## One Service, Another Target

When one service of a task has to go somewhere else, for example a feature that must land in `hotfix/3.4.6-agreement-event-key` and then in `release/3.5.0`, open Services, select the service and press `w`. Fill in `into` and, if needed, `then_into`, then press `Enter`. `Ctrl+R` returns the service to the configured rules.

1. `C` opens the MR into `into`. After it's merged, `C` opens a follow-up MR into `then_into`, and `M` merges it as a merge commit.
2. `S` syncs the service from `into`.
3. Releases skip this service. wtui never deletes `into` or `then_into`.
4. You can't set an override while the service is in an active release, and it isn't supported for multi-target rules or task types with a `machine`.

Details: [Per-task service overrides](configuration.md#per-task-service-overrides).

## Your Own Release Lifecycle

Releases run on a state machine. Besides `extends` presets you can describe it in `workflow.release.machine`: QA sign-off with a reject-and-fix loop, staging deploy hooks, waiting for green CI, environment chains such as `main → pre-production → production`. In the Releases panel the footer shows the keys of the current state; `F` advances or re-checks, `M` merges the reviews the release waits for. See [Release state machine](configuration.md#release-state-machine).

## Manual Cleanup

Nothing is deleted automatically after Close, merge, tags, or finalize.

1. Press `D` or `P` in Tasks or Releases.
![Manual cleanup candidate list in wtui](images/workflows/cleanup-candidates-80x24.png)
2. wtui shows a read-only candidate list.
![Read-only cleanup candidates in wtui](images/workflows/cleanup-candidates-80x24.png)
3. Select tasks or released releases.
![Selected manual cleanup candidate in wtui](images/workflows/cleanup-candidates-selected-80x24.png)
4. Every selected item is planned again and requires separate confirmation.
![Task cleanup confirmation in wtui](images/workflows/task-cleanup-confirm-120x40.png)

Cleanup removes worktrees, generated metadata, and task/release directories. It deletes local task and release branches it proves merged and unchanged. Remote branches go only after you tick them and confirm a second dialog. Tags stay; only Delete Release (`x`) removes them. A directory with unknown files stays and returns an error, unless you confirm force. Steps aren't rolled back: if cleanup stops midway, finished steps stay done, so press `D` again.

More detail: [cleanup.md](cleanup.md). All keys and constraints: [configuration.md](configuration.md).

## When an Operation Stops

| Where | What to do |
|---|---|
| Close | Check the push and MRs/PRs, then repeat `C`. |
| Merge check | After review and CI pass, repeat `M`. |
| Release | For a recoverable `failed`, use `Ctrl+R` in Releases. After a partial production merge, use `M`, not `Ctrl+R`. |
| Cleanup | Removed items are not restored. Press `D` or `P` and create a new plan. A changed push URL or new file in the task directory also needs a new plan. |
| "is being changed by another wtui" | Another wtui window is running a locked operation on this task or release. Wait for it or close it, then repeat the action. Not every change takes this lock (see [Several wtui windows](configuration.md#several-wtui-windows)). |
| Running operation | If wtui marks it safe to interrupt, `Esc` then `y` cancels it; otherwise wtui asks you to wait. There's no rollback and wtui doesn't quit: check the reported outcome, then repeat the action. |
| Unclear failure | `E` asks the configured AI provider (Codex by default, Claude with `ai.provider: claude`) to explain the cause and next step. It changes nothing. |
