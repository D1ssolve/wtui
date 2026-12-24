# Design

## Context

See proposal.md for the motivation. Today `O` routes to `editorTaskCmd` (`internal/tui/commands.go:233-240`), which picks `<taskID>.code-workspace` for the VS Code family and runs the editor through `execProcessCmd` with `--new-window` / `--new` (`commands.go:851-859`, `tea.ExecProcess`). Release `O`/`R` go through `openReleaseFolder` with a bare absolute path and no flags (`commands.go:242-263`). Rider is `riderTaskCmd` (`commands.go:229-231`); Rex is `rexTaskCmd` / `openRexSession` (`internal/tui/rex.go`). Keys live in the action registry (`internal/tui/actions.go:179-237`), which also feeds the footer, help and palette. An open modal receives keys before global routing (`internal/tui/model.go:396-400`). There is no persistent JSON state file yet; `logutil.XDGStateDir` (`internal/logutil/logutil.go:47`) and `fsutil.WriteFileAtomic` (`internal/fsutil/fsutil.go:63-94`) exist. Workflow event keys are checked against `reservedReleaseKeys` / `reservedTaskKeys` (`internal/gitflow/machine.go:174-179`).

## Goals / Non-Goals

**Goals:**
- One package owns launchers: catalog, detection, letter assignment, the state file and the command to run. The TUI only shows the menu and runs the returned command.
- Letter assignment is a pure function with a table-tested contract.
- Detection is injectable (file existence, `PATH` lookup, OS) so tests never depend on the machine.

**Non-Goals:**
- Enumerating every installed application.
- Watching the filesystem or rescanning in the background.
- A CLI subcommand for launchers.

## Decisions

### D1. New package `internal/launcher`
Files: `catalog.go` (built-in entries), `detect.go` (scan with an injected `Env{GOOS, LookPath, Exists, Home}`), `assign.go` (pure `Assign`), `store.go` (read/write `launchers.json`), `command.go` (build the process to run for a target). It imports neither `config` nor `tui`. `config` imports it only for the key alphabet and the menu's reserved keys, so validation and the menu share one definition.
Alternative: put it under `internal/tui`. Rejected: detection and the state file are not UI and would be untestable without the model.

### D2. Catalog entry shape
`Entry{ID, Name, Kind (ide|terminal|tool), Commands []string (PATH names, first found wins), MacApps []string (bundle names), Open func(target Target, found Found) Proc}` where `Target{Dir, TaskID, Workspace, Solution, IsRelease}` and `Proc{Name, Args, Dir, Mode}`. `Mode` is `Detach` (start and return) or `Foreground` (take over the terminal like today's `tea.ExecProcess`). Verified open commands:

| Entry | PATH | macOS app-only fallback | Linux/Windows |
| --- | --- | --- | --- |
| VS Code / Insiders / VSCodium / Cursor / Windsurf | `code --new-window <ws or dir>` (and `code-insiders`, `codium`, `cursor`, `windsurf`) | `open -na "<App>.app" --args --new-window <ws or dir>` | same CLI |
| Zed | `zed -n <dir>` (also `zeditor` on Linux) | `open -na Zed.app --args -n <dir>` | same CLI |
| Sublime Text | `subl --new-window <dir>` | `open -na "Sublime Text.app" --args --new-window <dir>` | same CLI |
| Rider / GoLand / IntelliJ IDEA / WebStorm / PyCharm | `rider <sln or dir>`, `goland`, `idea`, `webstorm`, `pycharm` (Toolbox scripts) | `open -na "<IDE>.app" --args <sln or dir>` | CLI |
| Ghostty | `ghostty --working-directory=<dir>` | `open -na Ghostty.app --args --working-directory=<dir>` | CLI |
| WezTerm | `wezterm start --cwd <dir>` | `open -na WezTerm.app --args start --cwd <dir>` | CLI |
| kitty | `kitty --directory <dir>` | `open -na kitty.app --args --directory <dir>` | CLI |
| Alacritty | `alacritty --working-directory <dir>` | `open -na Alacritty.app --args --working-directory <dir>` | CLI |
| iTerm2 / Terminal | - | `open -a iTerm <dir>` / `open -a Terminal <dir>` | - |
| Warp | - | `open warp://action/new_window?path=<url-escaped dir>` | - |
| Windows Terminal | `wt -d <dir>` | - | Windows |
| GNOME Terminal / Konsole | `gnome-terminal --working-directory=<dir>` / `konsole --workdir <dir>` | - | Linux |
| Rex | `rex` | - | uses the existing `openRexSession` flow |

Sources are recorded in the plan's Findings. Release targets pass the release folder in place of the workspace or solution. All catalog entries are `Detach`; GUI CLIs such as `code` return quickly, terminals would otherwise block the TUI until their window closes.

### D3. `editor` and `open.tools`
`editor` stays. If its basename matches a catalog command, that entry is moved to the top of the menu; otherwise wtui adds an entry `{id: editor, name: <basename>, Mode: Foreground}` so a terminal editor such as `nvim` keeps today's behaviour. `open.tools` entries are `{id, name, command, args, mode}`; `args` defaults to `["{dir}"]`, `mode` to `detach`. An `open.tools` id equal to a catalog id replaces that catalog entry, so users can change how a known tool is started.

### D4. Letter assignment
`Assign(AssignInput{Launchers, Pins, Previous, Reserved}) (AssignResult, error)`: (A) pins validated and reserved, absent pinned ids keep their key; (B) stored keys restored for listed launchers in list order; (C) four passes over the rest: first name character, remaining name characters, id characters, then `1234567890abcdefghijklmnopqrstuvwxyz`. Characters are ASCII `[a-z0-9]`, uppercase folded, everything else skipped. Leftover launchers go to `Overflow` (no key, reachable with arrows and `enter`). Keys reserved inside the menu: `esc`, `enter`, `up`, `down`, `ctrl+r`. The menu labels the key inside the name (`W[e]zTerm`) or as a prefix (`[7] …`) when it is not in the name.
Alternative: recompute deterministically each time. Rejected: an installed tool earlier in the list would move existing letters.

### D5. State file
`$XDG_STATE_HOME/wtui/launchers.json` (via `logutil.XDGStateDir("wtui")`), written with `fsutil.WriteFileAtomic`:
```json
{"version": 1, "goos": "darwin", "scanned_at": "2026-12-24T10:00:00Z",
 "launchers": [{"id": "zed", "path": "/Applications/Zed.app", "via": "app"}],
 "keys": {"zed": "z"}}
```
Only detection results and keys are stored; names and commands come from the catalog and config at load time, so a catalog update in a new wtui release takes effect without a rescan. A file for another `goos`, another `version`, or invalid JSON is treated as missing. A failed write keeps the in-memory result and reports one warning line.

### D6. TUI
A new action `o` in the Tasks and Releases scopes (`actions.go`) sends a message that the model turns into a `LauncherMenu` modal modelled on `HelpOverlay` (`internal/tui/modal/help_overlay.go:33-68`). The modal owns the second key: a listed letter emits `LaunchMsg{ID}`; arrows and `enter` select; `ctrl+r` emits `RescanLaunchersMsg`; `esc` closes. Loading and scanning run as `tea.Cmd`s; while scanning the menu shows a scanning line. `LaunchMsg` builds the `Proc` through `launcher` and runs it: `Detach` via `exec.Cmd.Start` with the process released, `Foreground` via the existing `execProcessCmd`; Rex keeps `rexTaskCmd`. `O`, `R` and `t` entries and their dispatch in `panels/tasks.go:463-471` and `panels/releases.go:113-121` are removed, as is the `O`/`R` check in the release mutation guard (`model.go:576-578`), which is moved to `o`.

### D7. Reserved workflow keys
Add `o` to `reservedReleaseKeys` and `reservedTaskKeys`; remove `O` and `R`. `describe.go:280` prints the lists, so `wtui flow` reflects the change without extra code.

## Risks / Trade-offs

- [Ghostty on Linux with a running single instance ignores `--working-directory`] → document it; users can override the entry through `open.tools` with `+new-window`.
- [Toolbox renames JetBrains app bundles per version, e.g. `Rider 2026.3.app`] → match bundle names by prefix (`Rider*.app`) and prefer the Toolbox shell script on `PATH`.
- [Removing `O`, `R`, `t` breaks muscle memory] → release notes and docs call it out; the menu shows every option after `o`.
- [A detached process hides start-up errors] → wait briefly only for `cmd.Start` errors (missing binary, permission); report them with the rescan hint.
- [Stored file from an older wtui] → `version` mismatch is treated as missing and rescanned once.
- [Detached children become zombies on Unix] → after `Start`, reap each child in a goroutine with `Wait`; never `Release` without waiting.
- [A console window flashes on Windows] → detached procs on Windows set `CREATE_NO_WINDOW`/`DETACHED_PROCESS` through a build-tagged helper, the same pattern as `internal/ai/internal/cliprocess/process_windows.go`.
- [Two wtui instances rewrite `launchers.json`] → writes are atomic and the menu re-reads the file on every open, so the last complete write wins and nothing is half-written.
- [Small terminals] → the menu scrolls like the help overlay and keeps the key hint line visible at 80x24 and 50x10.

## Migration Plan

No data migration. On upgrade the first `o` scans and writes `launchers.json`. Configs that bind a workflow event to `o` fail with the existing reserved-key message and must pick another key. Rollback: older wtui ignores `launchers.json` and the `open:` block would be rejected as an unknown key, so remove `open:` before downgrading.
