# ADR 0160: People see their own agents and use held tags

**Status:** Implemented

**Amends** ADR-0012 points 1–3 and 5, ADR-0046 point 5,
ADR-0065 points 2, 3 and 9, ADR-0068 points 2–4, ADR-0078's launcher
exception for people, ADR-0084, ADR-0092 point 2, ADR-0101 and
ADR-0121 point 3.

## Context

A grant to call one tool cannot safely become a tag that also supplies a
credential, a writable mount and other tools. Keeping both paths lets a
person retain access after an administrator removes the tag.

People may need the same tools and credentials for unrelated work.
Sharing a bundle must never expose another user's agents or transcripts.

## Decision

- The personal interfaces are chat and the user UI (`/me`).
  For a named caller, `/pao agents`
  lists only their own agents, even for an admin. An admin needs no
  grant to see them. The operator web UI and its admin API list every
  agent without a tag or grant, amending ADR-0012. Listing alone gives
  no permission to message or control an agent. Only administrators
  can launch on behalf of another user.
- People can add a channel through chat. They can see, configure and
  remove only channels they added and still own. Assigning ownership
  alone confers no right to change the channel definition.
- People can launch for themselves. They see only their own tags,
  defined by an admin. Typing an unheld tag is refused. A profile with
  a registered tag is offered only to people who hold it. A profile
  without one needs a tag from the person launching it.
- A person can message and watch only their own agents carrying at
  least one tag they currently hold. Neither a shared tag nor an earlier
  launch overrides ownership. Agent grants keep their existing rules.
- Under ADR-0065 a person reaches a tool when a held tag lists that exact
  tool. A tag listing only `notes__search` leaves `notes__write` out even
  though both come from the same upstream. Approval rules still apply.
- Under ADR-0068 the configured owner still counts as an admin for
  assigning tags, including at launch, even without the flag. Admins
  hold every tag. Others hold only recorded tags that are eligible for
  non-admins. If a tag becomes admin-only, non-admins immediately lose
  its reach even if it remains on their record. A person must supply at
  least one tag through the request or a registered profile tag. Launch
  checks every such tag against their holdings and applies deny rules,
  and the agent gets its whole bundle, including skills, mounts and
  secrets.

### Control after launch

A person controls their own agents while they hold an eligible tag
the agent carries, whoever launched it. They can message, watch,
stop, start, restart and kill them. They can request a private browser
link with `/pao browser`. Anyone holding the link can see and drive
the browser until the link expires.

Like the operator, an eligible owner can collect a stopped temporary
agent without ending it, except for task one-offs. Killing normally
collects the work first. An owner may choose `kill --no-collect` to
discard the work instead. This does not allow deleting past harvests.

Removing the last eligible tag revokes control immediately. The
owner can no longer stop the agent, change its mode or answer its
approval questions.

A personal harvest belongs to the owner recorded at collection.
Losing tags, removing the agent or reusing its name does not change
that ownership. Harvests without a recorded owner are operator-only.

People can watch their agents in chat with `/pao stream` on a channel
they own. The user UI will add watching at `/me` with #1122. People
have no machine access and cannot attach to a terminal session.

A person sets their own agents' permission modes with `/pao mode`
and answers their approval questions with `allow`, `always` or
`deny` on their permission channel. The signed-in user UI at `/me`
will offer the same answers with #1122. A remembered personal answer
follows the owner and agent name, including a later launch under
the same name by that owner. The operator answers for the operator's
agents, including the configured node owner's agents even if an older
record lacks the operator flag.

## Consequences

Only an operator can launch in auto or skip mode. After launch,
an owner with control can select either mode directly. This can let
yellow actions run without a question. More restrictive tags still
apply.

Approving an action for your own agent can affect other people and
their agents. An approved command could even stop the entire node.
We accept this risk because pao is a personal system shared by a few
trusted people. It provides no hardened isolation between tenants.

## Migration

Chat now reserves `channels`, `profiles`, `start`,
`stop`, `restart`, `collect` and `harvest`.
Before upgrading, rename any configured profile or persistent agent
with one of these names. Otherwise the node cannot load its
configuration. Existing temporary agents with these names can keep
running, but `/pao <name> <message>` no longer reaches them.

Archive the original grants document before retiring every person entry,
including tag-scoped reach grants. Keep existing identity tags. An admin
reviews the archived entries and assigns appropriate bundles explicitly.
A narrow grant may need a new tag. Legacy grant imports omit retired
entries and log them. Existing access.yaml entries require manual
removal so the node can start or reload. A failed backup also blocks
startup.

Restoring an ownerless agent requires a configured node owner. Without
one, restore returns an error. For stopped agents the node logs a warning
and may reclaim the work directory. Set the owner before upgrading.

## Open proposal for personal skills

Keep personal sources as content overrides. Resolve a skill only when a
carried tag names it. A personal file can change instructions but cannot
add a skill to the selection or grant a tool. This preserves
customization without creating a second permission list. Folding all
content into node tags would simplify review but require separate
bundles for personal text. This proposal leaves skill resolution
unchanged pending review.
