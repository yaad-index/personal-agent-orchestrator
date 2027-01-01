# ADR 0153 — One profile for starting agents

**Status:** Implemented

Amends the naming in ADR-0065 points 5 and 7 and ADR-0146 point 4. Relates to #1070.

## Context

ADR-0146 withdrew configured agents. The two views of a file in
`profiles_dir` could still disagree about whether it would start an agent.
For example, a backend can accept the command in the file even when the
command contains a placeholder pao cannot expand.

## Decision

Where an older ADR calls an agent profile a template, read that as
**profile**. An agent is still a running or recorded instance. This decision
leaves trigger templates (ADR-0145) unchanged.

One loader checks each YAML file against the backend both as written and
with launch values substituted. It also checks the node's defaults,
accounts, transcript readers and skills. The file has one verdict.
Configuration checks reject a failed file. When the running node reads the
directory again, it lists the failure alongside the usable profiles.
The Profiles page shows the reason and offers a start action for valid
profiles. The Node page groups those profiles by backend.

## Consequences

The file format stays the same. A file that would have failed only at
launch can now prevent startup or reload. Run `pao config check` before
restarting. Actual launches still check the chosen name, directory, tags
and other values known only at that point.
