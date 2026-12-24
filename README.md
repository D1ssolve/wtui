# wtui

[![Release](https://img.shields.io/github/v/release/D1ssolve/wtui)](https://github.com/D1ssolve/wtui/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/D1ssolve/wtui)](go.mod)
[![License](https://img.shields.io/github/license/D1ssolve/wtui)](LICENSE)

**One task, many repositories, one terminal.**

`wtui` is a terminal UI for managing task-scoped Git worktrees across multi-repository and microservice codebases.

https://github.com/user-attachments/assets/976ec6b9-acd5-47f9-a85c-33a191f46517

## Why wtui

A feature rarely stays inside one repository. You create the same branch several times, arrange worktrees by hand, repeat sync and push commands, open PRs/MRs, then remember which services are ready to merge and release.

`wtui` treats that work as one task. Pick the repositories once, then manage their worktrees, branches, validation, reviews and releases from one screen.

**A good fit if you:**
- Work on features that span several Git repositories or microservices.
- Want isolated working directories without repeatedly switching branches.
- Use GitHub or GitLab and need to track PR/MR readiness across services.
- Coordinate task branches and per-service release versions.

Tools such as `lazygit` are excellent inside one repository. wtui focuses on the *cross-repository task and release lifecycle*, and opens lazygit for individual services.

![wtui overview](docs/images/wtui-overview.png)

## Highlights

New in 0.24: per-task service flow overrides. When one service in a task has to go somewhere else - a hotfix branch, then on into a release - press `w` on it and set `into` and an optional `then into`; the other services keep the default flow. See the [release notes](https://github.com/D1ssolve/wtui/releases/tag/v0.24.0) and [per-task service overrides](docs/configuration.md#per-task-service-overrides).

New in 0.20: Jira issues inside wtui. Press `J` to pick an issue from your saved filters, `Enter` to start a task from it, and let wtui move the issue as the task progresses. See the [release notes](https://github.com/D1ssolve/wtui/releases/tag/v0.20.0).

![Jira issue to task: J lists issues, Enter creates the task, the issue moves to In Progress](docs/images/tracker-highlight.gif)

- **Task-scoped worktrees** - matching branches and worktrees across the repositories you select; sync, push, validate and inspect them together.
- **Your workflow, as configuration** - start from `git-flow`, `github-flow` or `trunk-based`, or describe your own task types and release state machines in YAML: gates, QA loops, CI waits, hooks, service order, per-service close targets.
- **One-off routes per task** - `w` sends one service of one task into another branch (say `hotfix/3.4.6`) and, optionally, on into a second one (`release/3.5.0`). `C` opens the follow-up MR once the first is merged, `M` merges it with a merge commit, and the service counts as delivered only when the final branch contains the work. Stored in the task, not in your config.
- **See what wtui will do** - `wtui flow` prints the compiled workflow; `W` in the TUI, `wtui flow --mermaid` and `wtui flow --html` (works offline) draw it.
- **GitHub and GitLab** - create and inspect MRs/PRs through `gh` or `glab`; merging stays on the forge and wtui reconciles the result. GitHub merge queues and GitLab merge trains, fork + upstream via `forge.remote`.
- **Issues** - link a Jira, GitHub or GitLab issue to a task (Jira keys need `issues.jira_url`), or start a task from a GitHub/GitLab issue.
- **Jira, as a plugin** - `J` lists issues from your named JQL filters (`Tab` switches them); `Enter` starts a task with the issue key as its ID. wtui moves the issue when the task is created and its MRs open or merge, and can comment the MR links ([`tracker:`](docs/configuration.md#tracker)). Other trackers plug in through the same small JSON protocol.
- **Releases** - per-service versions (optionally from Conventional Commits), promotion to production, tags, and GitHub/GitLab Release objects with the changelog.
- **Team defaults for MRs** - draft, labels, reviewers and assignees per task type or release ([`mr:`](docs/configuration.md#mr-policy)).
- **AI where it saves time (optional)** - MR and release texts, `E` explains the task's latest failure and the next step (and says when it has already recovered), `wtui flow --draft "how your team works"` writes a validated `workflow:` block. Codex CLI by default, or Claude Code with `ai.provider: claude`.
- **Focused workspaces** - a VS Code workspace per task, plus a .NET solution when the `dotnet` CLI is installed.
- **Open anywhere** - `o` then a letter opens the task (or a release folder) in any installed IDE or terminal, Rider and Rex included. Letters stay the same between runs, and `ctrl+r` in the menu rescans. To add tools or pin letters, see [Opening tasks](docs/configuration.md#opening-tasks).

## Key terms

- **Task**: a named unit of work (for example `PROJ-101`) that groups the same branch across several repositories.
- **Worktree**: an extra working copy of a repository. Each service in a task gets its own, so you never switch branches in your main clone.
- **MR/PR**: a merge request (GitLab) or pull request (GitHub). wtui creates them; the merge happens on GitHub/GitLab.
- **Release**: a wtui object that snapshots integrated work, promotes it to production, and tags versions per service.
- **Cleanup**: manual removal of finished task/release worktrees and directories. Always explicit, never automatic.

## Install

Download a binary from [GitHub Releases](https://github.com/D1ssolve/wtui/releases), or install from source:

```bash
go install github.com/D1ssolve/wtui/cmd/wtui@latest
```

## Quick Start

1. **Clone your service repositories** into one directory. wtui doesn't clone anything; it finds Git clones a few levels below that directory (`root_dir`). `git-flow` needs `master` and `develop` in every repository; with only `main`, use `github-flow` or `trunk-based`.
2. **Create a config** - `wtui init` asks for that directory, the task directory, the editor and a workflow, and writes a validated config (it never overwrites an existing one without `--force`). Non-interactive: `wtui init --root ~/dev --preset github-flow --yes`. Writing it by hand: see [minimal configuration](docs/configuration.md#minimal-configuration).
3. **Check and start** - `wtui flow` shows the workflow wtui will follow; `wtui` starts the TUI. `--config PATH` selects another file; `wtui --help` lists every command.
4. **Start a task** - press `i`, enter a task ID (for example `PROJ-101`) and select the repositories. wtui creates a branch and a worktree per service under `tasks_root/PROJ-101/`; press `o`, then a tool's letter, to open it in your IDE or terminal.

Press `?` for keyboard help in the focused panel, or `:` / `Ctrl+P` to search and run any action.

## Everyday flow

The default path from task to a cleaned-up release (with the `git-flow` preset):

1. **Develop** - work in the task worktrees. `V` validates Git state (clean worktree, no interrupted merge/rebase); it does not run your tests. `S` syncs branches.
2. **`C` (Close)** - shows a plan, then runs the task type's `close` steps: MRs for a `review` step, a direct merge for a `merge` step, then `tag`, `cherry_pick` or `pipeline` once the reviews are merged. A service with a task override (`w`) gets its own target and, if set, a follow-up MR on the next `C`.
3. **Review and CI** - complete reviews and wait for CI on GitHub/GitLab.
4. **`M` (Merge)** - rechecks readiness, asks for confirmation, merges ready MRs and verifies the result.
5. **Release** - in the Releases panel (`3`), `N` bundles merged tasks into a release and `F` moves it to its next step. With `git-flow`, `F` opens production MRs, `M` merges them, and `F` again back-merges and tags.
6. **`D` (Cleanup)** - remove finished task and release worktrees.

![Task workflow across multiple service worktrees](docs/images/task-workflow.png)

## Cleanup is always manual

Nothing is deleted automatically - not after Close, a merge, tagging or a finished release. Press `D` (or `P`) for a read-only scan of candidates, select what to remove, and confirm each item's plan; `d` skips the scan for the selected task or release. Remote branches are deleted only when you tick that and confirm it separately, and cleanup never deletes tags. Details: [cleanup guide (Russian)](docs/cleanup.md) and the [configuration reference](docs/configuration.md#release-cleanup).

![Manual cleanup review](docs/images/manual-cleanup.png)

## Release workflow at a glance

![Per-service release workflow](docs/images/release-workflow.png)

Prepare per-service versions, move each release through the steps your workflow defines, and tag from one release view. Full guides: [Russian](docs/workflows.md) and [English](docs/workflows.en.md).

## Optional Tools

- [`lazygit`](https://github.com/jesseduffield/lazygit) for service-level Git operations
- [`gh`](https://cli.github.com) for GitHub pull requests and workflows
- [`glab`](https://gitlab.com/gitlab-org/cli) for GitLab merge requests and pipelines
- `wtui-tracker-jira` (shipped with wtui) for Jira issues and status updates; see [Tracker](docs/configuration.md#tracker)

wtui detects available tools automatically. Press `.` to view their status.

## Requirements

- Git 2.5+
- On Windows, workflow `hook` commands run through `cmd.exe`, not `sh`, so write them for that shell. The Claude provider needs the native `claude.exe` on `PATH`.
- Go 1.26.1+ when installing from source
- A true-color terminal is recommended

## Documentation

- [Task-to-release workflows, step by step (Russian)](docs/workflows.md)
- [Task-to-release workflows, step by step (English)](docs/workflows.en.md)
- [Manual cleanup guide (Russian)](docs/cleanup.md)
- [Complete configuration reference](docs/configuration.md)
- [Releases](https://github.com/D1ssolve/wtui/releases)
- [License](LICENSE)

## Development

```bash
make test
make lint
make build
```
