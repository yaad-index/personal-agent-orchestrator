# ADR 0110: A Claude subscription's budget is read from a pao-owned statusline on each agent, not a usage-endpoint poll

**Status:** Proposed (2026-12-19)

**Builds on:** 0035 (the budget figure is the provider's own limit and remaining, read by the account's method, the per-provider reader left open), 0014 (per-account budget), 0007 point 4 (usage and budget are read from the backend's own source, not the agent reporting on itself). **Relates to:** 0036 point 3 and 0108 (budget-gated dispatch). **Amends:** 0035 (fills in the subscription reader method it deferred, and narrows what makes a subscription read as a fault); 0108 (its "the reader keeps polling underneath" no longer describes a subscription).

## Context

pao's current Claude-subscription reader calls the subscription usage endpoint (`/api/oauth/usage`) on a timer. That endpoint rate-limits (HTTP 429) on an account shared by many sessions. The 429 is a property of the endpoint under a shared account, not of how often we call it: observed on 2026-12-18 and 2026-12-19, a call every 10 minutes 429'd persistently, across a weekly reset. Under 0035 point 3 an unreadable figure becomes a fault that blocks all budget-gated dispatch, stalling real work. So polling less would not fix it; the endpoint itself is the wrong source.

The Claude Code harness already holds the authoritative figure without any extra call. It receives each account's live rate-limit status on the model-API responses the agent is already making, and exposes it locally to a configured **statusline** command: the harness passes a `rate_limits` object on the script's stdin (`five_hour.used_percentage` + `resets_at`, `seven_day.used_percentage` + `resets_at`), and that script, per the Claude Code docs, runs locally and consumes no API tokens. It is the only documented local channel for this figure (there is no per-API-call hook, and the OpenTelemetry metrics do not include rate-limit status). The figure originates in the harness from real responses, not from the agent's model output.

## Decision

1. **pao makes no call to a usage endpoint for a subscription's budget.** The 429-prone endpoint is not called at all, not merely called less often. This is the actual fix.

2. **pao installs a pao-owned statusline command into the Claude Code settings scope it provisions for each agent.** On each statusline update the harness passes the `rate_limits` object on the script's stdin; the script emits the figure to pao (the two windows' `used_percentage` and `resets_at`). Remaining headroom is `100 - used_percentage` (there is no separate remaining field). pao reads the latest emitted figure.

3. **The figure is from the backend via the harness, carried by a script pao owns, never from the agent's model.** The harness computes `rate_limits` from real model-API responses; pao writes and installs the statusline script and owns the agent's settings and home. So 0007 point 4 holds (the backend's own source, not the agent reporting on itself) and the agent cannot forge its headroom through its model output.

4. **The read costs no API tokens and makes no usage-endpoint call, so it cannot 429.** The emit is a local statusline invocation the harness already performs; pao only reads what it produced.

5. **A missing or stale figure never deadlocks dispatch, within limits that still honour a readable budget.**
   - `rate_limits` is present only for a subscription account and only after the agent's first API response. A fresh or never-run agent has no figure yet. That is genuine absence (point 6), a fault, and no dispatch proceeds, consistent with 0035 point 3.
   - If a usable last figure exists but is older than `max_stale` (an idle agent whose windows have not moved): if it showed the budget exhausted, no dispatch proceeds (0108 point 1, a readable exhausted always gates); otherwise pao lets ONE dispatch per `max_stale` window proceed on the last figure. That dispatch gives the agent work, the agent makes model calls, the harness refreshes `rate_limits`, and the statusline re-emits a current figure. So here the bootstrap both keeps work flowing and produces a fresh figure, bounded to one per window so a persistent staleness cannot become a stream of un-gated dispatches.

6. **A subscription faults (0035 point 3) only on genuine absence of a figure**, when none has ever been emitted (a never-run agent, or an account that is not subscription auth). A transient gap when a usable non-exhausted figure already exists is handled by point 5, not a fault.

7. **pao must not overwrite an operator's own statusline.** Only one statusline is active per settings scope; pao installs its statusline only into the scope it manages for its agents, leaving a human operator's personal Claude Code statusline untouched.

8. **This is the subscription method only.** Other account types (a pay-per-use API key, another provider) keep their own reader method, added when that provider is actually in use, not built as a general abstraction up front.

## Considered and rejected

- **pao's own on-demand call to the usage endpoint** (an earlier draft of this ADR): still calls the rate-limited endpoint. Since the endpoint, not the call frequency, is what 429s, this only narrows the problem rather than removing it. The statusline gives the same authoritative figure without ever calling the endpoint.
- **Reading the figure off the agents' model calls at pao's egress proxy:** the egress proxy terminates TLS only for the hosts it injects a secret into; the model API host is a plain byte tunnel, so reading there would require pao to TLS-intercept every model call, a large invasive capability. The statusline gives the harness-computed figure without it.
- **Summing the agent's transcript token counts (ccusage-style):** an estimate against hard-coded plan limits, computed from the agent's own token accounting, so it is both approximate and forgeable through the agent. The statusline carries the backend's authoritative figure instead.
- **A per-API-call hook that exposes the response headers:** Claude Code exposes no such hook; the statusline is the documented channel.

## What this ADR deliberately does NOT decide

- The transport of the emit (a file pao reads, or a POST to a pao channel): the implementation's choice, so long as it makes no usage-endpoint call and the script is pao-owned.
- The statusline `refreshInterval` and the exact `max_stale` threshold pao treats as stale.
- Other providers' reader methods (API-key credit balance, rate-limit remaining): added per provider when it is used (0035 frames the reader as one-per-method).
- How the budget gate or task priority acts on the figure: that is the task-priority work (#481); this ADR only changes how the figure is read.
- Behaviour if a future Claude Code drops `rate_limits` from the statusline: see the risk in Consequences.

## Consequences

- The 429 fault flakiness goes away at its source: the usage endpoint is not called at all, so there is nothing to rate-limit.
- Reading the budget costs no API tokens and adds no network call: it rides the figure the harness already computes and emits locally.
- The figure cannot be forged by an agent, because it comes from the harness off real responses and through a pao-owned script, not from the agent's model (0007 point 4 upheld rather than amended).
- A readable "exhausted" still hard-gates through a stale window (point 5), so the fix never loosens 0108 point 1.
- An idle agent's figure can be stale; the one bootstrap dispatch per `max_stale` both keeps work flowing and triggers a real response that re-emits a fresh figure, which the on-demand-endpoint design could not do.
- This depends on Claude Code continuing to expose `rate_limits` on the statusline, a harness contract outside pao's control. If a future version drops it, the subscription reader must fall back to another method; 0108's operator override covers the interim fault.
- 0108's operator override still stands for a genuine fault (point 6), but the common spurious-fault case it was there to paper over is removed, so the override becomes the rare exception it was meant to be; 0108's "the reader keeps polling underneath" is superseded for a subscription.
