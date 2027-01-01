# ADR 0161: Tags carry hooks on node streams

**Status:** Implemented

**Builds on:** ADR-0044, ADR-0147 and ADR-0148. **Relates to:** #1149 and #1150.

## Context

An agent that watches for failures needs to hear about them while they happen.
Polling from inside each agent spends turns and requires separate access to
history. Some future streams, such as permission requests, also need a way
to intervene before an event reaches a person.

## Decision

A tag may declare a hook under `hooks`, keyed by stream. The node resolves
each carrier's current tags and their live definitions. Every eligible carrier
receives matching events. Removing a tag or hook ends the subscription.
Deliver logs only to running agents. Hooks never start a stopped agent.
To prevent feedback, exclude events caused by the receiving agent and task
notices where it is the assignee or owner, even when another agent acts.

User scope follows the agent owner's view of the stream. Node scope spans
the node and makes the entire tag admin-only, including when someone other
than the owner grants it. Check eligibility at delivery too, since the owner
can lose admin access while the agent runs.

Each stream defines its filters and the actions a hook can take.

- Logs deliver information in batches. User scope reads the owner's operational
  notices before chat filtering. Node scope reads the node log. Neither waits
  for a response or alters the event. Only this stream is implemented here.
- Future permission hooks run before a request reaches a person. A node hook
  may block a matching request or let it continue. Only a user hook may also
  approve, and only for its own user's requests.
- A future task stream must specify visible changes and allowed actions before
  it ships. A subscription alone grants no task management rights.

## Consequences

The log worker reads completed records from the existing rotating files.
It keeps positions in memory per agent registration and scope. No log mount
or history query is required. Delivery is best effort. A restart, rotation
beyond retention or failed delivery can lose a batch. Producers never wait
for an agent. Hooks that can intervene will need their own rules for ordering,
timeout, conflicts and auditing before implementation.
