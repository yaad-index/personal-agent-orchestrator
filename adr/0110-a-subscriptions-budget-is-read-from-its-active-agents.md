# ADR 0110: A Claude subscription's budget is read on demand at pao's boundary, not a timed usage-endpoint poll

**Status:** Proposed (2026-12-19)

**Builds on:** 0035 (the budget figure is the provider's own limit and remaining, read by the account's method, the per-provider reader left open), 0014 (per-account budget), 0007 point 4 (usage and budget are read from the backend's own source, not the agent reporting on itself), 0049 and 0109 point W3 (every agent's https, model calls included, routes through pao's own egress proxy). **Relates to:** 0036 point 3 and 0108 (budget-gated dispatch). **Amends:** 0035 (fills in the subscription reader method it deferred, and narrows what makes a subscription read as a fault); 0108 (its "the reader keeps polling underneath" no longer describes a subscription).

## Context

pao's current Claude-subscription reader polls the subscription usage endpoint on a timer. That endpoint rate-limits (HTTP 429), heavily on an account shared by many sessions, and under 0035 point 3 an unreadable figure becomes a fault that blocks all budget-gated dispatch to the account. Observed on 2026-12-18 and 2026-12-19: the endpoint 429'd persistently, across a weekly reset, stalling real work, with the poll itself adding to the load that trips the limit. So the flakiness is the reader method, not the account.

We are subscription users, not pay-per-use API-key users. Every pao agent on the account is a Claude Code process whose model calls already route through pao's own egress proxy (0049, 0109 W3), and the backend returns its limit signal on those responses. So the backend's own figure is available to pao as a side effect of work the agents are already doing, read by pao at its own boundary, with no dedicated timed poll and nothing the agent itself reports.

## Decision

1. **pao makes no timed poll of a usage endpoint for a subscription's budget.** The timed poll, which is what trips the 429, is removed.

2. **The figure is read by pao from the backend's own signal, never from the agent.** pao takes it from the backend's limit/usage response observed at pao's own egress proxy on the agents' calls (0049, 0109 W3), or from pao's own on-demand call to the usage endpoint (point 4), never from a file or hook the agent writes. This keeps 0007 point 4 intact (the backend's own source, not the agent reporting on itself) and means an agent cannot forge its own headroom, because the figure never passes through anything the agent controls.

3. **While agents are active, reading rides their work.** Their responses refresh the figure at pao's boundary at no extra cost and no extra endpoint call.

4. **A stale or absent figure never deadlocks dispatch.** When a dispatch needs the figure and the last one is older than `max_stale` (or none exists), pao makes ONE on-demand read; if that read fails (for example a 429), ONE dispatch proceeds on the last figure so a real response refreshes the figure at the boundary. This read is on demand, triggered by a waiting dispatch, never a timer. It is the explicit answer to: a fault holds the one-offs, and holding them means no new figure would ever arrive.

5. **A subscription faults (0035 point 3) only on genuine absence**, when there is no usable figure and neither the on-demand read nor the one bootstrap dispatch of point 4 can produce one. A 429 by itself is no longer a fault, because there is no longer a timed poll to turn a 429 into one.

6. **This is the subscription method only.** Other account types (a pay-per-use API key, another provider) keep their own reader method, added when that provider is actually in use, not built as a general abstraction up front.

## What this ADR deliberately does NOT decide

- Other providers' reader methods (API-key credit balance, rate-limit remaining): added per provider when it is used (0035 frames the reader as one-per-method, added as providers are).
- The exact backend signal pao reads at its boundary (which response headers or fields carry the live 5 hour and weekly windows) and whether the on-demand refresh of point 4 reads those or the usage endpoint: the implementation's choice, so long as it is read by pao from the backend, never from the agent, and no timed poll is reintroduced.
- Cold-start policy beyond point 4 (on first need, one on-demand read; if it fails, one bootstrap dispatch).
- How the budget gate or task priority acts on the figure: that is the task-priority work (#481); this ADR only changes how the figure is read.

## Consequences

- The 429 fault flakiness goes away at its source: with no timed poll there is no repeated call to trip the limit, and a 429 on an on-demand read no longer becomes a fault because point 4 lets one dispatch bootstrap a fresh figure.
- Reading the budget never itself spends or rate-limits in steady state: it rides work the agents were doing anyway; the only extra call is the occasional on-demand read when the figure has gone stale with a dispatch waiting.
- The figure cannot be forged by an agent, because pao reads it from the backend at its own boundary, not from anything the agent writes (0007 point 4 upheld rather than amended).
- On an account shared with sessions outside pao, those sessions may still spend while pao's own agents are idle, so a long-idle figure can be stale; point 4 refreshes it on the next dispatch rather than trusting an old number indefinitely.
- 0108's operator override still stands for a genuine fault (point 5), but the common spurious-fault case it was there to paper over is removed, so the override becomes the rare exception it was meant to be; 0108's "the reader keeps polling underneath" is superseded for a subscription.
