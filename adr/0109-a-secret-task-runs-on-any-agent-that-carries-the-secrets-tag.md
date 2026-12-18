# ADR 0109: A secret task runs on any agent that carries the secret's tag, not only a one-off

**Status:** Proposed (2026-12-18)

**Builds on:** 0037 (a task's secret runs on a one-off, torn down, transcript wiped), 0044 (a secret's tag grants the right to resolve it), 0049 (credential injection: the agent holds a placeholder, never the raw value), 0036 point 3 and 0107 (a task routes by its tags to a running agent or a one-off), 0060 point 3. **Amends:** 0037 (its "only on a one-off" becomes "a one-off only when nothing running carries the tag"). **Supersedes:** nothing.

## Context

0037 made any task that names a secret run only on a one-off spawned for it, torn down with its transcript and workdir wiped after, to keep the credential's footprint ephemeral.

But a secret's tag *is* the grant to resolve that secret (0044), and the raw value never reaches the agent in any case: it is a placeholder in the agent's process, filled only at the egress proxy (0049). So an agent that already carries the secret's tag already holds the access and already never sees the raw value. Forcing its task onto a separate one-off protects nothing it does not already have, and it breaks the plain behaviour the operator expects, that a task whose tags a running agent carries is delivered to that agent (0036 point 3).

Observed 2026-12-18: a standing reviewer the operator had created with the exact matching tags could not take a review task, because the task named a secret and 0037 sent it to a one-off instead; that one-off was then stranded by a budget fault, so a task that a ready, matching, authorized agent could have run just waited.

## Decision

1. **A task that names a secret routes by its tags like any other task** (0036 point 3, 0107): to a running agent whose carried tags include the secret's tag and the task's other tags, or, when none does, to a one-off. The secret is no longer a reason to pass over a matching running agent.

2. **The raw credential is protected the same way on either agent.** The secret resolves per run through egress injection (0049): the agent holds only a placeholder and the real value is filled at the proxy, so nothing of the raw credential is stored whether the runner is standing or a one-off. 0037 point 3 (resolved per run, never a standing value in the task or on a channel) stands, as do the no-memory and no-round-trip rules for a secret run (0043 point 4, 0042 point 5) on whichever agent runs it.

3. **The one-off is the fallback, not the rule.** When no running agent carries the secret's tag, pao spawns a one-off from a recipe that carries it (0107) and tears that agent down with its transcript and workdir wiped (0037), because it existed only for this task. A running agent that matches is **not** torn down: the operator, having granted it the secret's tag, has already accepted that it does this work and keeps its record, which is the same trust any standing agent's tag already carries.

## What this ADR deliberately does NOT decide

- Whether a standing agent *should* be granted a secret's tag at all: that stays the operator's choice (0044, 0068 point 7). This ADR only settles that an agent which holds the tag may run the task.
- Any change to egress injection, the one-off teardown itself, or the per-run resolution; those stay as 0037 and 0049 set them.
- The data-source round-trip and memory treatment of a secret run, which stay keyed to whether a run resolved a secret (0042 point 5, 0043 point 4), on either kind of agent.

## Consequences

- The plain tag-match works for secret tasks too: a task whose tags a running agent carries runs on that agent, secret or not, which is the behaviour the operator expects and 0037 had blocked.
- The one-off returns to being the fallback for when nothing suitable is running, the fleet-less case 0037 was written for, rather than a mandatory detour that a budget fault or a cold start can strand.
- No protection is given up: the raw credential is still only a placeholder (0049), still resolved per run and never stored (0037 point 3); the single change is that a trusted standing agent carrying the secret's tag is no longer bypassed, and its record is kept because the operator chose to give it that tag.
- 0037's "only on a one-off" now reads as point 3 here: a one-off only when nothing running carries the tag.
