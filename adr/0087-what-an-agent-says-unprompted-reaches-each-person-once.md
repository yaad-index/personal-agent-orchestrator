# ADR 0087: What an agent says unprompted reaches each person once

**Status:** Implemented, amended by ADR-0088

**Builds on:** 0029, 0058, 0081. **Amends:** 0029 point 2 (output with no origin goes to each person once, until it goes only to standing bindings); 0081 point 4 (an agent's own output follows its bindings and, with no origin, the one-channel rule). **Supersedes:** nothing.

## Context

ADR-0029 point 2 sends an agent's reply back to the conversation the message came from. Output that no delivered message started has no origin, and that point says it goes only to the agent's standing bindings. Until standing bindings were configured, pao kept an interim rule: output with no origin went to every channel.

A task's message reaches its agent from pao, not from a channel, so the agent's work on it has no origin unless an earlier message left one. When the operator fires a trigger from the UI and the agent has no origin, its answer went to every channel that could show it. On a node where the operator owns four channels (two private ones on two services, and two groups), it was shown in all four.

ADR-0081 reaches each person on one channel with everything pao says to them. Its point 4 left an agent's own output to its bindings, and the interim rule is not a binding, so the answer still fanned out.

## Decision

1. **An agent's output with no origin reaches each person once.** Where the agent has no channel bound to it as a whole, its output with no origin goes to the channels that may show it, at most one of each person's:
   - the one channel pao reaches them on (ADR-0081), where that channel shows this agent's words;
   - otherwise the first of their channels that does, in the configuration's order, a private one before a group's.

   A channel shows only its own agent's words, or anything where it has no agent (ADR-0058 point 8), and a group or topic channel shows them only in its own conversation. The fallback keeps an answer from going nowhere because the person's one channel belongs to another agent. A person none of whose channels shows the agent's words doesn't see it in chat, as before.

2. **Each place is one where the output already went.** The rule picks among the channels the interim rule sent to, and adds none. It goes there as it went before: in a group channel's group, or to its owner privately.

3. **A log channel is never the one place.** A log channel shows its agent's output through its own binding (ADR-0058 point 7). It is not a person's place for output with no origin, as it is not for pao's messages (ADR-0081 point 2).

4. **The local channel still shows it.** The local channel belongs to no person. It is the node's own record, read through the CLI and the UI, and it notifies no one (ADR-0081 point 4). A trigger fired from the UI shows its task's answer there.

5. **Nothing else changes.**
   - A reply to a message goes to its origin (ADR-0029 point 2).
   - Standing bindings add their own conversations (point 3).
   - An agent bound to a channel as a whole speaks there.
   - Each conversation is still checked against everyone who reads it (point 6).

## Consequences

- An operator who fires a trigger from the UI sees its task's answer once in chat, on their one channel, or on the first of theirs that shows that agent's words, and in the UI.
- An agent's output with no origin from any other source, such as a message from another agent or a peer node, goes to each person once in the same way.
- A person who wants an agent's words on several channels binds its stdout to each of them, as ADR-0081 already says for notices.
- A task's turn still takes an origin left by an earlier message to the agent, if there is one. That is a separate question, of which conversation a task's work belongs in.
