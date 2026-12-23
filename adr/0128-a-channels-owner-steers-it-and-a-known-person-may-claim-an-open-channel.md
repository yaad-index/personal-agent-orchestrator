# ADR 0128: A channel's owner steers it, and a known person may claim an open channel

**Status:** Proposed

**Builds on:** 0046 (channel ownership: point 3's per-channel owner, point 4's gate answer, point 5's administration off chat, point 7's filtered help), 0058 (a channel is one conversation of one owner; points 2, 5 and 9), 0083 (a channel is claimed by its owner in its conversation), 0019 (registration binds a sender to a person; point 5), 0012 (the access matrix and its default deny), 0022 (the operator flag), 0120 (a reload applies a channel change). **Changes:** 0046 point 5, scoped as point 6 below says; 0058 point 9's interim operator-flag requirement, which point 1 ends. **Relates to:** #530.

## Context

ADR-0046 point 3 lets a non-operator own a channel and steer it, and leaves open how ownership is granted and recorded. Until that is decided, only the operator steers, by role. Every channel-scoped command is still gated on the operator flag alone, so a person who owns a channel but is not an operator can address their agents there and do nothing else.

ADR-0058 has since given every channel exactly one owner, recorded on the channel itself. ADR-0083 has made defining a channel from the UI a two-step act: the operator issues a token naming the owner, and the owner posts it in the conversation.

This ADR settles what 0046 left open on that ground, on one model: a channel's owner is the known person who defines or claims it. It also settles how that model fits 0046 point 5, which keeps granting ownership off chat so that a taken-over chat account cannot make itself an owner, when a claim is posted on chat.

## Decision

1. **A channel's owner is its owner under ADR-0046.** The owner ADR-0058 point 2 records on each channel is the per-channel ownership ADR-0046 point 3 grants. It is not a second grant kept on the access matrix. Ownership is held, read and changed as the channel's `owner` is, and a channel has exactly one owner or, under point 3, none yet. This ends ADR-0058 point 9's interim rule that an owner whose inbound is acted on must be operator-flagged.

2. **An owner steers their own channel, and nothing more.** The channel's owner may run ADR-0046 point 3's channel-scoped commands in that channel: binding an agent's output to it, setting its default agent or a conversation's default within it, and the view controls on it.
   - Each command is still limited to the agents the owner reaches (ADR-0012), and to agents of the owner's own user, since a channel binds only to those (ADR-0058 point 9).
   - Agent lifecycle, the gate answer (ADR-0046 point 4) and administration (point 5) stay the operator's. Owning a channel grants none of them.
   - The operator still steers every channel by role (ADR-0022), as before.
   - `/pao help` lists the steering commands to an owner only in a channel they own (ADR-0046 point 7). Anywhere else, a non-operator's steering command is refused as unknown (ADR-0012 point 4).

3. **A channel gets its owner in one of two ways.**
   - **Defined with an owner**, as today. The operator writes the channel in the configuration, or defines it in the UI naming the owner, who then claims it with the token issued for them (ADR-0083). Nothing changes here.
   - **Opened for a claim.** The operator defines a channel in the UI and leaves its owner open. pao issues a claim token for it that names no owner. The first known person (point 4) who posts it in that conversation, on that provider, becomes the channel's owner. Every other property of ADR-0083's token is kept: single use, ten minutes, kept only as a digest, never recorded, one fixed answer to a refused claim, and every claim recorded.

4. **Only a known person may claim.** A known person is a person subject the node already has whose sender is bound to them on the claim's provider. Being known needs an invitation the operator issued (ADR-0019 point 5) and a registration made with it. A sender bound to no one, or to an agent, is refused with the fixed answer. Neither knowing a token nor being in the conversation is enough.

5. **A claim never takes an owned channel.** A claim defines a channel that has no owner, or completes one whose token names its owner (ADR-0083). It never replaces an owner.
   - A token for an open channel is gone once one claim completes. A second claim, from anyone, is refused.
   - An owned channel changes owner only at the operator surface, and the new owner then claims it as ADR-0083 point 5 requires.
   - Removing a channel's owner reopens nothing. Only the operator opens a channel, by issuing a new open token.

6. **This changes ADR-0046 point 5 in one place: completing an open claim is a chat step.**
   - Point 5 still holds for every grant: making a channel claimable is the operator's act, at the operator surface, as is changing or removing an owner. No chat command makes anything claimable.
   - What moves to chat is only completing a grant the operator opened. This is the step ADR-0083 already put on chat for a named owner.
   - An account taken over can therefore, at most, take a channel the operator left open, while its token is live. With it, the account steers that one conversation for its own user's agents, which it could already address. It cannot reach an owned channel, another user's agents, or any administration.
   - The operator sees every claim in the record of rejected inbound, as ADR-0083 point 4 says, and can remove the owner.

7. **Ownership changes when the channel changes.** A new owner, or a removed one, applies when channel changes apply (ADR-0083, ADR-0120): at once on a reload, or at the next start. From then, the former owner's steering commands in that channel are refused as unknown. Bindings and defaults already set on the channel stay as they are, since they are the channel's settings and not the owner's. The operator changes them as before.

## What this ADR deliberately does NOT decide

- A person defining a channel from nothing, on a conversation the operator never opened. That would let an account bind its agents' output into any conversation it can post in. This ADR keeps opening a channel the operator's.
- A dedicated grant for agent lifecycle, which stays operator-only (ADR-0046).
- Retiring the operator flag in favour of per-resource ownership (ADR-0022 point 6).
- Showing an owner their own channels in the UI, which is operator-only today (ADR-0047).

## Consequences

- A person who is not an operator can steer their own channel. Until now only an operator could.
- An operator can hand a conversation to a person without knowing in advance which of their registered accounts will post the claim. Only one person ends up owning it, and it still needs an invitation and a registration first.
- The command gate changes from "is the operator" to "is the operator, or owns this channel" for the channel-scoped commands only. Lifecycle, gate answers and administration keep the operator check.
- A claim token now carries either a named owner or none. A refused claim is answered the same in both cases, so the answer reveals neither which channels are open nor who owns one.
