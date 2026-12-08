# ADR 0080: Media goes to any agent of the node, and a confined agent sees its own inbox

**Status:** Proposed (2026-12-08)

**Builds on:** 0066, 0049, 0006, 0058, 0078, 0079. **Amends:** 0066 point 3 (media goes to every agent of this node, a temporary one included, where it went only to a configured one). **Supersedes:** nothing.

## Context

ADR-0066 point 3 sends media only to a configured agent, and refuses it for a temporary one with a reason. The reason given was not that a temporary agent is less trusted. Some agents run confined behind the egress plane (ADR-0049), where pao's state directory is masked, and the inbox is in that state directory. A confined agent handed an inbox path couldn't open it. The ADR named the narrower rule it wanted: "narrowing that to only the genuinely confined temporary agents can come later".

Two things make the broad rule wrong now:
- Since ADR-0078 and ADR-0079, a temporary agent the operator launches onto a chat channel is that channel's agent. Its user talks to it there, and a photo or file they send was refused while their text went through.
- Temporary or configured is when an agent ends: one launched for a job and ended, or one kept running. It isn't what the agent may do. What an agent may do comes from its tags, and what reaches it from the channel's own user (ADR-0058). Gating media on temporary or configured gated a capability on lifecycle.

Confinement is the real condition, and only a task's one-off runs confined. A confined agent can be given its own inbox in sight, as it is already given its own workdir and its own run secrets.

## Decision

1. **Media goes to any agent of this node, configured or temporary.** It is fetched, kept and described as ADR-0066 says, at `<state_dir>/inbox/<agent>/`, the same path for every agent. What decides whether it is taken is unchanged:
   - it must come from someone the channel admits;
   - it must be for the agent the message reaches (the channel's agent, or the one it answers);
   - the agent must be on this node;
   - it must be a kind pao takes and within the size and length limits.

   An agent on another node is still refused.

2. **A confined agent sees its own inbox and no other.** When pao launches an agent behind the egress plane, it makes that agent's inbox directory and keeps it in the agent's sight through the confinement, beside its workdir and its run secrets. The rest of the state directory stays masked, every other agent's inbox with it. Media pao keeps there while the agent runs is in the agent's sight as it lands.

3. **An existing agent's inbox is not removed for being empty.** The retention sweep still removes media past `inbox_days`. It removes an empty inbox directory only once its agent is gone, because a confined agent sees the directory made at its launch, and one made again would be out of its sight.

4. **Media stays in the inbox, not the agent's working directory.** ADR-0066 point 2 still holds for every agent. Media is pao's own, swept by retention, and never written into a working directory the agent may commit from. That includes a temporary agent's working directory, which may be a clone.

5. **pao's part ends at delivery.** A temporary agent's harvest doesn't take its inbox. Whether a sent file is kept is the agent's to decide, on what its user asks at the time ("keep it" or "read it and summarize"). An agent asked to keep it copies the file, or what it made of it, into its working directory, which a temporary agent's harvest takes. It is not a recipe option or a node setting.

## Listed for review: other places temporary or configured decides something

These were found while making this change. The first two decide what may be done with an agent, so they are left as they are, for the operator to weigh. The rest decide nothing an agent may do.

- **Start, stop and restart refuse a temporary agent.** It is ended with kill, which harvests it. A temporary agent that is stuck can be killed but not restarted.
- **Only the operator's own launch answers on its channel (ADR-0079 point 4).** This turns on who launched the agent, not on its being temporary: an agent's launch or a task's one-off is not put in front of a person.
- **Not capability gates:**
  - whoever launched a temporary agent reaches it (ADR-0078), and a configured agent has no launcher;
  - a provisioned working directory's settings are not trusted, because they come from what it was cloned from;
  - a one-off carries its task's tags only while it runs its task (ADR-0065 point 8);
  - a tag edit is written to the agent's file only for a configured agent, which has one;
  - a new agent's name may not be one a temporary agent has;
  - listings show where a temporary agent came from;
  - only a temporary agent is killed, because a configured one is removed from its file.

## What this ADR deliberately does NOT decide

- **Start, stop and restart for a temporary agent** (listed above).
- **Media for an agent on another node.**

## Consequences

- A person's photos, files, video and voice reach their channel's agent whether it is temporary or configured, at the same kind of path, under the same checks.
- A confined one-off sees the media sent to it. It never sees another agent's media or the rest of pao's state.
- An agent's empty inbox directory stays until the agent is gone.
