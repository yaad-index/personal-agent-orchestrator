# ADR 0122: An agent's runtime uses the backend adapter and the shared control plane

**Status:** Proposed

**Builds on:** 0002, 0007, 0008, 0011, 0033 (supersedes 0025), 0051 as amended by 0084 and 0093, 0077. **Relates to:** #575, #571–574.

## Context

pao already starts a backend through an adapter, pastes into tmux and reads
the backend's transcript. A second backend needs the same operations. Some
choices still escape the adapter. For example, the daemon tells an operator
which command renews a particular backend's credential. A directory's newest
transcript can also belong to a different agent if a backend shares its
session directory. That would deliver one person's messages to another.

## Decision

1. **One runtime contract, assembled from the existing parts.** A profile's
   `backend` selects an adapter in `builtin.Table` (0011, 0077). The control
   plane implements the common session operations for that adapter. Extend
   the existing interfaces where a backend needs a choice. Keep one table,
   one agent identity and one owner of live sessions. Only the adapter and
   the table name the backend. A running session keeps the backend it was
   launched with until it ends.

2. **pao decides what is granted.** Resolve the profile, account, tags,
   memory folder, skills, gate and confinement before launch. The adapter
   translates them into the backend's command, model and provider selection,
   configuration, environment, instruction locations and authentication.
   It supplies any backend-specific renewal instructions. pao retains
   credential custody, proxying, permission decisions and budget policy.
   The adapter declares the files it needs and the directories it owns.

3. **Keep terminal input and transcript output.** Launch and deliver through
   the existing control plane and tmux driver. The adapter and profile supply
   readiness, startup questions, keys and backend commands. The control
   plane handles message prefixes, ordering, holds and operator questions.
   A pane can establish readiness or a blocked menu. Only a transcript
   supplies agent output. Use the existing transcript reader and core.Entry
   for messages, tool calls, results and other records. Keep context and
   usage readers separate from conversational output.

4. **Bind output to the live session.** The adapter supplies a transcript
   location scoped to the agent. Keep the existing file or newest JSONL
   convention where it is unambiguous. For a shared history, resolve the
   session's own source in the adapter before following it. Live output,
   replay, context measurement and cleanup must agree on that source.
   Treat a pending first record as pending. On ambiguous ownership, report
   the problem and refuse to read or delete the candidate. A backend
   without a verified transcript source cannot offer a managed profile.

5. **Adopt in place.** pao decides when to launch, stop, restart or end.
   Stop terminates the session, restart launches afresh, and end also
   applies the agent's collection and cleanup policy. On daemon restart,
   match live tmux sessions to configured agents and recorded temporary
   agents. Restore identity and confinement through the existing adopter
   and reattach the same backend's reader at the live tail. Reuse existing
   durable state for any required session binding. If it cannot be verified,
   report the session and leave it alone. Never launch a replacement or
   pick the last conversation implicitly. Keep 0051's handling of lost
   requests, unknown sessions and unavailable credentials.

6. **Validate guarantees at the boundary.** Use the existing optional
   adapter interfaces and profile checks. Reject an unsupported requirement
   at configuration check when known, and recheck effective settings at
   launch, including dynamic grants. Identify the failing field and
   requirement. Preserve 0033's isolation of provisioned settings and
   0004's fail-closed gate. A hook parser alone proves neither coverage
   nor failure behavior. A backend may offer a restricted tool set only
   when excluded operations are demonstrably unavailable. Never silently
   weaken a profile or substitute another account. Optional features
   such as automatic compaction need no implementation until requested.

## What this ADR deliberately does NOT decide

Concrete Go signatures, new profile keys, the supported CLI versions and
which Codex configurations meet these guarantees. The
[capability matrix](../docs/design/agent-runtimes.md) tracks evidence and
the checks needed before enabling them.

## Consequences

The Claude Code extraction can be tested independently with existing
profiles and fixtures. A second adapter can reuse the same terminal,
mirror and daemon lifecycle. A CLI whose history or permissions cannot
satisfy the contract may have fewer supported configurations. A change
to the terminal mediator would require a separate decision.
