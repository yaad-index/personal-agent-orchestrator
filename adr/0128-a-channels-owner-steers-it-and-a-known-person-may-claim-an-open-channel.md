# ADR 0128: A channel's owner steers it, and a known person may claim an open channel

**Status:** Proposed

**Builds on:** 0046 (channel ownership: point 3's per-channel owner, point 4's gate answer, point 5's administration off chat, point 7's filtered help), 0058 (a channel is one conversation of one owner; points 2, 5 and 9), 0083 (a channel is claimed by its owner in its conversation), 0019 (registration binds a sender to a person; point 5), 0012 (the access matrix and its default deny), 0022 (the operator flag), 0120 (a reload applies a channel change). **Amends:** 0046 point 5, in the one place point 6 below says; 0058 point 9, ending its interim operator-flag requirement and keeping its rule that a channel binds only its owner's user's agents; 0083 point 1, adding a token that names no owner. None of them is superseded: each stands as it is apart from the amendment named. **Relates to:** #530.

## Context

ADR-0046 point 3 lets a non-operator own a channel and steer it, and leaves open how ownership is granted and recorded. Until that is decided, only the operator steers, by role. Every channel-scoped command is still gated on the operator flag alone, so a person who owns a channel but is not an operator can address their agents there and do nothing else.

ADR-0058 has since given every channel exactly one owner, recorded on the channel itself. ADR-0083 has made defining a channel from the UI a two-step act: the operator issues a token naming the owner, and the owner posts it in the conversation. Only then is the channel written to the managed file.

This ADR settles what 0046 left open on that ground, on one model: a channel's owner is the known person who defines or claims it. It also settles how that model fits 0046 point 5, which keeps granting ownership off chat so that a taken-over chat account cannot make itself an owner, when a claim is posted on chat.

## Decision

1. **A channel's owner is its owner under ADR-0046, and a channel always has exactly one.** The owner ADR-0058 point 2 records on each channel is the per-channel ownership ADR-0046 point 3 grants. It is not a second grant kept on the access matrix. Ownership is held, read and changed as the channel's `owner` is. A stored channel is never ownerless: an open channel (point 3) is not a channel until its claim completes. This ends ADR-0058 point 9's interim rule that an owner whose inbound is acted on must be operator-flagged.

2. **An owner steers their own channel, and nothing more.**
   - In a channel, only its owner's inbound is acted on, as ADR-0058 point 5 says. Anyone else's, a former owner's included, is rejected and recorded, never answered. This ADR changes nothing there, except one case: a post carrying a claim token is taken as a claim (point 6) before the owner check, as ADR-0083 takes a claim, and is answered only as a claim is.
   - The owner may run ADR-0046 point 3's channel-scoped commands on that channel: binding an agent's output to it, setting its default agent or a conversation's default within it, and the view controls on it.
   - A channel-scoped command that names a channel its sender does not own is refused as unknown (ADR-0012 point 4). So is any other command the sender may not run. This applies to an owner acting from their own channel too.
   - `/pao help` lists the steering commands to a non-operator only while they own a channel (ADR-0046 point 7).
   - Agent lifecycle, the gate answer (ADR-0046 point 4) and administration (point 5) stay the operator's. Owning a channel grants none of them. The operator still steers every channel by role (ADR-0022).

3. **Every binding and default on a channel names an agent of the channel owner's user.** This is ADR-0058 point 9's rule, applied to whoever sets it.
   - It holds for the owner, for the operator steering by role, and for a binding written in configuration or set from the UI or the API alike. The operator's role lets them steer a channel they do not own, never bind another user's agent to it.
   - A binding or default that would break the rule is refused when it is made, wherever it is made.
   - A channel whose owner changes (point 6) has every binding and default on it cleared before the new owner's ownership takes effect. Each one named an agent of the former owner's user. None of them routes another message once the change applies.

4. **A channel gets its owner in one of two ways.**
   - **Defined with an owner**, as today. The operator writes the channel in the configuration, or defines it in the UI naming the owner, who then claims it with the token issued for them (ADR-0083).
   - **Opened for a claim.** The operator asks, at the operator surface, for a claim token for a channel whose owner is left open: its name, provider and conversation. Like every ADR-0083 token, it lives only in pao's memory, as a digest, for ten minutes. Nothing is written for it, and until it is claimed there is no channel. The first known person (point 5) who posts it in that conversation, on that provider, completes it. The channel is then written to the managed file with that person as its owner, exactly as a claim with a named owner writes it. Every other property of ADR-0083's token is kept: single use, never recorded, one fixed answer to a refused claim, and every claim recorded.

5. **Only a known person may claim.** A known person is a person subject the node already has whose sender is bound to them on the claim's provider. Being known needs an invitation the operator issued (ADR-0019 point 5) and a registration made with it. A sender bound to no one, or to an agent, is refused with the fixed answer. Neither knowing a token nor being in the conversation is enough.

6. **A claim never takes an owned channel, and an owner changes only at the operator surface.**
   - A token for an open channel is gone once one claim completes. A second claim, from anyone, is refused. An open token is issued only for a conversation that is no channel.
   - An owned channel changes owner only by the operator naming the new owner at the operator surface. That issues a named token for the existing channel, which only the named new owner can complete, by posting it in that channel's conversation as ADR-0083 point 5 requires. Until that claim completes, the channel stays as it was. When it completes, point 3's clearing applies.
   - The operator may also remove a channel. Nothing makes a channel ownerless, and nothing reopens one but the operator issuing a new open token for its conversation.

7. **This amends ADR-0046 point 5 in one place: completing an open claim is a chat step.**
   - Point 5 still holds for every grant: making a conversation claimable is the operator's act, at the operator surface, as is changing an owner or removing a channel. No chat command makes anything claimable.
   - What moves to chat is only completing a grant the operator opened. ADR-0083 already put the same step on chat for a named owner.
   - An account taken over can therefore, at most, complete a token the operator issued for a conversation that is no channel, while the token is live. With it, the account steers that one conversation for its own user's agents, which it could already address. It cannot take an owned channel, bind another user's agents, or reach any administration.
   - The operator sees every claim in the record of rejected inbound, as ADR-0083 point 4 says, and can remove the channel.

8. **Ownership changes when the channel changes.** A new owner, or a removed channel, applies when channel changes apply (ADR-0083, ADR-0120): at once on a reload, or at the next start. From then, a former owner's inbound in that channel is rejected as any non-owner's is (point 2).

## Acceptance cases

A build of this ADR is accepted when its tests show each of these:

- **A binding is made:**
  - the binder owns the channel and the agent is the binder's user's: it is made;
  - the agent is another user's: refused, whoever binds, the operator included;
  - the binder does not own the channel and is not the operator: refused as unknown;
  - the same rules for a default agent, and for a binding in configuration, from the UI and from the API.
- **A channel is claimed:**
  - an open token posted by a known person in its conversation: the channel is written with them as owner;
  - by an unknown or unbound sender, in another conversation or on another provider, or a second time: the fixed answer, nothing written;
  - an open token for a conversation that is already a channel is never issued.
- **An owner is named for an existing channel:** a named token is issued for it. Only the named new owner completes it; anyone else posting it, the current owner included, gets the fixed answer and the channel is unchanged.
- **An owner changes:** after the operator names a new owner and they claim, every binding and default from the former owner's time is gone, routes nothing, and the former owner's inbound there is rejected and recorded, not answered.
- **A non-owner posts in a channel:** rejected and recorded, not answered, for a command as for a message.

## What this ADR deliberately does NOT decide

- A person defining a channel on a conversation the operator never opened. That would let an account bind its agents' output into any conversation it can post in. This ADR keeps opening a conversation the operator's.
- A dedicated grant for agent lifecycle, which stays operator-only (ADR-0046).
- Retiring the operator flag in favour of per-resource ownership (ADR-0022 point 6).
- Showing an owner their own channels in the UI, which is operator-only today (ADR-0047).

## Consequences

- A person who is not an operator can steer their own channel. Until now only an operator could.
- An operator can hand a conversation to a person without knowing in advance which of their registered accounts will post the claim. Only one person ends up owning it, and it still needs an invitation and a registration first.
- The command gate changes from "is the operator" to "is the operator, or owns the channel the command names" for the channel-scoped commands only. Lifecycle, gate answers and administration keep the operator check.
- Binding checks gain one rule everywhere a binding or default is made: the agent is the channel owner's user's. A configuration whose binding breaks it no longer loads.
- A claim token now carries either a named owner or none. A refused claim is answered the same in both cases, so the answer reveals neither which conversations are open nor who owns a channel.
