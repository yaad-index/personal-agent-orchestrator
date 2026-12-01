# ADR 0071: A tag may carry the right to see and cancel every task

**Status:** Proposed

**Builds on:** 0012 (humans and agents as subjects; access only by grant; tags as access scopes), 0036 (tasks; the agent reports on its own assignment), 0044 (the tag as the one capability primitive), 0060 (a trigger fires a task, no stronger than its owner), 0061 (a task change reaches its owner), 0062 (standing authorization), 0065 point 1 (a tag's definition is a bundle), 0068 (who carries a tag, who may give it, and changing tags through the operator's surface only), 0070 point 2 (a tag's skills mean nothing on a human), 0004 (the gate). **Amends:** 0012 point 2, for tasks only (an agent carrying a task-admin tag sees every task without a grant on each task's tags). **Supersedes:** nothing.

## Context

An agent sees a task when it owns it, or when its grants reach an agent carrying one of the task's tags (0012 point 3, used as a task scope). Since 0036 point 4 makes a task the agent's own assignment, the agent a task is assigned to now also lists and reads it. Cancelling stays the owner's or the operator's.

That fits an agent that works tasks. It does not fit an agent a person uses to look after their work: one they ask "what is open, what is blocked, drop that one". Such an agent cannot find a task it is not assigned to unless a grant reaches every tag the person's tasks may carry. A grant on a tag also lets it reach every agent carrying that tag, which is more than seeing tasks. And no grant lets it cancel a task it does not own, so the person has to leave the agent and cancel on the operator's surface.

0012 point 2 says there is no blanket access: a subject reaches only what it is granted, and 0068 point 4 repeats that the operator does too. Seeing every task is blanket access to tasks, so it needs an ADR that says so, rather than a grant that quietly stands in for it.

## Decision

1. **A tag's definition may mark it a task-admin tag.** A tag's bundle (0065 point 1) may carry, beside its tools, grants and skills, a flag that makes it a task-admin tag. The name is the operator's to choose, `taskmaster` for example. The flag is the capability. The tag's name confers nothing by itself, as 0068 point 1 holds for every tag.

2. **An agent carrying a task-admin tag sees every task on its node.** It lists and reads every task, open or archived, whoever owns it and whatever tags it carries, without a grant on those tags. This amends 0012 point 2 for tasks, and only for tasks. It gives no reach to the agents a task runs on, their tools, channels or output, and no reach to any other kind of resource. A task's file never holds a secret's value (0036 point 3), so seeing a task shows its secret reference, never the secret.

3. **It may cancel any task that is not over, and only cancel.** Beyond its own tasks, a task-admin agent may cancel any task that is not done, failed or canceled. That is all it may do to a task it does not own:
   - it does not report on one: only the assignee reports (0036 point 4);
   - it does not resume a paused task: that stays the operator's act alone;
   - it does not create a task on another's behalf: a task it creates is its own, bounded by the tags it holds (0068 point 3).

   A cancel is recorded in the task's log under the agent's name, and the task's owner is told as for any cancel (0061). The assignee is told to stop.

4. **Every act goes through the gate.** A task-admin agent's list, read and cancel go to the gate as any agent's do (0004). This ADR adds no allow rule and no exception to a deny rule. Its acts on tasks are its own, never under a task's standing authorization (0062), since they are not that task's work. The gate's request for a cancel names the task's title and owner as well as its id, so whoever answers sees what is being dropped.

5. **Only the operator gives a task-admin tag.** It is carried as any tag is, but where it comes from is narrow:
   - On an agent instance or a template, it is set through the operator's surface only (0068 point 7). An agent launched from a template carrying it carries it, and the launcher must hold it (0068 point 5).
   - A task may not carry a task-admin tag. Creating a task, or a trigger whose task would carry one (0060), is refused, so a one-off launched for a task never carries it through the task's tags (0068 point 6).
   - On a user it means nothing for that user's own view, as 0070 point 2 holds for a skill on a human. A user holding it only bounds what the user may give (0068 point 3).

6. **Marking a tag task-admin, or removing the mark, takes effect at the agent's next call.** A tag definition change is read afresh, as grants and bundles are (0065 point 10). An agent that loses the tag, or whose tag loses the flag, sees only its own tasks again from its next call.

## What this ADR deliberately does NOT decide

- The key that marks a tag task-admin in its definition.
- Whether a task-admin agent may also see tasks on other nodes of a mesh. Here it sees its own node's tasks.
- Whether a human subject may be given the same view of every task through the UI.
- Any task act beyond seeing and cancelling, such as editing a task, reassigning it or answering a blocked one.

## Alternatives considered

- **Bound the view by the operator's.** A task-admin agent would see only the tasks the operator may see. That keeps 0012 point 2 whole. It was not chosen because the ask is every task, and because the operator's own view of tasks is by grant: a task owned by an agent, with tags the operator is not granted, would stay out of sight, which is the gap this ADR is for.
- **Grant the agent each tag its person's tasks carry.** No change to pao is needed, but each new tag needs a new grant, each grant also reaches every agent carrying the tag, and it still does not allow a cancel.
- **A per-agent setting instead of a tag.** It would work, but 0044 makes the tag the one capability primitive, and a tag lets the operator give the right to a template's agents at once.

## Consequences

An agent a person talks to can answer "what is open" and drop a task for them, under the gate, without the person switching to the operator's surface. The cost is one deliberate exception to "no blanket access" (0012 point 2), kept to tasks, kept to seeing and cancelling, and given only by the operator. A node with no task-admin tag behaves as before.

A task's title and description are visible to a task-admin agent whoever wrote them. On a node with more than one human, giving the tag lets that agent read every human's tasks, which is the operator's decision to make when marking the tag. A gate policy that allows `pao.cancel_task` without asking would let a task-admin agent cancel any task unasked; the operator decides that in the policy, not this ADR.
