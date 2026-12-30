# ADR 0146: Node administrators can read the node log

**Status:** Proposed

**Amends:** ADR-0137 points 1 and 3. **Relates to:** #1033.

An agent allowed to update the node needs to see where an update stopped.
The service manager's journal is outside the agent's sandbox and may include
unrelated services.

Keep a bounded history in node state alongside standard error. The supervisor
and daemon write to the same history through restarts. Keep structured diagnostics on standard error. Store fixed event messages
and selected operational fields in the file. Mask credentials at the source.

Reading these events is node-admin upkeep. Gate each read under the shipped
yellow node-admin group, without the green exception for ordinary reads.
The operator can change that group and use the same filters locally or in the UI.
No agent receives filesystem or journal access.
