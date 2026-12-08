# ADR 0079: A temporary agent answers on the channel it is launched onto

**Status:** Proposed (2026-12-08)

**Builds on:** 0006, 0023, 0038, 0058, 0078. **Amends:** 0006 point 1 (the channel a temporary agent is launched onto is its input as well as its output, for the operator's launch); 0023 point 3 (a channel's default agent is also set by such a launch, and taken back when the agent ends). **Supersedes:** nothing.

## Context

A temporary agent is launched onto a channel, and ADR-0006 point 1 binds only its output there. The agent that answers a message in a channel is the channel's default agent (ADR-0023 point 5), set on its own, on another page or with another command. So an agent launched onto a chat channel talked there, but what its user wrote there reached it only after a second, separate step, or not at all: "this channel has no agent yet".

An agent that can't be talked to where it talks is of little use. Since ADR-0078 a temporary agent has a user, so it may be the default agent of a channel its user owns (ADR-0058 point 9). Nothing stands in the way of the launch setting it.

## Decision

1. **The operator's launch onto a chat channel makes the agent that channel's agent.** The agent's output goes there, and what is written there reaches it, from the one launch. This holds for every way the operator launches one: the UI, `pao spawn`, the spawn request, and a chat command, which launches onto the channel it was given on.
   - The local channel has no default agent. An agent is addressed there by name, so a launch onto it binds output only, as before.
   - The checks are the ones setting a default makes: the channel must be the agent's user's (ADR-0058 point 9), and must not be a log channel. They run before anything is made, so a launch that may not answer on its channel is refused, saying why, and leaves nothing behind.
   - If making it the channel's agent fails after the agent is made, the launch is taken back whole, as a failed bind is.

2. **A channel that already has an agent is taken only when the launch says so.**
   - With no agent on the channel, the launched agent becomes its agent, with nothing more asked.
   - With an agent on the channel, the launch is refused, and the refusal says how to take the channel: `pao spawn --take-over`, `/pao spawn <recipe> [name] --take-over`, or Take over in the UI's form. The form shows which agent answers on the channel now, and offers Take over only then.
   - A launch that takes over answers on the channel until it ends. Then the agent it took the channel from gets it back.

3. **The channel goes back when the launched agent ends.**
   - Its kill gives the channel back as soon as the agent is stopped, before the harvest, which can fail and be retried.
   - A launch that fails outright gives it back with everything else it takes back.
   - A temporary agent does not outlive a restart, so its kill never runs. The node keeps, with the channels' defaults, every hold a launch has on a channel: the agent it took the channel from, or none for a channel it took free. As it starts, it gives back every channel whose launched agent is gone, and a channel taken free is left with no agent.
   - As it starts, the node also clears every channel default that names no agent it has. Such a default routes to no one, and kept, it would hand the channel to any agent later given that name. This covers a default set by a launch before holds on free channels were recorded. It also covers a configured agent whose file is missing at that start: its default is cleared, and setting it again once the file is back is the operator's step.
   - The channel's agent is put back only if nothing has changed it since. If the operator set or cleared the channel's default meanwhile, or moved the launched agent to another channel, that choice stays, and nothing is put back over it. If the agent to put back has become another channel's agent meanwhile, it stays there (ADR-0023 point 3), and the channel is left with none.
   - A channel taken over twice goes back to the agent it had before the first launch: that is the one that answered before any launch.

4. **Only the operator's own launch answers.** An agent's launch, the master's launch for an agent of another node, and a task's one-off stay output only, as before. A person talks to an agent the operator chose to put in front of them, never to one an agent or a task started on its own account.

## What this ADR deliberately does NOT decide

- **Launching into a group or a named topic.** A launch binds a whole channel. A group or topic of that channel with a default of its own (ADR-0038 point 5) keeps it, so on such a channel the launched agent answers only where the channel's own default applies.
- **An agent's or a task's launch answering anywhere.**
- **Taking over on another node.** A launch the operator starts on another node of the mesh is output only there, and a take over named for one is refused.

## Consequences

- A temporary agent is talked to where it talks, from one launch, with no second step.
- A launch onto a channel that has an agent is refused unless it says take over, so no one loses the agent they talk to without the operator choosing it. The refusal says how.
- A channel an agent took is given back when it ends, by its kill or, since a restart ends it without a kill, as the node starts. The defaults' stored document gains the agent to put back, per channel.
- `/v1/node` and the Agents page show which channel a temporary agent answers in.
