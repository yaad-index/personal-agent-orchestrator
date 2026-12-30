# ADR 0152: Skills ship with the configuration folder

**Status:** Proposed

**Amends** ADR-0070 points 1, 3, 4 and 7. Extends ADR-0135 and follows ADR-0144. Refs #1044.

## Context

Rebuilding a node from its configuration used to leave its skills behind. A skill
that needed scripts also required a separate mount in every tag carrying it.
Those paths could drift apart as the skill moved or a user supplied an override.

## Decision

Skills remain content for agents to read. They travel alongside the settings
in `skills/` beside `pao.yaml`. An explicit `skills:` path takes precedence
during migration. A node without a source or skill references needs no folder.
Operators can use ordinary files or Git submodules. Sync and rollback populate
all submodules recursively at their recorded commits in both the validation
checkout and the installed tree.

Check, startup, reload and sync validate the node index, each named file and
folder, and every tag's skill names against the node index. A broken snapshot
is refused. A running node keeps its last accepted configuration. ADR-0070's
refresh rules still cover content edited between loads.

A tag gives a name. The agent's own user's source still takes precedence over
the node's for the entire entry. Alongside the file and description an entry
can specify a `folder` inside its source with no links along the path.
At start the sandbox mounts it read-only at `<name>/` in the working directory.
The skills block lists that path alongside the file. A tag mount there wins
and pao warns once while the clash persists.

## Consequences

The file and description can refresh while the agent runs. Folder changes,
including loss of access, take effect at the next start. Operators can remove
redundant mounts before retiring the path setting and refusing clashes in a
later change. Personal source locations stay on the person's record.
