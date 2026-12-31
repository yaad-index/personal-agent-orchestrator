# ADR 0155: Tasks are owned by a user, and a Grantor carries their authorization

**Status:** Proposed. Requires operator approval. Not built.

**Builds on:** 0036, 0068, 0071, 0072, 0073, 0078, 0130 point 4, 0146, 0150. **Amends:** 0036 (a task's owner is a user, never an agent); 0068 point 6 (a task's tags are bounded by its Grantor at creation, not by its owner afresh at each launch and dispatch); 0071 point 2 (a task-admin agent's view is its own user's tasks, not every operator task); 0072 point 1 (the agent that made a task keeps an owner's acts on it); 0073 (on its paths the operator is the Grantor). **Supersedes:** nothing. **Replaces:** the proposal in `docs/design/task-ownership.md` (#986), removed with this ADR. **Relates to:** #476, #807, #995, #1085.

## Context

A task's `Owner` today is `operator` or `agent:<name>`. A task an agent makes belongs to that agent, so its user can be recovered only through the agent, and is lost once the agent is gone. Authorization also keys on the owner: dispatch, each one-off call, resume, drafts and triggers re-check that the owner holds every tag on the task, and pause it when it does not. A person holds nothing in that check, so simply making a person the owner of today's tasks would pause all of them.

The model decided here keeps four questions apart: whose work a task is (`Owner`), which agent asked for it (`Maker`), whose grants authorized its tags (`Grantor`), and which agent runs it (`Assignee`).

### What changed since the proposal

- **ADR-0129 is withdrawn.** The proposal leaned on its point 4 (an owner is always a user) and point 6 (a task goes only to an agent of its owner's user). Neither is in force, so this ADR states both rules itself, for the internal store. Should an external task source return (#807), it is held to the same rules.
- **ADR-0146 withdrew configured agents.** Every agent starts from a profile and carries its user in its record (0146 point 6). Where the proposal and #995 speak of a configured agent being removed, read a standing agent being removed.
- **ADR-0150** makes an agent-made operator task wait for the operator's acceptance. That is now part of how the operator lends its grants on the ADR-0073 paths (point 4). It is unchanged by this ADR.
- **ADR-0154** lets an authorized comment or edit reopen a blocked task. Who is authorized follows point 9.
- **#530**, which the proposal named for direct creation by a person, closed with ADR-0128 (channel ownership) and decided nothing about tasks. Point 6 tracks that question in #1085.
- Nothing in this ADR is built. On `main`, `Service.Create` still sets `Owner` to the creating subject, and there is no `Grantor` field.

## Decision

1. **An owner is always a user.** `Owner` is `operator` or `person:<name>`, on every path a task or trigger is made on, and never changes afterwards. The operator stays a subject of its own: it acts for the node owner (ADR-0078 point 2) and sees every user's tasks (ADR-0130 point 4). It does not become `person:<owner>`. Once migration (point 11) has run, `Validate` refuses an `agent:` owner.

2. **`Maker` records which agent asked, and nothing more.** It is set on every path an agent makes a task on, including a trigger an agent fires, so the record still shows which agent asked once ownership has moved to its user. `Maker` never authorizes a tag and never grants read access.

3. **`Grantor` names whose grants authorized the task's tags.** It is a new field on tasks and triggers, `operator`, `agent:<name>` or, on the path in point 6, `person:<name>`. It is set when the task is created and never changes. Every task and trigger has one; `Validate` refuses one without it. When `Grantor` is an agent, the task or trigger also records `GrantorProfile`, the profile that agent was started from, and `GrantorUser`, the user its record names (ADR-0146 point 6). Both are read from the agent's record at creation and never change, so revocation (point 7) can match them without the agent still existing. They are empty when `Grantor` is `operator` or a person.

4. **Each path sets the three fields:**

   | Path | `Owner` | `Maker` | `Grantor` |
   |---|---|---|---|
   | The operator creates a task (UI, CLI, chat) | `operator` | empty | `operator` |
   | A signed-in person creates a task directly (point 6) | `person:<name>` | empty | `person:<name>` |
   | An agent creates a task | the agent's user | the agent | the agent |
   | A task-admin agent asks for an operator task (`create_operator_task`, ADR-0073, accepted per ADR-0150) | `operator` | the agent | `operator`, lent at the gate or by acceptance |
   | A trigger fires (schedule, call, or the operator firing it) | the trigger's owner | the trigger's `Maker`, if any | the trigger's `Grantor` |
   | A task-admin agent asks to fire an operator trigger (`FireForOperator`) | the trigger's owner | the firing agent | the trigger's `Grantor` |

   An agent's user is the user its record names (ADR-0078, ADR-0146 point 6). An agent that belongs to the node owner makes tasks owned by `operator`.

5. **Authorization is decided at creation and stays with the task.** The creating subject must hold every tag on the task when it is created, as today: the agent, or on the ADR-0073 paths the operator. An agent therefore can never give a task more than it could do itself, although its user owns the task. Later steps (dispatch, each one-off call, resume, a trigger's firing) do not re-check the creating agent. A task outlives the agent that made it: a temporary agent ending, or a standing agent being removed, does not stop the work it created for its user. This replaces the proposal's re-check of `Grantor` at every later step, which would have paused for good every task a temporary agent made once that agent ended.

6. **A task created directly by a signed-in person has that person as its sole owner.** This mirrors an operator creation, which has `operator` as owner. `Owner` and `Grantor` are both `person:<name>`. No agent appears in `Owner` or `Maker`. This ownership rule is decided now, separately from the question of which tags a person may put on such a task. That question stays open (ADR-0068 point 3, where a user holds a tag by carrying it, is its starting point). Until it is decided, no path lets a person create a task directly: the UI and CLI create as the operator, and a person creates tasks through their agents. Enabling and testing this path is tracked in #1085.

7. **Revocation is what withdraws authorization.** pao pauses an open task or trigger that carries a tag, and tells its owner as a lost tag is reported today, at the moment any of these happens:
   - its `Grantor` agent stops holding the tag, because the tag or its grant is removed from that agent;
   - the tag is removed from the profile named by its `GrantorProfile`;
   - the tag is removed from the user named by its `GrantorUser`.

   The last two apply whether the `Grantor` agent is still running, has ended or has been removed. Without them, a recurring trigger set by a one-off that has ended would keep firing with a tag after the operator removes that tag from the one-off's profile or from its user, because an ended agent can no longer lose a tag. An agent ending its run, or being removed, is not itself a revocation. A paused task resumes only through the existing resume, by a subject that holds its tags. A change to the operator's grants does not touch tasks whose `Grantor` is `operator`, since the operator holds every tag.

8. **A task is given only to an agent whose user is the task's owner.** An operator-owned task goes to agents that belong to the node owner. The dispatcher's candidate filter enforces this, in place of today's "reachable by the owner". A one-off started for a task belongs to the task's owner.

9. **Access.**
   - A user sees and acts on the tasks they own, and the tasks assigned to their agents.
   - The operator sees and acts on every user's tasks.
   - An agent sees the tasks whose `Grantor` is that agent (the tasks it made on its own, which it owns today), the tasks carrying a tag it is granted to list, the tasks assigned to it, and, while it carries a task-admin tag, its own user's tasks. It no longer sees every operator task through that tag, unless its user is the node owner, whose tasks are the operator's.
   - The acts ADR-0072 gives a task's owner (comment, edit, release, cancel) belong, for an agent, to the task's `Grantor`. A task-admin agent may act, through the gate as ADR-0071 and ADR-0072 require, on every task of its own user, which is exactly its task-admin view. A task it sees only through a list grant it reads, as today.
   - `Maker` grants nothing. An agent that asked for an operator task or fired an operator trigger sees that task only while it is assigned to it, is granted to list one of its tags, or carries a task-admin tag that covers it. The task-admin check reads the tags the agent carries at the time of the read.
   - Owner notices go to the owning user's channel (ADR-0130 point 4), not to an agent's session.

10. **Triggers.** A trigger names the user its tasks belong to: an `owner:` field, defaulting to the user of the subject that set it, resolved as in point 4. It carries `Maker` and `Grantor` with the same meaning as a task's: an agent that sets a trigger on its own is both; a task-admin agent that asks for an operator trigger is its `Maker`, and its `Grantor` is `operator`. A firing authorizes its task with the trigger's `Grantor`, whoever caused the firing, because the gate approved firing the trigger as written and lent the firing agent nothing. The extra check on agent-made and agent-fired triggers (`checkAgentTrigger`, which keeps node management tags off delegated operator work) stays as it is. The set-time check and revocation follow points 5 and 7. A trigger records `GrantorProfile` and `GrantorUser` as a task does (point 3), so removing a tag from the profile or user of an ended or removed `Grantor` pauses the trigger before its next firing.

11. **Migration** is one rewrite pass over the task store's folders and the triggers, of the kind `internal/migrate` already runs:
    1. Every task and trigger gets `Grantor` set to its current `Owner`. For an operator task made through `create_operator_task` or an agent-fired operator trigger that is `operator`, so its authorization is unchanged.
    2. Each `agent:<n>` owner moves to `Maker` (unless one is set) and `Owner` becomes the user of `<n>`. `Grantor` stays `agent:<n>`.
    3. When `<n>` still exists, `GrantorProfile` and `GrantorUser` are set from its record.
    4. When `<n>` no longer exists, or was a temporary agent that has ended, its profile and user cannot be recovered, so `GrantorProfile` and `GrantorUser` stay empty. The task or trigger goes to the operator, `Grantor` stays `agent:<n>`, and its log records the reassignment. Because profile and user revocation (point 7) can never match it, an open one that carries a tag is paused and the operator is told. Today such a task is already paused at its next dispatch, since its owner no longer exists to hold the tag. One that carries no tag has nothing to revoke and continues.
    5. Before dispatch and trigger firing start, the pass reconciles existing grants: every open task and trigger whose `Grantor` is an agent that still exists, and that carries a tag that agent no longer holds, is paused and its owner told, as in point 7. This catches a tag lost before the upgrade. Today such a task or trigger is paused at its next step, and after the upgrade that later check is gone (point 5).
    6. Dispatch and trigger firing start only after the pass has finished.

## What this ADR deliberately does NOT decide

- Which tags a person may put on a task they create directly (point 6), and so when that path opens.
- The external task source (#807). Should one return, its tasks follow points 1, 6 and 8; how its owner and Grantor are read from the source is that ADR's to say.

## Consequences

- Whose work a task is no longer depends on an agent outliving it. A temporary agent's tasks keep running for its user after it ends.
- An agent can still never give a task more than it holds, and losing a tag still pauses what it made, now at the moment of revocation instead of at the next step.
- Removing a tag from a profile or from a user pauses the open tasks and triggers that agents of that profile or user made with the tag, including agents that have ended. Every task and trigger an agent makes records that agent's profile and user for this.
- At upgrade, open tasks and triggers whose `Grantor` no longer holds one of their tags, or no longer exists and so cannot be checked, are paused and their owners told, instead of running unchecked.
- A task-admin agent of a person who is not the node owner loses its view of the operator's tasks.
- Operator-owned tasks stop going to other users' agents.
- Notices about an agent-made task go to its user, not to the agent that made it.
- The store format changes (`Grantor`, `GrantorProfile`, `GrantorUser`, user owners); the migration runs once at upgrade and cannot be undone by a downgrade.
