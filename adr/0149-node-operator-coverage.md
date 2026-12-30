# ADR 0149 — Node management covers the operator's whole node

**Status** Proposed. Requires operator approval. Amends ADR-0137 points 1 and 8.

## Decision

An operator action in the UI, CLI or configuration folder must have an equivalent
node tool. A missing equivalent is a bug. Record the tool or a tracking issue
when adding a surface. This scope ends at the current node.

Node-admin acts for the operator. Node-root adds secrets, grants and gate
policy. ADR-0137's protected settings and out-of-band secret values still
apply. Gate each act, including reads, at its own danger level and log the
actor and outcome.

Trigger definitions follow ADR-0145. Either tier may inspect every definition
and runtime. Changing, retiring or resuming a template whose old or new task
carries node authority requires node-root. Bind that authorization to the
definition so subsequent tag promotion on an ordinary agent template cannot
authorize privileged runs. Direct agent firing remains subject to ADR-0073.
Only the operator issues or rotates call keys.

## Consequences

Rename retires the old identity and its key. Preserve pause and pending
acceptance so a rename cannot serve as resume or acceptance. A renamed call
trigger needs a fresh operator-issued key.
