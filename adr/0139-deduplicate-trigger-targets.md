# ADR 0139: Skip repeated signals for an active target

**Status:** Proposed

**Supersedes:** ADR-0126, retaining all its decisions with one exception to points 1 and 5 for repeated signals (#906).

## Context

Several events can ask for the same work on one item. Serial dispatch still leaves a queue of redundant tasks. Replacing the payload could change instructions that an agent is already following or that the operator has already approved.

## Decision

After the usual firing and creation checks, reuse the active task ID for the same owner, trigger name and target. Record the skip on the trigger. Keep the existing task and its payload unchanged. A terminal task releases the target. Store a target digest with each participating task and check the open queue under the same lock as insertion.

Prefer a sender-supplied target. Otherwise use the signal payload, falling back to the firing's title override. Recognize links to comments on one pull request or issue as the same item. Bare schedule ticks and manual starts with no target remain independent. A template can allow duplicates. Reminders, authorization, dispatch order and parking retain their existing behavior.

## Consequences

A sender whose event text varies should supply a stable target. A duplicate carries no new instructions into a running task. A separate follow-up after completion needs another signal. Tasks created before this change have no target digest and do not participate.
