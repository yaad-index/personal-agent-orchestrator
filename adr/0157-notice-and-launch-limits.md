# ADR 0157: Limit chat notices and reserve account slots

**Status:** Proposed amendment to ADR-0014, points 1, 2 and 4 (#526)

## Context

A busy node can flood chat. An agent can serve interactive work alongside
a low-priority task, so stopping the agent can interrupt both.

## Decision

1. File proactive notices before limiting their chat copies. Quiet hours
   suppress delivery. With a per-person minute cap, send only the first
   copy of identical text and notice metadata in each clock minute.
   Defer combining distinct notices into summaries. The folder retains
   each occurrence, so suppressed copies need no replay.
2. No notice kind or level is exempt, including task failures. Retire
   the mesh failover and stall pane exemptions. Permission asks go
   directly to chat so a blocked agent can get an answer. Replies and
   requested views are outside proactive delivery. If filing fails,
   send all copies to avoid losing the only record.
3. Apply budget and priority at dispatch under ADR-0113. Do not pause
   or shed running agents. Refuse new launches when the account reaches
   its configured max_agents. Every registered agent on that account,
   including a stopped or non-temporary agent, reserves a slot until
   removal because restarting it does not require a new launch.

## Consequences

A stopped agent can keep an account full. Recovery preserves reservations
even if a reduced limit leaves the account over capacity. The operator
can remove unused agents or raise the limit to admit more launches.
