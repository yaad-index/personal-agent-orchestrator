# ADR 0150 — Ask the operator to accept an agent-made task

**Status** Proposed. Requires operator approval. Amends ADR-0073 points 5 and 6 and ADR-0148 points 1–3.

## Decision

When an agent creates an operator task without a human decision, dispatch
waits for acceptance. Send one question on each operator's permission-ask
channel. Show the title, maker, tags, profile and how to read the full task.
Offer **Accept** and **Reject** through the same buttons and commands used
for gate answers. The decision applies only to this task as it stands.

The task owns the wait. No gate timer can reject it. Accept releases it for
dispatch and Reject cancels it. A decision in chat, the UI or the CLI closes
the question on every channel.

Keep the full waiting notice and the outcome in the operational folder.
Omit the waiting notice from chat because the question already asks for the
decision. Other waits, including work no agent can take, keep their notices.
