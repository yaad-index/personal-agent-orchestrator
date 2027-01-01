# ADR 0139: Skip repeated signals for an active target

**Status:** Implemented

**Supersedes:** ADR-0126 in full. Points 1 and 5 change how repeated signals create and queue work (#906). Points 2–4, 6 and 7 and the deferred decisions carry forward unchanged.

## Context

Several events can ask for the same work on one item. Serial dispatch still leaves a queue of redundant tasks. Replacing the payload could change instructions that an agent is already following or that the operator has already approved.

## Decision

1. **Create one task per active target by default.** A trigger defines its name, owner, signal and task. After the usual firing and creation checks, a new target creates an ordinary open task owned by the trigger's owner and linked to the trigger. Dispatch chooses the agent by tag. If the same owner and trigger already have a non-terminal task for that target, return only its ID and a duplicate indication where supported. Log the skip on the trigger and preserve the original task and payload.

   Use the sender's target when supplied. Otherwise use the trimmed signal payload, falling back to the firing's title override. A pull request or issue URL on its own identifies the item across query strings and comment fragments. Store a target digest with the task so that edits and restarts preserve the match. Bare schedule ticks and manual starts without a target remain independent.

2. **Signal sources remain pluggable.** Keep ADR-0126 point 2, including scheduled, manual and authenticated call signals.

3. **Check authority at each step.** Keep point 3, including the owner's tag checks at creation, firing and dispatch.

4. **Pause and report lost authority.** Keep point 4, including explicit resumption and the record of skipped firings.

5. **Queue distinct work and skip active duplicates.** Check the open queue and insert under the same store lock. Open, assigned, running, blocked and paused tasks retain their targets, even when parked. Done, failed and canceled tasks release them. Setting `task.allow_duplicates: true` permits each signal to create a task for the same target. This changes admission only.

   Each trigger still gives one task the turn at a time. An outstanding question parks the task and releases its turn. Answering lets it continue alongside the next task. Keep the existing question timeouts, exclusive folder constraints, and notifications.

   For silent assignees, #837 updates ADR-0126 point 5. A pending question, running call or interrupted turn prevents reclaim. After 30 minutes by default without task progress or session activity, pao takes the task back from either kind of agent. It removes a task-owned one-off and leaves a configured agent running. The node setting `tasks.max_attempts` (default 3, minimum 1) limits failed launches, lost one-offs and idle reclaims together for each task. While attempts remain, the task returns to normal dispatch. When the task reaches the limit, pao fails it and tells its owner.

6. **Reminders remain independent.** Keep point 6. Each reminder sends its message without creating a task.

7. **Keep trigger definitions local.** Keep point 7. The trigger store, inline task definitions and dispatch responsibilities stay unchanged.

## Consequences

A sender whose event text varies should supply a stable target. A duplicate carries no new instructions into a running task. A separate follow-up after completion needs another signal. Tasks created before this change have no target digest and do not participate.
