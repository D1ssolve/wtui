# Proposal

## Why

Opening a task outside wtui is limited to one configured editor (`O`), Rider (`R`) and Rex (`t`). People switch between several IDEs and terminals during a task, and each other tool means leaving wtui and finding the task directory by hand. Adding a key per tool does not scale, and the free single keys are running out.

Ideal state (from the plan): IS-1 `o` in Tasks/Releases opens a small menu of the installed IDEs, terminals, Rider, Rex and the configured editor, one letter each, and the second key opens the task or release there; IS-2 letters come from the tool's name, collisions resolve deterministically, and a letter never moves when another tool is installed or removed, with config pins winning; IS-3 discovery runs once and is stored on disk, startup only reads it, and `ctrl+r` in the menu rescans; IS-4 each tool opens the right target the right way (workspace file, new window, solution, Rex session, terminal in the task directory, release folder); IS-5 other tools are added in config and a bad `open:` block fails at load with a path-based message; IS-6 a tool missing since the scan fails with a cause and a next step, and an empty menu says how to fix it; IS-7 macOS, Linux and Windows are supported; IS-8 help, palette, footer, README and the RU/EN docs show `o` and no longer mention `O`, `R` or `t`, and workflow event keys cannot take `o`.

## What Changes

- New `o` menu in the Tasks and Releases panels that lists launchers with one letter each and opens the selected task or release in the chosen tool.
- A built-in catalog of known IDEs and terminals, detected through macOS application bundles and `PATH`, plus user entries under a new `open.tools` config key.
- Stable letter assignment from the tool name, with `open.keys` pins and persistence of assigned letters.
- Discovery results and letters stored in a file in the wtui state directory; the menu rescans on `ctrl+r`.
- Release folders open in the editor with the same new-window flags that tasks already use.
- `o` becomes a reserved key for workflow event bindings in both the Tasks and Releases scopes; `O` and `R` are released from those lists (`t` was never reserved).
- **BREAKING**: a workflow machine event bound to `o` now fails config validation with the reserved-key error.
- **BREAKING**: the single keys `O` (editor), `R` (Rider) and `t` (Rex) are removed from the Tasks and Releases panels; these actions are now in the `o` menu.

## Capabilities

### New Capabilities
- `task-launchers`: discovering IDEs and terminals, assigning stable menu letters, storing them, and opening a task or release in the chosen tool from the `o` menu.

### Modified Capabilities
- `rex-session`: the Remote Control hint now applies to the Rex entry of the `o` menu instead of the `t` key.

## Impact

- New launcher catalog, detection, letter assignment and state-file code; new TUI overlay; removal of the `O`, `R` and `t` bindings and their help, footer and palette rows.
- Config: new `open:` block (`tools`, `keys`) with validation; `editor` keeps working and is listed first.
- Workflow config: `o` added to the reserved event keys.
- Docs: README, `docs/configuration.md`, `docs/workflows.md`, `docs/workflows.en.md`.
- No new dependencies.
