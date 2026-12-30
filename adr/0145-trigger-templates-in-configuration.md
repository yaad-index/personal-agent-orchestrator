# ADR 0145 — Trigger templates belong in configuration

**Status** Proposed. Refines ADR-0060 point 7 for #1035.

## Context

A rebuild from the configuration repository loses any trigger defined only
on the running node. Copying whole state records into that repository would
also copy firing history and key hashes.

## Decision

The checked configuration snapshot supplies one template per
`triggers/<name>.yaml` beside `pao.yaml`. Reload and sync replace the active
set. The CLI edits these files.

A `node-admin` or `node-root` agent edits any trigger template on the
operator's behalf through the configuration gate and tiers of ADR-0137.
On a Git-sourced folder, ADR-0140 governs the commit and push. This amends
ADR-0073 so that only agents acting as task-admin are refused creation or
replacement of call triggers and attachment of named secrets. Editing a
template never shows, issues or rotates a call key.

The state store joins the template by name to its schedule clock, pause and
acceptance state, history, last task, log and call key hash. Only an explicit
`pao triggers key` issues or rotates a key. Changing signal kind leaves the
hash dormant while the trigger cannot receive calls.

## Consequences

Removing a file retires its runtime on application. Renaming creates a new
identity. A config-only rebuild restores definitions and requires explicit
provisioning of call keys. Existing definitions are moved by hand.
