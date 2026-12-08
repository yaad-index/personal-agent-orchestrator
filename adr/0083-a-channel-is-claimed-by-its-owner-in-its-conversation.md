# ADR 0083: A channel is claimed by its owner in its conversation

**Status:** Proposed (2026-12-08)

**Builds on:** 0058, 0020, 0055, 0019. **Amends:** 0058 point 3 (a channel defined in the UI is registered by its owner posting a one-time token in its conversation, not by a code pao sends there and the UI user enters); 0058 point 5 (a claim is answered in a conversation that is no channel, as a registration is taken there). **Supersedes:** nothing.

## Context

A channel defined in the UI was registered by a round trip (ADR-0058 point 3). pao sent a one-time code into the target conversation, and whoever used the UI typed it back. That proved the UI user could read the conversation. It didn't prove the channel's owner was in it. For a group, it also meant pao wrote into a conversation that wasn't a channel yet, at the UI user's request.

Setting up a node goes in this order:
1. The owner is a person and the operator (ADR-0082).
2. Providers and their credentials are in the configuration (ADR-0058 point 1, ADR-0057).
3. Each person registers on a provider by sending the bot an invitation privately (ADR-0020).
4. Each channel is then added in the UI.

The last step should prove both halves of what a channel is: this conversation, and this owner.

## Decision

1. **A channel defined in the UI is claimed by its owner, in its conversation.** The UI asks pao for a token for the channel the form describes: its name, provider, owner and conversation.
   - pao checks the definition as it would check writing it, and gives a token only if it could be written.
   - The UI shows the token and its expiry.
   - The owner posts `/claim <token>` in that conversation: the private conversation with the provider's bot, the group, or the topic.
   - pao then writes the channel to the managed file (ADR-0055). As any change there, it applies when pao next starts.

2. **pao accepts a claim only from the owner, in the conversation, on the provider it was given for.** The sender must be bound to the owner on that provider (ADR-0019 point 3), so the owner registers first. Otherwise:
   - a claim made by anyone else, elsewhere, or on another provider is refused, and the token is kept for its owner;
   - a used token is gone, and so is an expired one;
   - a new token for the same channel replaces the one before.

3. **A token is single-use, short-lived and never kept.**
   - It is random, 60 bits, shaped for typing.
   - It expires after 10 minutes, and pao keeps it only in memory, as a digest. A restart ends every token.
   - It is never written to the record of rejected inbound, even in part. The adapters drop it from the payload, and the record discards a claim's payload whatever it is given.
   - Others in a group read a token posted there. That is why it works for the owner alone and only once.

4. **A claim is answered, and nothing else about it is.**
   - A completed claim is answered in the conversation, saying which channel it is and that it applies at the next start.
   - Any other claim gets one fixed answer, saying nothing of why, so the answer tells no one which tokens, channels or owners exist.
   - Every claim is recorded in the record of rejected inbound, as a registration attempt is. The reason is the operator's to read there.
   - A claim reaches no agent.
   - It is taken in a conversation that is no channel, or another's, before anything a channel decides. This is the one thing pao answers outside a channel's own conversation, besides a private registration.

5. **Only a claim defines a channel or moves one.**
   - A channel already in the managed file may be changed through the UI without a claim, as long as it stays on the same conversation, owner and provider; a group's name is one such change.
   - A change to any of those three needs a new claim, as a new channel does.
   - The code pao sent into the conversation, and the UI's field for entering it, are removed.

## Consequences

- The owner proves they are in the conversation, under the identity pao already knows them by. pao writes nothing into a conversation before it is a channel, except its answer to a claim posted there.
- A claim is a command, so a group bot that sees only commands addressed to it, as a bot in privacy mode does, sees it when it is posted as `/claim@<bot> <token>`; both forms are taken.
- The owner must be registered on the provider before a channel of theirs on it can be claimed. The UI says so when it is not the case.
- Channels in `pao.yaml` are unchanged: whoever writes the configuration defines them.
- A claimed channel still applies only when pao next starts. Applying it at once is a separate decision.
