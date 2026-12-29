# How should Codex report subscription allowance?

Keep following the live rollout for both [subscription readers](budget.md).
Codex already writes the figure as part of normal work. The closest
equivalent to a Claude statusline also carries the figure, but its refresh
time can be much newer than the underlying observation.

## What counts as a report

In Codex 0.179.0 the [token event][protocol] can carry a rate-limit
snapshot independently of token totals. The [reader] selects the
account bucket (`codex`) and identifies windows by duration in either
slot. Require 300 and 10,080 minutes together for the two-window plan,
or just 10,080 for weekly alone. For each, keep the optional Unix reset
time in seconds and compute remaining percent as `max(0, 100 - used_percent)`.
Missing data gives no evidence of a refill.

## Local sources

None of these paths needs an additional provider request to forward
data already emitted by Codex.

- **Live rollout.** pao already follows the session file on the node.
  It can associate a snapshot with the recorded event even when reading
  it late. The event time records emission, with no guarantee of a fresh
  provider measurement. Idle sessions, omitted snapshots and spending
  elsewhere can leave the balance stale. The file format is a dependency
  to check on upgrades. No extra process or UI configuration is needed.
- **[MCP statusline][footer].** Configure a local stdio provider directly
  or via a plugin. On `resources/read` it could forward only the account
  limits from `params._meta["com.openai/codex-statusline-state"]` to pao
  and return a footer. The [account payload][account] supports both
  slots with usage, duration and reset. It depends on the displayed
  thread and account data can be absent. Codex repeats reads even for
  unchanged state after one second. There is no sample timestamp in
  the window. Counting each read as fresh could indefinitely renew an
  old balance. Deduplication also loses genuine equal-valued reports.
  This would take over footer rendering on each configured node.
- **[App-server notifications][rpc].** A client connected to the active
  server could forward `account/rateLimits/updated` snapshots and
  preserve both windows. This would require wiring the session transport
  into pao. A separate server cannot be assumed to observe the running
  session. Updates can be missed before connection or during disconnect,
  and silence gives no initial balance. Reconsider if pao becomes the
  session client.
- **[Hooks][hooks], plugins and [legacy notify][notify].** A local
  command could signal pao to read the rollout at turn completion.
  These lifecycle payloads lack the allowance windows. Installing a
  plugin to distribute a hook still leaves the file dependency and
  can delay reports during long or interrupted turns.
- **[Exec JSON][exec] and terminal output.** A wrapper around
  `codex exec --json` gets turn token counts, insufficient to infer
  subscription limits. Scraping the built-in footer or `/status`
  would require terminal handling and depend on layout, rounding,
  visible windows and refresh timing. Neither gives a reliable pair
  of machine-readable reset times.

## Active reads

Exclude periodic `account/rateLimits/read` [RPCs][rpc], direct usage
requests and scripted status refreshes that could initiate such reads.
A local RPC can still cause an [upstream request][usage]. No rate-limit
exemption was established, even for an occasional refresh. Keep the
existing stale-report handling. No implementation change is recommended.

[reader]: ../internal/backend/codex/subscription.go
[protocol]: https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/protocol/src/protocol.rs#L2756-L2813
[footer]: https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/skills/src/assets/samples/create-statusline/SKILL.md#general-behavior
[account]: https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/tui/src/chatwidget/statusline_state/account.rs
[rpc]: https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/app-server-protocol/src/protocol/common.rs
[hooks]: https://github.com/openai/codex/tree/rust-v0.179.0/codex-rs/hooks/schema/generated
[notify]: https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/hooks/src/legacy_notify.rs
[exec]: https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/exec/src/exec_events.rs#L62
[usage]: https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/app-server/README.md#provider-spend-in-account-usage-reads
