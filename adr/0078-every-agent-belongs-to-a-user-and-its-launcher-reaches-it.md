# ADR 0078: Every agent belongs to a user, and whoever launched a temporary agent reaches it

**Status:** Proposed (2026-12-08)

**Builds on:** 0006, 0012, 0022, 0058, 0065, 0068, 0004. **Amends:** 0058 point 9 (an agent with no user is no longer a state: every agent has one); 0006 point 1 (a temporary agent belongs to a user, found from its launcher); 0068 point 3 (the owner tag passes down with the user); 0012 point 2 (one reach no grant gives: to a temporary agent the subject launched, while it exists). **Supersedes:** nothing.

## Context

ADR-0058 point 9 lets a channel's agent be only an agent of the channel's own user. A recipe's template may not name a user (ADR-0065 point 7). So every temporary agent had no user, and no temporary agent could be a channel's default agent. A spawned helper could send its output to a channel but never be talked to there.

Separately, spawning and reaching are decided by different rules:
- Spawning: the operator holds every tag for a launch (ADR-0068 point 4).
- Reaching: messaging, watching, listing and killing an agent go through the access matrix, which gives the operator only what it was granted (ADR-0012 point 2).

So the operator could launch an agent it could then neither message, nor kill, nor see listed. The refusal reads as "no such agent", because a refused agent and a missing one are told in the same words (ADR-0012 point 4).

## Decision

1. **Every agent belongs to a user.** An agent without a user is invalid, not a state pao allows.
   - A configured agent's file names its `user:`, and a file without one stops the node at load, naming the file.
   - A temporary agent's user is found up the chain of who launched it (point 2), and a spawn no user can be found for is refused before anything is made.
   - Every agent carries its user's owner tag (ADR-0065 point 6).

2. **The user is found up the spawn chain.**
   - **Operator spawns:** the operator acts for the node's owner, a person the orchestrator config names (`owner:`). An agent the operator spawns belongs to the owner. That covers a spawn from the command line, from the UI, from a chat command, and a one-off for a task the operator owns.
   - **Naming another user:** a spawn may name another person on the node as the user, with `--user` or the UI's "Belongs to". A name that is not a person on the node is refused.
   - **No owner set:** with no owner set and no user named, the operator's spawn is refused, with that reason.
   - **Agent spawns:** an agent passes its own user to an agent it spawns. An agent names no user of its own choosing.
   - **Spawns from another node:** a spawn the master commands for an agent of another node belongs to this node's owner. The mesh does not carry that agent's user yet (see below).

3. **The owner tag passes down with the user** (amending ADR-0068 point 3 for that one tag). The child carries its user's owner tag whether or not the launching agent holds it in ADR-0068's sense. The launcher already carries that tag itself (point 1), so the child carries nothing its launcher lacks. Every other tag stays bounded by ADR-0068 point 3.

4. **Whoever launched a temporary agent reaches it while the agent exists.** That reach is what a grant naming the agent would give: messaging it, watching it, listing it, killing it, reading its harvest, and any other check made on that agent by name. It gives nothing beyond that agent: no tag the agent carries, and no tool.
   - It is a rule, not a stored grant. pao reads it from the agent's record, and it ends when the agent does. A grant written at spawn would have to be removed at kill. It would outlive the agent whenever the kill never runs, such as across a restart, which temporary agents do not survive. Removing it at kill could also delete an identical grant the operator had made by hand.
   - The reach is one subject to one agent, for that agent's life, so it is not the blanket access ADR-0012 point 2 rules out.
   - An agent's kill still goes through the gate (ADR-0006 point 3).
   - The access view shows the reach under the launcher, as "launched it" (ADR-0076 point 2).

5. **A temporary agent can be its channel's agent.** A temporary agent has a user, so it may be set as the default agent of a channel its user owns (ADR-0058 point 9). Everything else ADR-0058 says of an agent with a user now holds for it:
   - pao asks its gate questions about the agent in its user's permission channel (point 6);
   - its skills are looked up in its user's source first (ADR-0070).

6. **"Not reachable" says so.** A target the requester may not reach, and one that does not exist, are still told in the same words, but the words now say "no agent you may reach" in place of "no agent". The operator is no longer told an agent it can see in the UI does not exist.

## What this ADR deliberately does NOT decide

- **Several nodes, each with its own owner.** This node's owner is the user of everything on it that the operator launches.
- **Carrying a launching agent's user across the mesh.** Until the mesh carries it, a remote agent's spawn belongs to this node's owner (point 2).
- **Who besides the operator may name a user for a spawn.**
- **Moving an agent to another user after it is made.**

## Consequences

- A spawned agent can be set as a channel's agent and answer what its user writes there, so a temporary helper is a full participant and not only a source of output.
- The operator always reaches, and can always remove, what it launched. The case of an agent running on the node that no one can message or kill, short of killing its session by hand, is gone.
- Configuration that ran agents without a user no longer loads. A node is upgraded by giving every agent file its `user:` and owner tag, and the orchestrator config an `owner:`, before the new build starts.
- An agent's gate questions go to its user's permission channel. For a temporary agent that is now its user's, where it used to be each operator's private conversation.
