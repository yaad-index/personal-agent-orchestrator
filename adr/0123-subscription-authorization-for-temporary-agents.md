# ADR 0123: One owner authorizes subscription use by temporary agents

**Status:** Proposed

**Builds on:** 0004, 0033, 0077, 0111, 0122. **Relates to:** 0121 (Proposed), #596, #597, #598.

## Context

An owner wants to sign in once, run concurrent Codex agents, and destroy
or restart them without another login. The target is at most one interactive
sign-in per rolling 30 days of normal operation. Separately billed API
access cannot satisfy this requirement.

The [experiments](../docs/design/runtime-tests.md#native-refresh-inspection-596)
showed two different things. Real Codex sessions reused one native login.
A file mounted into a running session kept pointing to the old credential
after renewal. Two processes using one synthetic login could race to renew
it. Separately, pao's proxy changed a synthetic bearer during two active
tmux conversations without exposing either value to the workers. No live
test established that the provider supports that combination.

## Decision

Use [native Codex sign-in](https://developers.openai.com/codex/auth/)
for a local, single-owner deployment. Codex owns sign-in, storage,
renewal and logout. pao starts the installed CLI and manages the agent
lifecycle. It never parses, copies, distributes or refreshes subscription
credentials. This path requires no pao OAuth registration, central
credential process or bearer-injecting proxy. Existing configured agents
and explicit API modes keep their current behavior. A subscription
failure must never select API billing.

### First implementation step

Start with one owner-authorized Codex home and one active worker.
The operator signs in through Codex. The adapter verifies native ChatGPT
login without collecting tokens. Acquire exclusive write access
to the login before starting the first server. Keep that lease until
the server exits. Adoption must preserve the lease. A restart cannot drop
it. Refuse an interactive login prompt during unattended execution.

Run a separate Codex app-server for the worker. Give it a private Unix
socket, a private socket backing directory, and only its own workspace.
Run the native Codex TUI with `--remote` in the agent's tmux session.
Keep `pao attach`, terminal input, managed hooks and transcript ownership
under the existing adapter contract. No public listener is needed.

Exercise native renewal, server restart and worker replacement before
adding concurrency. Verify that a fresh worker can reuse the native
login without inheriting the predecessor's conversations, files, tools
or permissions. A persistent home contains more than credentials.
Reusing a whole home without proving history isolation fails this test.
Preserve operator-owned login state on teardown and collect only the
worker's own files. Retire stale mounts on renewal.

### Isolation and recovery

The [shared-server experiment](../docs/design/runtime-tests.md#shared-server-isolation-598)
with Codex 0.179.0 allowed a second client
to list and read the first conversation and read its file. The second
agent's shell read that file even though its TUI could not see the path
locally. Separate servers with separate homes, socket directories and
workspace mounts prevented those reads, including a read by known
thread ID. These checks used disposable fixtures and a read-only login.
They did not establish safe concurrent refresh.

Treat the server and its control socket as privileged. Verify that
agent tools cannot read the native login, reach the control socket,
inspect server credentials or access another worker's state. Enforce
workspace confinement, ADR 0033 settings restrictions and the managed
gate before delivery and adoption.
Bind the owner, workspace, server, socket, tmux session and rollout
to the instance. Refuse ambiguous adoption. If renewal fails or the
owner revokes access, pause work and report the need for operator
action. Never replay a partially completed turn automatically.

### Concurrent operation to test in #604

Use one native sign-in per owner and subscription. The first active
worker's Codex server is the sole writer and the only process allowed
to contact renewal endpoints. No extra sign-in per worker is permitted.
Additional servers have private homes and a read-only mount of the
current login file. The privileged native servers can read refresh
material. Their tools and TUI clients must have no access to it,
including through server file operations. Prove this separation before
allowing concurrent work. The current socket's file access makes this
an open question.

The [reader experiment](../docs/design/runtime-tests.md#native-reader-renewal-598)
showed that read-only mounts alone allow duplicate renewal attempts.
Require enforced network isolation of reader renewal traffic while
allowing native inference. Test real destination separation, including
fallbacks. A configuration override alone is insufficient.

On atomic login replacement, stop dispatch, drain completed work and
recreate reader servers with fresh mounts. Reconnect their tmux TUIs
and verify the original thread IDs and new authenticated turns before
resuming delivery. Pause uncertain turns for reconciliation. On writer
exit, fence the former writer before assigning its lease to a successor.
If lease ownership, login freshness or isolation cannot be verified,
stop dispatch. Test crashes during replacement and simultaneous expiry.

One worker is the experimental starting point. Failure to demonstrate
safe concurrency with one login fails the baseline.

### Ownership and provider limits

Require explicit, revocable owner consent for background work. Preserve
the initiating identity across delivery, scheduling, retries, delegation
and adoption. Reject ambiguous triggers, other users and mesh forwarding.
Stopping consent stops dispatch and active access. Respect plan limits
and workspace policy. Never pool accounts, switch on exhaustion or buy
credits automatically.

## Release gates

Keep temporary subscription profiles disabled pending operator acceptance
and evidence for the following checks.

- Verify supported native CLI use for the intended unattended workload,
  applicable terms, workspace permissions and actual plan-backed turns.
  Record Plus and Pro results separately. Successful test requests alone
  establish neither provider permission nor ongoing eligibility.
- Test renewal during normal use and after idle periods, expiry, process
  crashes, revocation, restart, adoption and temporary worker replacement.
  Verify credential and transcript isolation with real tool execution.
- Demonstrate concurrent workers without simultaneous writers to one
  grant. Count every required interactive sign-in, including initial
  setup across all homes, per owner and subscription. For #604, simulate
  clock boundaries and observe at least 31 days of authorized normal use.
  Record only redacted timestamps, causes and outcomes. Report explicit
  logout and revocation separately. A second required sign-in within
  any rolling 30 days fails acceptance. Missing evidence blocks release.

## Alternatives

- A shared server simplifies renewal but failed cross-agent isolation.
- The [registered application flow](https://developers.openai.com/siwc/token-sharing-open-source/codex-app-server)
  would make pao responsible for consent, grant storage, renewal and
  server replacement. The [snapshot inspection](../docs/design/runtime-tests.md#shell-snapshot-inspection-598)
  found synthetic access tokens on disk with default settings. This
  route is out of scope.
- Proxy injection also worked with synthetic credentials. It adds
  credential handling and does not establish support for native use.

If native operation cannot meet the baseline, report a no-go to the
operator before pursuing another authentication architecture.
