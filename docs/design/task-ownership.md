# Tasks owned by a user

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
  task-admin tag.
- **Triggers** are owned by the subject that set them (`engine.go`,
  `t.Owner = who.String()`). In practice that is the operator, and a firing
  copies the trigger's owner onto the task.

## Proposed model

### Identity

- The operator stays a subject of its own (`operator`). It acts for the node
  owner (ADR-0078 point 2) and sees every user's tasks (ADR-0130 point 4).
- Every other user is `person:<name>`, one of the people configured on the
  node.
- An owner is always one of these two kinds of subject. `Task.Validate` would
  refuse an owner of the form `agent:` once migration has run.

### Who made it, who owns it, who runs it

A task keeps three separate fields:

| Field | Holds | Set by |
|---|---|---|
| `Owner` | the user (`operator` or `person:<n>`) | the path the task was created on, then never changed |
| `Maker` | the agent that created it, where an agent did | `Service.Create` for every task an agent creates, not only operator tasks |
| `Assignee` | the agent running it | the dispatcher |

Today `Maker` is filled in only for `create_operator_task`. Under this model it
is filled in for every task an agent creates, so the record still shows which
agent made the task after ownership has moved to its user.

### Holding

The current check asks whether the owner holds the task's tags. Moving ownership
from an agent to its user cannot be allowed to widen what an agent can do, so
the check has to keep the creating agent's bound. Proposed:

- **When a task is created**, the creating subject must hold every tag on it,
  as it must today: the agent, or the operator. A task an agent makes can carry
  only tags that agent could give, even though its user owns it.
- **For later checks** (dispatch, each one-off call, resume), the check uses
  `Maker` when the task has one and `Owner` when it does not. This keeps the
  re-check pao makes today, so an agent that loses a tag still pauses the tasks
  it made, without asking "what does a person hold?".
- **A person who creates a task directly** (once a person can create one
  without going through an agent, see #530) holds what the operator's grants
  give that person. Defining this is the new decision for the ADR. Until it
  exists, a person creates tasks only through their agents (path 2).

The result: ownership decides whose work a task is, meaning visibility, who is
told and which agents may run it. Holding keeps deciding what a task can do, and
stays tied to the agent that asked for it.

### Agents run their user's work

Following ADR-0129 point 6, a task is given only to an agent whose user is the
task's owner. Operator-owned tasks go to agents that belong to the node owner.
This narrows today's "reachable by the owner" check and is enforced in the
dispatcher's candidate filter.

### Triggers

A trigger names the user its tasks belong to: an `owner:` field in its YAML,
defaulting to the subject that set it, which is resolved to a user the same way
a task's owner is. When a trigger set by an agent fires, its tasks belong to the
agent's user and record the agent as `Maker`. The checks at set time and at
each firing then use the same rule as tasks above.

### Access

- A user sees and acts on the tasks they own, plus the tasks assigned to their
  agents.
- The operator sees and acts on every user's tasks.
- An agent sees the tasks it made, the tasks assigned to it, and, with a
  task-admin tag, its own user's tasks. It no longer sees every operator task
  just because it holds that tag.
- Owner notices go to the owning user's channel, following ADR-0130 point 4.
  They no longer go to an agent's session. `pickedUp` and the other notices
  addressed to an agent owner change to match.

### Migration

The task store keeps one file per task in its folders (open, archive,
templates, recurring; `internal/task/store.go`), so migration is a single
rewrite pass of the kind `internal/migrate` already runs:

1. For each task whose owner is `agent:<n>`, set `Maker` to `agent:<n>` (unless
   it already has one) and set `Owner` to the user of `<n>`.
2. When `<n>` no longer exists, or was a temporary agent that has ended, the
   task's user cannot be recovered. Such a task goes to the node owner
   (`operator`) and its log records the reassignment.
3. Triggers owned by `agent:<n>` are rewritten in the same way.

After the rewrite, `Validate` refuses agent owners, so nothing can bring one
back.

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
