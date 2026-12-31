# Metrics

pao serves its operational metrics at `GET /metrics` on its own listener (`listen:`, `127.0.0.1:7744` by default), in the Prometheus text format. They cover tasks, dispatch, the budget, agents and the egress proxy, so a scraper sees how the node is doing without anyone reading the node log. Why it is built this way is in [ADR-0156](../adr/0156-operational-metrics.md).

## Reaching it

Give the scraper a **metrics token** of its own. It opens `GET /metrics` and nothing else: any other route, the UI's sign-in included, refuses it as unauthenticated. The operator's token would work too, but it authorizes every change on the listener (restarts, updates, configuration writes, gate answers, acting on tasks), which a tool that only reads counts should not hold.

Make the token, keep it in a file only pao's user and the scraper can read, and name the file in `pao.yaml`:

```sh
head -c 32 /dev/urandom | base64 > /etc/pao/metrics-token
chmod 600 /etc/pao/metrics-token
```

```yaml
# pao.yaml
metrics:
  token_file: /etc/pao/metrics-token   # a relative path is resolved against pao.yaml's folder
```

pao reads the file at start, so restart it after setting or changing the token. pao does not start if the file cannot be read, is empty, or holds the operator's token. The token never goes in `pao.yaml` itself.

```yaml
# prometheus.yml
scrape_configs:
  - job_name: pao
    static_configs:
      - targets: ["127.0.0.1:7744"]
    authorization:
      type: Bearer
      credentials_file: /etc/pao/metrics-token
```

To check it by hand:

```sh
curl -sH "Authorization: Bearer $(cat /etc/pao/metrics-token)" http://127.0.0.1:7744/metrics
```

The operator's token and the management UI's session also reach the endpoint. Without `metrics.token_file` only they do, so nothing is opened by default. A request with none of them is refused with 401.

pao does not push metrics anywhere (no OTLP). Point a collector that scrapes Prometheus endpoints at it if you use OpenTelemetry.

## What is exposed

Labels only take values from a bounded set: a status, a reason kind, or the name of an account, profile or backend from the node's configuration. A task's id or text, an agent's name, a host, a secret's name or value, and the free-text reason a task waits are never exposed. Agent names are left out because each one-off gets a new one.

There are two kinds of metric:

- **Gauges** are read from the state pao keeps each time the endpoint is asked: the tasks in the store (what `GET /v1/tasks` lists), the budget (what `GET /v1/budget` serves) and the agents (what `GET /v1/node` serves).
- **Counters** (`_total`) count events since this run of pao started, and start again at zero after a restart, as Prometheus expects. A counter is listed even before it has counted anything. Where a label takes its values from a fixed set (a status, a dispatch outcome, a wait kind, a refusal reason), every value is a sample from the start, at 0, and so is a counter without labels; so `increase()` sees the first event after pao starts. A counter labelled by account, profile or backend gets a sample on its first event.

### Gauges

| Metric | Labels | What it is |
|---|---|---|
| `pao_build_info` | `version` | Always 1; the label is the running build. |
| `pao_tasks` | `folder`, `status` | Tasks by folder (`open`, `archive`, `templates`, `recurring`, or one you made) and status. |
| `pao_tasks_waiting` | `reason` | Open tasks dispatch has noted a reason to wait for, by kind of reason (see below). |
| `pao_tasks_stalled` | | Tasks whose agent has gone quiet. |
| `pao_budget_state` | `account`, `state` | 1 for the state the account is in (`unmetered`, `readable`, `unknown`, `fault`), 0 for the others. |
| `pao_budget_headroom` | `account` | 1 if work may be dispatched to an agent on the account under the default rule, 0 if not. |
| `pao_budget_window_left_ratio` | `account`, `window` | The share of the `week` or `five_hour` window left, from 0 to 1, as last known. |
| `pao_agents` | `profile`, `backend`, `activity` | Agents the node holds, by their activity: `active`, `idle`, `unused` or `stopped` ([agents](agents.md)). |

### Counters

| Metric | Labels | What it counts |
|---|---|---|
| `pao_task_transitions_total` | `status` | Tasks entering a status, a new task included. `rate(pao_task_transitions_total{status="done"}[1h])` is the rate tasks finish. |
| `pao_dispatch_total` | `outcome` | `assigned`: a task handed to an agent that carries its tags. `oneoff_started`: a task handed to a one-off started for it. `oneoff_failed`: a one-off that could not be started. |
| `pao_dispatch_waits_total` | `reason` | A task starting to wait, or waiting for a new reason, by kind of reason. |
| `pao_budget_events_total` | `account`, `event` | `read_failed`: a read of the account's figure failed. `read_retrying`: a read failed for a reason that passes, such as a rate limit on the read, and is tried again. `limit_reached`: an agent on the account ended a turn at a usage or rate limit. |
| `pao_agent_lifecycle_total` | `event`, `profile`, `account`, `backend` | `spawned`, `started`, `adopted` (taken back after a restart of pao), `stopped`, `removed`. |
| `pao_egress_requests_total` | | Requests agents made of the egress proxy: each CONNECT and each plain HTTP request. |
| `pao_egress_refused_total` | `reason` | `host`: a destination the proxy blocks. `placeholder`: a secret's placeholder sent where it may not be filled. |
| `pao_egress_secret_substitutions_total` | | Secrets the proxy filled into agents' requests. Counted, never named. |

### Why a task waits

`reason` on `pao_tasks_waiting` and `pao_dispatch_waits_total` is one of these. The task's log keeps the full reason.

| Reason | The task waits because |
|---|---|
| `acceptance` | the operator has not accepted a task an agent made ([tasks](tasks.md)). |
| `trigger_turn` | an earlier task of its trigger is not over. |
| `undefined_tag` | it carries a tag the node no longer defines. |
| `launch` | its profile or checkout cannot be launched as it stands. |
| `agents_busy` | every agent that could run it holds another task. |
| `no_agent` | no agent could run it, and no one-off can be started for it. |
| `budget` | an account's budget holds it back ([budget](budget.md)). |
| `oneoff_unavailable` | its one-off needs something not available yet, such as a folder another agent holds read-write. |
| `oneoff_retry` | its one-off failed to start and is tried again after a while. |
| `parked` | a parked task of its trigger holds a folder its one-off would need. |
| `other` | it has waited since before pao recorded the kind; the next new reason gives it one. |

## What it does not cover

Budget overrides are gone (a [budget-exempt priority](tasks.md#priority) on a task replaced them), so no override or its expiry is exposed. Model calls, tokens and tool calls inside an agent are the harness's own and are not counted here.

## Alerts to start from

- `pao_budget_state{state="fault"} == 1` for 15 minutes: an account's figure cannot be read.
- `sum(pao_budget_headroom) == 0`: no account has headroom, so budget-gated work is held.
- Tasks wait and nothing is handed off: sum the waiting tasks and the dispatches that handed off work (a one-off that failed to start hands off nothing) per pao, then compare:

  ```promql
  sum by (job, instance) (pao_tasks_waiting) > 0
    and on (job, instance)
  sum by (job, instance) (increase(pao_dispatch_total{outcome!="oneoff_failed"}[1h])) == 0
  ```

- `increase(pao_dispatch_total{outcome="oneoff_failed"}[1h]) > 0`: one-offs fail to start.
- `pao_tasks_stalled > 0`: an agent has gone quiet on its task.
- `increase(pao_egress_refused_total[1h]) > 0`: an agent reached for something it may not.
