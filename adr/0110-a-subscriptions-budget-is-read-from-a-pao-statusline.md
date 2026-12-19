# ADR 0110: A Claude subscription's budget is read from a pao-owned statusline on each agent, not a usage-endpoint poll

**Status:** Proposed (2026-12-19)

**Builds on:** 0035 (the budget figure is the provider's own limit and remaining, read by the account's method, the per-provider reader left open), 0014 (per-account budget), 0007 point 4 (usage and budget are read from the backend's own source, not the agent reporting on itself), 0109 W2 (an accepted residual is stated, not hidden). **Relates to:** 0036 point 3 and 0108 (budget-gated dispatch). **Amends:** 0035 (fills in the subscription reader method it deferred, and narrows what makes a subscription read as a fault); 0108 (its "the reader keeps polling underneath" no longer describes a subscription).

## Context

pao's current Claude-subscription reader calls the subscription usage endpoint (`/api/oauth/usage`) on a timer. That endpoint rate-limits (HTTP 429) on an account shared by many sessions. The 429 is a property of the endpoint under a shared account, not of how often we call it: observed on 2026-12-18 and 2026-12-19, a call every 10 minutes 429'd persistently, across a weekly reset. Under 0035 point 3 an unreadable figure becomes a fault that blocks all budget-gated dispatch, stalling real work. So polling less would not fix it; the endpoint itself is the wrong source.

The Claude Code harness already holds the authoritative figure without any extra call. It receives each account's live rate-limit status on the model-API responses the agent is already making, and exposes it locally to a configured **statusline** command: the harness passes a `rate_limits` object on the script's stdin (`five_hour.used_percentage` + `resets_at`, `seven_day.used_percentage` + `resets_at`), and that script, per the Claude Code docs, runs locally and consumes no API tokens. It is the only documented local channel for this figure (there is no per-API-call hook, and the OpenTelemetry metrics do not include rate-limit status). The figure originates in the harness from real responses, not from the agent's model output.

## Decision

1. **pao makes no call to a usage endpoint for a subscription's budget.** The 429-prone endpoint is not called at all, not merely called less often. This is the actual fix.

2. **pao installs a pao-owned statusline command on each agent through the adapter's settings override** (the adapter's `--settings` flag), which outranks the agent workdir's own settings and leaves a human operator's personal Claude Code settings untouched. On each statusline update the harness passes the `rate_limits` object on the script's stdin; the script emits the figure (both windows' `used_percentage` and `resets_at`). Remaining headroom is `100 - used_percentage` (there is no separate remaining field).

3. **The figure's source is the backend via the harness, never the agent's model.** The harness computes `rate_limits` from real model-API responses; pao writes and installs the statusline script. So the no-self-reporting principle of 0007 point 4 holds: the figure is not the agent's model asserting its own headroom. **Accepted residual (stated, per 0109 W2):** the statusline script runs with the agent's uid inside the agent's sandbox, so a compromised agent could overwrite the sink the script emits to and feed pao a false figure. The impact is bounded, the provider still enforces the real limit server-side regardless of what pao reads, so a forged figure can at most let pao attempt work the provider then refuses; it cannot create real budget. pao does not treat the figure as tamper-proof.

4. **The read costs no API tokens and makes no usage-endpoint call, so it cannot 429.** The emit is a local statusline invocation the harness already performs; pao only reads what it produced.

5. **The figure is keyed by account, not by agent.** Agents on one subscription account share its budget, so pao keeps one figure per account and uses the freshest emit from any agent on that account. **pao persists the last figure across its own restarts**, so a daemon restart does not reset a known account to unknown.

6. **The gate acts on the account's figure, and a stale or unknown figure never deadlocks dispatch:**
   - **Known, within its `resets_at` window, showing headroom:** dispatch normally.
   - **Known and showing a window exhausted while its `resets_at` is still in the future:** no dispatch for budget-gated priorities (0108 point 1, a readable exhausted always gates). Once `resets_at` passes, the harness drops that window and pao treats it as unknown.
   - **Unknown** (never emitted, stale beyond `max_stale`, an exhausted window whose `resets_at` has passed, or a restart with no persisted figure): pao lets ONE dispatch per `max_stale` window proceed. That dispatch's calls cause the harness to emit a current figure, which pao then acts on. This is bounded to one per window, so a persistent unknown cannot become a stream of un-gated dispatches, and it is self-correcting: if the account is really spent, the probe's figure comes back exhausted and then hard-gates. This replaces the earlier "absence is a fault" rule, which deadlocked a one-off-only or just-restarted account that had no second source for a first figure.

7. **A subscription faults (0035 point 3) only when the statusline figure cannot be obtained in principle**, when the account is not subscription auth or the harness does not emit `rate_limits` at all, not on a transient unknown. The operator override (0108) covers that genuine fault; a transient unknown is handled by point 6, not a fault.

8. **This is the subscription method only.** Other account types (a pay-per-use API key, another provider) keep their own reader method, added when that provider is actually in use, not built as a general abstraction up front.

## Considered and rejected

- **pao's own on-demand call to the usage endpoint** (an earlier draft of this ADR): still calls the rate-limited endpoint. Since the endpoint, not the call frequency, is what 429s, this only narrows the problem rather than removing it. The statusline gives the same authoritative figure without ever calling the endpoint.
- **Reading the figure off the agents' model calls at pao's egress proxy:** the egress proxy terminates TLS only for the hosts it injects a secret into; the model API host is a plain byte tunnel, so reading there would require pao to TLS-intercept every model call, a large invasive capability. The statusline gives the harness-computed figure without it.
- **Summing the agent's transcript token counts (ccusage-style):** an estimate against hard-coded plan limits, computed from the agent's own token accounting, so it is both approximate and more forgeable than the harness figure. The statusline carries the backend's authoritative figure instead.
- **A per-API-call hook that exposes the response headers:** Claude Code exposes no such hook; the statusline is the documented channel.

## What this ADR deliberately does NOT decide

- The transport of the emit (a file pao reads, or a POST to a pao channel): the implementation's choice, so long as it makes no usage-endpoint call and the script is pao-owned.
- The statusline `refreshInterval` and the exact `max_stale` threshold pao treats as stale.
- Other providers' reader methods (API-key credit balance, rate-limit remaining): added per provider when it is used (0035 frames the reader as one-per-method).
- How the budget gate or task priority acts on the figure beyond the gating in point 6: the rest is the task-priority work (#481).
- Behaviour if a future Claude Code drops `rate_limits` from the statusline: see the risk in Consequences.

## Consequences

- The 429 fault flakiness goes away at its source: the usage endpoint is not called at all, so there is nothing to rate-limit.
- Reading the budget costs no API tokens and adds no network call: it rides the figure the harness already computes and emits locally.
- The figure's source is the harness off real responses, not the agent's model (0007 point 4's principle upheld), with a stated, bounded residual that the agent's sandbox could tamper with the emitted copy (point 3), which the provider's own server-side limit backstops.
- A one-off-only account and a just-restarted pao both get a first figure through the bounded bootstrap of point 6 rather than deadlocking, the defect the on-demand-endpoint and absence-is-fault drafts left open.
- A readable "exhausted" still hard-gates within its window (point 6), so the fix never loosens 0108 point 1.
- An idle account's figure can be stale; the one bootstrap dispatch per `max_stale` both keeps work flowing and triggers a real response that re-emits a fresh figure.
- This depends on Claude Code continuing to expose `rate_limits` on the statusline, a harness contract outside pao's control. If a future version drops it, the subscription reader must fall back to another method; 0108's operator override covers the interim fault.
- 0108's operator override still stands for a genuine fault (point 7), but the common spurious-fault case it was there to paper over is removed, so the override becomes the rare exception it was meant to be; 0108's "the reader keeps polling underneath" is superseded for a subscription.
