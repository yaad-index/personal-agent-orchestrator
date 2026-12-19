# ADR 0110: A Claude subscription's budget is read from its active agents, not a polled usage endpoint

**Status:** Proposed (2026-12-19)

**Builds on:** 0035 (the budget figure is the provider's own limit and remaining, read by the account's method, and the per-provider reader was left open), 0014 (per-account budget), 0007 point 4 (usage and budget are read from the backend's own source, not the agent). **Relates to:** 0108 (operator override while a figure is at fault), 0036 point 3 and 0108 (budget-gated dispatch). **Amends:** 0035 (fills in the subscription reader method it deferred, and narrows what makes a subscription read as a fault).

## Context

pao's current Claude-subscription reader polls the subscription usage endpoint on a timer. That endpoint rate-limits (HTTP 429), heavily on an account shared by many sessions, and under 0035 point 3 an unreadable figure becomes a fault that blocks all budget-gated dispatch to the account. Observed on 2026-12-18 and 2026-12-19: the endpoint 429'd persistently, across a weekly reset, stalling real work, with the poll itself adding to the load that trips the limit. So the flakiness is the reader method, not the account.

We are subscription users, not pay-per-use API-key users. Every pao agent on the account is a Claude Code process that already receives the account's real limit status (the 5 hour and weekly windows, with their reset times) on its own model calls. The authoritative figure is therefore available as a side effect of work the agents are already doing, with no dedicated poll. This is 0035's "read by the account's method" with the subscription method finally chosen.

## Decision

1. **A Claude subscription's budget figure is read from its active agents' own sessions**, the limit status Claude Code already receives on its calls (the 5 hour and weekly windows and their resets), not by a dedicated poll of a usage endpoint. This is the subscription's per-provider reader method that 0035 left open.

2. **pao makes no timed usage-endpoint call for a subscription's budget.** The reads ride the agents' own work; there is no separate polling loop to rate-limit.

3. **When no agent is active, the last reported figure holds**, keyed to the last activity and bounded by the existing `max_stale`. Nothing is spending while idle, so the figure cannot drift during idleness, and a subscription with a last figure within `max_stale` is readable, not at fault.

4. **A subscription reads as a fault (0035 point 3) only when there is genuinely no figure to use**: none has ever been reported, or the last is older than `max_stale`. A 429 on a usage endpoint is no longer a fault source for a subscription, because the subscription no longer reads that endpoint. This narrows 0035 point 3 for subscriptions: the unreadable-because-the-poll-429'd case is designed out rather than papered over.

5. **The account figure is any active agent's reading.** Agents on one account share its limit, so each agent's limit status is the account's; when several are active pao takes the freshest.

6. **This is the subscription method only.** Other account types (a pay-per-use API key, another provider) keep their own reader method, added when that provider is actually in use, not built as a general abstraction up front.

## What this ADR deliberately does NOT decide

- Other providers' reader methods (API-key credit balance, rate-limit remaining): added per provider when it is used (0035 already frames the reader as one-per-method, added as providers are).
- The exact mechanism by which a Claude Code session surfaces its limit status to pao (a file it writes, a hook, parsed output): the implementation's choice, so long as no timed usage-endpoint poll is reintroduced.
- Cold-start policy beyond "no figure within `max_stale` is a fault."
- How the budget gate or task priority acts on the figure: that is the task-priority work (#481); this ADR only changes how the figure is read, not how the gate decides on it.

## Consequences

- The 429 fault flakiness goes away at its source: with no polled endpoint there is no rate limit to trip, so a subscription stops faulting spuriously and dispatch stops being blocked by an unreadable poll.
- Budget reads cost nothing extra: they ride work the agents were doing anyway, so reading the budget never itself spends or rate-limits.
- An idle subscription rests on the last-known figure within `max_stale`, which is honest because nothing is spending while idle.
- It matches how usage tools generally work (local and session data) adapted to the shared-subscription case.
- 0108's operator override still stands for a genuine fault (no figure within `max_stale`), but the common spurious-fault case it was there to paper over is removed, so the override becomes the rare exception it was meant to be.
