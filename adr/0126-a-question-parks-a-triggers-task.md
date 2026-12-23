# ADR 0126: A question parks a trigger's task; an unresponsive one-off gives it back

**Status:** Proposed

**Builds on:** 0060 (a trigger fires a task; point 5, as amended by #547: a trigger's tasks run one at a time, and a one-off that never gets ready or dies gives its task back, three tries), 0105 (gate questions and their timeout), 0067 (a menu put to the operator), 0112 (read-write folders, and `concurrent`), 0006 point 3 (the quiet and unused flags only flag). **Amends:** 0060 point 5. **Supersedes:** nothing. **Relates to:** #760.

## Context

A trigger's tasks run one at a time (ADR-0060 point 5, as amended by #547). In #760, a task's one-off raised a gate question, and the question expired as a denial (ADR-0105 point 4). The one-off then stopped without reporting. pao noted that the assignee had gone quiet and left the task with it, so about thirty tasks waited behind it until the operator took it back by hand.

## Decision

ADR-0060 point 5's "a trigger's tasks run one at a time" becomes **one task holds a trigger's turn at a time**. A task that has given the turn up may still run beside it. The rest of point 5 is kept: every firing makes its task, the others wait open, and a one-off that never gets ready, or dies, gives its task back, the task failing after three tries with its owner told. Two rules are added, for a task run by a one-off only:

1. **A question in flight parks the task.** When a task's one-off raises a question to the operator (ADR-0105), or a menu on its screen is put to the operator (ADR-0067), the task gives up its turn at once, and the trigger's next task is dispatched.
   - The waiting task is parked: its one-off stays as it is, held in the call that asked, so the operator's answer reaches that call and the task goes on from there, beside the next one. It does not take the turn back.
   - It is shown as needing the operator's attention.
   - The question times out as any question does (ADR-0105 point 4); a parked task's question gets no longer.
   - A pending question is not unresponsiveness.

2. **An unresponsive one-off gives its task back.** A one-off is unresponsive when all of these hold for the node's `tasks.unresponsive_after` (10 minutes by default):
   - it has no question in flight;
   - no tool call is running (a call it made whose result has not come back);
   - it has written nothing and been sent nothing.

   Its task is given back as a take-back does: the one-off is harvested and removed, and the task is dispatched afresh. That counts as one of its three tries, so a task whose one-offs keep going unresponsive fails after the third, its owner is told why, and the trigger moves on. This is a task's rule: ADR-0006 point 3, that the quiet and unused flags only flag, is unchanged.

3. **The two chain.** A question parks the task. Once it is answered, denied or timed out, a one-off that then stops without reporting is unresponsive after `tasks.unresponsive_after` and is given back. The queue never waits on either.

4. **What may still hold the turn.** A parked one-off keeps the read-write folders its tags give it. When the trigger's next task needs one of them that is not `concurrent` (ADR-0112), it cannot start, and the turn stays with the parked task. The operator is told once that the trigger waits on it, so the wait is never silent.

5. **A configured agent is unchanged:** it is neither parked nor given back on silence.

## What this ADR deliberately does NOT decide

- A longer timeout for a parked task's question; that would be a change to ADR-0105.
- Killing the asking one-off and dispatching the task afresh once the operator answers. The question belongs to the killed one-off's call, so the answer would have nothing to reach, and the fresh one-off would ask again.

## Consequences

- A question or a silent one-off no longer holds a trigger's queue.
- While a task is parked, two of a trigger's one-offs can be alive at once.
- A running tool call is not silence, so a long test run is not taken back mid-run; the backend's own tool timeout bounds such a call.
- Once accepted, ADR-0060's status and the index record that its point 5 is amended by this ADR.
