# ADR 0147: Node administrators can read the node log

**Status:** Proposed

**Amends:** ADR-0137 points 1 and 3. **Relates to:** #1033.

An agent allowed to update the node needs to see where an update stopped.
The service manager's journal is outside the agent's sandbox and may include
unrelated services.

Keep a bounded history in node state alongside standard error. The supervisor
and daemon write to the same history through restarts.
Format each record once and write the same line to standard error and the
file. Include error text and outbound connection details so a reader can
diagnose an update failure across restarts.

Keep info, warn and error records. Use the same rotation code for
`node.log` and the per-person `notices.jsonl` in #1040. Node settings
`log_rotation.max_bytes` and `log_rotation.backups` default to 1 MiB and
five backups. Before the next record would overflow a nonempty file,
discard excess backups, shift older files up and rename the active file
to suffix `.1`. Lock a stable sibling file across rotation and append,
and reopen the current path for each write so a supervisor and its
successor cannot keep writing to different generations.

Each source must omit or mask credentials before logging, including before
truncating a response. Keep library diagnostics with credentials masked.
Omit request bodies, signed download URLs and raw command input. Test both
outputs with credentials present.

Reading these events is node-admin upkeep. Gate each read under the shipped
yellow node-admin group, without the green exception for ordinary reads.
The operator can change that group and use the same filters locally or in the UI.
No agent receives filesystem or journal access.
