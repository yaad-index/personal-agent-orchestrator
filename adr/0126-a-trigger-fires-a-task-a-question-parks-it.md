# ADR 0126: A trigger fires a task; a question parks it, and an unresponsive one-off gives it back

**Status:** Superseded by ADR-0139
**Superseded-by:** ADR-0139 (repeated signals reuse the active task for the same target, revising points 1 and 5 and retaining points 2–4, 6 and 7)

**Builds on:** 0037 (the task and its dispatch-and-report model), 0041 (task-agents), 0044 (the tag as the capability primitive), 0012 (grants and the access matrix), 0006 (temporary agents; point 3, the quiet and unused flags only flag), 0058 point 6 (where pao tells a user about their agents), 0073 (a task-admin agent may ask to set and fire the operator's triggers), 0105 (gate questions and their timeout), 0067 (a menu put to the operator), 0112 (read-write folders, and `concurrent`). **Supersedes:** 0060, keeping its points 1-4, 6 and 7 and its deferred list as they stand, with ADR-0073's amendments to them, and replacing point 5, as #547 changed it in place, with point 5 below. **Relates to:** #547, #760.

## Context

ADR-0060 made the trigger: a stored definition that fires a task from a signal, no stronger than its owner. Its point 5 refused a firing while the trigger's last task was open. #547 changed that in place: every firing makes its task, and a trigger's tasks run one at a time.

In #760, a task's one-off raised a gate question, and the question expired as a denial (ADR-0105 point 4). The one-off then stopped without reporting. pao noted that the assignee had gone quiet and left the task with it, so about thirty tasks waited behind it until the operator took it back by hand.

This ADR restates ADR-0060 whole, as an Accepted ADR is not edited, with its point 5 changed so neither a question nor a silent one-off holds a trigger's queue.

## Decision

1. **A trigger fires a task.** A trigger is a stored definition: a name, an owner, the signal it waits for, and the task it fires. That task is defined inline in the trigger for now: its title, description, definition of done, how and tags (ADR-0037 point 2). Each firing creates a new task from that definition in the open folder, owned by the trigger's owner and linked to the trigger, and from there it is an ordinary task: dispatched by its tags to an agent that carries them (ADR-0037 point 3), run, and reported on (point 4). A trigger never runs work itself and never chooses the agent.

2. **Signals come from sources, and a source is pluggable.** A source produces signals, each naming the trigger it fires. Sources are added without changing triggers, tasks or dispatch, the way providers sit behind channels (ADR-0058 point 1). The first sources are:
   - **time:** a schedule, checked about once a minute. This is coarse: a firing may come up to a few minutes late, and exact-time work stays with the operating system's scheduler. A firing missed while pao was down is made once at start, not once per missed time.
   - **manual:** fired on demand by the operator from the command line, the UI or chat. A task-admin agent may ask to fire a manual trigger the operator owns, each firing approved at the gate (ADR-0073).
   - **call:** an HTTP call to pao. It is a new way in, so it is authenticated: each call trigger has its own key, issued when the trigger is made and shown once. pao keeps only its hash. A key fires its one trigger and nothing else, and it does not act as the operator.

   A signal may carry a payload, such as an alert's text. The payload is data the task is given to read. It never changes the task's tags, owner, how or attachments, so a signal cannot widen what the task may do.

3. **A trigger is no stronger than its owner, at creation and at every firing.**
   - At creation, its owner must hold every tag its task carries: the same check ADR-0037 makes when a task is created, so a trigger is no way to a tag its owner lacks.
   - At each firing, the owner's grants are read afresh and the check is made again before the task is created.
   - Before any task is dispatched, triggered or not, its owner's hold on each of its tags is checked again, read afresh. A task whose owner lost a tag after it was created does not run with it.

4. **What its owner can no longer authorize is paused and shown, never dropped or left waiting.** When a check at firing or dispatch fails, the trigger, or the task, is paused, and the operator is told which tag its owner no longer holds. Nothing resumes on its own: the operator grants the tag again and resumes it, or retires it. A firing that did not create a task is recorded on the trigger with why, so a paused trigger shows what it missed.

5. **A trigger does not pile work up, and nothing holds its queue.** A firing is never refused: every firing makes its task, and the trigger's tasks wait open in turn. **One task holds a trigger's turn at a time**; a task that has given the turn up may still run beside it. A one-off that never gets ready, or dies, gives its task back, and after three tries the task fails and its owner is told. For a task run by a one-off:
   - **A question in flight parks the task.** When the task's one-off raises a question to the operator (ADR-0105), or a menu on its screen is put to the operator (ADR-0067), the task gives up its turn at once, and the trigger's next task is dispatched. The waiting task is parked: its one-off stays as it is, held in the call that asked, so the operator's answer reaches that call and the task goes on from there, beside the next one. It does not take the turn back. It is shown as needing the operator's attention. The question times out as any question does (ADR-0105 point 4); a parked task's question gets no longer. A pending question is not unresponsiveness.
   - **An unresponsive one-off gives its task back.** A one-off is unresponsive when, for the node's `tasks.unresponsive_after` (10 minutes by default), it has no question in flight, no tool call running (a call it made whose result has not come back), and has written nothing and been sent nothing. Its task is given back as a take-back does: the one-off is harvested and removed, and the task is dispatched afresh. That counts as one of its three tries, so a task whose one-offs keep going unresponsive fails after the third, its owner is told why, and the trigger moves on. This is a task's rule: ADR-0006 point 3 is unchanged.
   - **The two chain.** A question parks the task; once it is answered, denied or timed out, a one-off that then stops without reporting is unresponsive after `tasks.unresponsive_after` and is given back. The queue never waits on either.
   - **What may still hold the turn.** A parked one-off keeps the read-write folders its tags give it. When the trigger's next task needs one of them that is not `concurrent` (ADR-0112), it cannot start, and the turn stays with the parked task. The operator is told once that the trigger waits on it, so the wait is never silent.
   - A task run by a configured agent is neither parked nor given back on silence.

6. **A trigger may tell instead of run.** A trigger may carry a message for its owner in place of a task: a reminder. Firing it sends the message to the owner's permission channel (ADR-0058 point 6), with no agent and no task. The checks of point 3 do not apply to it, as it reaches only its owner. No existing reminder is moved onto triggers until this path has proved itself.

7. **Triggers are pao's; where a task's definition comes from may not always be.** pao keeps triggers in its own store, beside its tasks, as files. The firing, the checks and the dispatch stay pao's. A task's definition is held inline for now, and the place it comes from may later be an external task manager, which would also be a source of signals. That is a later decision.

## What this ADR deliberately does NOT decide

- The capacity trigger (fire when the node has headroom) and event sources beyond the call source.
- The connector to an external task manager, as a source of task definitions and of signals.
- Triggers made by agents, beyond what ADR-0073 lets a task-admin agent ask for. The checks of point 3 hold for any owner.
- The file format of a trigger and the exact shape of a schedule.
- A longer timeout for a parked task's question, which would be a change to ADR-0105.
- Killing the asking one-off and dispatching its task afresh once the operator answers: the question belongs to the killed one-off's call, so the answer would have nothing to reach, and the fresh one-off would ask again.

## Consequences

- ADR-0060 is superseded whole; its points 1-4, 6 and 7 hold here unchanged, under the same numbers, so a reference to one of them reads the same here. ADR-0073's amendments to it carry over.
- A question or a silent one-off no longer holds a trigger's queue. While a task is parked, two of a trigger's one-offs can be alive at once.
- A running tool call is not silence, so a long test run is not taken back mid-run; the backend's own tool timeout bounds such a call.
