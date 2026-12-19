# ADR 0110: A Claude subscription's budget is read on demand by pao, not a timed usage-endpoint poll

**Status:** Proposed (2026-12-19)

**Builds on:** 0035 (the budget figure is the provider's own limit and remaining, read by the account's method, the per-provider reader left open), 0014 (per-account budget), 0007 point 4 (usage and budget are read from the backend's own source, not the agent reporting on itself). **Relates to:** 0036 point 3 and 0108 (budget-gated dispatch). **Amends:** 0035 (fills in the subscription reader method it deferred, and narrows what makes a subscription read as a fault); 0108 (its "the reader keeps polling underneath" no longer describes a subscription).

## Context

pao's current Claude-subscription reader polls the subscription usage endpoint on a timer. That endpoint rate-limits (HTTP 429), heavily on an account shared by many sessions, and under 0035 point 3 an unreadable figure becomes a fault that blocks all budget-gated dispatch to the account. Observed on 2026-12-18 and 2026-12-19: the endpoint 429'd persistently, across a weekly reset, stalling real work, with the poll itself adding to the load that trips the limit. So the flakiness is the reader method, not the account.

We are subscription users, not pay-per-use API-key users. The goal is to stop the constant timed poll that trips the limit, while still reading the figure from the backend's own source and never from the agent (0007 point 4).

## Decision

1. **pao makes no timed poll of a usage endpoint for a subscription's budget.** The timed poll, which is what trips the 429, is removed. A figure is read only when a dispatch actually needs one and the last figure is too old, never on a clock.

2. **The figure is read by pao from the backend, never from the agent.** pao makes its own call to the usage endpoint, on demand (point 3). It is never taken from a file, hook, or report the agent writes, so 0007 point 4 stands (the backend's own source, not the agent reporting on itself) and an agent cannot forge its own headroom.

3. **A read happens only when a dispatch needs the figure and the last one is older than `max_stale` (or none exists).** pao makes ONE on-demand read. This is triggered by a waiting dispatch, never a timer, so in steady state there is no repeated call to trip the limit.

4. **A stale last figure never deadlocks dispatch, within limits that still honour a readable budget.** The on-demand read of point 3 is the only thing that produces a figure. When it fails (for example a 429) and a usable last figure exists:
   - **If the last figure showed the budget exhausted, no dispatch proceeds.** A readable "exhausted" always gates (0108 point 1); a 429 must never let work onto a spent account.
   - **Otherwise pao lets ONE dispatch per `max_stale` window proceed on the last figure**, so work keeps flowing at a bounded rate while the on-demand read keeps retrying. This does NOT itself refresh the figure, nothing reads the agent's response; it only keeps an account that last read as having headroom from freezing under a persistent read failure. A fresh figure arrives only when a later on-demand read succeeds. The bound means a persistent 429 yields at most one dispatch per window on the last figure, not a stream of un-gated dispatches.

5. **A subscription faults (0035 point 3) on genuine absence of a figure.** When there has never been a usable figure, a never-read account whose on-demand read fails (for example 429s), that is a fault and no dispatch proceeds; there is no last figure to bootstrap on, so point 4 does not apply. A 429 on an account that already has a usable non-exhausted figure is not a fault, it is handled by the bounded bootstrap of point 4. A 429 is never a fault by itself, because there is no longer a timed poll to turn one into a fault.

6. **This is the subscription method only.** Other account types (a pay-per-use API key, another provider) keep their own reader method, added when that provider is actually in use, not built as a general abstraction up front.

## Considered and rejected: reading the figure off the active agents' traffic

#480 framed the fix as reading the budget from whatever agent on the account is active, instead of a separate poll. The faithful form of that is for pao to read the backend's limit signal off the agents' own model-call responses at pao's egress boundary. That was rejected here because pao cannot see those responses without a new, invasive capability: the egress proxy terminates TLS only for the hosts it injects a secret into, and the model API host is a plain byte tunnel, so pao sees only encrypted bytes on a model call. Reading the figure there would require pao to TLS-intercept every subscription model call, sitting inside every streamed response, with the agent trusting pao's CA. That is a large architectural commitment for a marginal saving over point 3. The on-demand read achieves the actual goal (no constant poll, so no 429 in steady state) without it. If we later decide pao should intercept model-call TLS for other reasons, reading the figure there becomes free and this ADR can be revisited; until then, the on-demand read stands.

## What this ADR deliberately does NOT decide

- Other providers' reader methods (API-key credit balance, rate-limit remaining): added per provider when it is used (0035 frames the reader as one-per-method, added as providers are).
- The exact endpoint and fields pao's on-demand read uses to get the live 5 hour and weekly windows: the implementation's choice, so long as it is pao reading the backend, never the agent, and no timed poll is reintroduced.
- Cold-start policy beyond points 4 and 5 (on first need, one on-demand read; if it fails and no figure has ever been read, the account faults, there is nothing to bootstrap on).
- How the budget gate or task priority acts on the figure: that is the task-priority work (#481); this ADR only changes how the figure is read.

## Consequences

- The 429 fault flakiness goes away at its source: with no timed poll there is no repeated call to trip the limit, and a 429 on an on-demand read no longer becomes a fault for an account that already has a usable non-exhausted figure, because point 4 keeps work flowing on that last figure (bounded to one dispatch per `max_stale`) until a read succeeds. A never-read account whose read 429s still faults (point 5), there is nothing to run on.
- Reading the budget never rate-limits in steady state: the only call is the on-demand read when a dispatch needs a figure that has gone stale, and the read is not retried faster than one per `max_stale` window while it keeps failing.
- The figure cannot be forged by an agent, because pao reads it from the backend itself, not from anything the agent writes (0007 point 4 upheld rather than amended).
- A readable "exhausted" still hard-gates through a fault (point 4), so the fix never loosens 0108 point 1.
- On an account shared with sessions outside pao, those sessions may spend while pao's agents are idle, so a long-idle figure can be stale; the next dispatch refreshes it (point 3) rather than trusting an old number indefinitely.
- 0108's operator override still stands for a genuine fault (point 5), but the common spurious-fault case it was there to paper over is removed, so the override becomes the rare exception it was meant to be; 0108's "the reader keeps polling underneath" is superseded for a subscription.
