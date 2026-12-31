# ADR 0157: Mount paths in tag environment variables

**Status:** Proposed

Amends ADR-0112 point 5 for #1106.

## Context

Tools such as Go need absolute cache paths. Only the launch knows the
agent's workdir. Outside confinement there is no private bind destination.

## Decision

Resolve `${mount:<at>}` against the agent's launch mounts after merging tag
environment variables. Use the bind destination inside confinement.

An unconfined agent may use the existing node paths directly when every
folder is referenced and explicitly allows concurrent writes, with no memory
folder. No bind or link is created. All other mount sets still require
confinement. This preserves read-only and exclusive writer requirements
and leaves memory placement unchanged.
