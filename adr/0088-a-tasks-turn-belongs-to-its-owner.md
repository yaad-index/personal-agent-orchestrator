# ADR 0088: A task's turn belongs to its owner

**Status:** Proposed (2026-12-09)

**Builds on:** 0029, 0061, 0081, 0087. **Amends:** 0029 point 2 (a turn pao starts with a message about a task has no origin, whatever conversation spoke to the agent before); 0087 (what an agent says in a task's turn reaches only the people the task is for). **Supersedes:** nothing.

## Context

ADR-0029 point 2 sends an agent's reply back to the conversation the message that started its turn came from: the turn's origin. A message from a channel sets it. pao's messages about a task (the brief, a comment or an edit, a cancel, a release, a pause, a notice to an owning agent) reach the agent from pao, and set nothing. The agent's turn kept whatever origin the last message from a channel left.

So an agent's work on a task went to the conversation that last spoke to it. A person chatting with the agent in a group, and a task the operator owns, or a trigger fired, later: the task's answer was shown in that group, to everyone in it. It was the wrong place, and it showed the task's work to people it was not for.

ADR-0087 settled where output with no origin goes. Its last consequence left this open: a task's turn still took an origin left by an earlier message.

## Decision

1. **pao's message about a task starts a turn for the task's owner.** The turn has no origin: the conversation that spoke to the agent before is not where its words go. That covers every message pao sends an agent about a task: to the agent working it, and to an agent that owns it.

2. **What the agent says in that turn goes to the people the task is for, each once.**
   - A task an agent owns is for the user that agent belongs to.
   - A task the operator owns, or one owned by an agent of no user, is for the operators: every operator who owns a channel.
   - Each of those people is reached as ADR-0087 point 1 reaches a person, on their one channel where it shows this agent's words, otherwise on the first of theirs that does. No one else's channel shows it.
   - The local channel, which no one owns, shows it as before (ADR-0087 point 4).

3. **A message from a channel or from an agent ends a task's turn.** The next message to the agent starts its turn as it always has: from a channel, with that conversation as its origin; from an agent or a peer node, with no origin (ADR-0087).

4. **A message the agent never read starts no turn.** Where pao's message about a task can't be delivered, the agent's turn is left as it was, a conversation's or another task's, as for a message from a channel. A turn something else started meanwhile is left too.

5. **A task's turn has no one to propose to.** A proposal goes to the conversation the turn began in (ADR-0034 point 4), and a task's turn began in none. It is refused, never put into the conversation that spoke to the agent before.

6. **Nothing else changes.**
   - Standing bindings add their own conversations, and an agent bound to a channel as a whole speaks there.
   - Each conversation is still checked against everyone who reads it (ADR-0029 point 6).
   - pao's other messages to an agent, such as a compaction's or a skill's notice, start no task's turn.

## Consequences

- A task's answer reaches its owner, once, and is not shown in a group the agent was last asked something in.
- An agent that is mid-conversation with someone when a task's message arrives answers the task's owner until that person writes again. The two can't both be the turn's origin, and the task is what pao asked it.
- A person who is not an operator is shown an agent's words only where every reader may see them (ADR-0029 point 6), as before. A task an agent of theirs owns may then reach them on no channel, and it reaches no one else instead. Their task's notices still reach them as ADR-0061 says.
- A person who wants a task's work shown somewhere else binds the agent's stdout there.
