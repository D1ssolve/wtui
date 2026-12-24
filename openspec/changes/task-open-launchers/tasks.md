# Tasks

## 1. launcher: catalog, letter assignment and launch commands

- [x] 1.1 Add `internal/launcher` with `Entry`, `Target`, `Proc` (`Detach`/`Foreground`) and the built-in catalog from design D2; verify a table test that every entry has a unique id, a name and at least one of `Commands` / `MacApps`
- [x] 1.2 Implement `Assign` exactly as design D4 (pins, stored keys, four passes, overflow, reserved menu keys); verify table tests for first letter, the Cursor/Claude/Code collision, a new tool listed first, a removed tool, a pin that displaces a stored key, an absent pinned id, >36 launchers, non-ASCII and digit-leading names, duplicate ids and duplicate/invalid/reserved pins (errors checked with `errors.Is`)
- [x] 1.3 Implement the per-entry open command for task and release targets (workspace for the VS Code family, `-n` for Zed, `.sln` for Rider, cwd flags for terminals, `open -na`/`open -a`/`warp://` on macOS app-only); verify a table test of `Proc` name/args/dir per entry, OS and target kind

## 2. launcher: detection and the state file

- [ ] 2.1 Implement detection with an injected environment (GOOS, PATH lookup, file existence, home) covering `/Applications`, `~/Applications`, prefix-matched JetBrains bundles and `PATH`; verify table tests per OS with fake bundles and commands
- [ ] 2.2 Implement `launchers.json` load/save in the wtui state directory (design D5) with atomic writes; treat missing, invalid, other-`goos` and other-`version` files as missing; verify tests for each case, a round trip and a failed write that keeps the in-memory result
- [ ] 2.3 Wire the state path and detection environment through `internal/app` dependencies; verify `go build ./...` and an app test that the launcher service is built with the XDG state path

## 3. config: `open` block

- [ ] 3.1 Add `open.tools` (`id`, `name`, `command`, `args`, `mode`) and `open.keys` to the config with defaults (`args: ["{dir}"]`, `mode: detach`) and unknown-key rejection; verify parse tests including a catalog id override
- [ ] 3.2 Validate entries and pins with path-based messages (missing id/name/command, repeated id, bad id format, bad mode, pin not one lowercase letter or digit, repeated pin, reserved menu key); verify one table row per rule, each failing for its own reason
- [ ] 3.3 Document `open:` and the `editor` behaviour in `docs/configuration.md`; verify the documented example config loads in a test

## 4. gitflow: reserved event keys

- [x] 4.1 Add `o` to and remove `O`, `R` from `reservedReleaseKeys` and `reservedTaskKeys`; verify a machine test where an event on `o` fails with the reserved-key error and one on `R` compiles, in both scopes
- [x] 4.2 Update the reserved-key lists in `docs/configuration.md`; verify `wtui flow` output in an existing describe test lists `o` and not `O`/`R`

## 5. tui: the `o` menu

- [ ] 5.1 Add the `LauncherMenu` modal (rows with keys, overflow rows, selection, scanning line, empty-state text, `esc`, `enter`, arrows, `ctrl+r`); verify modal tests for each key and the rendered rows
- [ ] 5.2 Add the `o` action in Tasks and Releases, load or scan through the launcher service, run `Detach` procs with `Start`, `Foreground` with the existing exec path, Rex through `rexTaskCmd`; verify model tests with a fake launcher service for task and release targets, a start failure with cause and next step, and the Rex Remote Control hint
- [ ] 5.3 Remove `O`, `R`, `t` from the action registry, panel dispatch and the release mutation guard; update help, footer and palette tests; verify `go test ./internal/tui/...` and `go test -race ./internal/tui/...`
- [ ] 5.4 Verify end to end in an isolated PTY with fake launcher commands on `PATH`: `o` lists them with letters, a letter starts the right command for a task and a release, `ctrl+r` picks up a newly added command, and a restart does not rescan

## 6. docs

- [ ] 6.1 Update README (Highlights, Everyday flow), `docs/workflows.md` and `docs/workflows.en.md` (aligned) to describe `o` and drop `O`, `R`, `t`; verify `grep` finds no task-opening mention of `O`, `R` or `t` in README and docs

## Workflow follow-up

- Archive the change with `openspec archive task-open-launchers --yes` after every group above is done and verified.
- Replace the placeholder Purpose of the new `task-launchers` spec and run `openspec validate --specs --strict`.
