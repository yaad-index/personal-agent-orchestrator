# ADR 0071: A tag may give an agent the operator's view of tasks, and the right to cancel them

**Status:** Implemented, amended by ADR-0072, ADR-0073

**Builds on:** 0012 (humans and agents as subjects; access only by grant; tags as access scopes), 0036 (tasks; the agent reports on its own assignment), 0044 (the tag as the one capability primitive), 0060 (a trigger fires a task, no stronger than its owner), 0061 (a task change reaches its owner), 0062 (standing authorization), 0065 point 1 (a tag's definition is a bundle), 0068 (who carries a tag, who may give it, and changing tags through the operator's surface only), 0070 point 2 (a tag's skills mean nothing on a human), 0004 (the gate). **Amends:** 0012 point 2, for tasks only and narrowly: an agent carrying a task-admin tag sees tasks through the operator's grants as well as its own, never past them, so no blanket access follows. **Supersedes:** nothing.

## Context

An agent sees a task when it owns it, or when its grants reach an agent carrying one of the task's tags (0012 point 3, used as a task scope). Since 0036 point 4 makes a task the agent's own assignment, the agent a task is assigned to now also lists and reads it. Cancelling stays the owner's or the operator's.

That fits an agent that works tasks. It does not fit an agent a person uses to look after their work: one they ask "what is open, what is blocked, drop that one". Such an agent cannot find a task it is not assigned to unless a grant reaches every tag the person's tasks may carry. A grant on a tag also lets it reach every agent carrying that tag, which is more than seeing tasks. And no grant lets it cancel a task it does not own, so the person has to leave the agent and cancel on the operator's surface.

0012 point 2 says a subject reaches only what it is granted, with no blanket access, and 0068 point 4 repeats that the operator does too. The agent a person talks to needs to see what that person sees of tasks, not more. On a node the operator runs, that is the operator's view: the tasks the operator owns, and those whose tags the operator's grants reach. Letting an agent read through another subject's grants is a change to point 2, small as it is, so it needs an ADR that says so.

## Decision

1. **A tag's definition may mark it a task-admin tag.** A tag's bundle (0065 point 1) may carry, beside its tools, grants and skills, a flag that makes it a task-admin tag. The name is the operator's to choose, `taskmaster` for example. The flag is the capability. The tag's name confers nothing by itself, as 0068 point 1 holds for every tag.

2. **An agent carrying a task-admin tag sees the tasks the operator may see.** Beside the tasks it already sees (its own, those assigned to it, and those its own grants reach), it lists and reads every task, open or archived, that the operator may see: the operator's own, and those whose tags the operator's grants reach. The operator's grants are read afresh on each call, so a grant the operator loses narrows the agent's view at once. A task the operator may not see stays out of the agent's sight too. This amends 0012 point 2 for tasks, and only for tasks: the agent sees through the operator's grants as well as its own, never past them, so there is still no blanket access. It gives no reach to the agents a task runs on, their tools, channels or output, and no reach to any other kind of resource. A task's file never holds a secret's value (0036 point 3), so seeing a task shows its secret reference, never the secret.

3. **It may cancel a task it sees that is not over, and only cancel.** Beyond its own tasks, a task-admin agent may cancel any task in its view (point 2) that is not done, failed or canceled. No earlier ADR fixed who cancels a task; today the owner or the operator does, and this adds the task-admin agent. Cancelling is all it may do to a task it does not own:
   - it does not report on one: only the assignee reports (0036 point 4);
   - it does not resume a paused task: that stays the operator's act alone;
   - it does not create a task on another's behalf: a task it creates is its own, bounded by the tags it holds (0068 point 3).

   A cancel is recorded in the task's log under the agent's name, and the task's owner is told as for any cancel (0061). The assignee is told to stop.

4. **Every act goes through the gate.** A task-admin agent's list, read and cancel go to the gate as any agent's do (0004). This ADR adds no allow rule and no exception to a deny rule. Its acts on tasks are its own, never under a task's standing authorization (0062), since they are not that task's work. The gate's request for a cancel names the task's title and owner as well as its id, so whoever answers sees what is being dropped.

5. **Only the operator gives a task-admin tag.** It is carried as any tag is, but where it comes from is narrow:
   - On an agent instance or a template, it is set through the operator's surface only (0068 point 7). An agent launched from a template carrying it carries it, and the launcher must hold it (0068 point 5).
   - A task may not carry a task-admin tag. Creating a task, or a trigger whose task would carry one (0060), is refused, so a one-off launched for a task never carries it through the task's tags (0068 point 6).
   - On a user it means nothing for that user's own view, as 0070 point 2 holds for a skill on a human. A user holding it only bounds what the user may give (0068 point 3).

6. **Marking a tag task-admin, or removing the mark, takes effect when the node restarts; giving or taking the tag takes effect at the agent's next call.** The mark is part of the tag's definition in the node's configuration, which the node reads when it starts, so a change to it applies from the next restart, as any change to a tag's definition does today. Which tags an agent carries, and the operator's grants, are still read on each call (point 2). An agent given a task-admin tag at runtime gains the view at its next call. An agent that loses the tag sees only the tasks its own grants and assignments show from its next call.

## What this ADR deliberately does NOT decide

- The key that marks a tag task-admin in its definition.
- Whether a task-admin agent may also see tasks on other nodes of a mesh. Here it sees its own node's tasks.
- Whether a human subject may be given the same view through the UI.
- Which grants count as the operator's on a node with more than one operator-flagged human (0022): here it is the operator subject's.
- Any task act beyond seeing and cancelling, such as editing a task, reassigning it or answering a blocked one.

## Alternatives considered

- **Every task on the node.** A task-admin agent would see every task, whoever owns it and whatever its tags, without any grant. It would also find a task owned by an agent with tags the operator is not granted. It was rejected because it is blanket access to tasks, against 0012 point 2, and would let an agent see more than the operator does. A task the operator cannot see is one the operator has chosen not to be granted, and the agent acting for the operator should not see past that.
- **Grant the agent each tag its person's tasks carry.** No change to pao is needed, but each new tag needs a new grant, each grant also reaches every agent carrying the tag, and it still does not allow a cancel.
- **A per-agent setting instead of a tag.** It would work, but 0044 makes the tag the one capability primitive, and a tag lets the operator give the right to a template's agents at once.

## Consequences

An agent a person talks to can answer "what is open" and drop a task for them, under the gate, without the person switching to the operator's surface. The cost is a narrow change to 0012 point 2: an agent reads tasks through the operator's grants as well as its own. It is kept to tasks, kept to seeing and cancelling, never past what the operator sees, and given only by the operator. A node with no task-admin tag behaves as before.

A task's title and description are visible to a task-admin agent whoever wrote them, within the operator's view. On a node with more than one human, giving the tag lets that agent read every human's tasks the operator's grants reach, which is the operator's decision to make when marking the tag. A task the operator's grants do not reach, such as one owned by an agent with tags the operator is not granted, stays out of the agent's view; making it visible means granting the operator its tag. A gate policy that allows `pao.cancel_task` without asking would let a task-admin agent cancel any task unasked; the operator decides that in the policy, not this ADR.
