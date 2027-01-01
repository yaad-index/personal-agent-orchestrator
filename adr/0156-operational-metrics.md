# ADR 0156: Operational metrics on the local listener

**Status:** Implemented

Refs #474. Builds on ADR-0005 (the localhost listener and the operator's
token), ADR-0035 (budget), ADR-0036 (tasks) and ADR-0147 (the node log).

## Context

What pao does at run time (budget faults and rate limits, tasks that wait and
why, what dispatch did, agents starting and stopping, what the egress proxy
refused) is visible today only in the node log and in each task's log. An
operator who wants to be alerted, or to see a trend, has to read logs by hand.
Most of this state is already kept: the task store, the budget book and the
registry hold it, and `/v1/tasks`, `/v1/budget` and `/v1/node` serve it. Events
that are only logged (a dispatch, a refused host) are not counted anywhere.

## Decision

1. pao serves its metrics at `GET /metrics` on the listener it already has,
   in the Prometheus text exposition format (0.0.4). It does not push OTLP; a
   collector that scrapes Prometheus endpoints bridges to OpenTelemetry. No
   new dependency: the format is written with the standard library.
2. The endpoint takes a **metrics token**: a bearer token of its own that
   opens `GET /metrics` and no other route. Any other route, the UI's sign-in
   included, refuses it as unauthenticated. It is set by `metrics.token_file`,
   a file pao reads at start; the token is never in `pao.yaml`. The operator's
   token and the management UI's session reach the endpoint too, as they reach
   every route. With no metrics token configured only they do, so nothing
   opens by default, and there is no unauthenticated variant: the counts show
   what the node does and when. The operator's token alone is not enough
   because it authorizes every write on the listener (restarts, updates,
   configuration writes, gate answers, acting on tasks); a scraper that only
   reads counts should not hold it, and where it is kept cannot narrow what a
   leaked copy can do. pao refuses to start with a metrics token that is the
   operator's, which would undo the separation.
3. Gauges are read at each request from the state pao already keeps, through
   the same views the listener serves: tasks by folder and status, the kind of
   reason open tasks wait for, stalled tasks, each account's budget state,
   headroom and share of each window left, and agents by profile, backend and
   activity.
4. Counters count events since the process started, at the one place each
   event happens: a task entering a status (in the task store), dispatch
   outcomes and new waits (in the dispatcher), failed budget reads and limits
   reached (in the budget book), agent lifecycle transitions (in the
   registry), and egress requests, refusals and secret substitutions (in the
   egress proxy). They reset when pao restarts, which Prometheus handles.
5. A label value comes only from a bounded set: a status, a kind of reason,
   an outcome, or an account, profile or backend name from the configuration.
   A task's id or text, an agent's name (a one-off's is new each time), a host,
   a secret's name or value, and free-text reasons are never labels. To make
   the wait reason countable, dispatch records a kind beside the free-text
   reason it already keeps.
6. Names are in one `pao_` namespace, with Prometheus suffixes (`_total`,
   `_ratio`, `_info`). OpenTelemetry's GenAI conventions describe model and
   tool calls, which the harness makes and pao does not see, so none apply
   yet. The names and labels are documented in one place, `docs/metrics.md`.

## Consequences

A scraper holds only the metrics token. A leaked copy reveals the counts and
can change nothing; replacing it means writing the file and restarting pao.
`metrics` is a node-root setting, as the other keys that name a credential. Counters are lost on restart; history lives in the scraper.
Adding a metric is a docs change in the same pull request. Model, token and
tool-call metrics, and a push exporter, are left for later ADRs.
