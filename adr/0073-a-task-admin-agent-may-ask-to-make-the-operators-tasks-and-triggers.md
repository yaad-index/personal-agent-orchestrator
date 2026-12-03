# ADR 0073: A task-admin agent may ask to make the operator's tasks and triggers, each act approved at the gate

**Status:** Accepted (2026-12-03)

**Builds on:** 0060 (a trigger fires a task, no stronger than its owner, read afresh), 0071 (a task-admin agent sees the tasks the operator may see), 0072 (comment, edit, release; text the operator did not write ends standing authorization until the operator accepts it), 0062 (standing authorization), 0061 (a task change reaches its owner), 0068 (who may give a task its tags), 0036 (tasks; a task's file never holds a secret's value), 0004 (the gate). **Amends:** 0071 point 3, which says a task-admin agent does not create a task on another's behalf: it may now ask to create one the operator owns, as this ADR sets out; and 0060, whose "not decided" list leaves triggers made by agents open and whose point 2 has the manual signal fired by the operator alone: a task-admin agent may now ask to set a trigger the operator owns and to fire a manual one. **Supersedes:** nothing.

## Context

A task-admin agent (0071, 0072) is the agent a person talks to about their work. It can see the operator's tasks, cancel them, comment on them, edit their text and release them. It cannot start work for the operator. Asked "make a task to renew the car insurance" or "every Sunday, sweep the archive", it can only create a task it owns itself, or tell the person to go to the operator's surface.

A task it owns does not do what the person asked. It is bounded by the agent's own tags (0068 point 3), and a task-admin agent usually carries none of the tags the work needs, so the task is refused or never runs. It never runs under standing authorization, since only an operator-owned task does (0062 point 1). And no agent may make a trigger at all: 0060 left that open, and today a trigger is set only through the operator's surface.

What the person wants is the operator's own task or trigger, written by the agent and approved by the operator. The gate already puts an agent's act to the operator, with "allow", "always" and "deny", and a timeout that refuses (0004). This ADR lets a task-admin agent put these creations through it.

## Decision

1. **A task-admin agent may ask to create a task the operator owns, to set a trigger the operator owns, and to fire a manual trigger.** These are three acts, each its own action at the gate, apart from each other and from an agent creating its own task, so an answer or rule for one never covers another. Setting a trigger makes a new one or replaces one by its name, never a call trigger (point 3). Nothing else about a trigger is opened to the agent: it does not resume a paused trigger, remove one, or replace a call trigger's key. Those stay the operator's acts.

2. **What it makes is the operator's, checked as the operator's.** The task, or the trigger and each task it fires, is owned by the operator, and the checks are the ones made for a task or trigger the operator makes on its own surface:
   - the operator must hold every tag the task carries, at creation and again at every firing and dispatch, read afresh (0060 points 3 and 4);
   - the task may not carry a task-admin tag (0071 point 5);
   - a parent, if named, must be a task in the agent's view (0071 point 2).

   The agent does not need to hold the task's tags. The operator lends them by approving the act, and the gate is where that happens.

3. **Some parts are not the agent's to write.** A task or trigger it makes:
   - carries no secret reference among its attachments, since that would let an agent's text decide where an operator's secret is used;
   - is not a call trigger, since a call trigger's key is shown once, to whoever sets it, and the operator's key must not be shown to an agent;
   - does not replace a call trigger, since replacing one by its name with another signal would end its key and every caller using it, and ending a key stays the operator's act (point 1);
   - may set "still ask", which only makes a task stricter (0062 point 9).

   A request that breaks any of these is refused whole, before it reaches the gate. A trigger may carry a reminder in place of a task (0060 point 6). It reaches only the operator, and it is gated like any other trigger.

4. **Every act goes to the gate, and the operator is always asked unless a rule allows it.** None of these acts is ever under a task's standing authorization (0062), since none of them is a task's work. The gate's request carries the whole of what is being made, so the person answering sees all of it:
   - to create a task: every field of it, with its tags;
   - to set a trigger: its name, its signal and schedule, and its task or reminder in full; when it replaces a trigger, each part that changes, with its earlier value;
   - to fire a manual trigger: its name, its owner, its task's title and tags, and any payload.

   As at the gate for any act, an unanswered question refuses the act (0004), and the agent is told so.

5. **What the operator did not answer for starts unaccepted.** 0072 point 6 holds that text the operator did not write ends a task's standing authorization until the operator accepts it. The operator answering the gate's question has read the whole of what is made (point 4), so that answer counts as accepting it. An act a rule allows, an "always" answered earlier among them, was seen by no one, so what it makes is unaccepted:
   - a task created this way starts unaccepted, so it runs under the gate until the operator accepts it (0072 point 6);
   - a trigger set this way is unaccepted, and every task it fires starts unaccepted, until the operator accepts the trigger as it stands; setting a trigger whole through the operator's own surface also accepts it;
   - a manual trigger the agent fires makes a task as accepted as its trigger is.

   So an "always" lets an agent make work without asking, but never makes that work run unattended.

6. **Who made it is recorded, and the operator is told of what nobody saw.** A task or trigger made this way records the agent that made it beside its owner, and its log says whether the operator approved it or a rule allowed it. A replaced trigger's log keeps its earlier definition, so nothing is lost. When a rule allowed the act, the operator is told of what was made, as for a change someone else made to the operator's task (0061).

## What this ADR deliberately does NOT decide

- The action names, tool names, commands and the API shape of these acts, and of the operator accepting a trigger.
- Triggers or tasks an agent makes for any owner other than the operator, its own included as far as triggers go, or for a human on a node with more than one operator-flagged human (0022).
- Removing or resuming a trigger, or replacing a call trigger's key, by an agent.
- Letting an agent attach a secret reference, or make a call trigger whose key is delivered to the operator.
- Making a task or trigger on another node of a mesh.
- How the UI shows these acts, or a task's and trigger's maker.

## Alternatives considered

- **Let the agent own what it makes.** No change to ownership is needed, but the task is bounded by the agent's tags, which a task-admin agent usually lacks, and it never runs under standing authorization. It is not the operator's work, which is what the person asked for.
- **A queue of proposals the operator approves in the UI.** It would let proposals wait longer than the gate's timeout, but it is a second approval path beside the gate, with its own rules and its own way to be skipped. The gate already asks, remembers and refuses on time, and the operator already answers it where they are.
- **Let the task-admin tag allow these acts without asking.** It would be simpler, but the tag would then lend every tag the operator holds to an agent's text, unseen. 0071 keeps the tag to the operator's view, never past it, and lending the operator's tags is past it.
- **Count an "always" as accepting what it allows.** The gate would need no new state, but an "always" is an answer about a kind of act, not about one piece of text, and 0072 point 6 is about text the operator has not read.

## Consequences

A person can ask the agent they talk to for a task or a schedule and have it made as their own, approving it in one answer, without switching to the operator's surface. The approval sits where every other act is approved, and a node with no task-admin tag behaves as before.

The cost is that an agent's text can now become the operator's work. Each act shows its whole text before it is made, and the operator's own checks still bound it: an agent can only ask for tags the operator holds. A gate policy that allows these acts without asking lets a task-admin agent create tasks and schedules with every tag the operator holds, which run on whatever agents carry those tags. That is the operator's choice to make in the policy, not this ADR's. Point 5 keeps such work under the gate until the operator accepts it, so a standing allow can create work unseen but never makes it run unseen.
