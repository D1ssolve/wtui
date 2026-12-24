# rex-session Specification

## Purpose

Reports the result of opening a task's Rex session with the Rex entry of the `o` menu when Rex.app isn't accepting remote actions.

## Requirements

### Requirement: Remote Control off is a hint
When the session is found or created but switching to it fails because Rex.app is not accepting actions, opening a task with the Rex entry of the `o` menu SHALL print a one-line hint to turn on Remote Control and SHALL finish its operation without a failure. Any other error SHALL stay a failure.

#### Scenario: Remote Control off
- **WHEN** the user opens a task with the Rex entry and `rex do session.select` exits 1 with `not accepting actions`
- **THEN** the output shows the Remote Control hint and the operation completes with no error

#### Scenario: Other error
- **WHEN** the user opens a task with the Rex entry and `rex do session.select` exits 1 with `boom`
- **THEN** the operation reports a failure
