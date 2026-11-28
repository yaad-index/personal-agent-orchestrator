# ADR 0061: A task's status change or comment reaches its owner, through their agent

**Status:** Proposed

Builds on ADR-0037 (the task and its dispatch-and-report model), ADR-0036 point 4 (the task's log of comments, status changes and a cancel), ADR-0058 point 6 (where pao tells a user about their agents) and ADR-0060 point 6 (a reminder reaches its owner on that same path). Supersedes nothing.

## Context

ADR-0037 made the task the unit of work pao dispatches to an agent, and ADR-0036 point 4 gave the task a log: the agent working it reports a status change, a comment or a log line, and the task records them in order.

What is missing is the other direction. The task's owner, the one who created it or on whose behalf it was created, learns of those reports only by looking: opening the task, or watching the dashboard. A change fires one in-process signal that the live view listens to, and nothing more. So an owner who is not watching does not know that their task was picked up, commented on, or finished, until they go and check. The owner is, by ADR-0037, often an agent acting for a person, and that agent cannot watch a dashboard.

This ADR makes a task's change reach its owner. It keeps the task log where ADR-0036 put it and adds a notice on top of it, routed the way ADR-0058 and ADR-0060 already route what pao tells a user.

## Decision

1. **A task's change notifies its owner.** When a task's status changes or a comment is added to it, pao sends the task's owner a notice naming the task and what changed. This is part of the task, not an add-on: the task service sends it at the point it records the change, the same point that already signals the live view, so every change goes through it and none is forgotten by a caller.

2. **The notice goes to the owner's agent, not to a person.** It is delivered on the path pao already uses to tell a user about their agents (ADR-0058 point 6), the one a reminder uses (ADR-0060 point 6): to the owner's agent if the owner is an agent, or to the operators if the owner is the operator. pao tells the owner's agent; that agent decides what, if anything, to pass on to its own user. pao does not reach a person directly.

3. **The notice has a configurable label and a body its sender sets.** A notice is two parts. A label marks it as an automated notification, so whoever receives it can tell it from a person's message and handle it as it chooses; the label's text is configurable, with a plain default such as `[automated-notification]`, set for the node rather than written into each notice, in the spirit of the configurable message prefix (ADR-0059). A body carries the content, set by whoever raises the notice. For a task's change, pao is the sender and sets the body to what changed, for example that the task reached done, or that a comment was added and what it said.

4. **A status change and a comment notify; a bare log line does not.** The changes that notify are a status change, including the terminal done and failed and a cancel or pause, and a comment. A log line, the fine-grained progress an agent writes as it works, does not notify, so a task that logs heavily does not flood its owner. The log still records everything; only what notifies is narrowed.

5. **The one who made the change is not told of their own change.** When the subject making the change is the task's owner, no notice is sent: an agent reporting on its own task, or an operator acting on a task they own, does not notify itself. A notice is for an owner learning of work done by someone else.

6. **The notice is a side effect; the record of the change is the truth.** The change to the task is recorded first and stands on its own. Sending the notice comes after and never undoes the change. A notice that cannot be delivered is recorded as a failure and does not fail the report or roll back the task, so a broken or busy channel never loses a task's progress; at worst it loses the telling of it, which is visible as the failure and recoverable by looking.

## What this ADR deliberately does NOT decide

- Per-owner delivery preferences: muting a task, choosing which changes notify, or coalescing a burst into a digest. For now every qualifying change notifies.
- Notifying anyone other than the owner, such as a separate watcher or follower of a task.
- Any change to the agent-facing task tools; creating, listing, getting and reporting on a task already exist.
