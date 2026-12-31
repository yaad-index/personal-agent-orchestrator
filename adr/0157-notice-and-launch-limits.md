# ADR 0157: Limit chat notices and reserve account slots

**Status:** Proposed amendment to ADR-0014, points 1, 2 and 4 (#526)

## Context

A busy node can flood chat. An agent can serve interactive work alongside
a low-priority task, so stopping the agent can interrupt both.

## Decision

1. File proactive notices first. After chat level selection, send warn
   and error immediately, even during quiet hours or after the cap is
   reached. They neither consume slots nor undergo deduplication.
   Only info is subject to these optional settings in `pao.yaml`:
   - `notice_quiet_hours` defaults to empty (off). A local node time
     range such as `22:00-07:00` suppresses info from the start minute
     inclusive to the end minute exclusive.
   - `notice_per_minute` defaults to zero (unlimited, no deduplication).
     A positive value N sends each person the first N distinct info
     notices per clock minute. For example, 10 allows ten. Identical
     text and notice metadata count once. Quiet, duplicate and excess
     copies stay in the folder with no chat replay or summary.
2. Defer combining distinct notices into summaries. Retire
   the mesh failover and stall pane exemptions. Permission asks go
   directly to chat so a blocked agent can get an answer. Replies and
   requested views are outside proactive delivery. If filing fails,
   send all copies to avoid losing the only record.
3. Apply budget and priority at dispatch under ADR-0113. Do not pause
   or shed running agents. Refuse new launches when the account reaches
   its configured `max_agents` (agent slots per account across profiles).
   Zero or omitted means unlimited. Every registered agent on that account,
   including a stopped or non-temporary agent, reserves a slot until
   removal because restarting it does not require a new launch.

## Consequences

A full account leaves a task needing a launch open without consuming a
retry. The task-waiting reason names the account and lists any stopped
agents holding slots. Recovery preserves reservations
even if a reduced limit leaves the account over capacity. The operator
can remove unused agents or raise the limit to admit more launches.
