# ADR 0142 – Automatically resume a stale agent at a safe point

**Status:** Implemented

Amends ADR-0141 and ADR-0007 for #1018. Builds on ADR-0067 and ADR-0069.

## Context

A surviving harness may never reopen its tool connection. A fresh start
would lose the conversation. Even a resume can interrupt work if the
harness is between calls, waiting for an answer or receiving a task.

## Decision

Leave restarts manual by default. Allow an operator to opt in on the
node and override that setting by configured agent name. Start with one
reason for restarting, the stale mark. Resume the running profile and
the conversation verified by its adapter. Never fall back to a fresh
start. Pending profile edits still need a separate restart.

Check every ten seconds. Require recovered activity, no outstanding call,
command, gate question or menu, and no nonterminal task held by the agent,
including parked work. Exclude compaction. Require an input prompt and
a complete turn-end record followed only by backend-recognized bookkeeping
in the final MiB of the bound transcript. The file must have been updated
after the last input delivered by this process. A quiet interval alone
cannot distinguish an idle agent from one thinking or awaiting input.

Reserve the agent under the same lock that assigns tasks. Serialize the
final check and resume with delivery through the end of each paste.
Repeat the checks after selecting the conversation, immediately before
stopping the session. Release the reservation when the attempt returns.

## Consequences

The operator receives one waiting notice after a minute of deferrals
per stale episode and a notice
and log entry for a restart. Missing evidence can keep an agent waiting
indefinitely, including a transcript that ends with unknown records.
An operator can still inspect the session and resume manually. These
checks cover input routed by pao. Direct typing in an attached terminal
does not participate in the delivery lock.
