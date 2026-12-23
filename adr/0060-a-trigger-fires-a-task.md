# ADR 0060: A trigger fires a task, from a signal, under its owner's tags read afresh

**Status:** Implemented, amended by ADR-0073; point 5 amended by #547 and #760 (Proposed)

Builds on ADR-0037 (the task and its dispatch-and-report model), ADR-0041 (task-agents), ADR-0044 (the tag as the capability primitive), ADR-0012 (grants and the access matrix), ADR-0006 (temporary agents) and ADR-0058 point 6 (where pao tells a user about their agents). Supersedes nothing.

## Context

ADR-0037 made the task the unit of work pao dispatches, by its tags, to an agent that carries them. A task is created by an operator or an agent, and it runs once it is created. Nothing creates a task on its own: there is no "every morning", no "when this alert fires", no "when I press run". ADR-0037 point 6 names a recurring folder and leaves its working open.

This ADR adds the *when*. It keeps the *what* and the *how* where ADR-0037 and ADR-0041 put them, and it closes a gap they leave: a task's tags are checked when it is created and never again, so a task created before its owner lost a tag still runs with it.

## Decision

1. **A trigger fires a task.** A trigger is a stored definition: a name, an owner, the signal it waits for, and the task it fires. That task is defined inline in the trigger for now: its title, description, definition of done, how and tags (ADR-0037 point 2). Each firing creates a new task from that definition in the open folder, owned by the trigger's owner and linked to the trigger, and from there it is an ordinary task: dispatched by its tags to an agent that carries them (ADR-0037 point 3), run, and reported on (point 4). A trigger never runs work itself and never chooses the agent.

2. **Signals come from sources, and a source is pluggable.** A source produces signals, each naming the trigger it fires. Sources are added without changing triggers, tasks or dispatch, the way providers sit behind channels (ADR-0058 point 1). The first sources are:
   - **time:** a schedule, checked about once a minute. This is coarse: a firing may come up to a few minutes late, and exact-time work stays with the operating system's scheduler. A firing missed while pao was down is made once at start, not once per missed time.
   - **manual:** fired on demand by the operator from the command line, the UI or chat.
   - **call:** an HTTP call to pao. It is a new way in, so it is authenticated: each call trigger has its own key, issued when the trigger is made and shown once. pao keeps only its hash. A key fires its one trigger and nothing else, and it does not act as the operator.

   A signal may carry a payload, such as an alert's text. The payload is data the task is given to read. It never changes the task's tags, owner, how or attachments, so a signal cannot widen what the task may do.

3. **A trigger is no stronger than its owner, at creation and at every firing.**
   - At creation, its owner must hold every tag its task carries: the same check ADR-0037 makes when a task is created, so a trigger is no way to a tag its owner lacks.
   - At each firing, the owner's grants are read afresh and the check is made again before the task is created.
   - Before any task is dispatched, triggered or not, its owner's hold on each of its tags is checked again, read afresh. A task whose owner lost a tag after it was created does not run with it.

4. **What its owner can no longer authorize is paused and shown, never dropped or left waiting.** When a check at firing or dispatch fails, the trigger, or the task, is paused, and the operator is told which tag its owner no longer holds. Nothing resumes on its own: the operator grants the tag again and resumes it, or retires it. A firing that did not create a task is recorded on the trigger with why, so a paused trigger shows what it missed.

5. **A trigger does not pile work up.** A trigger whose last task is still open does not fire again; the skipped firing is recorded on the trigger. Firing again is the owner's to ask for, by manual signal, once the last task is over.

   *Amended by #547:* a firing is never refused. Every firing makes its task, and a trigger's tasks run one at a time: the others wait open until the one before is over. A one-off that never gets ready, or dies, gives its task back, and after three tries the task fails and its owner is told.

   *Amended by #760 (Proposed):* a trigger's one-off that cannot go on does not keep its trigger's turn. One task holds a trigger's turn at a time; a task that has given the turn up may still run beside it. Two rules, for a task run by a one-off only:
   - **A question in flight parks the task.** When a task's one-off raises a question to the operator (ADR-0105), or a menu on its screen is put to the operator (ADR-0067), the task gives up its turn at once, and the trigger's next task is dispatched. The waiting task is parked: its one-off stays as it is, held in the call that asked, so the operator's answer reaches that call and the task goes on from there, beside the next one. It does not take the turn back. It is shown as needing the operator's attention. The question times out as any question does (ADR-0105 point 4); a parked task's question gets no longer. A pending question is not unresponsiveness.
   - **An unresponsive one-off gives its task back.** A one-off is unresponsive when it has no question in flight, no tool call running (a call it made whose result has not come back), and has written nothing and been sent nothing for the node's `tasks.unresponsive_after` (10 minutes by default). Its task is given back as a take-back does: the one-off is harvested and removed, and the task is dispatched afresh. That counts as one of its three tries, so a task whose one-offs keep going unresponsive fails after the third, its owner is told why, and the trigger moves on. This is a task's rule: ADR-0006 point 3, that the quiet and unused flags only flag, is unchanged.
   - **The two chain.** A question parks the task; once it is answered, denied or timed out, a one-off that then stops without reporting is unresponsive after `tasks.unresponsive_after` and is given back. The queue never waits on either.
   - **What may still hold the turn.** A parked one-off keeps the read-write folders its tags give it. When the trigger's next task needs one of them that is not `concurrent` (ADR-0112), it cannot start, and the turn stays with the parked task. The operator is told once that the trigger waits on it, so the wait is never silent.
   - A configured agent is unchanged: it is neither parked nor given back on silence.

6. **A trigger may tell instead of run.** A trigger may carry a message for its owner in place of a task: a reminder. Firing it sends the message to the owner's permission channel (ADR-0058 point 6), with no agent and no task. The checks of point 3 do not apply to it, as it reaches only its owner. No existing reminder is moved onto triggers until this path has proved itself.

7. **Triggers are pao's; where a task's definition comes from may not always be.** pao keeps triggers in its own store, beside its tasks, as files. The firing, the checks and the dispatch stay pao's. A task's definition is held inline for now, and the place it comes from may later be an external task manager, which would also be a source of signals. That is a later decision.

## What this ADR deliberately does NOT decide

- The capacity trigger (fire when the node has headroom) and event sources beyond the call source.
- The connector to an external task manager, as a source of task definitions and of signals.
- Triggers made by agents. For now the operator makes them, and the checks of point 3 hold for any owner.
- The file format of a trigger and the exact shape of a schedule.
