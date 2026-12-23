# Runtime conformance

Run these checks from the repository root with the Go toolchain from
`go.mod`, tmux, a POSIX shell and permission to open loopback and Unix
sockets. They run in the default race suite. No CLI installation or account
is needed for this group.

```sh
go test -race -count=1 -v \
  -run 'TestRuntimeConformance|TestRuntimeLaunchAndAdoption|TestProvisionedDriverSettings|TestRecipeMasks|TestATemporaryAgentIsSpawnedUsedAndKilledWithItsOutputHarvested' \
  ./internal/daemon ./cmd/pao
```

Check the verbose output for skips. Without tmux the node tests skip.
A successful gate test alone leaves the session lifecycle untested.

- The [driver settings tests](../../internal/daemon/egress_test.go) launch
  a shell probe through PAO's confinement command in a provisioned workdir.
  A driver that supplies project settings for a recipe requires a read-only
  mount over its settings directory, even when the source provides files
  there. Instructions and ordinary workspace writes remain available.
  The node refuses to use the fallback command without confinement.
  Linux user namespaces are required for the mount check. The probe covers
  the daemon contract only. Codex recipes still require separate approval
  and verification of authentication, isolation and managed hooks.
- The [mixed node](../../internal/daemon/conformance_test.go) uses real
  tmux and the node's adapters with simulated CLIs. Each fixture goes
  through first delivery, adoption at the same address, another delivery,
  restart, fresh delivery and stop. A duplicate or misrouted reply fails
  the sender and text checks. Two independent Codex workdirs exercise the
  same reader concurrently. A tag gives only one agent a file-held secret.
- The [gate tests](../../cmd/pao/hook_test.go) exercise the native parsers
  and replies through a local gate socket. They check different decisions
  for two callers and denial when the gate is unavailable. A simulated
  hook review cannot establish that a real CLI enforces its hooks.
- The [temporary agent test](../../internal/daemon/temp_test.go) covers
  spawn, delivery, end, harvest, deregistration and workdir cleanup with
  the Claude adapter. Codex requires an operator-owned workdir. Leave it
  out of provisioned runs until it can isolate project settings.

## Real CLI smoke tests

Use `-count=1` to check the installed version. Each command skips if its
CLI is absent. The interactive tests also skip without tmux.

```sh
go test -tags contract -count=1 -v -run '^TestContract$' ./internal/backend/codex
```

On Linux, set `PAO_TEST_CODEX_BIN` to an absolute native executable and run
`go test -tags contract,spike -count=1 -run "^TestConfinedNPM$" ./internal/backend/codex`
to check the npm layout under the auto and skip home mask. This runs the
native login check with synthetic credentials and adds `--version` to the
terminal command. It checks read-only access and a hidden neighboring file.
For an interactive check using the same Linux prerequisites, install
make and Python 3 and run the following with the native executable path
exported in `PAO_TEST_CODEX_BIN`.

```sh
go test -race -tags contract,spike -count=3 -run '^TestConfiguredModes$' ./internal/backend/codex
```

This test drives the configured CLI in tmux with a synthetic ChatGPT
login. A test operator reviews the isolated hook before delivery. Auto
and skip use pao's network namespace, masked home, read-only settings,
MCP forward and gate. Neither has a patch allow rule or a remembered
command. The patch supplies the input for `make test`. Only skip runs
the alternate target classified as yellow. A red command requires an
operator in both modes. The plan case uses ordinary loopback egress and
must refuse the patch even with an allow rule. All three cases check
explicit denial, gate failures and workspace effects against the rollout.

The assigned-home auto and skip cases place the driver's MCP settings
beside writable and read-only mounts. Codex patches source under the
writable mount and the build writes its result there. The test checks
both files at the host source and verifies that the underlying agent
directory stays empty at those paths. The build reads a reference file
from the read-only mount. Both native patching and the build must fail
to write there.

The fixture supplies the mode and confinement spec directly. Daemon
mode selection and fallback on hosts without confinement are separate
tests. These checks cover configured agents after initial hook review.
Temporary subscription enrollment remains disabled.

Run the managed gate trial with the same prerequisites and an existing
native daemon directory at `/tmp/codex-daemon-$(id -u)`. The directory
serves as a mount point only. Check verbose output for skips.

```sh
go test -race -tags contract,spike -count=3 -v -run '^TestManagedConfiguredGate$' ./internal/backend/codex
```

This Linux trial runs the assigned-home auto and skip workflow with a
private app-server and a native `codex --remote` client in tmux.
The adapter builds both commands from the profile. The server takes
the lease before its native login check. The adapter sends the model
and permission settings to the server
and waits up to 160 short polls for its socket before starting the TUI.
The ordinary command without mounted project settings exits immediately
for this managed launch. Only the trial supplies a worker socket and lease directory.

Use a model the installed CLI can start without a migration prompt.
With CLI 0.179.0 and synthetic provider responses, the managed pair of
auto and skip trials passed with `--model gpt-6.1-sol` and with
`-m gpt-6.2-sol`. Selecting `gpt-5.4` showed a replacement prompt
before the turn could proceed. Pao did not approve that change.

PAO creates the missing `/etc/codex` mount point inside the agent namespace,
preserves neighboring entries, hides the staging directory and makes both
the policy and its parent read-only. The daemon socket directory is private.
The trial skips hosts where `/etc/codex` already exists. The launcher
refuses to cover any existing entry there, including a dangling symlink.
No policy or trust decision is written on the host.

The adapter derives the managed policy and the configured agent's
`hooks.json` from the same launch settings. Before delivery and after
the turn, the trial uses the adapter to compare the PreToolUse command and
timeout in `hooks/list` with those settings. The adapter checks the
worker's socket link, dials only the private mount source, and verifies
the same socket before and after each inspection. The first successful
inspection binds subsequent checks to that socket. Each check has an
eight-second deadline and accepts responses up to 1 MiB. It sends no
hook approval keys.

The auto trial checks readiness again with the selected rollout, stops
the fixture server and verifies that PAO refuses a follow-up message.
The remote client can remain open after the server exits. The skip
trial retains the normal shutdown path.

On the same connection the adapter asks `thread/list` for interactive
threads across all providers and working directories. A fresh worker
must report an empty list. After the turn, PAO locates the primary
rollout on disk and requires exactly one idle OpenAI thread with that
absolute path, matching thread and session IDs and the expected working
directory. A second result or a continuation cursor fails the check.
The trial rejects the same thread under a different directory and
rejects the populated worker when asked to verify a fresh start.

This checks the server's visible interactive history at those two
points. It does not identify a selected pane after a manual thread
switch or authorize adoption on daemon restart.

The ordinary Go suite tests socket replacement, link removal during a
check, stalled replies and mismatched hook metadata without an installed
CLI.

On Linux the trial records the native executable and PAO binary before
launch. Before the WebSocket handshake and again after reading the hooks,
the adapter checks the Unix peer's UID and PID through `SO_PEERCRED`.
It verifies the server and its parent run that native binary, and that
the client's parent is the PAO process named in the host's confinement
PID file. It pins the three PIDs and their start times across checks.
The native trial rejects a different binary, a different confinement
PID and a stale server start time on the same socket. After the control
plane closes the tmux session, the trial checks that the app-server,
TUI and namespace reaper no longer have live executables in `/proc`.

This check requires a trusted host PID file, a private socket directory
and access to the relevant host `/proc` entries. It verifies the peer
of PAO's inspection connection. It does not authenticate every client
connecting to the server or persist the binding across daemon restarts.

For the writer trial, install util-linux `flock` with `-F` support.
The fixture mounts a private empty lease directory read-only and runs
`flock -n -F` before the native login check. The shell then replaces
itself with the server. The tmux client starts separately. The adapter
checks the verified server's Linux `fdinfo` for an exclusive whole-file
lock acquired by that PID on the directory recorded before launch.
A busy directory alone cannot identify its owner.

The trial checks contention before and after the edit, rejects a lock
held by another process and reconnects after the turn with no cached
process IDs. The client does not own the writer lock. After teardown
the host can lock the directory again. The ordinary suite checks a
shared lock, a missing path, a symlink and a replacement directory.

After an idle turn the trial saves one digest in a private host file
using PAO’s atomic state writer. It covers the host boot ID, process
chain and start times, executable, socket and lease identities, profile
owner, worker account, gate, MCP settings and primary rollout path.
A second process receives the synthetic launch configuration on stdin.
It discovers the primary rollout again and compares the live writer
with the saved digest before the WebSocket handshake and after the
inspection. The trial rejects another PAO user, a missing or linked
record and a record with a different server start time.

Three PAO daemon processes use the same state directory and tmux
server in succession. The parent closes the initial MCP discovery
listener before daemon adoption. Each daemon opens its own MCP and
gate sockets. The confined worker reaches the new listeners through
the same read-only socket directory. The build in the workspace
checks that it cannot read the stored PAO agent token.

1. The first daemon adopts the configured worker and restores its PAO
   token. Codex calls `list_agents` and sees its own running agent.
2. Before starting the second daemon, the fixture withdraws the agent’s
   list grant. The operator retains permission to send work. Removing
   the saved writer record blocks delivery. After restoring the record,
   the operator sends a new message and Codex calls `list_agents` again.
   This time the result is an empty list.
3. The third daemon receives a record with a stale server start time.
   It leaves the worker running without adoption, drops its saved PAO
   token and rejects delivery. The original inspector checks that the
   same writer and conversation still exist.

Both successful runs check the streamed reply, the matching tool
result in the primary rollout and the transition from a stale MCP link
to a working one. The contract build supplies a trial adapter for
readiness. Production keeps the built-in adapters. The parent fixture
launches the worker and keeps its synthetic provider and network
bridge running. Production launch, consent and renewal enforcement
remain open under #599, #600 and #610.

The state directory must remain trusted. The digest checks continuity
and grants no authority to use an account. This advisory lock coordinates
cooperating launchers only. An independent CLI can ignore it.

The adapter also calls `account/read` with `refreshToken=false` on
the same connection after checking the hooks. The trial supplies the
expected ChatGPT user and workspace independently of that response.
A missing identity, different user or workspace, API login or unexpected
backend origin blocks the check. The trial uses synthetic credentials
and the `https://chatgpt.com` origin. The routing field is experimental
in the pinned CLI. This check compares the reported session identity.
It cannot establish consent, continued provider access or exclusive
renewal ownership. Only the trial uses this managed launch path.

For this writable worker, the adapter requests `config/read` for the
launch directory over the same connection. It checks the native ChatGPT
provider and file store, the required local PAO MCP server and its
bearer environment variable name, and the absence of additional servers,
custom providers and plugins. The check compares the reported permission
profile with the expected binary and workspace paths, requires disabled
shell networking and verifies the shell environment, snapshots, hooks,
memory and web search settings used by the trial.

The native trial also repeats the inspection with a different expected
server name, endpoint and binary path. Each must fail. This check covers
the effective settings reported by Codex 0.179.0. It neither verifies the
bearer value nor restricts operator-selected MCP servers in ordinary
configured sessions. The existing managed hook and runtime probes still
check actual tool execution.

The build checks that shell commands receive
neither the agent token nor the API key. The same denials, approval rules
and gate failures apply as in the configured test above.

This is a test-only readiness check. The production adapter continues to
require operator review. Creating a missing policy path by masking it
alone left the private parent directory writable in an earlier trial.
The test requires both the policy and its parent to be read-only.
It does not establish a production policy installation path, provider
authorization or live subscription renewal.

The Codex test uses a disposable home, a local MCP server and synthetic
credentials. The default launch cases start the installed CLI twice in
tmux, review the fixture hook once and check both replies in the transcript.

- `chatgpt` uses a synthetic native session and a loopback TLS server
  reached through the real egress tunnel. The fixture checks the ChatGPT
  account and bearer token with an unrelated API key in the environment.
  The native cases send synthetic rate-limit headers and verify both
  percentages and reset times through the installed CLI's rollout.
  Use `-run '^TestContract$/^chatgpt$'` for this case alone. Real browser
  sign-in, device login, token rotation and billing require a separate
  operator-authorized check.
- `workspace` runs the same native contract with a named subscription
  and a workspace UUID in the synthetic login. The mixed node runs two
  independently signed-in workspace fixtures through adoption and restart.
- `edit` and `edit-api` launch subscription and API profiles with workspace writes.
  Each builds pao and runs its real hook and gate over a private socket.
  A synthetic provider requests seven native patches in one turn. Check
  that only the allowed file is created. Inspect the rollout for denial
  by policy, a target outside the workspace, a malformed gate reply, a
  timeout, a stopped gate and an unavailable hook executable.
- `shell` and `shell-api` require Linux sandbox support, make and Python 3.
  A native patch creates the input to an exactly authorized `make test`.
  The test reads that input and writes the result in the workspace.
  It checks for absent agent and provider keys, rejects access to the
  synthetic login or private fixture file and verifies that an outside
  write fails. The same turn exercises a denied command, a different
  make target and the four gate failure cases above.
- `skills` and `skills-api` launch read-only commands on Linux. Install
  `zstd` to inspect compressed requests. The first request must include
  the role and skill index in `AGENTS.md` and omit the skill body. A gated
  read retrieves the user's override. An exactly approved `touch` fails
  inside the native sandbox and the hook blocks a patch. The daemon test
  `TestCodexDraftDeliversTagSkills` covers template selection, tag-based
  delivery, revocation and preservation of the role.
- `report` and `report-api` exercise native tool discovery with two local
  MCP tools. Only the allowed `report_task` call reaches the server. Pao
  denies the second report. Codex requires approval for the unrelated
  tool on a different MCP server even when the pao hook permits it.
- `exclude` and `exclude-api` use zstd to inspect native tool declarations
  with conflicting project settings. Seven excluded calls must return
  unsupported and a subsequent allowed patch must succeed. The
  `exclude-control` case verifies that image viewing, planning and
  questions appear without exclusions. The mixed node checks inherited
  exclusions and an empty override through adoption and restart.
- `compact` and `compact-api` run the shared compaction watcher on a
  deliberately tiny context window. Install zstd for compressed requests.
  The watcher types `/compact` through tmux while the control plane holds
  another delivery. The native ChatGPT fixture returns a compaction item.
  The custom API provider answers the CLI's summarization prompt. Both
  must report completion, send the held message once with the checkpoint
  and replay exactly two user messages and two replies. The shared
  gauge tests cover a completion marker followed by usage and turn-end
  records between polls, stale markers and timeouts.
- `direct` gives the CLI a generated API key for a local HTTP server.
- `injected` gives the CLI the placeholder and trust bundle from pao's
  open egress proxy. The proxy maps `a.test:443` to a local TLS server
  and refuses other upstream destinations. The server requires the real
  fixture key in the bearer header. The test checks a successful injection
  for the tagged agent on each launch.

Run `-run '^TestConfiguredTools$'` with zstd installed to check the
authenticated pao MCP server in both billing modes. The test substitutes
a local upstream, applies the native exclusions above, grants search by
tag and checks discovery, identity and forwarding.

After one authorized query completes, the fixture replaces the stateful
MCP handler at the same address. It closes the old sessions and restores
the agent token in a fresh store. With Codex 0.179.0 the old session ID
gets HTTP 404. The native client opens a fresh session in the same tmux
pane and the replacement server answers for the expected agent. Each
upstream must receive its own query exactly once. Check both results in
the rollout, then denials at the hook and service, an unanswered approval
and a tag revoked after discovery. The listener stays up throughout.
This checks lost session state between calls. It does not cover a network
outage or recovery of an interrupted tool call.

Run `-run '^TestConfiguredSchedule$'` with zstd installed to check
recurring work with private and shared ChatGPT logins and an explicit
API profile. The shared case checks the service login link before the
first task. After the initial hook review,
the test advances the trigger clock in one-hour steps. It checks a
single assignment per firing, authenticated `running` and `done`
reports from the assignee, an edit denied by the hook and a permitted
file in the same workspace for the first two tasks.

On the third task the model endpoint returns HTTP 401 after the allowed
edit and before the completion report. Both subscription cases check that
Codex attempted renewal against a local issuer that refused it. The
shared case also checks that the turn notice identifies an authorization
failure without disclosing the provider diagnostic.
All three turns must share one rollout. The third must record a terminal
error, preserve the edit and leave the task assigned and `running`.
Two passes of a fresh dispatcher must leave the saved report unchanged
without another delivery. This replaces the dispatcher only. The test
keeps the same task service and live pane. It then matches the authenticated
MCP report to the failed turn on the primary rollout and checks that the
task log gains a warning. A separate daemon test uses a simulated CLI and
a real MCP client to check that the match survives adoption of a tmux pane.

The trigger engine, dispatcher, tmux, Codex CLI, gate and task service
run locally. A test fleet connects the dispatcher to the control plane
with one unmetered candidate. The model responses and credentials are
synthetic. This case does not measure login lifetime or start a one-off.

To run just the proxy case, use `-run '^TestContract$/^injected$'`.
None of these cases needs a paid account. These tests cover CLI and proxy
interoperability. They leave live provider access, service configuration
and confined networking to deployment checks.

For Claude Code, use a test account with onboarding complete. Skip these
commands if it is unavailable. The first records trust for temporary
directories in the CLI's state. The second makes a billable model call
and checks transcript replay.

```sh
go test -tags contract -count=1 -v -run '^TestContractTrustQuestion$' ./internal/backend/claudecode
go test -tags contract -count=1 -v -run '^TestContract$' ./internal/backend/claudecode
```

## Live ChatGPT subscription acceptance

Run this only with the operator's authorization for each account, model
usage, sign-out and service restart. Each probe consumes subscription
allowance. Without authorization, record all live rows as skipped.
The installed CLI contract above remains the default offline check.

Use a dedicated test node with its own loopback `listen` address. The probe
uses the address from `PAO_LIVE_CONFIG`. If another service runs on the
same host, choose a distinct port and set `PAO_URL` to the test node’s
HTTP URL for the manual pao commands. Use the same checkout and OS user
as the test node and a private, unrecorded terminal. Follow
[the named workspace setup](../multi-runtime.md#assign-named-chatgpt-accounts)
with a fresh workdir per agent. Use only disposable test conversations.
Remove API keys, proxy key injection, provider overrides and access-token
overrides from the service, tmux server and test environment before launch.
Use the test node’s operator token through `PAO_TOKEN`. Keep shell tracing off.
Never paste login output, codes, credentials, config, rollouts, account
details or terminal captures into a report. Leave native refresh to Codex.

Run the following probe from the repository root after each step. Set
`PAO_LIVE_CONFIG` to the absolute path of the running node's config.
Replace `research` with the authorized agent name. Keep authorization
scoped to the single invocation. The probe checks the local backend and
workspace binding, private login and hook readiness, sends one random
challenge per agent through pao, then checks each active rollout for
exactly one matching assistant reply and no other agent's challenge.
A passing probe covers the exchange only. Verify each row's other
conditions separately.

```sh
PAO_LIVE_CONFIG=/absolute/path/to/pao.yaml PAO_LIVE_AGENTS=research \
  PAO_LIVE_SUBSCRIPTION=authorized \
  go test -tags contract -count=1 -v -run '^TestLiveSubscription$' ./internal/backend/codex
```

| Step | Operator action and required observation |
|---|---|
| Browser | Run `pao agent start research` with a fresh home. Expect a login instruction. Run it privately without `--device-auth`, preserving the home and workspace option. Verify ChatGPT with `login status` in that home. Start again and review the hook through `pao attach research`. Run the probe. |
| Agent restart | Run `pao agent restart research`. Verify a new session starts without signing in again. Probe it. |
| Daemon adoption | Record the pane PID privately through tmux's display-message command with format `#{pane_pid}`. [Restart the service](../running.md) with tmux preserved. Verify the same PID and running agent, then probe again. |
| Headless and reauthentication | Stop the test agent. Use the same private home and file store for `codex logout`. Verify start fails and `pao agents --all` gives the correct workspace and home. Run that command with `--device-auth` privately. Start again and probe. Verify the diagnostic clears. If browser login is unavailable, begin with device login and repeat after logout. |
| Concurrent isolation | Start a second independently signed-in agent in a different workspace. Check each selected workspace privately. Run one probe with `PAO_LIVE_AGENTS=research,second` while both agents run. |
| Confined egress | On a [confinement-capable host](../permissions.md), set the disposable agent to auto before restart and leave the profile pass list empty. Verify `pao agent mode research` reports no fallback to ask. Probe before and after daemon adoption. Verify the proxy permits the subscription hosts and a public test destination, refuses a private address, and logs successful connections with the agent, run, host and port. Restore the original mode and restart. |

Stop test agents and sign out of disposable homes when finished. Retain
only the pao revision, Codex, tmux and Go versions, and a pass, fail or
skip with a non-sensitive reason per row. Mark unavailable browser,
device login, second workspace or confinement checks separately. A failed
exchange on an available setup is a failure.

Initial verification at base `358f6ae` used Codex 0.179.0, tmux 3.4
and Go 1.26.2 on Linux. Local synthetic contracts and selection and
reply checks passed. All six live rows were skipped because no account
use was authorized.

## Adding a runtime fixture

Add a profile initializer to the mixed node's fixture map and install a
local stand-in executable in the test's temporary PATH. Have it reach the
ready pattern and echo the pasted line in the runtime's native transcript
format. Use a separate workdir for each instance. Keep the existing
lifecycle assertions shared. Supply the runtime's native request and
reply format in the gate test if it differs from the Bash envelope.
Exercise unsupported requirements with a launch refusal. Put tests that
require the installed CLI behind the `contract` build tag in its adapter
package and document the account, cost and skip conditions here.

## Subscription provider experiment (#596 and #597)

This Linux-only experiment runs the installed interactive CLI through
the tmux driver and PAO’s egress proxy with a loopback TLS Responses
fixture. It uses random synthetic bearer values and needs no account. It requires bubblewrap
and unprivileged user namespaces. It skips hosts with an existing
`/etc/codex` to preserve administrator policy.

```sh
go test -race -count=1 -tags contract,spike -v -run '^TestPlanProviderTmux$' ./internal/backend/codex
```

The test adapts the [ChatGPT plan provider settings](https://developers.openai.com/siwc/token-sharing-open-source/codex-app-server)
to the interactive CLI. Each agent receives a placeholder in its own proxy environment. The
upstream waits for both workers to send distinct challenges with the
original bearer. It rotates the shared synthetic credential before
returning a tool call. Each CLI must report the managed hook's denial
and receive its own final reply. Both follow-up requests and a second
user turn must use the replacement. The test checks the pane PIDs,
conversation history, per-agent proxy fills and absence of both bearer
values in launch arguments, supplied environment, config and rollouts.
The pair is destroyed and recreated with fresh homes starting from the
replacement credential.

This demonstrates request-time injection across a credential change.
The fixture rotates a value in memory. It does not refresh an OAuth
grant, prove the provider will accept this client, or enforce production
endpoint and user restrictions. See #598 for the authorization decision.

Observations with Codex 0.179.0 and tmux 3.4 on Linux:

- Fresh user hooks stopped for review. A disposable mount namespace with
  [managed hooks](https://developers.openai.com/codex/hooks/) allowed
  unattended startup and enforced the test denial. The fixture never
  accepts a prompt or writes a trust hash.
- The existing profile fixture's gpt-5.4 model setting emitted top-level
  function declarations. The gpt-6.1-sol catalog entry emitted
  `additional_tools`, matching the [preview tool format](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations).
  The fixture checks selected fields only. Model entitlement is untested.
- Production readiness still requires per-home hook trust. The experiment
  uses the terminal ready pattern and checks managed hook execution after
  sending a synthetic challenge. A production design must verify policy
  before delivery and preserve the PAO gate. This test exercises neither
  production provisioning nor security isolation between untrusted agents.

Live sign-in, user consent, plan billing, usage limits, credential renewal,
owner isolation and continuity across expiration remain unverified. Keep
the live subscription test separate. It uses native Codex login and cannot
validate this OAuth provider.

### Offline sign-in evidence (#604)

Check a redacted record locally. This command makes no provider calls.
It does not authorize or start a trial.

```sh
PAO_SIGNIN_EVIDENCE=/private/path/to/observations \
  go test -count=1 -tags contract -v -run '^TestSignInEvidence$' ./internal/backend/codex
```

Use one chronological file per owner and subscription across all homes.
Each line contains an RFC 3339 timestamp, a space and one event name.
Keep identity, versions and redacted causes in separate private notes.
Never include credentials, prompts or raw logs.

- Start with `setup` for the initial interactive sign-in. Record every
  further required interactive sign-in as `required`, including setup of
  additional homes. Two less than 30 elapsed days apart fail the check.
- Record successful unattended turns as `normal`. The first and last
  must span at least 31 elapsed days. Record `logout` and `revoked`
  separately. Either interrupts the observation for manual review.
- End with `complete` only after checking coverage and reconciling all
  homes. Exclude synthetic tests and forced refresh experiments.

The check cannot detect omitted events or prove normal usage between
samples. Review the underlying timeline, consent, entitlement, billing,
renewal and lifecycle evidence independently before a release decision.

### Live native login reuse (#596)

On 2026-12-22 (Europe/Berlin), an operator-authorized Linux test used
Codex 0.179.0 and tmux 3.4. This separate experiment exercised the
interactive CLI directly. It did not use the synthetic provider above.

Two sessions each had a fresh home, workdir, rollout directory and
process namespace. Each saw the same existing native login through a
read-only file mount. The environment was cleared, ChatGPT login was
required, and the managed hook denied tool use. The test blocked the
native refresh host to avoid rotating credentials from a disposable
home. Both agents received distinct random challenges before the
harness waited for either answer. It destroyed the pair and repeated
with two fresh sessions.

All four replies matched exactly. No rollout contained its peer's
challenge. No interactive sign-in was required. The source login file's
inode, size and modification time stayed unchanged, and the CLI still
reported ChatGPT authentication after cleanup.

This proves reuse during one valid session. It does not establish a
30-day login interval, refresh across expiry, plan accounting, or PAO
recipe support. Read-only mounts expose credentials to processes that
can read them. Do not use this experiment as a credential distribution
design for untrusted agents.

### Native refresh inspection (#596)

A second authorized run on 2026-12-22 used the same Linux, Codex and
tmux versions. The existing Codex login was the only writer. A native
Codex app-server process issued one [account/read request with
refreshToken enabled](https://developers.openai.com/codex/app-server/).
The two interactive CLI sessions retained read-only mounts and could
not contact the refresh host. No API key was provided.

| Live observation | Result |
|---|---|
| Two concurrent workers before refresh | Both exact replies received |
| Native renewal | Same account, new login file inode, current last_refresh and mode 0600 |
| Same workers immediately after renewal | Both replied, but both mounts still referenced the old inode |
| Destroy and recreate both workers | Both mounted the new inode and replied without sign-in |
| Cleanup | Login still recognized, no test tmux servers or temporary homes left |

All six challenges matched with no cross-session challenge in the
rollouts. This did not wait for natural expiry. A successful turn
immediately after renewal cannot establish that the worker has loaded
the new access token. A single-file bind mount keeps the previous inode
when Codex [atomically replaces its login file](https://github.com/openai/codex/blob/def35dcf1e9d26e96d542cbe87d9db15d088cb6b/codex-rs/login/src/auth/storage.rs#L367-L385).

The following **synthetic** contract uses a local OAuth endpoint and
rejects the old bearer with HTTP 401 on a second turn. No real login
is needed. It models what each process sees via its credential path.

```sh
go test -race -count=1 -tags contract,spike -v -run '^TestSubscriptionRotation$' ./internal/backend/codex
```

- **single-writer** refreshed once, persisted both replacements,
  completed the turn and used the saved login after restart.
- **updated** saw a replacement at the same path and completed the
  turn with the new bearer without a separate refresh.
- **pinned** still saw the old file and tried to refresh after rejection.
  The fixture rejected reuse. This is a negative control.

In a separate local concurrency experiment, two independent Codex
app-server processes shared one synthetic login directory. Both requested
refresh at once. The mock token endpoint held the first response for up
to four seconds to detect overlap, accepted one exchange and rejected
reuse. In three out of three runs both processes submitted the same
synthetic refresh token before the first response. The replacement was
saved. This tests concurrent requests, not the live provider's policy.

Do not deploy single-file mounts for long-lived workers or allow
independent workers to rotate one grant. A deployment needs one refresh
owner and a way to update or resume existing sessions without exposing
refresh credentials to workers. The native CLI experiment establishes
neither a minimum login interval nor third-party OAuth authorization.

### Shared server isolation (#598)

Linux, Codex 0.179.0, tmux 3.4. Two native remote TUIs ran in
separate mount namespaces with different working directories, private
client homes and no client networking. Only the server side mounted
the operator's existing native login read-only. Each workspace had a
different random note and each live conversation had a different
marker. Neither client had a local mount of its peer's directory.

Compare one server seeing both workspaces with two servers each seeing
only its own workspace, home and Unix socket directory. From Beta's
client namespace, use a test RPC client on Beta's socket. Check Beta's
own note and history as positive controls. Separately ask Beta's model
to read Alpha's disposable note with a shell command.

| Check from Beta | Shared server | Separate servers |
|---|---|---|
| Read own note and history | Matched | Matched |
| Read Alpha's note via fs/readFile | Matched | No match |
| List threads and read turns | Both markers in their respective threads | Only Beta |
| Read Alpha by known thread ID | Alpha's turns | No turns returned |
| Read Alpha's note through the model's shell | Matched | File absent |

The shell comparison used the installed code-mode helper. Earlier
attempts without it failed before execution and were discarded.
The history check demonstrates client authority. It does not show
that a model automatically receives another thread's contents.

### Shell snapshot inspection (#598)

Linux, Codex 0.179.0, tmux 3.4. Two isolated app-servers used a local
Responses fixture with synthetic ACCESS_TOKEN values. A single native
test process refreshed against a mock issuer. Restart both servers
between turns with the replacement and reconnect the existing TUIs.
Verify the expected bearer at the fixture and scan both temporary
trees for the synthetic markers before cleanup.

With default snapshots, both servers wrote their original and renewed
access tokens into shell_snapshots scripts. With shell_snapshot and
shell_snapshot_v2 disabled under features and ACCESS_TOKEN excluded
under shell_environment_policy, three consecutive runs resumed both
threads and found neither token in scanned files. Those changes were
tested together. This does not establish process isolation or indicate
that native login credentials appeared in snapshots.

### Native reader renewal (#598)

Linux, Codex 0.179.0. Two native stdio app-servers used separate homes.
The first had a writable synthetic file login. The second had a
read-only bind mount of that file. Issue concurrent account/read calls
with refreshToken enabled. The loopback issuer holds its first response
for up to one second and rejects reuse.

- In three of three runs both servers submitted the same refresh token
  before the first response. File permissions alone allow this race.
- In three more runs, direct the reader's test refresh URL to a separate
  rejecting handler. Only the writer reached the mock issuer and saved
  the replacement. Stop the reader, recreate its mount and process,
  and repeat its refresh request against the rejecting handler. The
  handler saw the old marker before restart and the new one afterward
  in all three runs.

The URL override simulates denial. It is not a security control.
The reader server can see refresh material. This test did not verify
tool confinement, real endpoint enforcement, live expiry or thread
recovery during native renewal.

### Native terminal over a local app-server socket (#598)

Run the remote variant with the same prerequisites as the subscription
provider experiment above, plus the `script` utility for a pseudo-terminal.
It builds the real pao CLI and uses synthetic credentials exclusively.

```sh
go test -race -count=1 -tags contract,spike -v -run '^TestRemoteTmux$' ./internal/backend/codex
```

With Codex 0.179.0 and tmux 3.4 on Linux, each agent has its own
`codex app-server --listen unix://PATH` and a stock
[`codex --remote unix://PATH`](https://developers.openai.com/codex/cli/reference/)
inside its tmux pane. The app-server opens no TCP listener. The fixture
gives each pair its own private backing directory because this release
creates a symlink from the requested path to a socket under a reserved
per-user directory. Both processes must see the same target.

The test runs two agents concurrently in each of two modes.

- **Direct** gives the synthetic bearer to the server process only.
  After two completed turns a replacement server must send a new bearer.
- **Proxy** gives the server a placeholder. The existing egress fixture
  rotates the bearer during the first turn and requires the new value
  through a subsequent server restart.

For the first agent the original terminal reconnects to a replacement
server at the same path. For the second, the test also kills the terminal
and launches a fresh one with `resume` and the exact thread ID. In both
cases it runs `pao attach`, types a third message, checks that the terminal
renders the reply and detaches. The same rollout must contain the original
challenge and the new reply. The test selects a separate window before
each attachment. The local daemon resolves the original window and
pane for the real attachment command. The trial checks the tmux
client’s read-only flag on the initial visit and confirms that later
attachments allow input. The operator gets a 404 before the grant and after
revocation. A grant for one agent leaves its peer inaccessible. Detaching
preserves the pane ID and process. The fixture still starts the servers
and terminals separately. This checks access at attachment time and
does not exercise daemon adoption, revocation of an attached client or
restart mid-turn.

The upstream observed `codex-tui` as the request originator. The
[documented subscription integration](https://developers.openai.com/siwc/token-sharing-open-source/codex-app-server)
uses stdio and supplies the registered application's identity at
initialization. A working terminal over a Unix socket does not establish
equivalent attribution, consent, billing or credential isolation. No
provider login or real OAuth renewal occurs in this test.

### Native login and worker replacement (#608)

**Warning for operators.** Treat anyone with access to the app-server
socket and any code the agent runs as trusted with the native login.
A build script or dependency could read credentials and potentially
use the owner's account. Use only trusted local work for this experiment.
A fresh home keeps prior conversations separate but leaves the mounted
login readable.

Run on Linux with the prerequisites above, including `codex` on PATH
and Python 3 under /usr. Also set PAO_TEST_CODEX_BIN to the absolute
path of the installed native Codex executable, since the
minimal mount namespace does not include the package manager's launcher.
The test skips if the variable is missing. Use verbose output to see
the access checks. A passing test means the experiment completed.

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/codex \
  go test -race -count=3 -tags contract,spike -v \
  -run '^TestNativeIsolation$' ./internal/backend/codex
```

The test generates a private synthetic ChatGPT file login and runs a
loopback provider requiring its bearer. A stock remote TUI in tmux
initiates the original turn. A managed PreToolUse hook records execution
and permits the fixed shell check. The tool reports access flags only.
A separate test client on the same socket compares RPC results in memory.
The socket check measures the authority of a connected client. It does
not establish that a normal terminal command exposes the login.

The original run configured `sandbox_mode="read-only"`, which permits
reads across the visible filesystem. The writable version below uses
`sandbox_mode="workspace-write"` and `approval_policy="never"`. The
fixture requests a fixed edit to a Python function, checks the changed
source on disk and requires a successful unit test. This checks tool
execution without a live model. Neither run independently verified
activation of the inner Codex sandbox or tested a read-restricting
policy. The socket client check is independent of the shell mode.

Writable results across three runs with Codex 0.179.0 and tmux 3.4

| Check | Result |
|---|---|
| Own note, managed hook and authenticated reply | Verified |
| Unattended source edit and unit test | Passed |
| Shell opens synthetic login with workspace-write configured | Yes |
| Shell sees the advertised socket or unmounted host marker | Neither |
| Socket client reads the exact synthetic login | All three server configurations |
| Replacement reusing the home lists, reads and resumes original thread | All three operations succeeded |
| Fresh home with only the login mounted read-only | Thread absent from list, known-ID read and resume failed |
| Listener after forced server shutdown | No longer accepted connections |
| Synthetic token markers outside the login in scanned homes and workdirs | None found |

The replacements use new server processes, workdirs and socket directories.
History checks use the original recorded thread ID and reply marker.
The scan covers regular files present during each check, including
rollouts, logs and any snapshots. The experiment does not establish
permission reset for every tool, daemon crash recovery or live renewal.
The managed hook recorded execution. It did not prevent login access.
Track the trusted-owner warning and remaining release gates in #598.
This fixture does not enable a production profile.

### One native writer with confined readers (#609)

Use the #608 prerequisites and a Linux host supporting PAO's
unprivileged network namespaces. Both agents run native Codex
app-servers with private Unix sockets and separate tmux clients.

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/codex \
  go test -race -count=3 -tags contract,spike -v \
  -run '^TestNativeRenewal$' ./internal/backend/codex
```

The test builds pao and runs each server through `egress-exec`.
Codex uses its built-in provider and native renewal URL. Test-only
resolvers map the simulated routes to numeric addresses and test dialers
connect only to local TLS fixtures. PAO
passes the encrypted connections through without injecting credentials.
Under these fixture routes the writer can reach chatgpt.com and
auth.openai.com. The reader can
reach only chatgpt.com. Its private home has a read-only bind mount of
the writer's synthetic login file.

Each inference fixture waits for the other role to use the old bearer
before returning simulated expiry. Both roles must have completed a
turn before this barrier. After expiry the reader must try to resolve
the issuer before the test makes any explicit retry probes.

Results from three runs on Linux with Codex 0.179.0 and tmux 3.4

| Check | Result in each run |
|---|---|
| Initial authenticated inference and simultaneous expiry | Both roles |
| Successful token exchanges across one generation | Exactly one |
| Writer recovery | Login inode replaced and same thread continued |
| Reader renewal | Issuer lookup observed and two tunnel probes denied |
| All fixture destinations resolve to loopback | Both hosts denied |
| Missing socket argument | Refused before the child ran |
| Reader fallback probe to api.openai.com | Denied |
| Restart reader with a new mount and resume by exact ID | First answer retained and new turn authenticated |
| Synthetic access and original refresh markers in rollouts | None found |

**Production limitation.** Since ADR 0125, public destinations pass
by default. The profile pass list cannot restrict renewal to one writer.
This test maps unavailable routes to loopback and checks that the
proxy rejects those inward connections. It counts reader issuer lookups
and checks refusal separately with explicit CONNECT probes. It does
not establish production isolation. Keep this reader and writer split disabled.

The reader's expired turn was interrupted. The test sent a new prompt
after resume and never automatically replayed the old one. Production
reconciliation, reader restart orchestration, writer handover, live
subscription eligibility and the 30-day target remain unverified.
The trusted-owner credential warning in #608 still applies.

### Confined renewal during a writable task (#611)

Use the #609 command with `-run '^TestNativeConfinedReload$'`.
The two native app-servers and their tmux clients have separate homes,
workspaces, sockets and threads. Each server sees a private home with
a link to a shared synthetic login directory. The reader sees that
directory read-only. The writer holds the fixture's exclusive lease.

Before starting the reader server, a probe in its namespace checks
that the login is readable and cannot be written. A direct TCP
connection to the host fixture's loopback address must be refused.
The probe then runs the server in place. The #609 synthetic routes
control the proxy connections separately.

After an initial turn in each pane, the reader uses an exact PAO gate
approval to copy source into `result.py` and run `make test`. The
model rejects the build result and a writer request with 401. The
issuer withholds the replacement until the reader has tried to reach
the renewal host twice. The test checks that both original threads
finish, the reader returns the original build result with the new
login, the writer keeps its lease and the login inode changes.
One gate decision, one successful build marker and one exchange
are required. The source change must stay in the reader's workspace.

This trial relies on synthetic routing and a responsive writer.
It does not enforce per-role destinations in production, establish
how long the reader will retry or test writer loss. The shared login
remains readable by trusted worker processes. ADR 0123 still applies.

Run `-run '^TestNativeTwoReaders$'` to add a second active reader.
The model waits for all three workers to submit requests with the
original login, including a completed build result from each reader.
The issuer waits for two denied renewal attempts from **each** reader
before releasing the writer's only replacement. Each reader has its
own gate, egress route, tmux pane and workspace. The test checks one
approval and one build per reader. Replay must yield exactly that
worker's two prompts and two answers in the original thread.
The same synthetic routing and trusted-worker limitations apply.

### Writer exit with a completed build awaiting acknowledgment (#611)

Use the #609 command with `-run '^TestNativeWriterExit$'`. The fixture
holds the reader's second renewal connection attempt while the writer
is stopped. It checks that the writer's lease was busy before shutdown,
then acquires and holds the lease before allowing the reader to continue.
No replacement writer starts. Both cases require one issuer request,
one gate decision, one successful build marker and separate workspaces.

| Writer exit point | Expected reader outcome |
|---|---|
| After the issuer receives the grant, before a response | The original login inode remains. The reader's transcript reports one failed turn and the same thread reports `systemError`. The normal idle check rejects it even though the reported account still matches. |
| After replacement and a successful writer turn | The login inode changes. The same reader thread finishes with one accepted build result and returns to idle. |

An unchanged file cannot establish whether the provider consumed the
grant. The test stops there without resubmitting it or replaying the
build. This synthetic trial does not implement production takeover,
sign-in recovery or a guarantee about retry timing.

### Writable tools with a native login deny rule (#620)

Use the #608 prerequisites and the `script` utility for a pseudo-terminal.
This opt-in experiment uses disposable homes and synthetic credentials.

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/codex \
  go test -race -count=3 -tags contract,spike -v \
  -run '^TestNativePermissions$' ./internal/backend/codex
```

Compare two [native permission profiles](https://developers.openai.com/codex/permissions)
inside the same type of restricted mount namespace. Both grant read
access to the visible filesystem and write access to the disposable
workspace. Only the rule for the synthetic login changes, from `read`
to `deny`. The shell searches for a fixed nonsecret marker and reports
only the outcome. A separate client checks file access on the private
server socket. The real pao attachment command uses the same local
daemon and grant checks as the remote tmux test above. Hosts with existing
administrator policy are skipped.

Three paired runs on Linux with Codex 0.179.0 and tmux 3.4 gave the
same results.

| Check | Read | Deny |
|---|---|---|
| Shell found the login marker | Yes | No |
| Client could read the synthetic login via RPC | Yes | Yes |
| Unattended source edit, unit test and managed hook | Passed | Passed |
| Attach and detach from the native terminal | Passed | Passed |
| Shell saw the advertised socket or peer marker | No | No |
| Replacement could resume old history with a reused home | Yes | Yes |
| Replacement could resume old history with a fresh home | No | No |

The difference supports using a targeted deny rule to limit shell
reads while retaining writable coding tasks. It does not establish
protection across every tool or an untrusted workload. The
[0.179.0 filesystem RPC implementation](https://github.com/openai/codex/blob/def35dcf1e9d26e96d542cbe87d9db15d088cb6b/codex-rs/app-server/src/request_processors/fs_processor.rs#L68-L78)
reads in the server context without applying the tool sandbox.
The client result is logged separately so that a test pass cannot
establish client isolation. Keep socket access privileged and retain
the trusted-owner warning. This experiment does not change ADR 0123
or authorize concurrent use of a shared login.

### Serialized native workers (#624)

Run the [renewal fixture](#one-native-writer-with-confined-readers-609)
with util-linux flock on the host and Python 3.9+ in the namespace.

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/native/codex \
  go test -race -count=3 -tags contract,spike -v \
  -run '^Test(NativeSerialized|QueuedFixtureLease)$' ./internal/backend/codex
```

The server inherits an exclusive directory lock through exec. The
directory is stable across worker homes and independent of auth.json.
A competing lock command must return conflict
status 75 without running its payload before and after the simulated
expiry and again after the tmux client exits. The native server replaces
the login inode during its single exchange.

After killing the launcher, the harness waits for the same lock before
moving the synthetic login into an empty home on the same filesystem.
A new server and tmux client must complete a fresh two-message thread
with a different ID using the renewed login. Both transcripts are
checked for fixture tokens.

#### Continuous handover (#626)

The host acquires the lock before the no-replace rename and passes
the open directory descriptor through a one-shot Unix socket in the
worker's private socket directory. The receiver inherits it into Codex
through exec. Only the lock descriptor crosses this channel. Contenders
are probed on both sides of the move, after the host closes its copy,
and while the successor serves turns. TestQueuedFixtureLease checks
that an unread descriptor keeps the lock until the receiver disconnects.

This advisory lock assumes cooperating processes and a trusted receiver.
The fixture supplies the directory and starts the client only after the
handover socket is gone. Production needs verified owner and subscription
identity, authenticated handover and recovery after interrupted moves.
This test does not exercise daemon adoption, revocation or live usage.

#### Interrupted handover (#599)

Run the command above with `-run '^Test(NativeInterrupted|InterruptedLoginMove)$'`.
TestNativeInterrupted releases the lock after a completed rename to
simulate launcher failure before the successor starts. Under a new
lock, the fixture accepts only the expected private, single-link file
at one of the two locations. The successor must still finish a turn
without another exchange. TestInterruptedLoginMove exercises missing,
ambiguous, substituted and unsafe files.

The harness retains file metadata in memory and controls both homes.
Inode equality cannot authenticate an account or detect an in-place
edit. Durable recovery and fencing of untrusted peers remain open.

#### Explicit logout after renewal (#685)

Run the serialized worker command with `-run '^TestNativeLogout$'`.
The app-server receives an explicit `account/logout` after two completed
turns and one synthetic refresh. The local issuer checks that Codex
attempts to revoke the replacement refresh token exactly once. It
returns HTTP 200 in one case and HTTP 503 in the other.

With Codex 0.179.0 both cases returned an empty success object.
`account/read` reported no account and the login file was absent.
The worker failed the admission check. The server still held the
exclusive lease after logout and after the tmux client exited.
Once the server stopped, the fixture recovered the lease and refused
to transfer the missing login to the next home.

Local logout alone cannot confirm provider revocation. Keep dispatch
paused on uncertain ownership. Ordinary worker teardown preserves the
login. This test uses no live account and does not exercise withdrawal
during a running command.

#### Project settings and skills in the PAO namespace (#601)

Run the offline discovery check on Linux with user namespaces and the
native CLI. The probe refuses to overlay an existing administrator policy.

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/native/codex \
  go test -race -count=3 -tags contract,spike -v \
  -run '^TestNativeRecipeSettings$' ./internal/daemon
```

The test takes the Codex adapter's project settings for an assigned home
and passes them through the daemon's provisioned mount path. It substitutes
a local app-server inspection command for the interactive client. It makes
no model request and uses no login. The unmasked control discovers a
repository MCP endpoint and skills in both `.codex` and `.agents`.
For both registered tasks and manually spawned temporary agents,
`config/read` with the mounts must show PAO's endpoint and exclude the
repository endpoint. A forced `skills/list` scan must omit both repository
skills. The driver names the extra directory to cover only for recipes.
The adapter also renders a managed hook into a namespace-only policy.
The probe checks `hooks/list` for exactly that blocking hook and rejects
the same response under another working directory or a changed gate
command. The host policy directory must remain absent. The unmasked
control must fail this gate check.

While the process runs, the daemon checks that its policy is the staged
file on a read-only mount with the expected contents. The same check
must fail before launch, after exit, for a different path and for a
one-byte change. The probe covers discovery at the workspace root.
The adapter still rejects provisioned launches.

#### Managed tools after replacement (#601, #610)

Run these Linux tests with the prerequisites above. They use the
installed Codex CLI, tmux, make, Python 3 and the locally built pao binary. All
subscription traffic terminates at the synthetic provider.

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/native/codex \
  go test -race -count=3 -tags contract,spike -v \
  -run '^Test(WorkerPreflight|WorkerSkills|NativeProjectSkills|ManagedGatePreflight|NativeSerialized|NativeInterrupted|NativeTaskGate)$' \
  ./internal/backend/codex
```

The worker gets an isolated home and a writable project. The tool
sandbox has minimal system reads, read access to the native executable,
write access to `/work` and networking disabled. Empty read-only mounts hide the project's
`.codex` and `.agents` directories, including a conflicting project setting
that disables shell tools. A networkless control server without a login
discovers a distinct fixture skill under each unmasked directory. The
worker checks `skills/list` with `forceReload` before opening tmux and
again when inspecting completed turns. Only system skills under the
fresh home's bundled skill directory are expected. Discovery errors,
plugin skills and project or user skills fail the check. This covers
native discovery at `/work`. It does not prevent explicit file reads by
authorized commands or test discovery under other working directories.

Before opening the tmux client the test calls
`hooks/list` for `/work`. It requires one enabled, synchronous, managed
PreToolUse command matching every tool, with the expected source, command
and timeout. Missing metadata, warnings or errors stop the test.

The fixture checks the synthetic user and workspace through
`account/read`. It inspects `config/read` for the expected provider,
login method, shell settings and filesystem and network permissions.
The project and system configuration layers must be empty. No plugins
or MCP servers are expected in this fixture.

On a fresh start the server must report no threads and pao must find no
rollout. After each completed turn a new inspection connection checks
the same socket path and inode, managed hook, configuration and identity.
The single idle thread from `thread/list` must match the rollout ID and
path found by pao. The old binding must reject the successor socket even
though the successor has the same owner. Synthetic response tests also
cover a different member of the workspace, extra grants, unexpected
configuration, incomplete history and a busy thread.

The command invokes `pao hook --backend=codex` against a private gate
socket. The gate uses the existing exact command rules with no operator
available. Task ownership alone never authorizes a shell command. The
fixture stores the approved command components before launch. The
successor must report the expected tool outcome in its rollout and
produce the corresponding filesystem effect.

| Case | Expected result |
|---|---|
| TestNativeSerialized | The approved command copies a Python implementation into place and runs `make test` unattended |
| TestNativeInterrupted | An explicit deny overrides the remembered permission |
| TestNativeTaskGate/changed-argument | Changing the source file requires fresh permission and leaves no output |
| TestNativeTaskGate/gate-unavailable | An unreachable gate denies the write |

The Python test checks the result and verifies that the login file,
gate socket and app-server socket are absent from this shell sandbox.
The earlier socket observation in #620 used a broader filesystem
profile. The server itself still has access to the login and socket.

This tests an inspection reconnect with a fixed synthetic owner and
one shell tool. Task ownership, daemon adoption, revocation, every
repository setting source and provider authorization remain unverified.
Production temporary recipes remain disabled.

#### Scheduled one-off handoff (#602)

Use the same prerequisites plus zstd to decode local Responses requests.

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/native/codex \
  go test -race -count=3 -tags contract,spike -v \
  -run '^TestNativeScheduled$' ./internal/backend/codex
```

A due operator schedule creates one task across repeated passes. The
dispatcher requests a temporary worker while the fixture replaces the
previous server after a synthetic credential refresh. The fixture supplies
the worker at the OneOffs interface. The real budget book reserves a
dispatch on an unknown workspace allowance and reopens its state file.
A pass one second before the retry boundary must leave the scheduled
task waiting. At the boundary the dispatcher reserves the next attempt.
Reopening the book after completion or cancellation must still show
that reservation. The clock and provider are synthetic.

The `stale-before-reset` case sends rate-limit headers on the first
worker's final answer. The synthetic provider reports 101.5% usage
for the five-hour window and 15% for the week. A live follower reads
the installed CLI's rollout and must report zero and 85% remaining,
respectively. After reopening the book with a one-hour stale limit, the
dispatcher must still hold the task one second before the five-hour
reset. At reset the next worker runs the scheduled build and reports
completion. The fixture advances the budget clock only.
The dispatcher delivers the brief through the existing tmux driver.

This case adds one authenticated local pao MCP server. Only `report_task`
is enabled and preapproved in the native client. The managed hook and
pao task service still check the request. The shell uses the existing
exact command rules. The test checks the build, native tool discovery,
completion through MCP, transcript replay, archival and harvested code.
Canceling during startup must prevent delivery and leave no rollout or
result file. Both cases check worker removal and token revocation.
The test checks the archived task, harvest manifest and each harvested
file for the original and renewed synthetic access and refresh tokens
and the worker's pao token. This checks what the fixture leaves behind.
It cannot prevent trusted code from writing sensitive data into its output.

This exercises the dispatcher with a test launcher. Production recipe
admission, daemon restart and live subscription behavior remain unverified.

#### Workspace access tokens (#655)

[OpenAI's access-token guide](https://learn.chatgpt.com/docs/enterprise/access-tokens)
covers trusted local automation through the CLI and app-server on ChatGPT
Business and Enterprise. The workspace must permit token creation and
local Codex use. Expiration depends on workspace policy. This route
uses the workspace member's identity and entitlements. It does not
establish availability on personal plans.

Use the Linux prerequisites for the serialized worker tests above.
The test generates a synthetic token. Leave live credentials out of it.

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/native/codex \
  go test -race -count=3 -tags contract,spike -v \
  -run '^TestNativeWorkspaceToken$' ./internal/backend/codex
```

With Codex 0.179.0 each of two successive workers starts in a fresh
home. The native CLI reads the synthetic token from stdin through
`login --with-access-token`. A mismatched workspace must fail without
creating a login. The matching workspace must pass `login status`.
Local HTTPS fixtures supply account metadata, an empty managed
configuration bundle and synthetic model replies. The API host is
outside the worker's allowed destinations.

The app-server must report the expected user, workspace and native
personal access token method with no token requested. The trial checks
the managed hook, separate thread IDs and a gated build in each tmux
session. It checks launcher arguments, captured output, client files,
worker files and rollouts for the synthetic token. The sole expected
storage location is the private native login file, which the test
removes after each worker stops. The build checks that neither that file
nor the token environment variable is visible to the command.

After a successful build, the fixture revokes the token while
the second worker is still running. The next prompt in the same tmux
session must reach the model endpoint, receive a 401 and end in a failed
turn containing only the user message. The worker must make no Platform
API host lookup. After shutdown, a separate native login status check
must fail on a fresh identity request.

This measures local behavior. It cannot verify live entitlements, costs,
permission for a particular workload, cancellation of work already in flight,
or the rolling 30-day sign-in target. The server and node user can still
read the credential. Production temporary recipes remain disabled.

### Memory across disposable Codex workers (#659)

Production decision for Codex 0.179.0 — **keep memory-designating mounts
disabled**. The native reader can use a persisted summary. A disposable
worker cannot rely on automatic extraction of its own task before exit.

Use the Linux workspace-token fixture above with zstd installed.

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/native/codex \
  go test -race -count=3 -tags contract,spike -v \
  -run '^TestNativeMemory$' ./internal/backend/codex
```

Four successive tmux sessions use separate homes, private thread stores,
synthetic credentials and an exact command grant for the build. The
first three get the same disposable folder bound at both `/work/notes`
and `$CODEX_HOME/memories`. This extra bind is a test of the native file
layout. It is absent from the production confinement driver.

1. An ordinary short task runs with generation and reading enabled.
   Its project identifier stays private. No automatic summary appears
   when the worker exits.
2. The approved test target explicitly writes a synthetic fact into
   `notes/memory_summary.md`. A separate native `memories.add_ad_hoc_note`
   call hits the managed hook. PAO rejects the unsupported tool and no
   note file appears.
3. The next worker receives the saved fact on its first model request,
   before executing any command. The private marker from the preceding
   prompt must be absent.
4. A fresh worker without the mount sees neither the folder nor the fact.

The test scans shared files for the credential, private markers, settings
and rollouts. It checks each worker's login, policy, empty initial history,
gated build and final transcript. A synthetic provider verifies delivery
of context. This trial does not measure a model's recall quality.

The pinned [reader](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/ext/memories/src/prompts.rs)
loads the version-specific summary under the private home. The
[startup pipeline](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/memories/write/src/start.rs)
uses the state database. Its [selection rules](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/state/src/runtime/memories.rs)
exclude the current thread. The [idle threshold](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/config/src/types.rs)
defaults to six hours and has a one-hour minimum. Another worker with a
fresh database and no prior rollout cannot extract that task. Extraction
and consolidation can consume additional model requests. No live usage
or billing was measured.

Keep ADR 0116's read-write, path containment, single-folder, writer and
tag-loss checks. The config and daemon mount tests cover those shared
rules. The extra bind in this experiment would need its own revocation
and restart handling. An untrusted writable tree also needs protection
against file substitution and links before a privileged reader consumes
it. A successful explicit write alone does not satisfy native auto-memory.
Do not persist the login, database or session tree to make extraction work.

#### One memory mount and a private link (#661)

Run the same four-worker trial with `-run '^TestNativeLinkedMemory$'`.
Only `/work/notes` is mounted. A link from the fresh worker's
`$CODEX_HOME/memories` points there. The native reader receives
the explicitly saved summary on the next worker's first request.
The worker without the mount receives no summary. Automatic extraction
is still missing and the native note tool is still denied.

A separate test exercises the node's real confinement driver with a
shell probe. It checks both the original session and a simulated daemon
restart that restores the mount record and namespace PID.

```sh
go test -race -count=1 -v -run '^TestMemoryLinkFollowsLiveRevocation$' ./internal/daemon
```

The same process writes through the link and reads through the mount.
A second writer is refused. After tag removal neither path can open the
saved file. Recreating the directory and writing through the link
changes only the disposable working tree. The original file is intact
and the next writer can acquire the mount.

These experiments cover fresh path lookups. They do not revoke open
file descriptors or remove context already delivered to a model.
Keep the existing restart or one-off pause on memory loss. The probe
does not establish safe handling of untrusted memory contents or links
within a shared tree. Configured agents use the single mount and private link described above.

#### Configured Codex memory

Run with the native Codex 0.179.0 binary, Python 3 with SQLite, tmux,
bubblewrap and the other contract prerequisites.

```sh
PAO_TEST_CODEX_BIN=/path/to/native/codex go test -race -count=1 -tags contract,spike -run '^Test(ConfiguredMemory|MemoryExtraction)$' ./internal/backend/codex
```

The confined shell trial checks a seeded private summary and one shared
summary on two separate agents' first requests. The restart trial ages a
disposable thread by a day, serves a synthetic extraction response and
checks the native database for the result. These trials use a local
provider fixture. They do not measure live model quality, billing or
completion of the separate consolidation step.

### One native login and distinct configured agent homes (#702)

On Linux with tmux, bubblewrap, zstd and the native Codex 0.179.0 binary, run

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/native/codex \
  go test -race -count=1 -tags contract,spike -v \
  -run '^TestNativeCommonHome$' ./internal/backend/codex
```

The test starts two independent CLI processes with `--no-daemon` through
PAO's tmux control plane. Both see one disposable native login and use a
loopback provider with synthetic credentials. Each starts in a unique
agent directory with a distinct local `.codex/config.toml`, MCP endpoint
and token. The same writable project is mounted below both directories.
A test-only managed hook writes a marker in that mount and rejects a
tool call in each pane. The fixture pre-trusts both directories and
supplies the launch command in place of production adapter preparation.

Codex can emit extra SessionStart events for background work with no
transcript path. On the pinned CLI, waiting for a persisted event before
sending the first prompt stalled both panes. The fixture delivers the
prompt first. The Codex adapter then binds the one persisted event to
the assigned working directory and exact path below the native sessions
directory. It checks the ID and directory against the primary transcript
header on each lookup. The provider waits for PAO's mirror to stream the
prompt before returning the answer. Replay must match. Both agents launch
again with their previous rollouts still present.

Each launch gets a fresh event file mounted outside the project. The
managed policy adds a SessionStart hook for startup and retains the
blocking PreToolUse hook. The reader waits on the empty file. After it
verifies the primary transcript, it records a digest of the host home,
working directory and relative transcript path beside the mount source.
Replay uses a fresh reader and requires that record. A missing, partial
or mismatched record stops replay. A running reader checks the saved
record again on each lookup and cannot recreate it after removal.

In the shared layout the second pair of panes stays up across three
successive daemon processes. Each daemon gets the two launch paths and
reconstructs the transcript selection from disk. The first two daemons
recover each conversation through the local watch API. Each posts a new
prompt through PAO and checks the reply on both the watch and the normal
message stream. The second also checks that removing the record blocks
delivery and watch access until the operator restores it. The third
starts without one record and must adopt only the other agent. Pane IDs
and process IDs must stay the same throughout.

Both agents use the same synthetic metered workspace. The provider sends
a distinct five-hour reading for each pane and restart, plus a weekly
reading. Each live reply must advance the budget timestamp and expose
the expected balances through the local API. Replaying a conversation
must leave the timestamp alone. The daemon regression test
`TestMeteringKeepsTheSelectedTranscript` also leaves an older valid
conversation in the private home. Context recovery and live metering
must both follow the launch selected by the adapter.

The contract adapter supplies launch paths and checks transcript readiness.
The parent keeps the synthetic provider and MCP fixtures running. This
trial covers daemon adoption and message routing with that adapter.
Production launch preparation, gate verification, MCP reconnection and
subscription renewal across daemon restarts remain separate checks.

The production launcher still uses private homes. Sharing native history
allows trusted local processes to inspect peer files even when PAO routes
messages to the correct agent.

#### Check history beyond the current transcript (#705)

The same command tests three layouts. After both rounds, each pane
opens `codex resume --all`. A separate check searches the fixture files
for each unique prompt marker, excluding the synthetic login.

| Layout | What the test checks |
| --- | --- |
| Shared home | Both prior answers are readable from the hook. The native picker shows both agents’ sessions. Both prompt markers appear in shared history, the index and SQLite files. |
| Private sessions directory | The hook finds only its own prior answer in the sessions directory. Both markers still appear in the shared history, index and SQLite files. |
| Private history | The picker shows both sessions for the current agent and no peer marker. Each private history, index and database contains its own marker. Neither marker appears in the shared files scanned. |

The last layout uses project-local `sqlite_home` and `log_dir` under a
private mount. It also mounts a private `sessions` directory,
`history.jsonl`, `session_index.jsonl` and the index lock at their
native paths. The login stays in the shared directory.

This is an experiment with a fresh disposable home. It does not hide
pre-existing state in an operator’s home. A single-file mount can also
block the atomic replacement used by [Codex index cleanup](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/rollout/src/session_index.rs#L75-L117).
The test covers normal append and relaunch. It leaves archive and
deletion, credential visibility and renewal, model tool access, the
production gate and provider authorization for unattended work unverified.

#### Private native homes with one synthetic login (#701)

Run the same fixture with `-run '^TestNativeLinkedLogin$'`. It gives each
tmux pane a complete private Codex home. Each home has its own trust
settings, session directory, history, index, database and logs. A link
inside each test namespace points at the same synthetic `auth.json` in
a separate directory. No individual history files are mount points.
The operator's real home and login are never mounted.

The history trial checks both launches, hook visibility, project-local
MCP routing, the unfiltered resume picker and prompt markers on disk.
The shared directory contains only the synthetic login. On renewal,
Codex also creates `auth.json.lock`. The two links survive and the
target inode changes, consistent with the pinned CLI's
[credential replacement](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/login/src/auth/storage.rs#L367-L385)
and [commit lock](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/login/src/auth/storage_commit.rs#L64-L99).

Staggered expiry produced one exchange. Simultaneous expiry still
produced two exchanges and one interrupted turn. The lock protects
credential commits. It did not prevent duplicate redemption at the
synthetic issuer. Both agents can reach the same writable credential
directory. This experiment provides no credential isolation or provider
authorization. ADR 0123 still applies to temporary agents.

#### Configured agents sharing the service login

Run `-run '^TestConfiguredSharedPair$|^TestConfiguredModes$/.*shared$'`
with the native binary and the contract and spike build tags. The pair
uses the configured adapter and a single synthetic service login. The
test reviews each fixture hook, delivers a different marker to each
tmux session and waits for both requests before replying. Each MCP
server checks its own bearer. Replay must match each prompt and reply.
Run `-run "^TestConfiguredMixedPair$"` with the same options to keep
one agent private on the same account. Its first launch must refuse a
missing login even with the service login present. After setup the two
requests must use their respective synthetic sessions on the same workspace.

The auto and skip cases exercise patching, a build and refusal to read
the service credential from the command sandbox. See the
[operator warning](../codex.md#share-your-native-login) for the trust
required by the outer Codex process. These trials do not measure renewal
frequency or establish a 30-day login interval.

Run `-run '^TestSubscriptionRotation$/^service-writer$'` to exercise a
401, native renewal and relaunch through the configured adapter. The test
checks that the target inode changes, the link survives, readiness still
passes and the next launch needs no extra renewal. Run
`-run '^TestContract$/^service-mismatch$'` to verify that the pinned
CLI refuses a different workspace before launch and leaves the synthetic
login file and link in place.

#### Reloading a login during a turn (#611)

Run the linked login fixture with `-run '^TestNativeReaderReload$'`.
Only the left pane can write the synthetic login directory. The right
pane can read the credentials. The synthetic issuer identifies each
pane and fails the test if the reader requests a refresh.

The model fixture holds the right pane's tool result after its hook
denies an image read. It rejects the left pane's request and waits
for that pane to use the replacement token before returning a 401
to the right pane. The reader must resubmit the same denial once
with the replacement token. The fixture checks one hook invocation
per task, one exchange overall and successful work after relaunch.

This ordering requires the new login to be saved before the reader
handles the 401. It leaves simultaneous expiry unresolved. The probe
covers a denied tool call and uses no live subscription.

#### Simultaneous expiry with a read-only login (#611)

Run `-run '^TestNativeReaderDenial$'` with the same prerequisites.
Both native tmux panes use the standard provider and renewal hostnames
without a refresh URL override. Each has a separate PAO egress route.
The fixture maps both destinations to local TLS servers for the writer.
The reader can reach the model. Its attempts to reach the renewal host
resolve to an address that PAO blocks before TLS. The fixture dialer
also refuses to connect the reader to the issuer.

The reader submits a denied tool result before the model returns 401
to both panes. The issuer withholds the writer's replacement until the
reader has tried to reach the renewal host twice. The pinned CLI retries
the stale result, reloads the file and finishes the original turn.
The test requires one exchange, one accepted submission of the reader's
result with the new login, one hook invocation per task, separate
transcripts and successful relaunch.

Only this synthetic setup supplies the per-role routing. The worker
can read the login and has a loopback proxy without network namespace
enforcement. This test does not establish a production network boundary,
a retry duration guarantee or recovery if the writer exits. It covers
a denied tool call. It does not authorize sharing a live subscription.
ADR 0123 still applies.

#### Two configured panes renewing a shared login (#707)

Using the private history layout above, run

```sh
PAO_TEST_CODEX_BIN=/absolute/path/to/native/codex \
  go test -race -count=1 -tags contract,spike -v \
  -run '^TestNativePairedExpiry$' ./internal/backend/codex
```

The test waits for both foreground requests to present the original
bearer. A loopback issuer accepts one synthetic refresh grant. No PAO
component reads or distributes the replacement. Background requests
from other models get a fixture reply so they cannot trigger this race.

- **Staggered expiry.** The second pane receives its 401 after the first
  pane has used the replacement. One exchange suffices. Both turns
  finish and both panes pass the gate and transcript checks.
- **Simultaneous expiry.** The issuer holds its first response until it
  receives the same grant twice. It rejects the duplicate. One pane
  completes its turn. The other displays a sign-in error before reaching
  the tool hook. Once the peer has used the replacement, a distinct
  prompt succeeds in the affected pane without a restart or login.
  Streaming and replay show the interrupted prompt, the new prompt
  and only the new answer.

Both cases also start fresh panes and check that they use the renewed
login. A passing simultaneous test reproduces an interrupted turn.
The fixture deliberately keeps the replacement valid after duplicate
redemption. Real provider behavior, a minimum login lifetime and
permission to share a subscription across workers remain unverified.
This test does not authorize automatic replay of interrupted tasks.

#### Renewal before the first task (#707)

Run the same fixture with `-run '^TestNativeProactiveExpiry$'`. It
seeds a synthetic access token with three minutes left, inside the
[five-minute window in Codex 0.179.0](https://github.com/openai/codex/blob/rust-v0.179.0/codex-rs/login/src/auth/manager.rs#L3911-L3926).
The model endpoint never challenges the initial bearer. Each tmux
pane has a distinct query parameter at the same loopback issuer so
the test can tell two callers apart from a retry by one caller.

When the second pane started after the first had saved a replacement,
the issuer saw one exchange. When both launched together and the
issuer held the first response, it saw the same grant from both
panes before either received a task. The issuer rejected the duplicate
and kept the replacement valid. Both panes completed their first tasks
and passed the gate, streaming and relaunch checks in both cases.

Ordering launches covered this startup case only. The foreground
expiry test above exercises a separate race after startup. Neither
result establishes how a live issuer would handle duplicate redemption.
