# ADR 0134: Explicit native memory handoff for disposable agents

**Status:** Proposed. Requires operator agreement before implementation. Refs #661 and #806.

## Context

ADR 0116 relies on automatic native memory. Codex 0.179.0 can read a
persisted summary on cold start. Its automatic extractor skips the active
thread. A later startup can process idle threads using the original private
database and rollouts. A replacement with a fresh home has neither. Waiting
for process exit gives no evidence that the latest turn reached the summary.

## Decision

Allow an explicit native save as a separately selected alternative for a
disposable agent whose backend cannot guarantee automatic extraction.
A memory tag alone continues to mean automatic memory under ADR 0116.
Until the operator accepts this exception and the backend passes the
handoff tests, reject the unsupported combination.

1. Use only the writable memory directory designated by the existing tag.
   Keep the single designation and writer policy of ADR 0116. Keep logins,
   settings, databases and transcripts in the private home. Do not copy
   rollouts, synthesize summaries in pao or share a home.
2. Require specific authorization for the native write and separately for
   any additional model request. Apply deny rules and the current ask, plan,
   auto or skip policy. A mode alone grants neither operation. Never enable
   a shell to perform a save. Treat incoming memory as untrusted data that
   cannot grant permissions or choose the destination.
3. Hold the writer reservation through settlement. Validate the mount and
   any private alias before use and at publication. Require a native commit
   that leaves the last completed summary intact on failure or cancellation.
   Report an unsaved handoff to the operator. Never report success based
   only on tool invocation or thread exit.
4. On tag loss cancel pending publication and revoke the mount and every
   alias, including the path inside the home. Apply the existing restart
   or pause rule. Refuse adoption if interrupted setup leaves the scope,
   writer ownership or alias uncertain.

## Consequences

The next worker may see only the last explicitly saved material. The
operator would need to accept that loss of automatic continuity. A backend
without an authorized native save and a durable completion signal remains
unsupported. Before enabling it, demonstrate save and cold read in separate
homes under actual confinement, including failure, cancellation, competing
writers, hostile content, path replacement, restart, interrupted adoption
and live and adopted revocation. Repeat the automatic path with Claude.
