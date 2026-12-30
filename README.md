<h1 align="center">wtui</h1>

<p align="center"><strong>One task. Multiple repositories. One terminal.</strong></p>

<p align="center">
  <a href="https://github.com/D1ssolve/wtui/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/D1ssolve/wtui"></a>
  <a href="go.mod"><img alt="Go" src="https://img.shields.io/github/go-mod/go-version/D1ssolve/wtui"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/github/license/D1ssolve/wtui"></a>
</p>

<p align="center">
  <a href="#get-started">Get started</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#workflows-and-releases">Workflows and releases</a> ·
  <a href="#documentation">Documentation</a> ·
  <a href="https://github.com/D1ssolve/wtui/issues">Issues</a>
</p>

**wtui is a terminal UI for work that spans multiple Git repositories.** Instead of creating branches, switching working copies and tracking pull requests separately for every service, group them under one task ID and manage their worktrees, reviews and releases together.

![wtui task overview showing repositories and their branch status](docs/images/wtui-overview.png)

https://github.com/user-attachments/assets/976ec6b9-acd5-47f9-a85c-33a191f46517

## How it works

1. **Create a task.** Give it an ID such as `PROJ-101` and select the repositories you need. wtui creates a branch and worktree in each repository.
2. **Develop in isolation.** Open the task in your editor or terminal. Each service has its own working copy, so you can work and commit normally without switching branches in your original clones.
3. **Review and merge.** Check Git state, open pull or merge requests, and see which services are ready. Review and CI still happen on GitHub or GitLab.
4. **Release when needed.** For a workflow that includes releases, choose per-service versions and advance the release through its configured steps.

A task links existing repositories without turning them into a monorepo. For example:

```text
~/dev/services/
├── api/                        # original Git clone
├── billing/                    # original Git clone
├── worker/                     # original Git clone
└── .tasks/
    └── PROJ-101/
        ├── api/                 # task worktree
        ├── billing/             # task worktree
        └── worker/              # task worktree
```

Each worktree is a normal Git working directory. Your editor, tests and coding agents work as usual.

## Get started

**[Download the latest release](https://github.com/D1ssolve/wtui/releases/latest)**

Prebuilt binaries are available for macOS, Linux and Windows (x64 and ARM64). Extract the archive and put the executable on your `PATH`.

Or install from source with Go 1.26.1 or newer:

```bash
go install github.com/D1ssolve/wtui/cmd/wtui@latest
```

### First task

You need Git 2.5+ and a directory containing your existing service clones. For pull requests or merge requests, install and authenticate [GitHub CLI (`gh`)](https://cli.github.com) or [GitLab CLI (`glab`)](https://gitlab.com/gitlab-org/cli).

If your repositories use `main` as their long-lived branch, start with GitHub Flow:

```bash
wtui init --root ~/dev/services --preset github-flow --yes
wtui flow
wtui
```

Replace `~/dev/services` with your own directory. `wtui init` creates a validated config; it never overwrites an existing one without `--force`. Run `wtui init` without flags if you prefer an interactive setup.

In the TUI:

| Key | Action |
| --- | --- |
| `i` | Create a task and select services |
| `o`, then a letter | Open the selected task in an editor or terminal |
| `V` | Check Git state (not application tests) |
| `S` | Sync task branches |
| `C` | Review and confirm the configured close plan, such as opening PRs/MRs |
| `M` | Check, confirm and merge ready PRs/MRs |
| `D` | Review and confirm cleanup candidates |

Press `?` for contextual keyboard help or `Ctrl+P` / `:` to find an action.

![Creating a task and selecting repositories](docs/images/workflows/feature-01-init.png)

## Workflows and releases

Choose the workflow your team already uses rather than adapting your repositories to a tool.

| Preset | When to use it |
| --- | --- |
| `github-flow` | Feature branches and reviews into `main`; no separate release lifecycle |
| `git-flow` | Integration in `develop`, production in `master`, with releases and hotfixes |
| `trunk-based` | Short-lived changes into `main`, with release branches and tags |

Customize the workflow in YAML: task types, review targets, release steps, QA gates, CI waits and hooks. Preview it with `wtui flow` or `W` in the TUI.

![Task lifecycle from feature development to review and merge](docs/images/task-workflow.png)

In workflows with releases, press `3`, then `N` to bundle tasks and choose service versions. Press `F` to advance the release through its configured steps. Released means the configured release steps finished; it does not prove deployment.

![Release progress for individual services](docs/images/release-workflow.png)

Need one service to follow a different path? Press `w` on that service to choose alternate close targets for that task. The other services keep their original workflow.

See the [step-by-step workflow guide](docs/workflows.en.md) for concrete feature, hotfix and release examples, and the [configuration reference](docs/configuration.md#workflow) for custom workflows.

## Fits your existing tools

- **GitHub and GitLab.** Open and track reviews with `gh` or `glab`. Merging is performed on the forge, and wtui reconciles the results.
- **Jira.** With the bundled Jira tracker configured, press `J` to browse issues from saved filters and start a task from its issue ID. Status transitions and comments are configurable. [Setup](docs/configuration.md#tracker)
- **Editors and terminals.** Open tasks in VS Code, Rider, Rex or other detected tools. wtui can also generate a task-specific VS Code workspace and, when the .NET CLI is available, a solution. [Setup](docs/configuration.md#opening-tasks)
- **Lazygit.** Open it for individual service-level Git operations.
- **Optional AI.** Use Codex CLI or Claude Code to draft PR/release text, explain an operation failure or draft a workflow. Normal Git operations do not require AI. [Setup](docs/configuration.md#ai)

![Starting a wtui task from a Jira issue](docs/images/tracker-highlight.gif)

## You stay in control

Review plans before closing, merging or cleaning up. wtui does not replace your test suite or bypass your forge's review requirements.

Finished task and release worktrees stay in place until you clean them up. `D` (or `P`) lists candidates, and you confirm removals. Remote branch deletion requires a separate confirmation; cleanup keeps tags.

![Reviewing a cleanup plan before accepting it](docs/images/manual-cleanup.png)

[Cleanup guide](docs/cleanup.md) · [Configuration reference](docs/configuration.md#release-cleanup)

## Documentation

- [From task to release (English)](docs/workflows.en.md) · [Русский](docs/workflows.md)
- [Configuration reference](docs/configuration.md)
- [Cleanup guide (Русский)](docs/cleanup.md)
- [Release notes](https://github.com/D1ssolve/wtui/releases)
- [Report an issue or suggest a feature](https://github.com/D1ssolve/wtui/issues)

## Development

```bash
git clone https://github.com/D1ssolve/wtui.git
cd wtui
make test
make lint
make build
```

A true-color terminal is recommended. On Windows, workflow hooks use `cmd.exe`; write them for that shell.

## License

[MIT](LICENSE).
