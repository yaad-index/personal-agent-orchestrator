# ADR 0081: A person is reached on one channel

**Status:** Implemented, amended by ADR-0082, ADR-0087

**Builds on:** 0058, 0029, 0046, 0023. **Amends:** 0058 point 6 (the permission channel becomes the one channel pao reaches a person on with everything it says to them, and an unset one is the first of the person's channels, not their private conversation on every service); 0029 point 4 (pao's messages to the operators go to each operator once, on their one channel, not to their private conversation on every channel). **Supersedes:** nothing.

## Context

pao says things to people that no agent says: a gate question, a notice about an agent, a task's notice, and the node's own messages to an operator, such as a budget that can't be read. Where each went depended on what it was:
- **About an agent of theirs:** the user's permission channel (ADR-0058 point 6). Unset, that was their private conversation once per provider that carries a channel of theirs.
- **The node's messages to the operators:** each operator's private conversation through every channel.
- **A question about the agent of a user who isn't an operator:** also each operator's private conversation through every channel.

A person on two services got everything twice. With an agent's own output bindings on top, one task result was shown in four places.

## Decision

1. **Each person is reached on one channel.** pao sends everything it says to a person there, once:
   - its questions and notices about their agents;
   - for an operator, the node's own messages, a task's notices to the operators among them;
   - for an operator, the copy of a question about the agent of a user who isn't an operator.

   It is the permission channel of ADR-0058 point 6, which now covers all of these.

2. **The person chooses it, from their own channels.** It may be any channel they own on any provider: a private conversation, a group, or a topic. A log channel is excluded, since a press there isn't taken. It is set with `pao identity permission <user> [<channel>]`, with `pao identity add --permission`, or on the Access page. A channel that isn't, or no longer is, the person's own is not used: pao warns once and falls back as in point 3.

3. **Unset, it is the first of the person's channels, privately.** With no channel chosen, pao uses the first of the person's channels in the configuration's order, a private channel before a group's, and writes to them privately there.
   - It never sends into a group the person didn't choose: a group reaches other readers.
   - It is still one channel, never one per service.
   - `pao identity` and the Access page show which channel is in use, so the person can see it and change it.
   - A person with no channel pao can show a message in isn't reached.

4. **Some things are unchanged:**
   - an agent's stderr binding, where it has one, still decides where pao's messages about that agent go (ADR-0029 point 4);
   - an answer to a command goes where the command was sent;
   - a message sent on a channel named for it, such as a viewer's notice on the channel its agent is bound to, goes there;
   - an agent's own output follows its bindings;
   - the local channel, which no person owns, still shows the node's messages, as the node's own record;
   - who may answer a gate question is unchanged: only an operator (ADR-0046 point 4).

## Consequences

- A person on several services gets each of pao's messages once, where they chose, or on the first of theirs.
- A person who chooses a group is told there, with whoever else reads it. That choice was already open to them for their agents' questions, and now covers the rest.
- The fan-out removed here told a person on every service at once. A person who wants an agent's notices on several channels can bind that agent's stderr to each of them, which then decides where they go. The node's own messages go to the one channel.
