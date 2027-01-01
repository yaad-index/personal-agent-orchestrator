# ADR 0158: Mount paths in tag environment variables and skills

**Status:** Implemented

Amends ADR-0112 point 5 and ADR-0152 point 3 for #1106.

## Context

Tools such as Go need absolute cache paths. Only the launch knows the
agent's workdir. Outside confinement there is no private bind destination.

## Decision

Resolve `${mount:<at>}` against the agent's launch mounts after merging tag
environment variables. Use the bind destination inside confinement.

At configuration load, reject an environment reference if no tag defines
the named mount. If another tag supplies it, reject the launch if the
agent lacks that mount. In environment values and skill files, write
`$${mount:` for a literal `${mount:`.

An unconfined agent may use the existing node paths directly when every
tag mount is referenced in the environment and allows concurrent writes, with no memory
folder. No bind or link is created. Other tag mounts still require
confinement. This preserves read-only and exclusive writer requirements
and leaves memory placement unchanged.

Resolve the same references in skill files at delivery, before hashing and
recording the last delivered text. Skip a skill with a missing target and
notify the operator. A bundle folder uses the skill name as its target.
Outside confinement it is already visible at its source path with node
permissions. No read-only bind is possible there.
