# task-launchers Specification

## Purpose

Discovers IDEs and terminals, assigns and stores stable menu letters, and opens a task or release from the `o` menu.

## Requirements

### Requirement: Open menu
In the Tasks and Releases panels, `o` SHALL open a menu that lists every available launcher with its letter. Pressing a listed letter SHALL open the selected task, or the selected release folder, in that launcher and close the menu. `esc` SHALL close the menu without opening anything. The single keys `O`, `R` and `t` SHALL NOT be bound in these panels.

#### Scenario: Open a task in a launcher
- **WHEN** a task is selected, the menu lists `[z]ed`, and the user presses `o` then `z`
- **THEN** Zed is started for that task's directory and the menu closes

#### Scenario: Open a release folder
- **WHEN** a release is selected in the Releases panel and the user presses `o` then a listed letter
- **THEN** that launcher is started for the release folder

#### Scenario: Cancel
- **WHEN** the menu is open and the user presses `esc`
- **THEN** the menu closes and no process is started

#### Scenario: Removed single keys
- **WHEN** a task is selected and the user presses `O`, `R` or `t`
- **THEN** no launcher is started

### Requirement: Launcher discovery
wtui SHALL find launchers from a built-in catalog of known IDEs, terminals, Rider and Rex. On macOS a catalog entry is available when its application bundle is in `/Applications` or `~/Applications` or its command is on `PATH`; on Linux and Windows when its command is on `PATH`. Entries from `open.tools` and the tool named by `editor` SHALL always be listed.

#### Scenario: Installed application found
- **WHEN** a catalog application bundle is present in `/Applications`
- **THEN** the menu lists that launcher after a scan

#### Scenario: Command on PATH found
- **WHEN** a catalog command such as `wezterm` is on `PATH`
- **THEN** the menu lists that launcher after a scan

#### Scenario: Not installed
- **WHEN** neither the bundle nor the command of a catalog entry exists
- **THEN** the menu does not list it

#### Scenario: Configured editor listed first
- **WHEN** `editor` names a command
- **THEN** that launcher is the first row of the menu

### Requirement: Stored launcher list
The scan result and the assigned letters SHALL be stored in `launchers.json` in the wtui state directory. Opening the menu SHALL read that file and SHALL NOT scan when the file is readable. When the file is missing or unreadable, the first `o` SHALL scan, show that it is scanning, and write the file. `ctrl+r` in the menu SHALL rescan and rewrite the file.

#### Scenario: No scan when stored
- **WHEN** `launchers.json` exists and the user presses `o`
- **THEN** the menu shows the stored launchers without scanning

#### Scenario: First use
- **WHEN** `launchers.json` does not exist and the user presses `o`
- **THEN** wtui scans, the menu shows the result, and `launchers.json` is written

#### Scenario: Rescan
- **WHEN** a new tool was installed after the last scan and the user presses `ctrl+r` in the menu
- **THEN** the menu lists the new tool and `launchers.json` is rewritten

#### Scenario: Unreadable file
- **WHEN** `launchers.json` contains invalid JSON
- **THEN** wtui scans as on first use and replaces the file

### Requirement: Stable letters
Each launcher SHALL get one lowercase letter or digit. A pin from `open.keys` SHALL win. A letter stored for a launcher SHALL be kept while that launcher is listed. Other launchers SHALL get the first free character of their name, then any later character of their name, then of their id, then the first free digit or letter. Installing or removing a launcher SHALL NOT change the letter of another listed launcher.

#### Scenario: First letter
- **WHEN** Zed is found and `z` is free
- **THEN** Zed gets `z`

#### Scenario: Collision
- **WHEN** Cursor, Claude and Code are found in this order with no stored letters
- **THEN** they get `c`, `l` and `o`

#### Scenario: New tool does not move letters
- **WHEN** Code has `o` stored and a newly installed Opera is listed before it
- **THEN** Code keeps `o` and Opera gets `p`

#### Scenario: Pin wins
- **WHEN** `open.keys` pins `c` to Claude and Cursor had `c` stored
- **THEN** Claude gets `c` and Cursor gets another free letter

#### Scenario: More launchers than letters
- **WHEN** more than 36 launchers are listed
- **THEN** the extra rows have no letter and can be opened with the arrow keys and `enter`

### Requirement: Opening each launcher
Each launcher SHALL open its target the way the tool expects: VS Code, VS Code Insiders, VSCodium and Cursor open the task's `.code-workspace` in a new window; Zed opens the directory in a new window; Rider opens `<taskID>.sln`; Rex opens the task's session; a terminal starts in the task directory. For a release, every launcher opens the release folder, with the same new-window behaviour.

#### Scenario: VS Code family
- **WHEN** the user opens a task in VS Code
- **THEN** `code` is started with `--new-window` and `<taskID>.code-workspace` in the task directory

#### Scenario: Rider
- **WHEN** the user opens a task in Rider
- **THEN** Rider is started with `<taskID>.sln` in the task directory

#### Scenario: Terminal
- **WHEN** the user opens a task in WezTerm
- **THEN** WezTerm is started with the task directory as its working directory

#### Scenario: Release in Zed
- **WHEN** the user opens a release folder in Zed
- **THEN** Zed is started with `-n` and the release folder

### Requirement: Custom launchers and pins
`open.tools` SHALL accept entries with `id`, `name`, `command` and optional `args`, where `{dir}` in `args` is replaced with the target directory. `open.keys` SHALL map a launcher id to one lowercase letter or digit. Loading the config SHALL fail with a message naming the key path when an entry is incomplete, an id repeats, a pin is not one lowercase letter or digit, a pin repeats, or a pin uses a key the menu reserves.

#### Scenario: Custom tool listed
- **WHEN** `open.tools` has `{id: nvim-term, name: Neovim, command: ghostty, args: ["-e", "nvim", "{dir}"]}`
- **THEN** the menu lists Neovim and opening it runs that command with the task directory

#### Scenario: Duplicate pin
- **WHEN** `open.keys` pins `c` to both `cursor` and `claude`
- **THEN** loading fails with a message naming `open.keys` and both ids

#### Scenario: Invalid pin
- **WHEN** `open.keys` pins `Z` to `zed`
- **THEN** loading fails with a message naming `open.keys.zed`

### Requirement: Launcher failures
When a launcher cannot be started, wtui SHALL report the cause and one next step, for example to rescan with `ctrl+r` in the menu. When no launcher is listed, the menu SHALL say so and name `ctrl+r` and `open.tools`.

#### Scenario: Tool removed since the scan
- **WHEN** the listed command no longer exists and the user opens a task with it
- **THEN** the output shows the cause and suggests `ctrl+r` in the `o` menu

#### Scenario: Empty menu
- **WHEN** no launcher is found
- **THEN** the menu says no launchers were found and names `ctrl+r` and `open.tools`

### Requirement: Reserved event key
Workflow machine events in the Tasks and Releases scopes SHALL NOT use `o`; `O` and `R` SHALL no longer be reserved.

#### Scenario: Event bound to o
- **WHEN** a release machine event has `key: o`
- **THEN** loading fails with the reserved-key error for that event

#### Scenario: Event bound to R
- **WHEN** a task machine event has `key: R`
- **THEN** the workflow compiles
