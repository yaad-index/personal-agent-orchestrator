# ADR 0108: The operator may override an account's budget status when its meter is unreadable

**Status:** Proposed (2026-12-18)

**Builds on:** 0035 (the budget figure, the unmetered account, and the unreadable one), 0014 (budget and the gate exemption), 0068 and 0107 (one-off dispatch and recipe selection), 0062 (operator-owned tasks and standing authorization), 0022 (operator subjects), 0007 point 4 (budget in the control plane). **Amends:** 0035 (an unreadable figure is still a fault, but the operator may override the block for a bounded window). **Supersedes:** nothing.

## Context

0035 made a metered account with no readable figure a fault: no new budget-gated dispatch, surfaced to the operator, with a rate-limit's remaining counting as a readable figure. That is fail-closed, and it is right as a default: pao must not run metered work when it cannot tell whether there is budget.

But the figure and the meter are two different things, and 0035 conflates them at the failure. Observed 2026-12-18: an account's usage endpoint returned HTTP 429 (and briefly 401) while reading usage, so pao could not read a figure, marked the account at fault, and held every one-off for it, including a queued PR review, even though nothing was wrong with the account's actual spend. The meter was unreadable; the budget was fine. Restarting the node re-polled immediately and got another 429, confirming a sustained server-side rate limit that pao cannot clear by waiting or retrying.

Today the only way past this is to make the account unmetered (0035), which permanently drops budget gating for every one-off on it, far more than the situation calls for. The operator needs a narrow, temporary, reversible way to say "the meter is broken, let this account's work run anyway" without giving up gating for good.

## Decision

1. **The operator may place a budget override on a configured, metered account, and it stands in only for a fault.** While the override holds, an account whose figure is *unreadable* (at fault, 0035) passes the budget-headroom check as if it had headroom, so its one-offs dispatch (0068, 0107) and its budget-gated work runs. A *readable* figure always gates as usual: an account whose figure is read and sits at or under its floor has no headroom and is still held, override or not. The override stands in for a broken meter, never for a genuinely exhausted budget, which is what the title and Context mean. It reads no figure and invents none (0035's no-estimate rule stands). An override is accepted only for an account the config defines as metered; a name the budget book reports at fault because it is unknown or empty takes none.

2. **The override is bounded in time.** It carries an expiry, set by the operator or a configured default, and ends at the expiry or when the operator clears it, whichever is first. It never persists indefinitely: an override that could outlive the outage silently is the unmetered footgun again. An expired override simply returns the account to its reader-driven status. The override and its expiry persist across a node restart (0051), so a restart neither drops it nor resets its clock.

3. **It is the operator's alone.** Only the operator surface (the local command line and API, 0022) sets or clears an override. No user, agent, or task may, and no task carries a right to run under one; this is the operator deciding the meter is untrustworthy, not a capability granted downstream. The gate exemption of 0014 is unchanged.

4. **The reader keeps running underneath, and a readable figure wins.** The budget poller keeps polling the account while an override holds, and its real status shows beside the override. Because the override stands in only for a fault (point 1), the moment the reader gets a figure again that figure gates: a recovered meter showing an exhausted budget correctly holds work even inside the override window. The override persists until its expiry or an operator clear, but it has effect only while the account is at fault; it is a backstop for a meter that never recovers, never a licence to run past a readable figure.

5. **The override touches only the budget gate.** Every other dispatch check still applies in full: the owner holds every tag, the recipe carries all the task's tags, it reaches the attached tools, it carries the attached secret's tags (0107), and the per-call gate (0004) is unchanged. An override is about budget, never about running a mismatched or unauthorized recipe.

6. **It is logged as the override it is.** Setting an override, each dispatch that ran under one, and the override's end are recorded for the operator, so a run that happened without a real budget read is never invisible after the fact.

## What this ADR deliberately does NOT decide

- **The per-task "enforce" variant.** The operator may also want to force a single task past the headroom check rather than the whole account; that is a narrower lever on the same need and is left for a later ADR. This one does the account-level override, which fits a broken meter (the failure is the account's meter, not any one task).
- **Changing the reader to treat a 429 as readable.** 0035 already counts a rate-limit's *remaining* as a readable figure; the unresolved case is a rate-limit with no figure at all. Whether the reader should hold the last figure longer, or back off differently, is budget-reader resilience, tuned by `budget.poll`/`recheck`/`max_stale` and left to its own work; the override is the operator's lever regardless of how the reader behaves.
- The exact command spelling, the default and maximum override window, and whether the override is one flag with a duration or a set/clear pair.
- Whether an override may be scoped to a subset of an account's work rather than all of it.

## Consequences

- A flaky usage endpoint no longer strands budget-gated work: the operator overrides the account for a window, its one-offs run, and gating resumes by itself when the window ends. The 2026-12-18 stranded review is the motivating case.
- The override is strictly safer than unmetering: it is one account, time-bounded, logged, auto-expiring, and leaves every non-budget check in place, where unmetered is permanent and total. Unmetered (0035) stays for an account that genuinely should never be budget-gated.
- 0035's fail-closed default is kept: an unreadable figure is still a fault that blocks by default, and work runs without a real budget read only when the operator has explicitly, visibly, and temporarily said so.
- The operator can tell "the meter is down" from "the budget is out" in the surface, because the real reader status stays visible beside any override.
