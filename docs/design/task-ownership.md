# Tasks owned by a user

> Since [ADR 0146](../../adr/0146-configured-agents-are-withdrawn.md) every agent starts from a profile; where these notes describe configured or temporary agents, they record the code as it was then.

Design notes for [#476](https://github.com/yaad-index/personal-agent-orchestrator/issues/476),
which [#807](https://github.com/yaad-index/personal-agent-orchestrator/issues/807) absorbs.
They describe the checkout at `d88f1a2` and propose a direction. They decide
nothing. The access-model change in [Holding](#holding) needs an ADR, and an
ADR change needs the operator's approval (AGENTS.md).

## Goal

Every task has one owner, and that owner is a user: the operator or a person
on the node, never an agent. The owner is not the assignee, the agent that runs
the task. A task gets its owner in one of three ways:

1. **A user creates it.** The creator owns it.
2. **An agent creates it.** It belongs to the agent's user.
3. **A trigger fires it.** It belongs to the user the trigger names.

[ADR 0129](../../adr/0129-tasks-run-from-an-external-manager-through-a-tasksource.md)
point 4 already states this rule for an external task source: "an owner is
always a user, never an agent", written as `person:<user>`. These notes cover
the internal store as well, so that both sources follow one rule.

## What is built today

- **`Task.Owner`** (`internal/task/task.go`) is a subject string, either
  `operator` or `agent:<name>`. A task an agent creates is owned by that agent
  (`Service.Create`, `Owner: who.String()`). The one exception is
  `create_operator_task`, which makes an operator-owned task and records the
  agent in `Maker` (ADR-0073 point 6).
- **Every agent already has a user**
  ([ADR 0078](../../adr/0078-every-agent-belongs-to-a-user-and-its-launcher-reaches-it.md)).
  A configured agent names its `user:` and carries that user's owner tag
  (`internal/config/agents.go`, `CheckOwnerTag`). A temporary agent gets its
  user from whoever launched it. The operator acts for the node owner, the
  person named by `owner:`. That makes path 2 something pao can compute:
  `user(agent)`.
- **Ownership is approximated by the owner tag.** Today the way to ask "whose
  work is this?" is to look for the user's name among the tags an agent
  carries. A task records nothing like that. Its user can only be recovered
  through its owning agent, and is lost once that agent is renamed or removed,
  or once a temporary agent ends.
- **Authorization keys on the owner.** `access.Holder` (`internal/access/holds.go`)
  answers whether the owner holds each tag on a task. The operator holds every
  tag. An agent holds a tag it carries and is granted. **A person holds
  nothing.** The dispatcher (`dispatch.go`, `oneoff.go`), drafts (`draft.go`)
  and the trigger engine (`internal/trigger/engine.go`) all repeat this check
  at each step and pause the task or trigger when it fails. If the owner of
  today's tasks simply became `person:<user>`, every such task would pause.
- **Visibility** (`Service.readable`) follows the owner, the assignee and the
  task-admin tag. An agent sees the tasks it owns, the tasks carrying a tag
  it is granted to list, the tasks assigned to it, and, while it carries a
  task-admin tag, the tasks the operator may see. The admin check
  reads the tags the agent carries now, so an agent that loses the tag stops
  seeing the operator tasks it asked for. `Maker` plays no part in it.
- **`Maker` does not mean "whose grants authorize".** On the ADR-0073 paths
  an agent only asks; the operator lends the act by answering at the gate.
  `CreateForOperator` (`internal/task/foroperator.go`) checks the task's tags
  against the operator, not the agent, so a task-admin agent can make an
  operator task carrying a tag it does not hold itself
  (`internal/task/foroperator_test.go`, where `boss` makes a task tagged `r`
  without holding `r`). Its `Maker` names the agent that asked, and the tag
  check at dispatch still runs against `Owner`, the operator.
- **Triggers** are owned by the subject that set them (`engine.go`,
  `t.Owner = who.String()`). In practice that is the operator, and a firing
  copies the trigger's owner onto the task. A task-admin agent may also ask
  to fire an operator trigger (`FireForOperator`,
  `internal/trigger/foroperator.go`). That firing passes the asking agent to
  `fireLocked`, which copies it into the task's `Maker`, while the task's owner
  and its tag check are still the trigger's owner. The agent that fires a
  trigger can differ from the subject that set it.

## Proposed model

### Identity

- The operator stays a subject of its own (`operator`). It acts for the node
  owner (ADR-0078 point 2) and sees every user's tasks (ADR-0130 point 4).
- Every other user is `person:<name>`, one of the people configured on the
  node.
- An owner is always one of these two kinds of subject. `Task.Validate` would
  refuse an owner of the form `agent:` once migration has run.

### Who asked, whose grants, who owns it, who runs it

Who requested a task and whose grants authorize it are different questions.
They have the same answer when an agent makes a task on its own, and different
answers on the ADR-0073 paths, where an agent asks and the operator lends the
act. The model keeps them in separate fields:

| Field | Holds | Set by |
|---|---|---|
| `Owner` | the user (`operator` or `person:<n>`) | the path the task was created on, then never changed |
| `Maker` | the agent that requested it, where an agent did | every path an agent creates a task on, including a trigger an agent fires; a record of who asked, never used for authorization or read access |
| `Grantor` (new) | the subject whose grants authorize the task's tags: `operator` or `agent:<n>` | the path the task was created on, then never changed |
| `Assignee` | the agent running it | the dispatcher |

`Grantor` is set per path:

| Path | `Owner` | `Maker` | `Grantor` |
|---|---|---|---|
| The operator creates a task | `operator` | empty | `operator` |
| An agent creates a task (`Service.Create`) | `user(agent)` | the agent | the agent |
| A task-admin agent asks for an operator task (`create_operator_task`, ADR-0073) | `operator` | the agent | `operator`, lent at the gate |
| A trigger fires (schedule, call, or the operator firing it) | the trigger's owner | the trigger's `Maker`, if any | the trigger's `Grantor` |
| A task-admin agent asks to fire an operator trigger (`FireForOperator`) | the trigger's owner | the firing agent | the trigger's `Grantor`, lent at the gate |

Today `Maker` is filled in only on the ADR-0073 paths and for an agent firing
an operator trigger. Under this model it is filled in for every task an agent
creates, so the record still shows which agent asked after ownership has moved
to its user. Because `Maker` only records who asked, filling it in more widely
changes no authorization and no read access (see [Access](#access)).

### Holding

The current check asks whether the owner holds the task's tags. Moving ownership
from an agent to its user cannot be allowed to widen what an agent can do, so
the check has to keep the creating agent's bound. Proposed:

- **When a task is created**, the creating subject must hold every tag on it,
  as it must today: the agent, or the operator. A task an agent makes can carry
  only tags that agent could give, even though its user owns it.
  On the ADR-0073 paths the subject checked is the operator, as today: the
  agent only asks, and the operator's answer at the gate is what lends the
  tags.
- **For later checks** (dispatch, each one-off call, resume), the check uses
  `Grantor`, never `Maker`. This keeps the re-check pao makes today for each
  path. An agent that loses a tag still pauses the tasks it made on its own
  (`Grantor` is that agent). An operator task a task-admin agent asked for
  keeps the operator's authorization (`Grantor` is `operator`), so a task like
  the one in `foroperator_test.go`, tagged `r` and asked for by an agent
  without `r`, still dispatches. No check needs to ask "what does a person
  hold?".
- **A person who creates a task directly** (once a person can create one
  without going through an agent, see #530) holds what the operator's grants
  give that person. Defining this is the new decision for the ADR. Until it
  exists, a person creates tasks only through their agents (path 2).

The result: ownership decides whose work a task is, meaning visibility, who is
told and which agents may run it. Holding keeps deciding what a task can do, and
stays tied to the subject whose grants authorized it: the agent that made it on
its own, or the operator who lent an act at the gate.

### Agents run their user's work

Following ADR-0129 point 6, a task is given only to an agent whose user is the
task's owner. Operator-owned tasks go to agents that belong to the node owner.
This narrows today's "reachable by the owner" check and is enforced in the
dispatcher's candidate filter.

### Triggers

A trigger names the user its tasks belong to: an `owner:` field in its YAML,
defaulting to the subject that set it, which is resolved to a user the same way
a task's owner is. A trigger carries `Maker` and `Grantor` with the same meaning
as a task's, set when the trigger is written:

- An agent that sets a trigger on its own is its `Maker` and its `Grantor`; the
  trigger's tasks belong to the agent's user.
- A task-admin agent that asks for an operator trigger (ADR-0073) is its
  `Maker`; its `Grantor` is `operator`, lent at the gate.

A firing authorizes the task with the trigger's `Grantor`, whoever caused the
firing. When an agent asks to fire a trigger it did not set (`FireForOperator`),
the requester and the trigger's creator differ: the task's `Maker` is the
firing agent, because that is who asked for this task, and its `Grantor` and
`Owner` are the trigger's, because the gate approved firing that trigger as
written, not lending the firing agent anything. The extra check pao makes
today for an agent-made or agent-fired trigger (`checkAgentTrigger`, which
keeps node management tags off delegated operator work) stays, and runs
against the trigger's tags as it does now. The checks at set time and at each
firing otherwise use the same rule as tasks above.

### Access

- A user sees and acts on the tasks they own, plus the tasks assigned to their
  agents.
- The operator sees and acts on every user's tasks.
- An agent sees the tasks whose `Grantor` is that agent (the tasks it made on
  its own, which it owns today), the tasks carrying a tag it is granted to
  list, as today, the tasks assigned to it, and, while it
  carries a task-admin tag, its own user's tasks. It no longer sees every
  operator task just because it holds that tag, unless its user is the node
  owner, whose tasks are the operator's.
- `Maker` grants no read access. An agent that asked for an operator task
  (`create_operator_task`) or fired an operator trigger (`FireForOperator`) is
  that task's `Maker` but not its `Grantor`, so it sees the task only while it
  is assigned to it, is granted to list one of its tags, or carries a
  task-admin tag, as today. The
  task-admin check reads the tags the agent carries at the time of the read,
  so an agent that loses the tag loses that view, even of tasks it asked for.
  This adds no read grant beyond today's.
- Owner notices go to the owning user's channel, following ADR-0130 point 4.
  They no longer go to an agent's session. `pickedUp` and the other notices
  addressed to an agent owner change to match.

### Migration

The task store keeps one file per task in its folders (open, archive,
templates, recurring; `internal/task/store.go`), so migration is a single
rewrite pass of the kind `internal/migrate` already runs:

1. Every task gets `Grantor` set to its current `Owner`, the subject today's
   check already uses. For an operator task made through `create_operator_task`
   or an agent-fired operator trigger, that is `operator`, so its `Maker` stays
   a record of who asked and its authorization is unchanged.
2. For each task whose owner is `agent:<n>`, set `Maker` to `agent:<n>` (unless
   it already has one) and set `Owner` to the user of `<n>`. Its `Grantor`
   stays `agent:<n>` from step 1.
3. When `<n>` no longer exists, or was a temporary agent that has ended, the
   task's user cannot be recovered. Such a task goes to the node owner
   (`operator`) and its log records the reassignment. Its `Grantor` stays
   `agent:<n>`, so it pauses at its next check rather than gaining the
   operator's tags.
4. Triggers are rewritten in the same way: `Grantor` from the current owner,
   then an `agent:<n>` owner moved to its user.

After the rewrite, `Validate` refuses agent owners, so nothing can bring one
back, and refuses a task or trigger without a `Grantor`.

## Relation to #807

#807 replaces the internal store with a `TaskSource`. Under that interface, an
external task's owner is already its connection's user (ADR-0129 point 4). If
this model is applied to the internal store first, both implementations of the
interface keep the same owner rule and the contract test can check it once. The
other order, landing #807 first, leaves agent owners only in the internal
store, where the migration above still applies.

## Open questions for the ADR

- What a person holds when they create a task without an agent (see
  [Holding](#holding)).
- Whether a task-admin agent may act on every task of its own user, or only on
  the tasks in its view.
- Whether the operator remains a separate subject or becomes `person:<owner>`
  with extra reach. This document keeps it separate, as ADR-0078 does.
