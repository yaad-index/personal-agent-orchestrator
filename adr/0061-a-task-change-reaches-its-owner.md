# ADR 0061: A task's status change or comment reaches its owner, through their agent

**Status:** Proposed

Builds on ADR-0037 (the task and its dispatch-and-report model), ADR-0036 point 4 (the task's log of comments, status changes and a cancel), ADR-0058 point 6 (how pao tells a user about their agents, the path used here for an operator owner and as the fallback), ADR-0060 point 6 (a reminder, the other automated notice to an owner) and ADR-0060 point 4 (the pause pao raises at a stale-tag re-check and warns the operators of). Supersedes nothing.

## Context

ADR-0037 made the task the unit of work pao dispatches to an agent, and ADR-0036 point 4 gave the task a log: the agent working it reports a status change, a comment or a log line, and the task records them in order.

What is missing is the other direction. The task's owner, the one who created it or on whose behalf it was created, learns of those reports only by looking: opening the task, or watching the dashboard. A change fires one in-process signal that the live view listens to, and nothing more. So an owner who is not watching does not know that their task was picked up, commented on, or finished, until they check. The owner is, by ADR-0037, often an agent acting for a person, and an agent cannot watch a dashboard.

The path pao already has for telling a user about their agents (ADR-0058 point 6, which a reminder uses, ADR-0060 point 6) reaches a person: the agent's user, through that user's permission channel, or the operators. It does not reach an agent's own session. So an agent owner needs a delivery that path does not provide, and this ADR names it.

## Decision

1. **A task's change notifies its owner, from wherever the change is made.** When a task's status changes or a comment is added, pao sends the owner a notice naming the task and what changed. A task's changes are not made in one place: the task service makes some (a report's comment or status, a cancel, a pause, a resume), and the dispatcher makes others by writing the task directly, among them the move to assigned and running when a task is picked up, in both the dispatch and the one-off paths. The notice must be emitted at each of these, in both layers, so the picked-up case the Context opens with is not the one silently skipped. This is why the decision is "wherever the change is made" and not "at one point": hooking only the task service's own methods would miss the pickup. Creating a task does not notify, because the owner is the one who just created or triggered it.

2. **A notice to an agent owner is delivered into that agent's session, as an input it acts on.** This is a new use of delivery, not the person-facing path of ADR-0058 point 6: the owner agent receives the notice as input on its next turn and decides what, if anything, to pass to its own user; pao does not reach that user directly. Delivering into a running agent's session is a path pao already has, the one a cancel uses to reach the agent; what is new is carrying this notice on it and settling the rest. For an operator owner, which has no agent session, the notice goes to the operators' conversation, the ADR-0058 point 6 path, which for the operator is the right destination. When the owner agent is stopped or not bound to a session, the notice is neither woken into it nor queued for it; it goes to the operators instead, so it is never silently lost and an operator can act or restart the agent. A notice delivered into a running agent costs it a turn; that is accepted, and point 4 keeps the notifying changes few so the cost stays bounded.

3. **The notice has a configurable label and a body its sender sets.** A notice is two parts. A label marks it as an automated notification, so its receiver can tell it from a person's message and handle it as it chooses; the label's text is configurable, with a plain default such as `[automated-notification]`, set for the node rather than written into each notice, in the spirit of the configurable message prefix (ADR-0059). A body carries the content, set by whoever raises the notice. For a task's change, pao is the sender and sets the body to what changed. When the body repeats a comment, it carries that comment as quoted data, capped at the task entry limit, and never as instructions, because a comment is text one agent wrote and the notice may enter another agent's session. The reminder of ADR-0060 point 6, being the same kind of automated notice, carries the same label.

4. **What notifies: a status change or a comment, including the changes pao makes itself; not a bare log line.** The changes that notify are a status change, including the terminal done and failed and a cancel or pause, and a comment. A log line, the fine-grained progress an agent writes as it works, does not notify, so a task that logs heavily does not flood its owner; the log still records everything, only what notifies is narrowed. Some status changes are pao's own, with no acting subject: a dispatch, when the task is picked up and starts running, notifies the owner, and so does the dispatch-time re-check pause (ADR-0060 point 4). Where ADR-0060 point 4 already warns the operators of that pause, that warning is this notice for an operator-owned task, not a second one.

5. **The one who made a change is not told of their own change.** When a change has an acting subject and that subject is the task's owner, no notice is sent: an agent reporting on its own task, or an operator acting on a task they own, does not notify itself. A change pao makes has no such subject and always notifies the owner. A notice is for an owner learning of work done by someone, or something, other than itself.

6. **The notice is a side effect; the record of the change is the truth.** The change to the task is recorded first and stands on its own. Sending the notice comes after and never undoes the change. A notice that cannot be delivered is recorded in the node's log, not as a task log entry, so a failed notice cannot itself become a change that notifies. A broken or busy channel never loses a task's progress; at worst it loses the telling of it, which is visible in the log and recoverable by looking.

## What this ADR deliberately does NOT decide

- Per-owner delivery preferences: muting a task, choosing which changes notify, or coalescing a burst into a digest. For now every qualifying change notifies.
- A task owned by a user directly (ADR-0036 point 2), rather than by an agent or the operator. Today an owner is the operator or an agent; a user owner is out of scope here.
- Notifying anyone other than the owner, such as a separate watcher or follower of a task.
- Any change to the agent-facing task tools; creating, listing, getting and reporting on a task already exist.
- The exact mechanism of the delivery into an agent's session, which is the implementation's to choose within point 2.
