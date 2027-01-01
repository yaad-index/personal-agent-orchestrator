# ADR 0124: Serialize temporary Codex workers per subscription

**Status:** Withdrawn (#800): the managed worker experiment ended before adoption, and configured Codex agents continue to use the interactive adapter

**Builds on:** [0123](0123-subscription-authorization-for-temporary-agents.md), 0122.
**Relates to:** #596, #599, #624.

## Context

The owner can trade parallel execution for unattended coding work.
The [provider evidence in ADR 0123](0123-subscription-authorization-for-temporary-agents.md#provider-evidence)
leaves the intended local workload unconfirmed. Serial execution removes
the need for concurrent readers. It still requires a trusted workload,
a supported sign-in path and evidence of sustained renewal.

## Decision

Limit the first subscription mode to one trusted local owner on one
machine with one dedicated native login and one active temporary worker
per subscription. Queue later work before granting access to the login.
Do not enroll a login used independently by other clients. Keep the
concurrent design disabled under ADR 0123.

Require exclusive ownership from before login access through shutdown
and recovery. A terminal disconnect, timeout or daemon restart cannot
transfer ownership. If the old worker cannot be fenced or the identity
of the owner or login is uncertain, pause dispatch. Reconcile interrupted
turns before retrying. Never switch to API billing.

Codex owns sign-in and refresh. Each new job gets a fresh home, private
server socket, writable workspace and attachable tmux client. Carry only
the native login across jobs. Verify managed hooks and effective policy
before delivery and adoption. Retain the credential visibility warning
and revocable owner, workspace and background consent from ADR 0123.

## Consequences

Long or stalled turns can delay all later jobs on that subscription.
The [synthetic test](../docs/design/runtime-tests.md#serialized-native-workers-624)
checks local exclusion and replacement. It cannot authorize production
use. Require provider evidence covering the intended workload and
operator approval before production implementation.

Retain ADR 0123's release gates for this mode, exercising queued jobs
and rejected overlap in place of concurrent execution. After simulated
expiry and explicit live-test authorization, require at least 31 days of
normal operation with at most one required interactive sign-in in any
rolling 30 days, including setup. Keep the concurrent trial on hold.
