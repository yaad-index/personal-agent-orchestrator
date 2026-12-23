# Budget

How pao knows what is left on each account its agents draw on (ADR-0035).

## Configuring accounts

For native subscriptions, see [assigning named ChatGPT accounts](multi-runtime.md#assign-named-chatgpt-accounts).
A `workspace_id` pins a login to a provider workspace and carries no credential.
Set `metered: true` and choose the reader that matches the limits shown
for the account. Use `reader: codex-subscription` for five-hour and weekly
limits or `reader: codex-subscription-weekly` for a weekly limit alone.
With `metered: false`, omit the reader.

In the orchestrator config:

```yaml
accounts:
  - name: sub
    metered: true
    reader: claude-subscription
  - name: local
    metered: false
budget:
  poll: 5m
  max_stale: 15m
  recheck: 1m
  notify_after: 5
  override_for: 1h
```

- `metered` must be set on every account. `false` declares the account unmetered: its agents always have headroom, and it is never read.
- A metered account names its `reader`. A reader that reads a credentials file also needs `credentials`, the path of that file; a relative path is resolved against the config file's directory. The `claude-subscription` reader reads nothing: its agents report the figure (see [What is read](#what-is-read)), so it needs no `credentials`, and one given is not read.
- `budget.poll` is how often each account with a reader that reads is read. The default is 5m. No reader in this build reads: `poll`, `recheck` and `notify_after` apply only to such a reader.
- `budget.max_stale` is how old the last good figure may grow before it no longer counts. For a figure the account's agents report, it is how long the figure is known after the last report, and how often a dispatch may go ahead with the figure unknown. For a read figure, it is how long the last one is kept while reads fail for a reason that passes, before the account is at fault. The default is 15m, and it is never less than `budget.poll`.
- `budget.recheck` is how soon a failed read is tried again, until the operator is told. The default is 1m, or `budget.poll` if that is shorter, and it is never more than `budget.poll`.
- `budget.notify_after` is how many reads in a row must fail before the operator is told. The default is 5; 1 tells at the first failed read.
- `budget.override_for` is how long an operator's budget override lasts when no time is given (see [Overriding a fault](#overriding-a-fault)). The default is 1h.

A profile names the account its agent draws on, and how its headroom is judged:

```yaml
account: sub
budget:
  windows: [week, five_hour]
  floor: 10
```

- `windows` lists the windows weighed. Leaving it out weighs every window.
- `floor` is the share, in percent, each weighed window must keep above. The default is 0, so any share left is headroom.

## What is read

For `codex-subscription`, pao follows the live rollout for native Codex
rate limits. It uses the percentage left in the five-hour and weekly
windows and shows each reset time when available. It makes no extra
provider request. Token counts alone say nothing about the allowance.
The two-window reader requires both windows.

The [Codex protocol](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/protocol/src/protocol.rs#L2805-L2813)
allows usage above 100%. Both Codex readers treat 100% or more as
zero remaining for that window. The reset time and the other window’s
balance still apply. A rule that weighs the spent window holds new
work even if an earlier report showed spare capacity.

For `codex-subscription-weekly`, pao accepts exactly one weekly window
(10,080 minutes) in either position. The default rule weighs the week.
A rule that explicitly requires `five_hour` blocks dispatch even before
the first report. Use `windows: [week]` or leave the list empty.
Switching between readers ignores an incompatible saved figure and
keeps the existing probe reservation for that workspace.

Check the account's actual limits before enabling unattended work.
[OpenAI's rate card](https://help.openai.com/en/articles/12642688-chatgpt-rate-card-for-plus-pro-and-business)
describes weekly-only plans and automatic use of existing credits after
included usage runs out. pao checks dispatch and cannot cap spending
during a run. Disabling automatic reload alone still leaves existing
credits available. Check [workspace spending controls](https://help.openai.com/en/articles/20001155-managing-credits-and-spend-controls-in-chatgpt-business)
where applicable.

Run `pao budget` to check the reader. If an account-wide report has
valid percentages but a different set of windows, the account shows
**UNKNOWN** with “unsupported allowance windows for the configured
reader”. Check which windows the account reports and select the matching
reader. A compatible figure clears the warning. Missing or malformed
data and reports for other buckets leave the account unchanged.

The last complete figure remains visible across restart. A mismatch
cannot turn its positive balance into permission for repeated dispatches.
An exhausted window still holds work until its reset or a new compatible
figure. With no reset time, it holds work until that figure grows stale.

Codex can end a turn at a usage limit or a rate limit without reporting
either allowance window. Pao recognizes `usage_limit_exceeded`,
`rate_limit_exceeded` and a final HTTP 429 after Codex exhausts retries.
Intermediate retries alone do not trigger a pause.

On a terminal limit, pao marks the account **UNKNOWN** and
keeps the previous figure for reference. It pauses budget-gated work
on that account for one `budget.max_stale` interval unless a newer
compatible reading arrives. An exhausted window with a later reset
still holds work. The pause survives restart. Check the interrupted
task before retrying it.

Without a fresh compatible figure the account is unknown. A budget-gated task
can use at most one dispatch per account per `budget.max_stale` to obtain
a new figure, subject to the reset times below. History reads cannot renew
a figure. Changing the workspace ID discards the saved figure and the
last reservation tied to that workspace.

A `claude-subscription` account's figure is the share used of its weekly and five-hour windows, as the harness is given them on its own model calls (ADR-0110). That figure covers the whole plan: every session on the login counts toward it, pao's agents and any other. pao shows and judges the share left, which is 100 minus the share used.

pao calls no usage endpoint for it. Each agent is started with pao's status line, given through the settings pao starts it with, which stand above any in its working directory and leave the operator's own settings alone. The harness runs the status line as it draws it, after each answer, and hands it the windows and when each resets. The status line sends them to the node on the gate socket, and draws them in the agent's pane: `week 64% left · five-hour 31% left`. If it cannot send them, it draws why.

- **One figure per account:** the account's figure is the freshest any of its agents sent.
- **Before any figure:** an agent sends none until its first model call has answered. An account none of whose agents has sent one is **unknown**, not at fault.
- **Stale:** a figure no agent has refreshed for `budget.max_stale` is unknown from then on. `pao budget` still shows it, as the last one.
- **A window at or below its floor** holds work until its reported reset or a newer figure shows headroom. This applies to every window the rule weighs, even if the balance has become stale. A stale report without a reset time allows the normal bounded retry.
- **Unknown** accounts can admit one budget-gated dispatch per `budget.max_stale` when no weighed window is still holding work. Its agent's calls send a figure, and from then on the figure decides. If the account is really spent, the figure that comes back says so and holds work. The task's own log says it was assigned with the account's figure unknown, and so does the node's.
- **Across a restart:** the last figure, and when it was sent, are kept in `budget-figures.json` in the state directory. A restart neither forgets a known figure nor makes a stale one fresh.

For example, suppose a Codex agent exhausts its five-hour window at
10:00 and reports a reset at 13:00. With `budget.max_stale: 15m`, the
balance will show as unknown at 10:16. A task weighing that window still
waits until 13:00. At reset, one dispatch can request a new figure if the
retry interval permits and no other weighed window holds the task.
Pao never assumes a full allowance at reset.

For both reported meters, pao saves the time of the last dispatch with an
unknown figure in the same private file, even before the first reading.
`pao budget` shows that time while waiting for a figure. Restarting the
node preserves the retry interval. A fresh report can restore headroom
immediately. A canceled or failed start still uses its reservation.

Pao checks the selected account again before assigning a running agent
or starting a one-off. If it cannot save a required reservation, the
task waits and the node logs the storage error. Restore write access
to the state directory for the next dispatch pass. The configured
priority exemptions still apply. Losing the state file also loses the
retry history.

The status line runs as the agent's own user, in the agent's own confinement, so an agent that wanted to could send a figure of its own. pao does not treat the figure as tamper-proof. The provider enforces the real limit whatever pao believes: a false figure can only let pao start work the provider then refuses.

## A subscription's login token

A `claude-subscription` account can be given a long-lived login token in place of the interactive login (ADR-0111):

```yaml
secrets:
  - name: claude-login
    file: /path/to/claude-login.token
accounts:
  - name: sub
    metered: true
    reader: claude-subscription
    login:
      secret: claude-login
      deliver: direct
      issued: 2026-12-19
```

- **Making the token:** run `claude setup-token` once and sign in in the browser. Put the token it prints in the secret's file (mode 0600) or its environment variable, by hand. It never goes through a channel, and pao never signs in.
- **`deliver`** must be set; there is no default.
  - **`direct`:** each agent on the account is given the token itself in `CLAUDE_CODE_OAUTH_TOKEN`. pao writes it to a file in its state directory that only the node user can read, and the agent's session reads it into the agent's environment before the agent starts, so it is never on a command line. pao stays out of the connection to the model host:
    - an agent that is not confined has `api.anthropic.com` in its `NO_PROXY` and reaches it itself;
    - a confined agent, whose only network is its proxy, reaches it through the proxy's plain tunnel, which forwards the encrypted bytes and never reads them.
    The token is in the agent's environment, so the agent can read it, and an agent that is not confined, running as the node user, can also read the secret's file. pao cannot see the model host refuse the token, so its expiry is known only from `issued`.
  - **`proxy`:** each agent holds a placeholder in `CLAUDE_CODE_OAUTH_TOKEN`, and pao's egress proxy fills the real token into the `Authorization` header of calls to `api.anthropic.com`, and to no other host. The proxy ends the agent's TLS to the model host to do so; responses still stream. The agent's environment, configuration and transcript hold only the placeholder. When the model host refuses the token (HTTP 401), each operator is told once, with what to do, and told again once it is accepted.
- **The secret is the account's alone:** no task can name it and no run is given it. It sets no `inject` or `tags` of its own; pao sets where it goes from the backend.
- **No other credential in the agents' view, in either mode:** an agent on the account does not start while the node user's home holds `~/.claude/.credentials.json` (an interactive login, whose rotating refresh token every agent would refresh), a saved API key in `~/.claude.json`, or an `apiKeyHelper` in its settings or its working directory's. So once the token is in place, remove the interactive login from the node user's home. Every Claude agent on the node shares that home, so all of them move to the token together. An agent whose startup command names `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL`, `CLAUDE_CODE_USE_BEDROCK` or `CLAUDE_CODE_USE_VERTEX` does not start either, and those variables are unset in every such agent's launch, so none it would inherit can outrank the token or move its calls elsewhere.
- **No refresh:** the token has none, and pao does none.
- **Its expiry:** a token lasts about a year from `issued`. Each operator is told, privately, from 30 days before, at the node's start and once a day after, and again once it has expired. To renew it: run `claude setup-token`, put the new token in the secret, set `issued` to the day, and restart the account's agents.
- **Any injected secret:** a host's 401 on a call pao filled a secret into is told once, and its acceptance after.

## Faults

A metered account whose figure cannot be read is at fault. For a `claude-subscription` account, that is an agent whose model calls have answered with no limits given while the account's figure is unknown: its login is not a subscription that has them, or the harness does not give them to its status line. The operator is told at once, and the next figure an agent sends clears it.

An account whose reader is not in this build is at fault from the start. Work already running on an account at fault keeps running.

The rest of this section is about a reader that reads, of which this build has none. For such a reader, a fault is a refused token, a window missing from the answer, or an answer that isn't the expected one. The account has no headroom from the first failed read until it reads again.

A failed read is logged and tried again after `budget.recheck`. Each operator is told privately, never in a group, only once `budget.notify_after` reads in a row have failed: with the defaults, about four minutes after the first. They are told once, not at every read after that, and told again when the account reads again. A failure that clears before then is in the log only. After the operator is told, the account is read at `budget.poll` again.

A failure that passes is not a fault at first: a rate limit (HTTP 429), a server error (5xx), or no connection. The last good figure is kept, and headroom is judged on it. `pao budget` shows the failure and when the account is read again. Such a failure is rechecked like any other, never sooner than a `Retry-After` the endpoint gives. Once the rechecks are spent, reads back off: each wait doubles from `budget.poll` up to 30 minutes, and is still never shorter than a `Retry-After`. No one is told while the kept figure is no older than `budget.max_stale`. The moment it is older, the account is at fault and grants no headroom, whether or not a read has been tried since. The operator is told at the next poll, however few reads were tried, since reads have failed for the whole of `budget.max_stale`; a `Retry-After` longer than that is still honoured before the next read. With no good figure at all, the account is at fault.

The same rule covers an agent whose profile names no account, or an account the node does not have: it has no headroom. That is never treated as unmetered.

## Overriding a fault

When a metered account's meter is down, the operator can let its work run for a while without a budget read (ADR-0108):

```
pao budget override sub --for 2h
pao budget clear sub
```

- **What it does:** while the override holds, the account has headroom whenever its figure cannot be read, by any agent's rule. A figure that is read always gates, override or not. If the meter recovers inside the window and shows the budget is exhausted, work is held.
- **What it reads:** it reads and invents no figure. The account's figure is still read, or still taken from its agents, and `pao budget` shows its own state beside the override.
- **How long it lasts:** `--for` sets how long. Without it, the override lasts `budget.override_for`. Setting it again replaces it.
- **How it ends:** it ends at its time or at `pao budget clear`, whichever comes first.
- **Across a restart:** the override is kept in the state directory. A restart neither drops it nor resets its clock. One whose time ran out while the node was down ends at the start. So does one whose account is no longer a configured metered account.
- **Which accounts take one:** only a configured, metered account. An unmetered account never lacks headroom. A name that is no configured account, and an agent that names no account, never gain headroom from one.
- **Who may set it:** only the operator. It is served at `PUT` and `DELETE /v1/budget/{account}/override` on the local channel, to the operator's token and the management UI's session. No agent, task or user can set or clear one.
- **What else still applies:** it is only about budget. Every other dispatch check still applies: tags, owner, tools, secrets (see [tasks.md](tasks.md)), and the gate on each call.
- **What is logged:**
  - Setting an override and its end are in the node's log.
  - So is each dispatch that ran under one. The task's own log also says the agent was assigned under the operator's budget override, and until when.
  - An operator told of a fault while an override holds is told that work still runs.

## Seeing it

```
pao budget
```

lists each account with its state, the share left of each window and when it was read, and whether it has headroom by the default rule. An agent's own rule may be stricter. An unknown account says why, shows the last figure if there was one, and when a dispatch last went ahead with the figure unknown. An account under a budget override says until when. The same is served at `GET /v1/budget` on the local channel.
